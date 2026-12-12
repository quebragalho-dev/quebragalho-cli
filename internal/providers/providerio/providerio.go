package providerio

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/providercatalog"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
	"github.com/quebragalho-dev/quebragalho-cli/internal/trace"
)

const maxSSELineBytes = 16 * 1024 * 1024

var ErrStreamIdle = errors.New("idle timeout (upstream stopped sending data)")

var ErrStreamStalled = errors.New("stream stalled (upstream kept the connection alive but produced no output)")

func StreamTimeoutMessage(err error, idleTimeout time.Duration) string {
	if errors.Is(err, ErrStreamStalled) {
		return fmt.Sprintf("no output for %s (the model kept the connection alive but produced nothing — it may be stuck; try a faster model or lower reasoning effort)", ContentStallTimeout(idleTimeout))
	}
	return fmt.Sprintf("idle timeout after %s (upstream stopped sending data)", idleTimeout)
}

const DefaultStreamIdleTimeout = 5 * time.Minute

func ContentStallTimeout(idleTimeout time.Duration) time.Duration {
	if idleTimeout <= 0 {
		return 0
	}
	extra := idleTimeout / 5
	if idleTimeout > math.MaxInt64-extra {
		return math.MaxInt64
	}
	return idleTimeout + extra
}

const streamIdleTimeoutEnv = "QG_STREAM_IDLE_TIMEOUT"

func ResolveStreamIdleTimeout(option time.Duration) time.Duration {
	if option > 0 {
		return option
	}
	if raw := strings.TrimSpace(os.Getenv(streamIdleTimeoutEnv)); raw != "" {
		switch strings.ToLower(raw) {
		case "0", "off", "none", "disabled":
			return 0
		}
		if d, err := time.ParseDuration(raw); err == nil && d > 0 {
			return d
		}
		if secs, err := strconv.Atoi(raw); err == nil && secs > 0 {
			return time.Duration(secs) * time.Second
		}
	}
	return DefaultStreamIdleTimeout
}

func NormalizeBaseURL(baseURL string, defaultBaseURL string, label string) (string, error) {
	baseURL = strings.TrimSpace(baseURL)
	if baseURL == "" {
		baseURL = defaultBaseURL
	}
	baseURL = strings.TrimRight(baseURL, "/")
	if _, err := url.ParseRequestURI(baseURL); err != nil {
		return "", fmt.Errorf("invalid %s base URL: %w", label, err)
	}
	return baseURL, nil
}

var sharedHTTPClient = func() *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = 120 * time.Second
	transport.IdleConnTimeout = 30 * time.Second
	// Periodically close idle connections to prevent stale HTTP/2
	// connections from causing PROTOCOL_ERROR on the next request.
	// OpenRouter (and other HTTP/2 backends) can silently RST or
	// GOAWAY a connection that has been idle in the pool; the next
	// request over that connection gets a PROTOCOL_ERROR.
	if runtime.GOOS != "darwin" {
		startIdleConnCloser(transport, defaultIdleConnCloseInterval)
	}
	transport.DisableKeepAlives = runtime.GOOS == "darwin"
	return &http.Client{Transport: transport}
}()

const defaultIdleConnCloseInterval = 30 * time.Second

func startIdleConnCloser(transport *http.Transport, interval time.Duration) func() {
	if interval <= 0 || transport == nil {
		return func() {}
	}
	ticker := time.NewTicker(interval)
	done := make(chan struct{})
	go func() {
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				transport.CloseIdleConnections()
			}
		}
	}()
	return func() {
		select {
		case <-done:
		default:
			close(done)
		}
	}
}

func HTTPClient(client *http.Client) *http.Client {
	if client != nil {
		return client
	}
	return sharedHTTPClient
}

func SendEvent(ctx context.Context, events chan<- qgruntime.StreamEvent, event qgruntime.StreamEvent) {
	select {
	case <-ctx.Done():
		if event.Type == qgruntime.StreamEventError {
			select {
			case events <- event:
			default:
			}
		}
	case events <- event:
	}
}

func scanSSEPayloads(scanner *bufio.Scanner, handle func(data string) bool, onComment func() bool) error {
	dataLines := []string{}
	sawDone := false
	flush := func() bool {
		if len(dataLines) == 0 {
			return true
		}
		data := strings.TrimSpace(strings.Join(dataLines, "\n"))
		dataLines = dataLines[:0]
		if data == "" {
			return true
		}
		if data == "[DONE]" {
			sawDone = true
			return true
		}
		return handle(data)
	}

	for scanner.Scan() {
		line := strings.TrimRight(scanner.Text(), "\r")
		if line == "" {
			if !flush() {
				return nil
			}
			continue
		}
		if strings.HasPrefix(line, ":") {
			if onComment != nil && !onComment() {
				return nil
			}
			continue
		}
		if strings.HasPrefix(line, "data:") {
			fragment := strings.TrimLeft(strings.TrimPrefix(line, "data:"), " \t")
			if strings.TrimSpace(fragment) == "[DONE]" {
				if len(dataLines) > 0 && !flush() {
					return nil
				}
				sawDone = true
				return nil
			}
			dataLines = append(dataLines, fragment)
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	if !flush() {
		return nil
	}
	if !sawDone {
		return fmt.Errorf("sse stream ended without [DONE] terminator: %w", io.ErrUnexpectedEOF)
	}
	return nil
}

func ScanSSEDataWithContext(
	ctx context.Context,
	cancel context.CancelFunc,
	reader io.Reader,
	idleTimeout time.Duration,
	handle func(data string) bool,
) error {
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 0, 4096), maxSSELineBytes)

	type payload struct {
		data      string
		keepAlive bool
	}
	payloads := make(chan payload)
	scanDone := make(chan error, 1)

	go func() {
		scanDone <- scanSSEPayloads(scanner, func(data string) bool {
			select {
			case payloads <- payload{data: data}:
				return true
			case <-ctx.Done():
				return false
			}
		}, func() bool {
			select {
			case payloads <- payload{keepAlive: true}:
				return true
			case <-ctx.Done():
				return false
			}
		})
		close(payloads)
	}()

	var idleC, contentC <-chan time.Time
	resetIdle := func() {}
	resetContent := func() {}
	if idleTimeout > 0 {
		reset := func(t *time.Timer, d time.Duration) func() {
			return func() {
				if !t.Stop() {
					select {
					case <-t.C:
					default:
					}
				}
				t.Reset(d)
			}
		}
		idle := time.NewTimer(idleTimeout)
		defer idle.Stop()
		idleC = idle.C
		resetIdle = reset(idle, idleTimeout)

		contentTimeout := ContentStallTimeout(idleTimeout)
		content := time.NewTimer(contentTimeout)
		defer content.Stop()
		contentC = content.C
		resetContent = reset(content, contentTimeout)
	}

	for {
		select {
		case <-ctx.Done():
			cancel()
			return ctx.Err()
		case <-idleC:
			cancel()
			return ErrStreamIdle
		case <-contentC:
			cancel()
			return ErrStreamStalled
		case item, ok := <-payloads:
			if !ok {
				if err := <-scanDone; err != nil {
					return err
				}
				if err := ctx.Err(); err != nil {
					return err
				}
				return nil
			}
			resetIdle()
			if item.keepAlive {
				continue
			}
			resetContent()
			if !handle(item.data) {
				cancel()
				return nil
			}
			trace.FromContext(ctx).StampFirstToken()
		}
	}
}

func ClassifiedError(statusCode int, message string, secrets ...string) string {
	if statusCode == http.StatusForbidden && isModelNotAllowed(message) {
		return Redact("provider request error: "+message, secrets...)
	}
	switch statusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		curated := "auth error: your API key is missing or invalid — set " + providercatalog.KeyEnvHint + " in your environment or run `qg login` (see `qg setup qg`), then retry."
		if detail := strings.TrimSpace(Redact(message, secrets...)); detail != "" {
			return curated + " (provider said: " + detail + ")"
		}
		return curated
	case http.StatusTooManyRequests, http.StatusServiceUnavailable, 529:
		return Redact("rate limit error: "+message, secrets...)
	default:
		prefix := "provider error: "
		if statusCode >= http.StatusBadRequest && statusCode < http.StatusInternalServerError {
			prefix = "provider request error: "
		}
		return Redact(prefix+message, secrets...)
	}
}

func isModelNotAllowed(message string) bool {
	lowered := strings.ToLower(message)
	return strings.Contains(lowered, "model_not_allowed") || strings.Contains(lowered, "model not allowed")
}

var tokenShape = regexp.MustCompile(`^[A-Za-z0-9._\-]{16,}$`)

func looksLikeToken(w string) bool {
	w = strings.Trim(w, ".,;:\"'`)(")
	if !tokenShape.MatchString(w) {
		return false
	}
	if len(w) >= 24 {
		return true
	}
	return strings.ContainsAny(w, "0123456789")
}

func Redact(message string, secrets ...string) string {
	for _, secret := range secrets {
		if secret != "" {
			message = strings.ReplaceAll(message, secret, "[REDACTED]")
		}
	}
	words := strings.Fields(message)
	for index := 0; index < len(words)-1; index++ {
		if strings.EqualFold(strings.TrimRight(words[index], ":"), "Bearer") && looksLikeToken(words[index+1]) {
			words[index+1] = "[REDACTED]"
		}
	}
	return strings.Join(words, " ")
}

var upstreamFailureMarkers = []string{
	"TLS handshake timeout",
	"context deadline exceeded",
	"connection refused",
	"no such host",
	"network is unreachable",
	"i/o timeout",
}

func UpstreamUnreachable(message string) (string, bool) {
	reason := ""
	for _, marker := range upstreamFailureMarkers {
		if strings.Contains(message, marker) {
			reason = marker
			break
		}
	}
	host := upstreamHost(message)
	if reason == "" || host == "" {
		return message, false
	}

	return "upstream unreachable: the model server could not connect to " + host +
		" (" + reason + "). The request never reached the model — this is a network failure " +
		"between the model server and its upstream, not a model error. Verify the host is " +
		"reachable from the machine running the model server (DNS/proxy/VPN/firewall); a local " +
		"daemon proxying a cloud model — e.g. an Ollama daemon serving a \"-cloud\" model — must " +
		"itself be able to reach the internet.", true
}

func upstreamHost(message string) string {
	if index := strings.Index(message, "\"http"); index >= 0 {
		rest := message[index+1:]
		if end := strings.IndexByte(rest, '"'); end >= 0 {
			if parsed, err := url.Parse(rest[:end]); err == nil && parsed.Host != "" {
				return parsed.Host
			}
		}
	}
	const dialPrefix = "dial tcp "
	if index := strings.Index(message, dialPrefix); index >= 0 {
		rest := message[index+len(dialPrefix):]
		if end := strings.Index(rest, ": "); end >= 0 {
			rest = rest[:end]
		}
		if host := strings.TrimSpace(rest); host != "" && !strings.Contains(host, " ") {
			return host
		}
	}
	return ""
}

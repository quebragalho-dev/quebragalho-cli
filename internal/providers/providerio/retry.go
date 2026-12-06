package providerio

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/trace"
)

const defaultMaxRetryAttempts = 6

const maxBackoff = 30 * time.Second

var retryBackoffBase = 2 * time.Second

func ShrinkBackoffForTest() func() {
	savedRetry, savedPreSend := retryBackoffBase, preSendBackoffBase
	retryBackoffBase = time.Millisecond
	preSendBackoffBase = time.Millisecond
	return func() {
		retryBackoffBase = savedRetry
		preSendBackoffBase = savedPreSend
	}
}

const preSendMaxAttempts = 3

var preSendBackoffBase = 500 * time.Millisecond

type callerRetryKey struct{}

func WithCallerRetry(ctx context.Context) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, callerRetryKey{}, true)
}

func CallerOwnsRetry(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	owned, _ := ctx.Value(callerRetryKey{}).(bool)
	return owned
}

type StatusError struct {
	StatusCode int
	RetryAfter time.Duration
	Message    string
}

func (e *StatusError) Error() string {
	if e == nil {
		return ""
	}
	return e.Message
}

func doOnce(ctx context.Context, client *http.Client, method string, url string, body []byte, setHeader func(*http.Request)) (*http.Response, error) {
	request, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if setHeader != nil {
		setHeader(request)
	}
	connectSpan := trace.FromContext(ctx).Span(trace.SpanProviderConnect)
	response, err := client.Do(request)
	connectSpan.End()
	return response, err
}

func SendWithRetry(
	ctx context.Context,
	client *http.Client,
	method string,
	url string,
	body []byte,
	setHeader func(*http.Request),
	maxAttempts int,
) (*http.Response, error) {
	if maxAttempts <= 0 {
		maxAttempts = defaultMaxRetryAttempts
	}
	if client == nil {
		client = http.DefaultClient
	}
	redirected := false
	callerCheckRedirect := client.CheckRedirect
	redirectAwareClient := *client
	redirectAwareClient.CheckRedirect = func(request *http.Request, via []*http.Request) error {
		redirected = true
		if callerCheckRedirect != nil {
			return callerCheckRedirect(request, via)
		}
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		return nil
	}
	if CallerOwnsRetry(ctx) {
		response, err := doOnce(ctx, &redirectAwareClient, method, url, body, setHeader)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, err
		}
		if ctx.Err() != nil {
			_ = response.Body.Close()
			return nil, ctx.Err()
		}
		return response, nil
	}
	preSendAttempts := 0
	statusAttempts := 0
	for {
		redirected = false
		request, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		if setHeader != nil {
			setHeader(request)
		}

		connectSpan := trace.FromContext(ctx).Span(trace.SpanProviderConnect)
		response, err := redirectAwareClient.Do(request)
		connectSpan.End()
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if isPreSendTransportError(err) && !redirected {
				preSendAttempts++
				if preSendAttempts < preSendMaxAttempts {
					if r := trace.FromContext(ctx); r != nil {
						r.Counter(trace.CounterRetryCount, 1)
					}
					if preSendBackoff(ctx, preSendAttempts) {
						continue
					}
					return nil, ctx.Err()
				}
			}
			return nil, err
		}

		preSendAttempts = 0

		if ShouldRetryStatus(response.StatusCode) {
			statusAttempts++
			if statusAttempts < maxAttempts {
				if r := trace.FromContext(ctx); r != nil {
					r.Counter(trace.CounterRetryCount, 1)
				}
				wait := RetryAfter(response)
				_ = response.Body.Close()
				if Backoff(ctx, statusAttempts, wait) {
					continue
				}
				return nil, ctx.Err()
			}
		}

		if ctx.Err() != nil {
			_ = response.Body.Close()
			return nil, ctx.Err()
		}
		return response, nil
	}
}

func isPreSendTransportError(err error) bool {
	if err == nil {
		return false
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return !dnsErr.IsNotFound
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || isConnResetErrno(err) {
		return false
	}
	if opErr := connectOpError(err); opErr != nil && opErr.Timeout() {
		return true
	}
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "connection reset") ||
		strings.Contains(msg, "broken pipe") ||
		strings.Contains(msg, "i/o timeout") {
		return false
	}
	if connectOpError(err) != nil {
		for _, errno := range dialPreSendErrnos {
			if errors.Is(err, errno) {
				return true
			}
		}
		switch {
		case strings.Contains(msg, "connection refused"),
			strings.Contains(msg, "network is unreachable"),
			strings.Contains(msg, "no route to host"):
			return true
		}
	}
	if strings.Contains(msg, "tls handshake timeout") {
		return true
	}
	return false
}

func connectOpError(err error) *net.OpError {
	var opErr *net.OpError
	if errors.As(err, &opErr) && (opErr.Op == "dial" || opErr.Op == "proxyconnect") {
		return opErr
	}
	return nil
}

func ShouldRetryStatus(code int) bool {
	return code == http.StatusTooManyRequests || code == http.StatusServiceUnavailable || code == 529
}

func Backoff(ctx context.Context, attempt int, retryAfter time.Duration) bool {
	timer := time.NewTimer(backoffWait(attempt, retryAfter))
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func preSendBackoff(ctx context.Context, attempt int) bool {
	timer := time.NewTimer(preSendBackoffWait(attempt))
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func preSendBackoffWait(attempt int) time.Duration {
	exponent := attempt - 1
	if exponent > 5 {
		exponent = 5
	}
	if exponent < 0 {
		exponent = 0
	}
	wait := preSendBackoffBase * time.Duration(1<<exponent)
	if wait > maxBackoff {
		wait = maxBackoff
	}
	return wait
}

func backoffWait(attempt int, retryAfter time.Duration) time.Duration {
	wait := retryAfter
	if wait <= 0 {
		exponent := attempt - 1
		if exponent > 5 {
			exponent = 5
		}
		if exponent < 0 {
			exponent = 0
		}
		wait = retryBackoffBase * time.Duration(1<<exponent)
	}
	if wait > maxBackoff {
		wait = maxBackoff
	}
	return wait
}

func RetryAfter(response *http.Response) time.Duration {
	if response == nil {
		return 0
	}
	value := strings.TrimSpace(response.Header.Get("Retry-After"))
	if value == "" {
		return 0
	}
	if seconds, err := strconv.Atoi(value); err == nil {
		if seconds <= 0 {
			return 0
		}
		return time.Duration(seconds) * time.Second
	}
	if when, err := http.ParseTime(value); err == nil {
		if delay := time.Until(when); delay > 0 {
			return delay
		}
	}
	return 0
}

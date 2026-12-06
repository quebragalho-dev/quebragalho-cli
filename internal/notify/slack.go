package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/redaction"
)

const defaultWebhookTimeout = 10 * time.Second

const maxWebhookBodyBytes = 2 << 10

type WebhookLink struct {
	Label string `json:"label,omitempty"`
	URL   string `json:"url"`
}

// Shaped for a generic consumer and renderable by Slack incoming webhooks (top-level "text" field).
type webhookPayload struct {
	Text    string        `json:"text"`
	Type    string        `json:"type"`
	Message string        `json:"message"`
	Summary string        `json:"summary,omitempty"`
	Links   []WebhookLink `json:"links,omitempty"`
}

type WebhookConfig struct {
	URL          string
	Summary      string
	Links        []WebhookLink
	Client       *http.Client
	Logf         func(format string, args ...any)
	ExtraSecrets []string
}

type WebhookSink struct {
	url     string
	summary string
	links   []WebhookLink
	client  *http.Client
	logf    func(format string, args ...any)
	secrets []string
}

func NewWebhookSink(cfg WebhookConfig) *WebhookSink {
	client := cfg.Client
	if client == nil {
		client = &http.Client{Timeout: defaultWebhookTimeout}
	}
	return &WebhookSink{
		url:     strings.TrimSpace(cfg.URL),
		summary: cfg.Summary,
		links:   append([]WebhookLink(nil), cfg.Links...),
		client:  client,
		logf:    cfg.Logf,
		secrets: append([]string(nil), cfg.ExtraSecrets...),
	}
}

func (s *WebhookSink) Emit(event Event, message string) {
	if s == nil || s.url == "" {
		return
	}

	options := redaction.Options{ExtraSecretValues: append([]string{s.url}, s.secrets...)}
	safeMessage := redaction.RedactString(message, options)
	safeSummary := redaction.RedactString(s.summary, options)
	links := s.redactLinks(options)

	payload := webhookPayload{
		Text:    s.text(event, safeMessage),
		Type:    eventType(event),
		Message: safeMessage,
		Summary: safeSummary,
		Links:   links,
	}

	body, err := json.Marshal(payload)
	if err != nil {
		s.log("notify: webhook payload encode failed: %v", err)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), defaultWebhookTimeout)
	defer cancel()

	request, err := http.NewRequestWithContext(ctx, http.MethodPost, s.url, bytes.NewReader(body))
	if err != nil {
		s.log("notify: webhook request build failed: %v", err)
		return
	}
	request.Header.Set("Content-Type", "application/json")

	response, err := s.client.Do(request)
	if err != nil {
		s.log("notify: webhook delivery failed: %v", err)
		return
	}
	defer func() { _ = response.Body.Close() }()

	if response.StatusCode < 200 || response.StatusCode >= 300 {
		snippet := readSnippet(response.Body)
		s.log("notify: webhook returned %d %s", response.StatusCode, snippet)
		return
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, maxWebhookBodyBytes))
}

func (s *WebhookSink) text(event Event, safeMessage string) string {
	if strings.TrimSpace(safeMessage) != "" {
		return safeMessage
	}
	return DefaultMessage(event)
}

func (s *WebhookSink) redactLinks(options redaction.Options) []WebhookLink {
	if len(s.links) == 0 {
		return nil
	}
	out := make([]WebhookLink, 0, len(s.links))
	for _, link := range s.links {
		out = append(out, WebhookLink{
			Label: redaction.RedactString(link.Label, options),
			URL:   redaction.RedactString(link.URL, options),
		})
	}
	return out
}

func (s *WebhookSink) log(format string, args ...any) {
	if s.logf == nil {
		return
	}
	line := fmt.Sprintf(format, args...)
	options := redaction.Options{ExtraSecretValues: append([]string{s.url}, s.secrets...)}
	s.logf("%s", redaction.RedactString(line, options))
}

func (s *WebhookSink) logSinkPanic(recovered any, event Event) {
	s.log("notify: webhook sink panicked (%s): %v", eventType(event), recovered)
}

func eventType(event Event) string {
	switch event {
	case AwaitingInput:
		return "awaiting_input"
	default:
		return "completion"
	}
}

func readSnippet(body io.Reader) string {
	data, _ := io.ReadAll(io.LimitReader(body, maxWebhookBodyBytes))
	snippet := strings.TrimSpace(string(data))
	snippet = strings.ReplaceAll(snippet, "\n", " ")
	snippet = strings.ReplaceAll(snippet, "\r", " ")
	return snippet
}

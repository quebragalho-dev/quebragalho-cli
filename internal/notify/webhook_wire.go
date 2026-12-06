package notify

import "strings"

const (
	EnvWebhookURL     = "QG_NOTIFY_WEBHOOK_URL"
	EnvWebhookSummary = "QG_NOTIFY_WEBHOOK_SUMMARY"
)

func MaybeAddWebhookSink(n *Notifier, env func(string) string, logf func(format string, args ...any)) {
	if n == nil || env == nil {
		return
	}
	url := strings.TrimSpace(env(EnvWebhookURL))
	if url == "" {
		return
	}
	n.AddSink(NewWebhookSink(WebhookConfig{
		URL:     url,
		Summary: strings.TrimSpace(env(EnvWebhookSummary)),
		Logf:    logf,
	}))
}

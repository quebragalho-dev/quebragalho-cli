package sandbox

import (
	"reflect"
	"testing"
)

func TestScrubSensitiveEnvDropsNotifyWebhookURL(t *testing.T) {
	env := []string{
		"PATH=/usr/bin",
		"QG_NOTIFY_WEBHOOK_URL=https://hooks.example.test/token-secret",
		"qg_notify_webhook_url=https://hooks.example.test/lowercase",
		"QG_NOTIFY_WEBHOOK_SUMMARY=nightly audit run",
		"HOME=/home/u",
	}

	got := scrubSensitiveEnvWithHeuristic(env, true)
	want := []string{
		"PATH=/usr/bin",
		"QG_NOTIFY_WEBHOOK_SUMMARY=nightly audit run",
		"HOME=/home/u",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("scrubSensitiveEnv() = %v, want %v", got, want)
	}
}

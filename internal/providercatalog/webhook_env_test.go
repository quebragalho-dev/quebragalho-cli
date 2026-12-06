package providercatalog

import (
	"reflect"
	"testing"
)

func TestWithoutQGCredentialsDropsWebhookURLKeepsSummary(t *testing.T) {
	env := []string{
		"PATH=/usr/bin",
		"QG_API_KEY=qg-sk-primary",
		"QG_NOTIFY_WEBHOOK_URL=https://hooks.example.test/token-secret",
		"qg_notify_webhook_url=https://hooks.example.test/lowercase",
		"QG_NOTIFY_WEBHOOK_SUMMARY=nightly audit run",
		"HOME=/home/u",
	}
	original := append([]string(nil), env...)

	got := WithoutQGCredentials(env)
	want := []string{
		"PATH=/usr/bin",
		"QG_NOTIFY_WEBHOOK_SUMMARY=nightly audit run",
		"HOME=/home/u",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("WithoutQGCredentials() = %v, want %v", got, want)
	}
	if !reflect.DeepEqual(env, original) {
		t.Fatal("WithoutQGCredentials modified its input")
	}
}

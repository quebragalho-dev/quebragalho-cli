package openai

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
)

type oauthRecorder struct {
	mu     sync.Mutex
	auth   []string
	forced []bool
}

func (recorder *oauthRecorder) resolver(_ context.Context, forceRefresh bool) (string, string, bool, error) {
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	recorder.forced = append(recorder.forced, forceRefresh)
	return "Authorization", fmt.Sprintf("Bearer token-%d", len(recorder.forced)), true, nil
}

func (recorder *oauthRecorder) record(r *http.Request) int {
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	recorder.auth = append(recorder.auth, r.Header.Get("Authorization"))
	return len(recorder.auth)
}

func TestStreamCompletionResolvesOAuthTokenPerRequest(t *testing.T) {
	t.Parallel()
	recorder := &oauthRecorder{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		recorder.record(r)
		writeSSE(w, `{"choices":[{"delta":{"content":"ok"},"finish_reason":"stop"}]}`)
		writeSSE(w, `[DONE]`)
	}))
	defer server.Close()

	provider, err := New(Options{APIKey: "sk-unused", BaseURL: server.URL, Model: "gpt-test", OAuthResolver: recorder.resolver})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	for range 2 {
		events := collectProviderEvents(t, provider)
		if len(eventsOfType(events, qgruntime.StreamEventError)) != 0 {
			t.Fatalf("events = %#v, want no error", events)
		}
	}
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	if strings.Join(recorder.auth, ",") != "Bearer token-1,Bearer token-2" {
		t.Fatalf("Authorization = %v, want a freshly resolved bearer per request instead of the API key", recorder.auth)
	}
	if len(recorder.forced) != 2 || recorder.forced[0] || recorder.forced[1] {
		t.Fatalf("forceRefresh = %v, want two plain resolutions", recorder.forced)
	}
}

func TestStreamCompletionForcesOneOAuthRefreshOn401(t *testing.T) {
	t.Parallel()
	recorder := &oauthRecorder{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if recorder.record(r) == 1 {
			http.Error(w, `{"error":{"message":"expired"}}`, http.StatusUnauthorized)
			return
		}
		writeSSE(w, `{"choices":[{"delta":{"content":"ok"},"finish_reason":"stop"}]}`)
		writeSSE(w, `[DONE]`)
	}))
	defer server.Close()

	provider, err := New(Options{BaseURL: server.URL, Model: "gpt-test", OAuthResolver: recorder.resolver})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	events := collectProviderEvents(t, provider)
	if len(eventsOfType(events, qgruntime.StreamEventError)) != 0 {
		t.Fatalf("events = %#v, want the refreshed retry to succeed", events)
	}
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	if len(recorder.auth) != 2 || recorder.auth[1] != "Bearer token-2" {
		t.Fatalf("Authorization = %v, want one retry with the refreshed bearer", recorder.auth)
	}
	if len(recorder.forced) != 2 || recorder.forced[0] || !recorder.forced[1] {
		t.Fatalf("forceRefresh = %v, want exactly one forced refresh on the retry", recorder.forced)
	}
}

func TestStreamCompletionReportsRejectedOAuthLoginAfterOneRetry(t *testing.T) {
	t.Parallel()
	recorder := &oauthRecorder{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		recorder.record(r)
		http.Error(w, `{"error":{"message":"revoked"}}`, http.StatusUnauthorized)
	}))
	defer server.Close()

	provider, err := New(Options{BaseURL: server.URL, Model: "gpt-test", OAuthResolver: recorder.resolver})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	errorsSeen := eventsOfType(collectProviderEvents(t, provider), qgruntime.StreamEventError)
	if len(errorsSeen) != 1 || !strings.HasPrefix(errorsSeen[0].Error, "auth error:") || strings.Contains(errorsSeen[0].Error, "QG_API_KEY") {
		t.Fatalf("errors = %#v, want one account-login auth error", errorsSeen)
	}
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	if len(recorder.auth) != 2 {
		t.Fatalf("requests = %d, want the original plus a single refreshed retry", len(recorder.auth))
	}
}

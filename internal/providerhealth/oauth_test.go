package providerhealth

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"strings"
	"testing"

	"github.com/quebragalho-dev/quebragalho-cli/internal/config"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providercatalog"
)

func TestProbeAuthenticatesWithTheOAuthResolverAndRetriesOnceAfter401(t *testing.T) {
	var seen []string
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		seen = append(seen, r.Header.Get("Authorization"))
		status, body := http.StatusUnauthorized, `{"error":{"message":"expired"}}`
		if r.Header.Get("Authorization") == "Bearer at-fresh" {
			status, body = http.StatusOK, `{"data":[{"id":"m1"}]}`
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
	})}
	var forced []bool
	resolver := func(_ context.Context, forceRefresh bool) (string, string, bool, error) {
		forced = append(forced, forceRefresh)
		if forceRefresh {
			return "Authorization", "Bearer at-fresh", true, nil
		}
		return "Authorization", "Bearer at-stale", true, nil
	}

	result := Probe(context.Background(), Options{
		Profile:       config.ProviderProfile{Name: "corp", ProviderKind: config.ProviderKindOpenAICompatible, BaseURL: "https://gw.example.com/v1", Model: "m1"},
		Connectivity:  true,
		HTTPClient:    client,
		Resolver:      staticResolver{addr: netip.MustParseAddr("93.184.216.34")},
		OAuthResolver: resolver,
	})

	if result.Status != StatusPass {
		t.Fatalf("Status = %q, want pass: %#v", result.Status, result.Checks)
	}
	if auth := result.Check("provider.auth"); auth == nil || !strings.Contains(auth.Message, "OAuth") {
		t.Fatalf("provider.auth = %#v, want the OAuth credential reported", auth)
	}
	if len(seen) != 2 || seen[0] != "Bearer at-stale" || seen[1] != "Bearer at-fresh" {
		t.Fatalf("Authorization headers = %q, want the stale token then the forced refresh", seen)
	}
	if len(forced) != 2 || forced[0] || !forced[1] {
		t.Fatalf("resolver calls = %v, want one normal and one forced refresh", forced)
	}
	for _, check := range result.Checks {
		if strings.Contains(check.Message, "at-stale") || strings.Contains(check.Message, "at-fresh") {
			t.Fatalf("check %s leaked a token: %q", check.ID, check.Message)
		}
	}
}

func TestProbeReportsAnUnresolvableOAuthLoginWithoutTouchingTheNetwork(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("network reached although the OAuth credential failed")
		return nil, errors.New("unreachable")
	})}
	result := Probe(context.Background(), Options{
		Profile:      config.ProviderProfile{Name: "chatgpt", CatalogID: "chatgpt", AuthMethod: config.AuthMethodOAuth, Model: "gpt-5.5"},
		Connectivity: true,
		HTTPClient:   client,
		OAuthResolver: func(context.Context, bool) (string, string, bool, error) {
			return "", "", false, errors.New("o login de chatgpt expirou")
		},
	})
	auth := result.Check("provider.auth")
	if result.Status != StatusFail || auth == nil || auth.Status != StatusFail || !strings.Contains(auth.Message, "expirou") {
		t.Fatalf("result = %#v, want the OAuth failure as the auth check", result.Checks)
	}
}

func TestProbeSubscriptionTransportsDoNotProbeTheBackend(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("the subscription backend was probed")
		return nil, errors.New("unreachable")
	})}
	for _, profile := range []config.ProviderProfile{
		{Name: "chatgpt", CatalogID: "chatgpt", AuthMethod: config.AuthMethodOAuth, BaseURL: providercatalog.ChatGPTCodexBaseURL, Model: "gpt-5.5"},
		{Name: "google", CatalogID: "google", AuthMethod: config.AuthMethodOAuth, BaseURL: providercatalog.GoogleCodeAssistBaseURL, Model: "gemini-2.5-pro"},
	} {
		result := Probe(context.Background(), Options{
			Profile:      profile,
			Connectivity: true,
			HTTPClient:   client,
			OAuthResolver: func(context.Context, bool) (string, string, bool, error) {
				return "Authorization", "Bearer at-account", true, nil
			},
		})
		connectivity := result.Check("provider.connectivity")
		if result.Status != StatusPass || connectivity == nil || !strings.Contains(connectivity.Message, "not probed") {
			t.Fatalf("%s: result = %#v, want a passing account check without probing", profile.Name, result.Checks)
		}
	}
	missing := Probe(context.Background(), Options{
		Profile:      config.ProviderProfile{Name: "chatgpt", CatalogID: "chatgpt", AuthMethod: config.AuthMethodOAuth, Model: "gpt-5.5"},
		Connectivity: true,
		HTTPClient:   client,
	})
	if auth := missing.Check("provider.auth"); missing.Status != StatusFail || auth == nil || auth.Status != StatusFail {
		t.Fatalf("result = %#v, want an account profile without a login to fail the auth check", missing.Checks)
	}
}

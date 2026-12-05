package mcp

import (
	"context"
	"errors"
	"math/rand"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

func TestResolveAuthorizationServerSkipsDiscoveryWhenEndpointsAreConfiguredProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(20261217))
	for iteration := 0; iteration < 120; iteration++ {
		var hits atomic.Int32
		client := &http.Client{Transport: roundTripperCountingProperty(func(request *http.Request) (*http.Response, error) {
			hits.Add(1)
			return nil, errors.New("discovery must not run")
		})}
		authorization := randomOAuthConfiguredURL(rng, "authorize")
		token := randomOAuthConfiguredURL(rng, "token")
		registration := randomOAuthConfiguredURL(rng, "register")
		if rng.Intn(4) == 0 {
			registration = ""
		}
		metadata, err := resolveAuthorizationServer(context.Background(), client, "http://127.0.0.1/mcp", OAuthConfig{
			AuthorizationEndpoint: authorization,
			TokenEndpoint:         token,
			RegistrationEndpoint:  registration,
		})
		if err != nil {
			t.Fatalf("iteration %d: resolveAuthorizationServer() error = %v", iteration, err)
		}
		if hits.Load() != 0 {
			t.Fatalf("iteration %d: discovery HTTP requests = %d, want 0", iteration, hits.Load())
		}
		if metadata.AuthorizationEndpoint != strings.TrimSpace(authorization) || metadata.TokenEndpoint != strings.TrimSpace(token) || metadata.RegistrationEndpoint != strings.TrimSpace(registration) {
			t.Fatalf("iteration %d: metadata = %#v, want configured endpoints", iteration, metadata)
		}
	}
}

type roundTripperCountingProperty func(*http.Request) (*http.Response, error)

func (fn roundTripperCountingProperty) RoundTrip(request *http.Request) (*http.Response, error) {
	return fn(request)
}

func randomOAuthConfiguredURL(rng *rand.Rand, path string) string {
	hosts := []string{"issuer.example", "auth.example", "accounts.example"}
	padding := []string{"", "  ", "\t"}[rng.Intn(3)]
	return padding + "https://" + hosts[rng.Intn(len(hosts))] + "/" + path + padding
}

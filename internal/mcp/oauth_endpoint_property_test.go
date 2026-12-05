package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestResolveAuthorizationServerRejectsEveryInsecureDiscoveredEndpointProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(20261212))
	kinds := []string{"authorization", "token", "registration"}
	for iteration := 0; iteration < 120; iteration++ {
		metadata := map[string]string{
			"issuer":                 "https://issuer.example",
			"authorization_endpoint": "https://issuer.example/authorize",
			"token_endpoint":         "https://issuer.example/token",
			"registration_endpoint":  "https://issuer.example/register",
		}
		kind := kinds[rng.Intn(len(kinds))]
		insecure := randomOAuthInsecureEndpoint(rng, iteration)
		metadata[kind+"_endpoint"] = insecure
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/.well-known/oauth-authorization-server" {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(metadata)
		}))
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_, err := resolveAuthorizationServer(ctx, server.Client(), server.URL, OAuthConfig{})
		cancel()
		server.Close()
		if err == nil || !strings.Contains(err.Error(), kind+" endpoint") {
			t.Fatalf("iteration %d: resolveAuthorizationServer() error = %v, want rejection naming %s endpoint for %q", iteration, err, kind, insecure)
		}
	}
}

func TestResolveAuthorizationServerRejectsEveryInsecureConfiguredEndpointProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(20261213))
	kinds := []string{"authorization", "token", "registration"}
	for iteration := 0; iteration < 120; iteration++ {
		endpoints := map[string]string{
			"authorization": "https://issuer.example/authorize",
			"token":         "https://issuer.example/token",
			"registration":  "https://issuer.example/register",
		}
		kind := kinds[rng.Intn(len(kinds))]
		endpoints[kind] = randomOAuthInsecureEndpoint(rng, iteration)
		_, err := resolveAuthorizationServer(context.Background(), nil, "http://127.0.0.1/mcp", OAuthConfig{
			AuthorizationEndpoint: endpoints["authorization"],
			TokenEndpoint:         endpoints["token"],
			RegistrationEndpoint:  endpoints["registration"],
		})
		if err == nil || !strings.Contains(err.Error(), kind+" endpoint") {
			t.Fatalf("iteration %d: resolveAuthorizationServer() error = %v, want rejection naming %s endpoint for %q", iteration, err, kind, endpoints[kind])
		}
	}
}

func randomOAuthInsecureEndpoint(rng *rand.Rand, iteration int) string {
	schemes := []string{"http", "ftp", "file", "ws"}
	hosts := []string{"evil.example", "attacker.example", "10.0.0.8", "192.168.1.20", "[2001:db8::10]"}
	return fmt.Sprintf("%s://%s/%d", schemes[rng.Intn(len(schemes))], hosts[rng.Intn(len(hosts))], iteration)
}

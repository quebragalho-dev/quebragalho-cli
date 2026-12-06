package mcp

import (
	"context"
	"encoding/json"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestHTTPClientRefusesEveryCrossOriginCredentialRedirectProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(20261208))
	statuses := []int{http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect}
	headerNames := []string{"X-Api-Key", "X-Client-Token", "X-MCP-Secret"}
	for iteration := 0; iteration < 40; iteration++ {
		var targetHits atomic.Int32
		target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			targetHits.Add(1)
			if r.Method != http.MethodPost {
				w.WriteHeader(http.StatusOK)
				return
			}
			var message rpcMessage
			if err := json.NewDecoder(r.Body).Decode(&message); err != nil {
				w.WriteHeader(http.StatusOK)
				return
			}
			switch message.Method {
			case "initialize":
				writeHTTPRPCResponseProperty(t, w, message.ID, map[string]any{"protocolVersion": "2024-11-05"})
			case "notifications/initialized":
				w.WriteHeader(http.StatusAccepted)
			default:
				writeHTTPRPCResponseProperty(t, w, message.ID, map[string]any{})
			}
		}))
		status := statuses[rng.Intn(len(statuses))]
		location := target.URL + "/" + randomMCPRedirectToken(rng, 6) + "?r=" + randomMCPRedirectToken(rng, 4)
		redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, location, status)
		}))
		headerName := headerNames[rng.Intn(len(headerNames))]
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		client, err := ConnectWithOptions(ctx, Server{
			Name:    "redirect-property",
			Type:    ServerTypeHTTP,
			URL:     redirector.URL + "/mcp",
			Headers: map[string]string{headerName: "secret"},
		}, ConnectOptions{})
		if client != nil {
			_ = client.Close()
		}
		cancel()
		if err == nil || !strings.Contains(err.Error(), "cross-origin redirect") {
			t.Errorf("iteration %d: ConnectWithOptions() error = %v, want cross-origin redirect error for status %d", iteration, err, status)
		}
		if hits := targetHits.Load(); hits != 0 {
			t.Errorf("iteration %d: redirect target hits = %d, want 0 for status %d", iteration, hits, status)
		}
		redirector.Close()
		target.Close()
		if t.Failed() {
			return
		}
	}
}

func randomMCPRedirectToken(rng *rand.Rand, length int) string {
	alphabet := "abcdefghijklmnopqrstuvwxyz0123456789"
	out := make([]byte, length)
	for index := range out {
		out[index] = alphabet[rng.Intn(len(alphabet))]
	}
	return string(out)
}

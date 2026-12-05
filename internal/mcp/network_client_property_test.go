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

func TestNetworkClientRejectsEveryMethodBearingCallResponseProperty(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	rng := rand.New(rand.NewSource(20261205))
	methods := make([]string, 48)
	for index := range methods {
		methods[index] = "server/" + randomMCPMethodToken(rng, 5+rng.Intn(15))
	}
	methods = append(methods, "roots/list", "sampling/createMessage", "elicitation/create", "notifications/progress")
	var methodIndex atomic.Int32

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		message := readHTTPRPCMessageProperty(t, r)
		switch message.Method {
		case "initialize":
			writeHTTPRPCResponseProperty(t, w, message.ID, map[string]any{"protocolVersion": "2024-11-05"})
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		case "tools/call":
			method := methods[int(methodIndex.Load())]
			w.Header().Set("Content-Type", "application/json")
			if err := json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      message.ID,
				"method":  method,
				"params":  map[string]any{},
			}); err != nil {
				t.Errorf("write method-bearing response: %v", err)
			}
		default:
			writeHTTPRPCResponseProperty(t, w, message.ID, map[string]any{})
		}
	}))
	defer upstream.Close()

	client, err := ConnectWithOptions(ctx, Server{Name: "plain", Type: ServerTypeHTTP, URL: upstream.URL}, ConnectOptions{})
	if err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	defer func() {
		if err := client.Close(); err != nil {
			t.Fatalf("Close() error = %v", err)
		}
	}()

	for iteration := 0; iteration < len(methods); iteration++ {
		methodIndex.Store(int32(iteration))
		method := methods[iteration]
		result, err := client.CallTool(ctx, "lookup", map[string]any{"query": method})
		if err == nil {
			t.Fatalf("iteration %d: CallTool() error = nil, result = %#v, want protocol error for method %q", iteration, result, method)
		}
		if !strings.Contains(err.Error(), `"`+method+`"`) {
			t.Fatalf("iteration %d: CallTool() error = %q, want it to name method %q", iteration, err, method)
		}
	}
}

func readHTTPRPCMessageProperty(t *testing.T, request *http.Request) rpcMessage {
	t.Helper()
	defer func() {
		if err := request.Body.Close(); err != nil {
			t.Fatalf("close HTTP JSON-RPC request body: %v", err)
		}
	}()
	var message rpcMessage
	if err := json.NewDecoder(request.Body).Decode(&message); err != nil {
		t.Fatalf("decode HTTP JSON-RPC request: %v", err)
	}
	return message
}

func writeHTTPRPCResponseProperty(t *testing.T, response http.ResponseWriter, id any, result any) {
	t.Helper()
	data, err := json.Marshal(result)
	if err != nil {
		t.Fatalf("marshal HTTP JSON-RPC result: %v", err)
	}
	response.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(response).Encode(rpcMessage{JSONRPC: "2.0", ID: id, Result: data}); err != nil {
		t.Fatalf("write HTTP JSON-RPC response: %v", err)
	}
}

func randomMCPMethodToken(rng *rand.Rand, length int) string {
	alphabet := "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_"
	out := make([]byte, length)
	for index := range out {
		out[index] = alphabet[rng.Intn(len(alphabet))]
	}
	return string(out)
}

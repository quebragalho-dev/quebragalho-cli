package openai

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
)

func TestStreamCleanEOFAfterPartialIsTransportError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeSSE(w, `{"choices":[{"delta":{"content":"PARCIAL"}}]}`)
	}))
	t.Cleanup(server.Close)

	stream, err := testProvider(t, server).StreamCompletion(context.Background(), qgruntime.CompletionRequest{})
	if err != nil {
		t.Fatalf("StreamCompletion: %v", err)
	}
	var sawError, sawDone bool
	var errText string
	for _, event := range readAll(stream) {
		switch event.Type {
		case qgruntime.StreamEventError:
			sawError = true
			errText = event.Error
		case qgruntime.StreamEventDone:
			sawDone = true
		}
	}
	if sawDone {
		t.Fatal("clean EOF after partial text must not emit Done")
	}
	if !sawError {
		t.Fatal("clean EOF after partial text must emit a transport error")
	}
	if !strings.Contains(strings.ToLower(errText), "eof") {
		t.Fatalf("error must read as a truncated transport failure, got %q", errText)
	}
}

func TestStreamEOFBeforeAnyByteIsTransportError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	t.Cleanup(server.Close)

	stream, err := testProvider(t, server).StreamCompletion(context.Background(), qgruntime.CompletionRequest{})
	if err != nil {
		t.Fatalf("StreamCompletion: %v", err)
	}
	var sawError, sawDone bool
	for _, event := range readAll(stream) {
		switch event.Type {
		case qgruntime.StreamEventError:
			sawError = true
		case qgruntime.StreamEventDone:
			sawDone = true
		}
	}
	if sawDone || !sawError {
		t.Fatalf("empty EOF must error, got done=%v err=%v", sawDone, sawError)
	}
}

func TestStreamLengthFinishWithoutDoneSucceeds(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeSSE(w, `{"choices":[{"delta":{"content":"cut by budget"},"finish_reason":"length"}]}`)
	}))
	t.Cleanup(server.Close)

	stream, err := testProvider(t, server).StreamCompletion(context.Background(), qgruntime.CompletionRequest{})
	if err != nil {
		t.Fatalf("StreamCompletion: %v", err)
	}
	collected := qgruntime.CollectStream(context.Background(), stream)
	if collected.Error != "" {
		t.Fatalf("length finish without [DONE] must not error (no false retry), got %q", collected.Error)
	}
	if collected.Text != "cut by budget" {
		t.Fatalf("text = %q", collected.Text)
	}
}

func TestStreamContentFilterFinishWithoutDoneSucceeds(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeSSE(w, `{"choices":[{"delta":{"content":"partial"},"finish_reason":"content_filter"}]}`)
	}))
	t.Cleanup(server.Close)

	stream, err := testProvider(t, server).StreamCompletion(context.Background(), qgruntime.CompletionRequest{})
	if err != nil {
		t.Fatalf("StreamCompletion: %v", err)
	}
	collected := qgruntime.CollectStream(context.Background(), stream)
	if collected.Error != "" {
		t.Fatalf("content_filter finish without [DONE] must not error, got %q", collected.Error)
	}
}

func TestStreamToolCallsFinishWithoutDoneSucceeds(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeSSE(w, `{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","function":{"name":"read_file","arguments":""}}]}}]}`)
		writeSSE(w, `{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"path\":\"a.go\"}"}}]}}]}`)
		writeSSE(w, `{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`)
	}))
	t.Cleanup(server.Close)

	stream, err := testProvider(t, server).StreamCompletion(context.Background(), qgruntime.CompletionRequest{})
	if err != nil {
		t.Fatalf("StreamCompletion: %v", err)
	}
	events := readAll(stream)
	if n := len(eventsOfType(events, qgruntime.StreamEventError)); n != 0 {
		t.Fatalf("tool_calls finish without [DONE] must not error, got %d errors: %#v", n, events)
	}
	if n := len(eventsOfType(events, qgruntime.StreamEventToolCallEnd)); n != 1 {
		t.Fatalf("complete tool call must close exactly once, got %d", n)
	}
	if n := len(eventsOfType(events, qgruntime.StreamEventDone)); n != 1 {
		t.Fatalf("tool_calls finish must emit Done, got %d", n)
	}
}

func TestStreamToolCallTruncatedByCleanEOFErrors(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeSSE(w, `{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","function":{"name":"read_file","arguments":"{\"path\":"}}]}}]}`)
	}))
	t.Cleanup(server.Close)

	stream, err := testProvider(t, server).StreamCompletion(context.Background(), qgruntime.CompletionRequest{})
	if err != nil {
		t.Fatalf("StreamCompletion: %v", err)
	}
	events := readAll(stream)
	if n := len(eventsOfType(events, qgruntime.StreamEventDone)); n != 0 {
		t.Fatalf("truncated tool call must not emit Done, got %d", n)
	}
	if n := len(eventsOfType(events, qgruntime.StreamEventError)); n != 1 {
		t.Fatalf("truncated tool call must end with one transport error, got %d: %#v", n, events)
	}
	if n := len(eventsOfType(events, qgruntime.StreamEventToolCallEnd)); n != 1 {
		t.Fatalf("truncated tool call must be closed exactly once (no dangling start), got %d", n)
	}
}

func TestStreamFinishReasonWithoutDoneSucceeds(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeSSE(w, `{"choices":[{"delta":{"content":"complete"}}]}`)
		writeSSE(w, `{"choices":[{"delta":{},"finish_reason":"stop"}]}`)
	}))
	t.Cleanup(server.Close)

	stream, err := testProvider(t, server).StreamCompletion(context.Background(), qgruntime.CompletionRequest{})
	if err != nil {
		t.Fatalf("StreamCompletion: %v", err)
	}
	collected := qgruntime.CollectStream(context.Background(), stream)
	if collected.Error != "" {
		t.Fatalf("finish_reason end must not error, got %q", collected.Error)
	}
	if collected.Text != "complete" {
		t.Fatalf("text = %q, want %q", collected.Text, "complete")
	}
}

func TestStreamDoneWithoutFinishReasonSucceeds(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeSSE(w, `{"choices":[{"delta":{"content":"complete"}}]}`)
		writeSSE(w, `[DONE]`)
	}))
	t.Cleanup(server.Close)

	stream, err := testProvider(t, server).StreamCompletion(context.Background(), qgruntime.CompletionRequest{})
	if err != nil {
		t.Fatalf("StreamCompletion: %v", err)
	}
	collected := qgruntime.CollectStream(context.Background(), stream)
	if collected.Error != "" {
		t.Fatalf("[DONE] end must not error, got %q", collected.Error)
	}
	if collected.Text != "complete" {
		t.Fatalf("text = %q, want %q", collected.Text, "complete")
	}
}

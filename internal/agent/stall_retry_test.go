package agent

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
	"github.com/quebragalho-dev/quebragalho-cli/internal/tools"
)

type stallProvider struct {
	calls           int32
	stallBefore     int32
	partialText     string
	reasoningText   string
	partialToolCall string
}

func (p *stallProvider) StreamCompletion(_ context.Context, _ qgruntime.CompletionRequest) (<-chan qgruntime.StreamEvent, error) {
	n := atomic.AddInt32(&p.calls, 1)
	ch := make(chan qgruntime.StreamEvent, 5)
	if n <= p.stallBefore {
		if p.partialText != "" {
			ch <- qgruntime.StreamEvent{Type: qgruntime.StreamEventText, Content: p.partialText}
		}
		if p.reasoningText != "" {
			ch <- qgruntime.StreamEvent{Type: qgruntime.StreamEventReasoning, Content: p.reasoningText}
		}
		if p.partialToolCall != "" {
			ch <- qgruntime.StreamEvent{Type: qgruntime.StreamEventToolCallStart, ToolCallID: "tc_1", ToolName: p.partialToolCall}
			ch <- qgruntime.StreamEvent{Type: qgruntime.StreamEventToolCallDelta, ToolCallID: "tc_1", ArgumentsFragment: `{"path":"x.html","content":"<!doctype`}
		}
		ch <- qgruntime.StreamEvent{
			Type:  qgruntime.StreamEventError,
			Error: "provider stream error: no output for 6m (the model produced nothing)",
		}
		close(ch)
		return ch, nil
	}
	ch <- qgruntime.StreamEvent{Type: qgruntime.StreamEventText, Content: "done"}
	ch <- qgruntime.StreamEvent{Type: qgruntime.StreamEventDone}
	close(ch)
	return ch, nil
}

func TestRunRetriesStreamStallWithNoOutput(t *testing.T) {
	p := &stallProvider{stallBefore: 1}
	result, err := Run(context.Background(), "go", p, Options{
		Registry:   tools.NewRegistry(),
		RetrySleep: instantRetrySleep(&[]time.Duration{}),
	})
	if err != nil {
		t.Fatalf("a no-output stall should retry to success, got %v", err)
	}
	if result.FinalAnswer != "done" {
		t.Fatalf("final answer = %q, want %q", result.FinalAnswer, "done")
	}
	if got := atomic.LoadInt32(&p.calls); got != 2 {
		t.Fatalf("want 2 calls (1 stall + 1 retry), got %d", got)
	}
}

func TestRunRetriesStallAfterPartialOutputDiscardingIt(t *testing.T) {
	p := &stallProvider{stallBefore: 1, partialText: "partial"}
	var waits []time.Duration
	result, err := Run(context.Background(), "go", p, Options{
		Registry:   tools.NewRegistry(),
		RetrySleep: instantRetrySleep(&waits),
	})
	if err != nil {
		t.Fatalf("a stall after partial output must retry to success, got %v", err)
	}
	if result.FinalAnswer != "done" {
		t.Fatalf("final answer = %q, want %q", result.FinalAnswer, "done")
	}
	if got := atomic.LoadInt32(&p.calls); got != 2 {
		t.Fatalf("partial-then-stall must retry, got %d calls", got)
	}
	for _, message := range result.Messages {
		if strings.Contains(message.Content, "partial-upstream-text") {
			t.Fatalf("partial text must not reach the model history: %#v", message)
		}
	}
}

func TestRunRetriesStallAfterOnlyReasoning(t *testing.T) {
	p := &stallProvider{stallBefore: 1, reasoningText: "thinking hard"}
	var waits []time.Duration
	result, err := Run(context.Background(), "go", p, Options{
		Registry:    tools.NewRegistry(),
		OnReasoning: func(string) {},
		RetrySleep:  instantRetrySleep(&waits),
	})
	if err != nil {
		t.Fatalf("a stall after only reasoning should retry to success, got %v", err)
	}
	if result.FinalAnswer != "done" {
		t.Fatalf("final answer = %q, want %q", result.FinalAnswer, "done")
	}
	if got := atomic.LoadInt32(&p.calls); got != 2 {
		t.Fatalf("want 2 calls (1 stall + 1 retry), got %d", got)
	}
}

func TestRunRetriesStallAfterIncompleteToolCall(t *testing.T) {
	starts := 0
	p := &stallProvider{stallBefore: 1, reasoningText: "planning", partialToolCall: "write_file"}
	var waits []time.Duration
	result, err := Run(context.Background(), "go", p, Options{
		Registry:        tools.NewRegistry(),
		OnReasoning:     func(string) {},
		OnToolCallStart: func(string, string) { starts++ },
		OnToolCallDelta: func(string, string) {},
		RetrySleep:      instantRetrySleep(&waits),
	})
	if err != nil {
		t.Fatalf("a stall mid-incomplete-tool-call should retry to success, got %v", err)
	}
	if result.FinalAnswer != "done" {
		t.Fatalf("final answer = %q, want %q", result.FinalAnswer, "done")
	}
	if got := atomic.LoadInt32(&p.calls); got != 2 {
		t.Fatalf("want 2 calls (1 stall + 1 retry), got %d", got)
	}
	if starts != 1 {
		t.Fatalf("the incomplete tool call should have been forwarded once before the stall, got %d starts", starts)
	}
}

func TestRunGivesUpAfterMaxStallRetries(t *testing.T) {
	p := &stallProvider{stallBefore: 99}
	var waits []time.Duration
	_, err := Run(context.Background(), "go", p, Options{
		Registry:   tools.NewRegistry(),
		RetrySleep: instantRetrySleep(&waits),
	})
	if err == nil {
		t.Fatal("a persistent stall must surface an error after exhausting retries")
	}
	if got := atomic.LoadInt32(&p.calls); got != int32(maxModelCallAttempts) {
		t.Fatalf("want %d calls (one budget), got %d", maxModelCallAttempts, got)
	}
}

func TestIsStreamTimeoutError(t *testing.T) {
	timeouts := []string{
		"provider stream error: no output for 10m (the model produced nothing)",
		"provider stream error: idle timeout after 5m0s (upstream stopped sending data)",
		"stream stalled (upstream kept the connection alive but produced no output)",
	}
	for _, m := range timeouts {
		if !isStreamTimeoutError(m) {
			t.Fatalf("want timeout-classified: %q", m)
		}
	}
	notTimeouts := []string{"", "context length exceeded", "rate limit error: slow down", "model not found"}
	for _, m := range notTimeouts {
		if isStreamTimeoutError(m) {
			t.Fatalf("must NOT classify as timeout: %q", m)
		}
	}
}

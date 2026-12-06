package qgruntime

import (
	"context"
	"testing"
)

func TestCollectStreamRecordsFinishReason(t *testing.T) {
	events := make(chan StreamEvent, 4)
	events <- StreamEvent{Type: StreamEventText, Content: "partial answer that got cut"}
	events <- StreamEvent{Type: StreamEventDone, FinishReason: FinishReasonLength}
	close(events)

	got := CollectStream(context.Background(), events)
	if got.FinishReason != FinishReasonLength {
		t.Fatalf("FinishReason = %q, want %q", got.FinishReason, FinishReasonLength)
	}
}

func TestCollectStreamFinishReasonEmptyOnNormalCompletion(t *testing.T) {
	events := make(chan StreamEvent, 4)
	events <- StreamEvent{Type: StreamEventText, Content: "complete answer"}
	events <- StreamEvent{Type: StreamEventDone}
	close(events)

	got := CollectStream(context.Background(), events)
	if got.FinishReason != "" {
		t.Fatalf("FinishReason = %q, want empty for a normal completion", got.FinishReason)
	}
}

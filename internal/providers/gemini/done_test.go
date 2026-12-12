package gemini

import (
	"context"
	"testing"

	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
)

func TestEmitDoneMarksStateDoneThroughPointer(t *testing.T) {
	t.Parallel()
	events := make(chan qgruntime.StreamEvent, 4)
	state := &streamState{}
	Stream{}.emitDone(context.Background(), state, events)
	close(events)

	if !state.done {
		t.Fatal("emitDone did not mark state.done = true through the pointer")
	}
	var sawDone bool
	for event := range events {
		if event.Type == qgruntime.StreamEventDone {
			sawDone = true
		}
	}
	if !sawDone {
		t.Fatal("emitDone did not emit a done event")
	}
}

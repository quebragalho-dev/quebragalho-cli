package tui

import (
	"strings"
	"sync"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
	"github.com/quebragalho-dev/quebragalho-cli/internal/sessions"
)

var syncSnapshotWrites = false

type continuationWriter struct {
	store *sessions.Store

	mu       sync.Mutex
	pending  map[string]pendingWrite
	lastRun  map[string]int64
	lastSeq  map[string]int
	failures map[string]int
	inFlight bool

	onRepeatedFailure func(sessionID string)

	wake chan struct{}
	once sync.Once
}

type pendingWrite struct {
	snap  sessions.ContinuationSnapshot
	runID int64
}

func newContinuationWriter(store *sessions.Store) *continuationWriter {
	return &continuationWriter{
		store:    store,
		pending:  map[string]pendingWrite{},
		lastRun:  map[string]int64{},
		lastSeq:  map[string]int{},
		failures: map[string]int{},
		wake:     make(chan struct{}, 1),
	}
}

func (w *continuationWriter) Queue(snap sessions.ContinuationSnapshot, runID int64) bool {
	if w == nil || w.store == nil {
		return false
	}
	if strings.TrimSpace(snap.SessionID) == "" || len(snap.Messages) == 0 {
		return false
	}
	if !syncSnapshotWrites {
		w.once.Do(func() { go w.loop() })
	}
	w.mu.Lock()
	if last, ok := w.lastRun[snap.SessionID]; ok {
		if runID < last {
			w.mu.Unlock()
			return false
		}
		if runID == last && snap.EventSeq < w.lastSeq[snap.SessionID] {
			w.mu.Unlock()
			return false
		}
	}
	w.lastRun[snap.SessionID] = runID
	w.lastSeq[snap.SessionID] = snap.EventSeq
	return w.persistLocked(snap, runID)
}

func (w *continuationWriter) QueueRewrite(snap sessions.ContinuationSnapshot) bool {
	if w == nil || w.store == nil {
		return false
	}
	if strings.TrimSpace(snap.SessionID) == "" || len(snap.Messages) == 0 {
		return false
	}
	if !syncSnapshotWrites {
		w.once.Do(func() { go w.loop() })
	}
	w.mu.Lock()
	w.lastSeq[snap.SessionID] = snap.EventSeq
	return w.persistLocked(snap, 0)
}

func (w *continuationWriter) persistLocked(snap sessions.ContinuationSnapshot, runID int64) bool {
	if syncSnapshotWrites {
		w.mu.Unlock()
		if err := w.store.WriteContinuation(snap); err != nil {
			w.mu.Lock()
			w.failures[snap.SessionID]++
			notify := w.failures[snap.SessionID] == 3 && w.onRepeatedFailure != nil
			cb := w.onRepeatedFailure
			w.mu.Unlock()
			if notify {
				cb(snap.SessionID)
			}
			return true
		}
		w.mu.Lock()
		w.failures[snap.SessionID] = 0
		w.mu.Unlock()
		return true
	}
	w.pending[snap.SessionID] = pendingWrite{snap: snap, runID: runID}
	w.mu.Unlock()
	select {
	case w.wake <- struct{}{}:
	default:
	}
	return true
}

func (w *continuationWriter) Flush(timeout time.Duration) bool {
	if w == nil {
		return true
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		w.mu.Lock()
		empty := len(w.pending) == 0 && !w.inFlight
		w.mu.Unlock()
		if empty {
			return true
		}
		time.Sleep(5 * time.Millisecond)
	}
	return false
}

func (w *continuationWriter) loop() {
	for range w.wake {
		for {
			w.mu.Lock()
			if len(w.pending) == 0 {
				w.mu.Unlock()
				break
			}
			batch := make([]pendingWrite, 0, len(w.pending))
			for _, pending := range w.pending {
				batch = append(batch, pending)
			}
			for sessionID := range w.pending {
				delete(w.pending, sessionID)
			}
			w.inFlight = true
			w.mu.Unlock()
			for _, pending := range batch {
				if err := w.store.WriteContinuation(pending.snap); err != nil {
					w.mu.Lock()
					w.failures[pending.snap.SessionID]++
					notify := w.failures[pending.snap.SessionID] == 3 && w.onRepeatedFailure != nil
					w.mu.Unlock()
					if notify {
						w.onRepeatedFailure(pending.snap.SessionID)
					}
					continue
				}
				w.mu.Lock()
				w.failures[pending.snap.SessionID] = 0
				w.mu.Unlock()
			}
			w.mu.Lock()
			w.inFlight = false
			w.mu.Unlock()
		}
	}
}

func buildContinuationSnapshot(sessionID string, modelID, provider, effort, goalKey string, eventSeq int, messages []qgruntime.Message, loadedTools []string) sessions.ContinuationSnapshot {
	repaired := sessions.RepairOrphanToolCalls(messages)
	msgs := append([]qgruntime.Message(nil), repaired...)
	loaded := append([]string(nil), loadedTools...)
	return sessions.ContinuationSnapshot{
		SessionID: sessionID, ModelID: modelID, Provider: provider,
		ReasoningEffort: effort, GoalKey: goalKey, EventSeq: eventSeq,
		Messages: msgs, LoadedTools: loaded,
	}
}

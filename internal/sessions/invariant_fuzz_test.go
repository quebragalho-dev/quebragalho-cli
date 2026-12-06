package sessions

import (
	"bytes"
	"encoding/json"
	"fmt"
	"testing"
	"unicode/utf8"
)

func FuzzInvariantAppendReadRoundTripPreservesSequenceAndPayload(f *testing.F) {
	f.Add("alpha", "beta", byte(2))
	f.Fuzz(func(t *testing.T, first, second string, count byte) {
		if !utf8.ValidString(first) || !utf8.ValidString(second) {
			return
		}
		n := int(count%4) + 1
		store := NewStore(StoreOptions{RootDir: t.TempDir()})
		session, err := store.Create(CreateInput{SessionID: "fuzz"})
		if err != nil {
			t.Fatalf("Create: %v", err)
		}
		payloads := []string{first, second, first + second, second + first}
		inputs := make([]AppendEventInput, 0, n)
		for i := 0; i < n; i++ {
			inputs = append(inputs, AppendEventInput{Type: EventMessage, Payload: map[string]string{"text": payloads[i]}})
		}
		appended, err := store.AppendEvents(session.SessionID, inputs)
		if err != nil {
			t.Fatalf("AppendEvents: %v", err)
		}
		read, err := store.ReadEvents(session.SessionID)
		if err != nil {
			t.Fatalf("ReadEvents: %v", err)
		}
		if len(read) != len(appended) {
			t.Fatalf("read %d events, want %d", len(read), len(appended))
		}
		for i, event := range read {
			wantSeq := i + 1
			if event.Sequence != wantSeq || event.ID != fmt.Sprintf("fuzz:%d", wantSeq) {
				t.Fatalf("event %d identity = (%q,%d), want sequence %d", i, event.ID, event.Sequence, wantSeq)
			}
			var payload map[string]string
			if err := json.Unmarshal(event.Payload, &payload); err != nil {
				t.Fatalf("event %d payload invalid: %v", i, err)
			}
			if payload["text"] != payloads[i] {
				t.Fatalf("event %d payload text = %q, want %q", i, payload["text"], payloads[i])
			}
			raw, err := json.Marshal(map[string]string{"text": payloads[i]})
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(bytes.TrimSpace(event.Payload), raw) {
				t.Fatalf("event %d raw payload mutated: %s want %s", i, event.Payload, raw)
			}
		}
	})
}

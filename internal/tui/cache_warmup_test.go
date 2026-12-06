package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/quebragalho-dev/quebragalho-cli/internal/config"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providers"
	openaiprovider "github.com/quebragalho-dev/quebragalho-cli/internal/providers/openai"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
	"github.com/quebragalho-dev/quebragalho-cli/internal/sessions"
	"github.com/quebragalho-dev/quebragalho-cli/internal/tools"
)

const (
	testCacheWarmupDelay   = 4*time.Minute + 30*time.Second
	testCacheWarmupMaxIdle = 30 * time.Minute
)

type cacheWarmupCapture struct {
	mu     sync.Mutex
	bodies []map[string]any
}

func (capture *cacheWarmupCapture) add(body map[string]any) int {
	capture.mu.Lock()
	defer capture.mu.Unlock()
	capture.bodies = append(capture.bodies, body)
	return len(capture.bodies)
}

func (capture *cacheWarmupCapture) count() int {
	capture.mu.Lock()
	defer capture.mu.Unlock()
	return len(capture.bodies)
}

func (capture *cacheWarmupCapture) body(index int) map[string]any {
	capture.mu.Lock()
	defer capture.mu.Unlock()
	return capture.bodies[index]
}

func newCacheWarmupServer(t *testing.T, cachedForCall func(call int) int) (*httptest.Server, *cacheWarmupCapture) {
	t.Helper()
	return newCacheWarmupServerWithStatus(t, nil, cachedForCall)
}

func newCacheWarmupServerWithStatus(t *testing.T, statusForCall func(call int) int, cachedForCall func(call int) int) (*httptest.Server, *cacheWarmupCapture) {
	t.Helper()
	capture := &cacheWarmupCapture{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			t.Errorf("unexpected path %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode body: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		call := capture.add(body)
		if statusForCall != nil {
			if status := statusForCall(call); status != http.StatusOK {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(status)
				fmt.Fprint(w, `{"error":{"message":"warmup rejected"}}`)
				return
			}
		}
		cached := 900
		if cachedForCall != nil {
			cached = cachedForCall(call)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n\n")
		fmt.Fprintf(w, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":1000,\"completion_tokens\":1,\"prompt_tokens_details\":{\"cached_tokens\":%d}}}\n\n", cached)
		fmt.Fprint(w, "data: [DONE]\n\n")
		if flusher, ok := w.(http.Flusher); ok {
			flusher.Flush()
		}
	}))
	t.Cleanup(server.Close)
	return server, capture
}

func isolateCacheWarmupEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_STATE_HOME", "XDG_DATA_HOME", "APPDATA", "LOCALAPPDATA"} {
		t.Setenv(key, t.TempDir())
	}
}

func newCacheWarmupModel(t *testing.T, server *httptest.Server, enabled bool) (model, *sessions.Store) {
	t.Helper()
	isolateCacheWarmupEnv(t)
	provider, err := openaiprovider.New(openaiprovider.Options{
		APIKey:  "sk-test",
		BaseURL: server.URL + "/",
		Model:   "deepseek-v4.1-flash",
	})
	if err != nil {
		t.Fatal(err)
	}
	store := testSessionStore(t)
	registry := tools.NewRegistry()
	registry.Register(continuationEchoTool{})
	m := newModel(context.Background(), Options{
		Cwd:                t.TempDir(),
		ProviderName:       "openai",
		ModelName:          "deepseek-v4.1-flash",
		Provider:           provider,
		Registry:           registry,
		SessionStore:       store,
		CacheWarmupEnabled: enabled,
		UserConfigPath:     filepath.Join(t.TempDir(), "config.json"),
	})
	releaseSessionLocksUnder(t, store.RootDir)
	writer := m.snapshotWriter
	t.Cleanup(func() {
		if writer != nil {
			writer.Flush(10 * time.Second)
		}
	})
	return m, store
}

func runCacheWarmupRealTurn(t *testing.T, m model) model {
	t.Helper()
	m.input.SetValue("hello")
	updated, cmd := m.Update(testKey(tea.KeyEnter))
	m = updated.(model)
	if cmd == nil {
		t.Fatal("expected an agent command after submit")
	}
	msg, ok := execCmd(cmd).(agentResponseMsg)
	if !ok {
		t.Fatalf("expected agentResponseMsg, got %T", execCmd(cmd))
	}
	updated, _ = m.Update(msg)
	m = updated.(model)
	if m.snapshotWriter != nil {
		m.snapshotWriter.Flush(10 * time.Second)
	}
	return m
}

func driveCacheWarmup(t *testing.T, m model, at time.Time) model {
	t.Helper()
	m.now = func() time.Time { return at }
	seq := m.cacheWarmup.seq
	updated, cmd := m.Update(cacheWarmupTickMsg{seq: seq})
	m = updated.(model)
	if cmd == nil {
		return m
	}
	msg := execCmd(cmd)
	if msg == nil {
		return m
	}
	updated, _ = m.Update(msg)
	return updated.(model)
}

func TestCacheWarmupDisabledSendsNothing(t *testing.T) {
	server, capture := newCacheWarmupServer(t, nil)
	m, _ := newCacheWarmupModel(t, server, false)
	base := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	m.now = func() time.Time { return base }
	m = runCacheWarmupRealTurn(t, m)
	if m.cacheWarmup.scheduled || m.cacheWarmup.sessionID != "" {
		t.Fatalf("warmup state = %#v, want unscheduled", m.cacheWarmup)
	}
	m = driveCacheWarmup(t, m, base.Add(testCacheWarmupDelay))
	if got := capture.count(); got != 1 {
		t.Fatalf("provider calls = %d, want only the real call", got)
	}
}

func TestCacheWarmupSendsExactPrefixAtDueTimeAndRecordsCost(t *testing.T) {
	server, capture := newCacheWarmupServer(t, nil)
	m, store := newCacheWarmupModel(t, server, true)
	base := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	m.now = func() time.Time { return base }
	m = runCacheWarmupRealTurn(t, m)
	if !m.cacheWarmup.scheduled {
		t.Fatal("cache warmup was not scheduled after a cache-friendly idle turn")
	}
	m = driveCacheWarmup(t, m, base.Add(testCacheWarmupDelay-time.Second))
	if got := capture.count(); got != 1 {
		t.Fatalf("early warmup sent a request: provider calls = %d", got)
	}
	m = driveCacheWarmup(t, m, base.Add(testCacheWarmupDelay))
	if got := capture.count(); got != 2 {
		t.Fatalf("provider calls = %d, want real call plus warmup", got)
	}

	first := capture.body(0)
	warm := capture.body(1)
	if got := warm["max_completion_tokens"]; got != float64(1) {
		t.Fatalf("warm max_completion_tokens = %#v, want 1", got)
	}
	if _, ok := first["max_completion_tokens"]; ok {
		t.Fatalf("real request unexpectedly limited generation: %#v", first["max_completion_tokens"])
	}
	if first["prompt_cache_key"] == "" || first["prompt_cache_key"] != warm["prompt_cache_key"] {
		t.Fatalf("prompt cache keys differ: first=%#v warm=%#v", first["prompt_cache_key"], warm["prompt_cache_key"])
	}
	firstTools, ok := first["tools"].([]any)
	if !ok || len(firstTools) == 0 {
		t.Fatalf("real request lacks the tools prefix needed for this comparison: %#v", first["tools"])
	}
	if !reflect.DeepEqual(first["tools"], warm["tools"]) {
		t.Fatalf("warm tools differ:\nfirst=%#v\nwarm=%#v", first["tools"], warm["tools"])
	}
	if warm["reasoning_effort"] != "low" {
		t.Fatalf("warm reasoning_effort = %#v, want lowest supported effort low", warm["reasoning_effort"])
	}
	warmMessages, ok := warm["messages"].([]any)
	if !ok {
		t.Fatalf("warm messages missing: %#v", warm["messages"])
	}
	if len(warmMessages) != len(m.continuation.messages)+1 {
		t.Fatalf("warm message count = %d, want continuation prefix plus minimal user", len(warmMessages))
	}
	for index, continuationMessage := range m.continuation.messages {
		wire, ok := warmMessages[index].(map[string]any)
		if !ok || wire["role"] != string(continuationMessage.Role) || wire["content"] != continuationMessage.Content {
			t.Fatalf("warm message %d = %#v, want continuation role/content %#v", index, wire, continuationMessage)
		}
	}
	last := warmMessages[len(warmMessages)-1].(map[string]any)
	if last["role"] != "user" || last["content"] != "." {
		t.Fatalf("warm minimal final message = %#v", last)
	}

	events, err := store.ReadEvents(m.activeSession.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	messageEvents := 0
	warmUsageEvents := 0
	for _, event := range events {
		if event.Type == sessions.EventMessage {
			messageEvents++
			if strings.Contains(string(event.Payload), `"content":"."`) {
				t.Fatalf("warm synthetic message entered history: %s", event.Payload)
			}
		}
		if event.Type == sessions.EventUsage && strings.Contains(string(event.Payload), `"cacheWarmup":true`) {
			warmUsageEvents++
		}
	}
	if messageEvents != 2 {
		t.Fatalf("message events = %d, want original user+assistant only", messageEvents)
	}
	if warmUsageEvents != 1 {
		t.Fatalf("warm usage events = %d, want 1", warmUsageEvents)
	}
	warmRecords := 0
	for _, record := range m.usageTracker.Records() {
		if record.Source == "tui-cache-warmup" && record.Usage.InputTokens == 1000 {
			warmRecords++
		}
	}
	if warmRecords != 1 {
		t.Fatalf("warm usage records = %d, want 1; all=%#v", warmRecords, m.usageTracker.Records())
	}
	if transcriptContains(m.transcript, "\n.\n") {
		t.Fatal("warm synthetic message appeared in the transcript")
	}
	segment, _ := cacheStatusSegment(m.cacheStatusData())
	if got := stripANSI(segment); !strings.Contains(got, "quente") {
		t.Fatalf("cache status = %q, want warm marker", got)
	}

	m = runCacheWarmupRealTurn(t, m)
	if got := capture.count(); got != 3 {
		t.Fatalf("provider calls = %d, want first real, warmup, and next real", got)
	}
	nextReal := capture.body(2)
	if nextReal["prompt_cache_key"] != warm["prompt_cache_key"] {
		t.Fatalf("next real cache key = %#v, want warm key %#v", nextReal["prompt_cache_key"], warm["prompt_cache_key"])
	}
	if !reflect.DeepEqual(nextReal["tools"], warm["tools"]) {
		t.Fatalf("next real tools differ from warmup:\nnext=%#v\nwarm=%#v", nextReal["tools"], warm["tools"])
	}
	nextMessages, ok := nextReal["messages"].([]any)
	if !ok || len(nextMessages) != len(warmMessages) {
		t.Fatalf("next real message count = %d, want %d", len(nextMessages), len(warmMessages))
	}
	if !reflect.DeepEqual(nextMessages[:len(warmMessages)-1], warmMessages[:len(warmMessages)-1]) {
		t.Fatalf("next real request does not start with the exact warm prefix:\nnext=%#v\nwarm=%#v", nextMessages[:len(warmMessages)-1], warmMessages[:len(warmMessages)-1])
	}
	nextLast := nextMessages[len(nextMessages)-1].(map[string]any)
	if nextLast["role"] != "user" || nextLast["content"] == last["content"] {
		t.Fatalf("next real final message = %#v, want a real user message distinct from the synthetic warmup suffix", nextLast)
	}
}

func TestCacheWarmupErrorStopsSilentlyAndDoesNotBlockNextRealCall(t *testing.T) {
	server, capture := newCacheWarmupServerWithStatus(t, func(call int) int {
		if call == 2 {
			return http.StatusBadRequest
		}
		return http.StatusOK
	}, nil)
	m, _ := newCacheWarmupModel(t, server, true)
	base := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	m.now = func() time.Time { return base }
	m = runCacheWarmupRealTurn(t, m)
	rowsBefore := len(m.transcript)
	m = driveCacheWarmup(t, m, base.Add(testCacheWarmupDelay))
	if got := capture.count(); got != 2 {
		t.Fatalf("provider calls = %d, want real call plus rejected warmup", got)
	}
	if m.cacheWarmup.sessionID != "" || m.cacheWarmup.scheduled || m.cacheWarmup.inFlight {
		t.Fatalf("warmup did not stop after provider error: %#v", m.cacheWarmup)
	}
	if len(m.transcript) != rowsBefore {
		t.Fatalf("warmup error added visible transcript rows: before=%d after=%d", rowsBefore, len(m.transcript))
	}
	m = driveCacheWarmup(t, m, base.Add(2*testCacheWarmupDelay))
	if got := capture.count(); got != 2 {
		t.Fatalf("warmup retried after provider error: provider calls = %d", got)
	}

	m = runCacheWarmupRealTurn(t, m)
	if got := capture.count(); got != 3 {
		t.Fatalf("next real call did not proceed after warmup error: provider calls = %d", got)
	}
	if _, ok := capture.body(2)["max_completion_tokens"]; ok {
		t.Fatalf("next real request inherited the warmup generation cap: %#v", capture.body(2))
	}
}

func TestCacheWarmupCircuitBreakerStopsBelowEightyPercent(t *testing.T) {
	server, capture := newCacheWarmupServer(t, func(call int) int {
		if call == 1 {
			return 900
		}
		return 700
	})
	m, store := newCacheWarmupModel(t, server, true)
	base := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	m.now = func() time.Time { return base }
	m = runCacheWarmupRealTurn(t, m)
	m = driveCacheWarmup(t, m, base.Add(testCacheWarmupDelay))
	if got := capture.count(); got != 2 {
		t.Fatalf("provider calls = %d, want real call plus first warmup", got)
	}
	if m.cacheWarmup.sessionID != "" || m.cacheWarmup.scheduled {
		t.Fatalf("circuit breaker did not stop warmup: %#v", m.cacheWarmup)
	}
	m = driveCacheWarmup(t, m, base.Add(2*testCacheWarmupDelay))
	if got := capture.count(); got != 2 {
		t.Fatalf("warmup continued after circuit breaker: provider calls = %d", got)
	}
	events, err := store.ReadEvents(m.activeSession.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(events[len(events)-1].Payload), `"cacheWarmup":true`) {
		t.Fatalf("failed warm call cost was not recorded as warmup: %s", events[len(events)-1].Payload)
	}
}

type cacheWarmupTestCompactor struct{}

func (cacheWarmupTestCompactor) CompactSession(context.Context, CompactRequest) (CompactResult, error) {
	return CompactResult{}, nil
}

func TestCacheWarmupStopsOnTypingModelSwitchAndIdleCeiling(t *testing.T) {
	t.Run("typing", func(t *testing.T) {
		server, capture := newCacheWarmupServer(t, nil)
		m, _ := newCacheWarmupModel(t, server, true)
		base := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
		m.now = func() time.Time { return base }
		m = runCacheWarmupRealTurn(t, m)
		updated, _ := m.Update(testKeyText("x"))
		m = updated.(model)
		if m.cacheWarmup.sessionID != "" {
			t.Fatalf("typing did not cancel warmup: %#v", m.cacheWarmup)
		}
		m = driveCacheWarmup(t, m, base.Add(testCacheWarmupDelay))
		if got := capture.count(); got != 1 {
			t.Fatalf("provider calls = %d, want no warmup after typing", got)
		}
	})

	t.Run("compaction", func(t *testing.T) {
		server, capture := newCacheWarmupServer(t, nil)
		m, _ := newCacheWarmupModel(t, server, true)
		base := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
		m.now = func() time.Time { return base }
		m = runCacheWarmupRealTurn(t, m)
		m.sessionCompactor = cacheWarmupTestCompactor{}
		m, _, _ = m.handleCompactCommand("now")
		if m.cacheWarmup.sessionID != "" {
			t.Fatalf("compaction did not cancel warmup: %#v", m.cacheWarmup)
		}
		m.compactInFlight = false
		m = driveCacheWarmup(t, m, base.Add(testCacheWarmupDelay))
		if got := capture.count(); got != 1 {
			t.Fatalf("provider calls = %d, want no warmup after compaction", got)
		}
	})

	t.Run("model switch", func(t *testing.T) {
		server, capture := newCacheWarmupServer(t, nil)
		m, _ := newCacheWarmupModel(t, server, true)
		base := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
		m.now = func() time.Time { return base }
		m = runCacheWarmupRealTurn(t, m)
		switched, err := m.applySwitchedProvider(m.providerProfile, providersMetadataForTest("other-model"), m.provider, "other-model")
		if err != nil {
			t.Fatal(err)
		}
		m = switched
		if m.cacheWarmup.sessionID != "" {
			t.Fatalf("model switch did not cancel warmup: %#v", m.cacheWarmup)
		}
		m = driveCacheWarmup(t, m, base.Add(testCacheWarmupDelay))
		if got := capture.count(); got != 1 {
			t.Fatalf("provider calls = %d, want no warmup after model switch", got)
		}
	})

	t.Run("idle ceiling", func(t *testing.T) {
		server, capture := newCacheWarmupServer(t, nil)
		m, _ := newCacheWarmupModel(t, server, true)
		base := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
		m.now = func() time.Time { return base }
		m = runCacheWarmupRealTurn(t, m)
		m = driveCacheWarmup(t, m, base.Add(testCacheWarmupMaxIdle+time.Second))
		if got := capture.count(); got != 1 {
			t.Fatalf("provider calls = %d, want no warmup after idle ceiling", got)
		}
		if m.cacheWarmup.sessionID != "" {
			t.Fatalf("idle ceiling did not stop warmup: %#v", m.cacheWarmup)
		}
	})
}

func providersMetadataForTest(model string) providers.RuntimeMetadata {
	return providers.RuntimeMetadata{APIModel: model}
}

type cacheWarmupBlockingProvider struct {
	started chan int
	release chan struct{}
	calls   atomicInt
}

type atomicInt struct {
	mu sync.Mutex
	n  int
}

func (n *atomicInt) add() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.n++
	return n.n
}

func (provider *cacheWarmupBlockingProvider) StreamCompletion(context.Context, qgruntime.CompletionRequest) (<-chan qgruntime.StreamEvent, error) {
	call := provider.calls.add()
	provider.started <- call
	out := make(chan qgruntime.StreamEvent)
	go func() {
		<-provider.release
		close(out)
	}()
	return out, nil
}

func TestCacheWarmupProviderSerializationPreventsOverlap(t *testing.T) {
	underlying := &cacheWarmupBlockingProvider{started: make(chan int, 2), release: make(chan struct{})}
	provider := serializeStreamProvider(underlying)
	first, err := provider.StreamCompletion(context.Background(), qgruntime.CompletionRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if call := <-underlying.started; call != 1 {
		t.Fatalf("first underlying call = %d", call)
	}
	secondStarted := make(chan error, 1)
	var second <-chan qgruntime.StreamEvent
	go func() {
		var err error
		second, err = provider.StreamCompletion(context.Background(), qgruntime.CompletionRequest{})
		secondStarted <- err
	}()
	select {
	case call := <-underlying.started:
		t.Fatalf("second provider call overlapped the first: call %d", call)
	case <-time.After(30 * time.Millisecond):
	}
	close(underlying.release)
	for range first {
	}
	if err := <-secondStarted; err != nil {
		t.Fatal(err)
	}
	if call := <-underlying.started; call != 2 {
		t.Fatalf("second underlying call = %d", call)
	}
	for range second {
	}
}

func TestCacheWarmupConfigRowPersistsAndExplainsCost(t *testing.T) {
	isolateCacheWarmupEnv(t)
	configPath := filepath.Join(t.TempDir(), "config.json")
	m := newModel(context.Background(), Options{UserConfigPath: configPath})
	if m.cacheWarmupEnabled {
		t.Fatal("cache warmup must be off by default")
	}
	m.picker = m.newConfigPicker()
	var item pickerItem
	for _, candidate := range m.picker.items {
		if candidate.Value == configRowCacheWarmup {
			item = candidate
		}
	}
	if item.Value == "" {
		t.Fatal("settings menu lacks cache warmup row")
	}
	if item.Meta != "desligado" || !strings.Contains(item.Detail, "Desligado por padrão") ||
		!strings.Contains(item.Detail, "R$ 0,004") || !strings.Contains(item.Detail, "30 minutos") ||
		!strings.Contains(item.Detail, "glm-5.4") || !strings.Contains(item.Detail, "R$ 4") {
		t.Fatalf("cache warmup row does not explain default, ceiling, and cheap/expensive cost: %#v", item)
	}
	updated, _ := m.chooseConfigRow(item)
	m = updated.(model)
	if !m.cacheWarmupEnabled {
		t.Fatal("settings toggle did not enable cache warmup")
	}
	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	var saved config.FileConfig
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	if saved.Preferences.CacheWarmup == nil || !*saved.Preferences.CacheWarmup {
		t.Fatalf("config did not persist cacheWarmup: %s", data)
	}
	updated, _ = m.chooseConfigRow(item)
	m = updated.(model)
	data, err = os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	saved = config.FileConfig{}
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	if m.cacheWarmupEnabled || saved.Preferences.CacheWarmup == nil || *saved.Preferences.CacheWarmup {
		t.Fatalf("settings toggle off failed: enabled=%t config=%s", m.cacheWarmupEnabled, data)
	}
}

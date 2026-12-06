package mediajobs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeGateway struct {
	mu         sync.Mutex
	statuses   map[string][]statusAnswer
	cancelled  []string
	download   map[string][]byte
	downloadEr map[string]error
	calls      map[string]int
}

type statusAnswer struct {
	status   string
	progress int
	err      error
}

func newFakeGateway() *fakeGateway {
	return &fakeGateway{
		statuses:   map[string][]statusAnswer{},
		download:   map[string][]byte{},
		downloadEr: map[string]error{},
		calls:      map[string]int{},
	}
}

func (g *fakeGateway) VideoStatus(_ context.Context, id string) (string, int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.calls[id]++
	answers := g.statuses[id]
	if len(answers) == 0 {
		return "running", 0, nil
	}
	answer := answers[0]
	if len(answers) > 1 {
		g.statuses[id] = answers[1:]
	}
	return answer.status, answer.progress, answer.err
}

func (g *fakeGateway) DownloadVideo(_ context.Context, id string, w io.Writer) (int64, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if err, ok := g.downloadEr[id]; ok {
		return 0, err
	}
	data := g.download[id]
	if data == nil {
		data = []byte("fake-mp4-bytes")
	}
	n, err := w.Write(data)
	return int64(n), err
}

func (g *fakeGateway) CancelVideo(_ context.Context, id string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.cancelled = append(g.cancelled, id)
	return nil
}

type eventCollector struct {
	mu     sync.Mutex
	events []Event
	done   chan Event
}

func newEventCollector() *eventCollector {
	return &eventCollector{done: make(chan Event, 64)}
}

func (c *eventCollector) sink(event Event) {
	c.mu.Lock()
	c.events = append(c.events, event)
	c.mu.Unlock()
	select {
	case c.done <- event:
	default:
	}
}

func (c *eventCollector) waitKind(t *testing.T, kinds ...EventKind) Event {
	t.Helper()
	want := map[EventKind]bool{}
	for _, kind := range kinds {
		want[kind] = true
	}
	deadline := time.After(5 * time.Second)
	for {
		select {
		case event := <-c.done:
			if want[event.Kind] {
				return event
			}
		case <-deadline:
			c.mu.Lock()
			defer c.mu.Unlock()
			t.Fatalf("timeout waiting for %v, got %#v", kinds, c.events)
			return Event{}
		}
	}
}

func testTracker(t *testing.T, gateway Gateway) (*Tracker, *eventCollector) {
	t.Helper()
	tracker := New(gateway, t.TempDir())
	tracker.SetPollInterval(5 * time.Millisecond)
	collector := newEventCollector()
	tracker.SetNotify(collector.sink)
	t.Cleanup(tracker.Close)
	return tracker, collector
}

func TestTrackVideoFullFlow(t *testing.T) {
	gateway := newFakeGateway()
	gateway.statuses["job-1"] = []statusAnswer{
		{status: "queued", progress: 0},
		{status: "running", progress: 40},
		{status: "running", progress: 62},
		{status: "completed", progress: 100},
	}
	gateway.download["job-1"] = []byte("mp4-data")
	tracker, collector := testTracker(t, gateway)
	if err := tracker.TrackVideo("job-1", "nano-banana-pro", "Nano Banana Pro", "um farol", 5, "720p", "1.20"); err != nil {
		t.Fatalf("TrackVideo: %v", err)
	}
	completed := collector.waitKind(t, EventCompleted)
	if completed.Path == "" || !strings.HasSuffix(completed.Path, ".mp4") {
		t.Fatalf("completed event = %#v, want saved .mp4 path", completed)
	}
	if !strings.HasPrefix(completed.Path, "qg-media"+string(filepath.Separator)) {
		t.Fatalf("completed path = %q, want workspace-relative qg-media/", completed.Path)
	}
	if completed.Display != "Nano Banana Pro" || completed.CostBRL != "1.20" {
		t.Fatalf("completed event = %#v, want model display and cost", completed)
	}
	if len(tracker.Active()) != 0 {
		t.Fatalf("Active = %#v, want empty after completion", tracker.Active())
	}
	saved, err := os.ReadFile(filepath.Join(tracker.root, completed.Path))
	if err != nil {
		t.Fatalf("saved file unreadable: %v", err)
	}
	if string(saved) != "mp4-data" {
		t.Fatal("saved file does not carry the downloaded bytes")
	}
}

func TestTrackVideoProgressAndActive(t *testing.T) {
	gateway := newFakeGateway()
	gateway.statuses["job-2"] = []statusAnswer{
		{status: "running", progress: 10},
		{status: "running", progress: 10},
		{status: "running", progress: 55},
	}
	tracker, collector := testTracker(t, gateway)
	if err := tracker.TrackVideo("job-2", "m", "M", "p", 5, "720p", "1.00"); err != nil {
		t.Fatalf("TrackVideo: %v", err)
	}
	first := collector.waitKind(t, EventProgress)
	if first.Progress != 10 {
		t.Fatalf("first progress = %d, want 10 (no event for unchanged 10)", first.Progress)
	}
	second := collector.waitKind(t, EventProgress)
	if second.Progress != 55 {
		t.Fatalf("second progress = %d, want 55", second.Progress)
	}
	active := tracker.Active()
	if len(active) != 1 || active[0].JobID != "job-2" || active[0].Progress != 55 {
		t.Fatalf("Active = %#v, want the running job at 55", active)
	}
}

func TestTrackVideoGatewayFailure(t *testing.T) {
	gateway := newFakeGateway()
	gateway.statuses["job-3"] = []statusAnswer{{status: "failed", progress: 30}}
	tracker, collector := testTracker(t, gateway)
	if err := tracker.TrackVideo("job-3", "m", "M", "p", 5, "720p", "1.00"); err != nil {
		t.Fatalf("TrackVideo: %v", err)
	}
	failed := collector.waitKind(t, EventFailed)
	if !strings.Contains(failed.Message, "job-3") || !strings.Contains(failed.Message, "Nada foi cobrado; a reserva voltou ao saldo") {
		t.Fatalf("failed event = %#v, want job id + returned reservation", failed)
	}
	if len(tracker.Active()) != 0 {
		t.Fatal("failed job must leave Active")
	}
}

func TestTrackVideoExpired(t *testing.T) {
	gateway := newFakeGateway()
	gateway.statuses["job-4"] = []statusAnswer{{status: "expired", progress: 90}}
	tracker, collector := testTracker(t, gateway)
	if err := tracker.TrackVideo("job-4", "m", "M", "p", 5, "720p", "1.00"); err != nil {
		t.Fatalf("TrackVideo: %v", err)
	}
	expired := collector.waitKind(t, EventFailed)
	if !strings.Contains(expired.Message, "expirou") {
		t.Fatalf("expired event = %#v, want expiry in Portuguese", expired)
	}
}

func TestTrackVideoTransientFailuresSurvive(t *testing.T) {
	gateway := newFakeGateway()
	boom := errors.New("gateway 502")
	gateway.statuses["job-5"] = []statusAnswer{
		{status: "", progress: 0, err: boom},
		{status: "", progress: 0, err: boom},
		{status: "running", progress: 20},
		{status: "completed", progress: 100},
	}
	tracker, collector := testTracker(t, gateway)
	if err := tracker.TrackVideo("job-5", "m", "M", "p", 5, "720p", "1.00"); err != nil {
		t.Fatalf("TrackVideo: %v", err)
	}
	completed := collector.waitKind(t, EventCompleted)
	if completed.JobID != "job-5" {
		t.Fatalf("completed = %#v, want job-5 after transient errors", completed)
	}
}

func TestTrackVideoPersistentPollFailureGivesUpWithDelete(t *testing.T) {
	gateway := newFakeGateway()
	boom := errors.New("gateway down")
	gateway.statuses["job-6"] = []statusAnswer{
		{status: "", progress: 0, err: boom},
		{status: "", progress: 0, err: boom},
		{status: "", progress: 0, err: boom},
	}
	tracker, collector := testTracker(t, gateway)
	tracker.SetGiveUpAfter(30 * time.Millisecond)
	if err := tracker.TrackVideo("job-6", "m", "M", "p", 5, "720p", "1.00"); err != nil {
		t.Fatalf("TrackVideo: %v", err)
	}
	failed := collector.waitKind(t, EventFailed)
	if !strings.Contains(failed.Message, "job-6") || !strings.Contains(failed.Message, "pode ainda ser gerado e cobrado") {
		t.Fatalf("give-up = %#v, want job id + charge warning", failed)
	}
	gateway.mu.Lock()
	found := false
	for _, id := range gateway.cancelled {
		if id == "job-6" {
			found = true
		}
	}
	gateway.mu.Unlock()
	if !found {
		t.Fatal("give-up must attempt a best-effort DELETE")
	}
	if len(tracker.Active()) != 0 {
		t.Fatal("given-up job must leave Active")
	}
}

func TestTrackVideoPermanentErrorEndsAtOnce(t *testing.T) {
	gateway := newFakeGateway()
	gateway.statuses["job-404"] = []statusAnswer{
		{status: "", progress: 0, err: &PermanentError{Err: errors.New("o job de vídeo não existe mais no gateway")}},
	}
	tracker, collector := testTracker(t, gateway)
	if err := tracker.TrackVideo("job-404", "m", "M", "p", 5, "720p", "1.00"); err != nil {
		t.Fatalf("TrackVideo: %v", err)
	}
	failed := collector.waitKind(t, EventFailed)
	if !strings.Contains(failed.Message, "Nada foi cobrado; a reserva voltou ao saldo") {
		t.Fatalf("permanent = %#v, want definitive refusal", failed)
	}
	gateway.mu.Lock()
	defer gateway.mu.Unlock()
	if len(gateway.cancelled) != 0 {
		t.Fatalf("no DELETE for a job the gateway does not know: %#v", gateway.cancelled)
	}
	if len(tracker.Active()) != 0 {
		t.Fatal("refused job must leave Active")
	}
}

func TestTrackVideoCancel(t *testing.T) {
	gateway := newFakeGateway()
	tracker, collector := testTracker(t, gateway)
	if err := tracker.TrackVideo("job-7", "m", "M", "p", 5, "720p", "1.00"); err != nil {
		t.Fatalf("TrackVideo: %v", err)
	}
	if err := tracker.Cancel(context.Background(), "job-7"); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	cancelled := collector.waitKind(t, EventCancelled)
	if !strings.Contains(cancelled.Message, "reserva") {
		t.Fatalf("cancelled = %#v, want reservation note", cancelled)
	}
	gateway.mu.Lock()
	found := false
	for _, id := range gateway.cancelled {
		if id == "job-7" {
			found = true
		}
	}
	gateway.mu.Unlock()
	if !found {
		t.Fatal("CancelVideo was not called on the gateway (no DELETE)")
	}
	if len(tracker.Active()) != 0 {
		t.Fatal("cancelled job must leave Active")
	}
}

func TestTrackVideoCancelUnknown(t *testing.T) {
	tracker, _ := testTracker(t, newFakeGateway())
	if err := tracker.Cancel(context.Background(), "nope"); err == nil {
		t.Fatal("Cancel of unknown job should error")
	}
}

func TestTrackVideoCancelAll(t *testing.T) {
	gateway := newFakeGateway()
	tracker, collector := testTracker(t, gateway)
	for _, id := range []string{"a", "b", "c"} {
		if err := tracker.TrackVideo(id, "m", "M", "p", 5, "720p", "1.00"); err != nil {
			t.Fatalf("TrackVideo %s: %v", id, err)
		}
	}
	if report := tracker.CancelAll(context.Background()); len(report.Cancelled) != 3 || len(report.Downloading) != 0 || len(report.Failed) != 0 {
		t.Fatalf("CancelAll = %#v, want 3 cancelled", report)
	}
	for i := 0; i < 3; i++ {
		collector.waitKind(t, EventCancelled)
	}
	if len(tracker.Active()) != 0 {
		t.Fatal("no actives after CancelAll")
	}
}

func TestTrackVideoDownloadErrorDeletesPartial(t *testing.T) {
	gateway := newFakeGateway()
	gateway.statuses["job-8"] = []statusAnswer{{status: "completed", progress: 100}}
	gateway.downloadEr["job-8"] = errors.New("connection reset")
	tracker, collector := testTracker(t, gateway)
	if err := tracker.TrackVideo("job-8", "m", "M", "p", 5, "720p", "1.00"); err != nil {
		t.Fatalf("TrackVideo: %v", err)
	}
	failed := collector.waitKind(t, EventFailed)
	if !strings.Contains(failed.Message, "download") {
		t.Fatalf("failed = %#v, want download failure in Portuguese", failed)
	}
	entries, err := os.ReadDir(filepath.Join(tracker.root, "qg-media"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("ReadDir: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("qg-media holds %#v, want no partial file", entries)
	}
}

func TestTrackVideoNeverOverwrites(t *testing.T) {
	gateway := newFakeGateway()
	gateway.statuses["job-9"] = []statusAnswer{{status: "completed", progress: 100}}
	gateway.download["job-9"] = []byte("new-bytes")
	tracker, collector := testTracker(t, gateway)
	if err := os.MkdirAll(filepath.Join(tracker.root, "qg-media"), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	stem := time.Now().Format("2006-01-02") + "-um-farol"
	occupied := filepath.Join(tracker.root, "qg-media", stem+".mp4")
	if err := os.WriteFile(occupied, []byte("old-bytes"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if err := tracker.TrackVideo("job-9", "m", "M", "um farol", 5, "720p", "1.00"); err != nil {
		t.Fatalf("TrackVideo: %v", err)
	}
	completed := collector.waitKind(t, EventCompleted)
	if completed.Path == filepath.Join("qg-media", stem+".mp4") {
		t.Fatalf("completed reused the occupied name: %q", completed.Path)
	}
	kept, err := os.ReadFile(occupied)
	if err != nil || string(kept) != "old-bytes" {
		t.Fatalf("occupied file = %q, %v; want untouched old-bytes", kept, err)
	}
	saved, err := os.ReadFile(filepath.Join(tracker.root, completed.Path))
	if err != nil || string(saved) != "new-bytes" {
		t.Fatalf("saved file = %q, %v; want new-bytes", saved, err)
	}
}

func TestTrackVideoValidation(t *testing.T) {
	tracker, _ := testTracker(t, newFakeGateway())
	if err := tracker.TrackVideo("", "m", "M", "p", 5, "720p", "1.00"); err == nil {
		t.Fatal("empty job id should error")
	}
	tracker.Close()
	if err := tracker.TrackVideo("late", "m", "M", "p", 5, "720p", "1.00"); err == nil {
		t.Fatal("tracking after Close should error")
	}
}

func TestTrackerDuplicateJob(t *testing.T) {
	tracker, _ := testTracker(t, newFakeGateway())
	if err := tracker.TrackVideo("dup", "m", "M", "p", 5, "720p", "1.00"); err != nil {
		t.Fatalf("first TrackVideo: %v", err)
	}
	if err := tracker.TrackVideo("dup", "m", "M", "p", 5, "720p", "1.00"); err == nil {
		t.Fatal("duplicate job id should error")
	}
}

type blockingGateway struct {
	*fakeGateway
	started chan string
	release chan struct{}
}

func (g *blockingGateway) DownloadVideo(ctx context.Context, id string, w io.Writer) (int64, error) {
	select {
	case g.started <- id:
	default:
	}
	select {
	case <-g.release:
	case <-ctx.Done():
		return 0, ctx.Err()
	}
	return g.fakeGateway.DownloadVideo(ctx, id, w)
}

func TestTrackVideoCancelAfterCompletionDownloads(t *testing.T) {
	gateway := newFakeGateway()
	gateway.statuses["job-c"] = []statusAnswer{
		{status: "running", progress: 10},
		{status: "completed", progress: 100},
	}
	gateway.download["job-c"] = []byte("mp4-data")
	tracker := New(gateway, t.TempDir())
	collector := newEventCollector()
	tracker.SetNotify(collector.sink)
	t.Cleanup(tracker.Close)
	if err := tracker.TrackVideo("job-c", "m", "M", "p", 5, "720p", "1.00"); err != nil {
		t.Fatalf("TrackVideo: %v", err)
	}
	waitForStatusCalls(t, gateway, "job-c", 1)
	err := tracker.Cancel(context.Background(), "job-c")
	if !errors.Is(err, ErrJobAlreadyReady) {
		t.Fatalf("Cancel = %v, want ErrJobAlreadyReady", err)
	}
	gateway.mu.Lock()
	deleted := len(gateway.cancelled) != 0
	gateway.mu.Unlock()
	if deleted {
		t.Fatal("no DELETE for a completed job")
	}
	completed := collector.waitKind(t, EventCompleted)
	if completed.JobID != "job-c" || !strings.HasSuffix(completed.Path, ".mp4") {
		t.Fatalf("completed = %#v, want download after ready-check", completed)
	}
}

func TestTrackVideoCancelUnconfirmedOnStatusError(t *testing.T) {
	gateway := newFakeGateway()
	boom := errors.New("gateway 500")
	gateway.statuses["job-u"] = []statusAnswer{
		{status: "running", progress: 10},
		{status: "", progress: 0, err: boom},
	}
	tracker := New(gateway, t.TempDir())
	collector := newEventCollector()
	tracker.SetNotify(collector.sink)
	t.Cleanup(tracker.Close)
	if err := tracker.TrackVideo("job-u", "m", "M", "p", 5, "720p", "1.00"); err != nil {
		t.Fatalf("TrackVideo: %v", err)
	}
	waitForStatusCalls(t, gateway, "job-u", 1)
	err := tracker.Cancel(context.Background(), "job-u")
	if err == nil || !strings.Contains(err.Error(), "não foi possível confirmar") {
		t.Fatalf("Cancel = %v, want unconfirmed-state error", err)
	}
	gateway.mu.Lock()
	deleted := len(gateway.cancelled) != 0
	gateway.mu.Unlock()
	if deleted {
		t.Fatal("no DELETE without a confirmed state")
	}
	if len(tracker.Active()) != 1 {
		t.Fatal("unconfirmed job keeps being tracked")
	}
}

func TestTrackVideoCancelTerminalStatusFinishes(t *testing.T) {
	gateway := newFakeGateway()
	gateway.statuses["job-t"] = []statusAnswer{
		{status: "running", progress: 10},
		{status: "failed", progress: 30},
	}
	tracker := New(gateway, t.TempDir())
	collector := newEventCollector()
	tracker.SetNotify(collector.sink)
	t.Cleanup(tracker.Close)
	if err := tracker.TrackVideo("job-t", "m", "M", "p", 5, "720p", "1.00"); err != nil {
		t.Fatalf("TrackVideo: %v", err)
	}
	waitForStatusCalls(t, gateway, "job-t", 1)
	err := tracker.Cancel(context.Background(), "job-t")
	if err == nil || !strings.Contains(err.Error(), "falhado") {
		t.Fatalf("Cancel = %v, want already-failed note", err)
	}
	failed := collector.waitKind(t, EventFailed)
	if !strings.Contains(failed.Message, "Nada foi cobrado") {
		t.Fatalf("failed = %#v", failed)
	}
	gateway.mu.Lock()
	deleted := len(gateway.cancelled) != 0
	gateway.mu.Unlock()
	if deleted {
		t.Fatal("no DELETE for a terminal job")
	}
}

func TestTrackVideoCancelAllMixed(t *testing.T) {
	gateway := newFakeGateway()
	boom := errors.New("gateway 500")
	gateway.statuses["a"] = []statusAnswer{{status: "running", progress: 10}, {status: "running", progress: 20}}
	gateway.statuses["b"] = []statusAnswer{{status: "running", progress: 10}, {status: "completed", progress: 100}}
	gateway.statuses["c"] = []statusAnswer{{status: "running", progress: 10}, {status: "", progress: 0, err: boom}}
	gateway.download["b"] = []byte("mp4-data")
	tracker := New(gateway, t.TempDir())
	collector := newEventCollector()
	tracker.SetNotify(collector.sink)
	t.Cleanup(tracker.Close)
	for _, id := range []string{"a", "b", "c"} {
		if err := tracker.TrackVideo(id, "m", "M", "p", 5, "720p", "1.00"); err != nil {
			t.Fatalf("TrackVideo %s: %v", id, err)
		}
	}
	for _, id := range []string{"a", "b", "c"} {
		waitForStatusCalls(t, gateway, id, 1)
	}
	report := tracker.CancelAll(context.Background())
	if len(report.Cancelled) != 1 || report.Cancelled[0] != "a" {
		t.Fatalf("report.Cancelled = %#v, want [a]", report)
	}
	if len(report.Downloading) != 1 || report.Downloading[0] != "b" {
		t.Fatalf("report.Downloading = %#v, want [b]", report)
	}
	if len(report.Failed) != 1 || report.Failed[0].JobID != "c" {
		t.Fatalf("report.Failed = %#v, want [c]", report)
	}
	gateway.mu.Lock()
	cancelled := append([]string(nil), gateway.cancelled...)
	gateway.mu.Unlock()
	if len(cancelled) != 1 || cancelled[0] != "a" {
		t.Fatalf("gateway cancels = %#v, want DELETE only for a", cancelled)
	}
	completed := collector.waitKind(t, EventCompleted)
	if completed.JobID != "b" {
		t.Fatalf("completed = %#v, want b downloaded", completed)
	}
}

func waitForStatusCalls(t *testing.T, gateway *fakeGateway, id string, n int) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		gateway.mu.Lock()
		calls := gateway.calls[id]
		gateway.mu.Unlock()
		if calls >= n {
			return
		}
		select {
		case <-deadline:
			t.Fatalf("timeout waiting for %d status calls on %s", n, id)
			return
		case <-time.After(5 * time.Millisecond):
		}
	}
}

func TestTrackVideoCloseRemovesTempAndPartial(t *testing.T) {
	inner := newFakeGateway()
	inner.statuses["job-close"] = []statusAnswer{{status: "completed", progress: 100}}
	gateway := &blockingGateway{fakeGateway: inner, started: make(chan string, 1), release: make(chan struct{})}
	tracker := New(gateway, t.TempDir())
	collector := newEventCollector()
	tracker.SetNotify(collector.sink)
	if err := tracker.TrackVideo("job-close", "m", "M", "ondas", 5, "720p", "1.00"); err != nil {
		t.Fatalf("TrackVideo: %v", err)
	}
	select {
	case <-gateway.started:
	case <-time.After(5 * time.Second):
		t.Fatal("download never started")
	}
	if !tracker.Downloading() {
		t.Fatal("setup: job must be downloading")
	}
	tracker.mu.Lock()
	tempPath := ""
	for _, entry := range tracker.jobs {
		tempPath = entry.tempPath
	}
	tracker.mu.Unlock()
	if tempPath == "" {
		t.Fatal("setup: staged temp must be recorded")
	}
	if _, err := os.Stat(tempPath); err != nil {
		t.Fatalf("setup: staged temp missing: %v", err)
	}
	tracker.Close()
	if _, err := os.Stat(tempPath); !os.IsNotExist(err) {
		t.Fatalf("staged temp survived Close: %v", err)
	}
	failed := collector.waitKind(t, EventFailed)
	if failed.JobID != "job-close" {
		t.Fatalf("failed = %#v, want job-close", failed)
	}
}

func TestTrackVideoCloseSweepsStalePaths(t *testing.T) {
	tracker := New(newFakeGateway(), t.TempDir())
	tracker.SetNotify(newEventCollector().sink)
	staged, err := os.CreateTemp("", "qg-video-*.mp4")
	if err != nil {
		t.Fatalf("CreateTemp: %v", err)
	}
	stagedPath := staged.Name()
	if err := staged.Close(); err != nil {
		t.Fatalf("Close temp: %v", err)
	}
	partial := filepath.Join("qg-media", "20261204-stale.mp4")
	if err := os.MkdirAll(filepath.Join(tracker.root, "qg-media"), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(filepath.Join(tracker.root, partial), []byte("half-bytes"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	tracker.mu.Lock()
	tracker.jobs["stale"] = &job{id: "stale", tempPath: stagedPath, partialPath: partial}
	tracker.mu.Unlock()
	tracker.Close()
	if _, err := os.Stat(stagedPath); !os.IsNotExist(err) {
		t.Fatalf("stale temp survived Close: %v", err)
	}
	if _, err := os.Stat(filepath.Join(tracker.root, partial)); !os.IsNotExist(err) {
		t.Fatalf("stale partial survived Close: %v", err)
	}
}

func TestTrackVideoCancelDuringDownloadIsRefused(t *testing.T) {
	inner := newFakeGateway()
	inner.statuses["job-dl"] = []statusAnswer{{status: "completed", progress: 100}}
	inner.download["job-dl"] = []byte("mp4-data")
	gateway := &blockingGateway{fakeGateway: inner, started: make(chan string, 1), release: make(chan struct{})}
	tracker, collector := testTracker(t, gateway)
	if err := tracker.TrackVideo("job-dl", "m", "M", "p", 5, "720p", "1.00"); err != nil {
		t.Fatalf("TrackVideo: %v", err)
	}
	select {
	case <-gateway.started:
	case <-time.After(5 * time.Second):
		t.Fatal("download never started")
	}
	if !tracker.Downloading() {
		t.Fatal("tracker must report downloading while bytes land")
	}
	if err := tracker.Cancel(context.Background(), "job-dl"); err == nil || !strings.Contains(err.Error(), "sendo baixado") {
		t.Fatalf("Cancel during download = %v, want refusal", err)
	}
	if report := tracker.CancelAll(context.Background()); len(report.Cancelled) != 0 || len(report.Downloading) != 1 || report.Downloading[0] != "job-dl" {
		t.Fatalf("CancelAll = %#v, want job-dl listed as downloading", report)
	}
	if len(tracker.Active()) != 1 {
		t.Fatal("downloading job stays active through refused cancels")
	}
	close(gateway.release)
	completed := collector.waitKind(t, EventCompleted)
	if completed.JobID != "job-dl" || !strings.HasSuffix(completed.Path, ".mp4") {
		t.Fatalf("completed = %#v, want saved path after release", completed)
	}
	if tracker.Downloading() {
		t.Fatal("no longer downloading after completion")
	}
}

func TestEventString(t *testing.T) {
	if fmt.Sprint(EventCreated) != "created" {
		t.Fatalf("EventKind = %q", EventCreated)
	}
}

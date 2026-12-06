package mediajobs

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type failingCancelGateway struct {
	*fakeGateway
	cancelCalls     int
	downloadStarted chan string
	releaseDownload chan struct{}
}

func (g *failingCancelGateway) CancelVideo(_ context.Context, id string) error {
	g.mu.Lock()
	g.cancelCalls++
	g.statuses[id] = []statusAnswer{{status: "completed", progress: 100}}
	g.mu.Unlock()
	return errors.New("gateway 409: job already completed")
}

func (g *failingCancelGateway) DownloadVideo(ctx context.Context, id string, w io.Writer) (int64, error) {
	select {
	case g.downloadStarted <- id:
	default:
	}
	select {
	case <-g.releaseDownload:
	case <-ctx.Done():
		return 0, ctx.Err()
	}
	return g.fakeGateway.DownloadVideo(ctx, id, w)
}

func (g *failingCancelGateway) cancelCallCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cancelCalls
}

func TestCancelDeleteFailureKeepsTrackingAndDownloads(t *testing.T) {
	gateway := &failingCancelGateway{
		fakeGateway:     newFakeGateway(),
		downloadStarted: make(chan string, 1),
		releaseDownload: make(chan struct{}),
	}
	gateway.download["job-delete-fails"] = []byte("charged-mp4")
	tracker := New(gateway, t.TempDir())
	tracker.SetPollInterval(5 * time.Millisecond)
	collector := newEventCollector()
	tracker.SetNotify(collector.sink)
	t.Cleanup(tracker.Close)
	if err := tracker.TrackVideo("job-delete-fails", "m", "M", "p", 5, "720p", "1.00"); err != nil {
		t.Fatalf("TrackVideo: %v", err)
	}
	waitForStatusCalls(t, gateway.fakeGateway, "job-delete-fails", 1)

	err := tracker.Cancel(context.Background(), "job-delete-fails")
	if err == nil || !strings.Contains(err.Error(), "409") {
		t.Fatalf("Cancel = %v, want gateway delete failure", err)
	}
	if gateway.cancelCallCount() != 1 {
		t.Fatalf("CancelVideo calls = %d, want 1", gateway.cancelCallCount())
	}
	if active := tracker.Active(); len(active) != 1 || active[0].JobID != "job-delete-fails" {
		t.Fatalf("job disappeared after failed DELETE: %#v", active)
	}
	select {
	case id := <-gateway.downloadStarted:
		if id != "job-delete-fails" {
			t.Fatalf("download started for %q, want job-delete-fails", id)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("automatic polling never started the completed download after failed DELETE")
	}
	close(gateway.releaseDownload)
	completed := collector.waitKind(t, EventCompleted)
	if completed.JobID != "job-delete-fails" || !strings.HasSuffix(completed.Path, ".mp4") {
		t.Fatalf("completed = %#v, want charged download after failed DELETE", completed)
	}
	if len(tracker.Active()) != 0 {
		t.Fatal("downloaded job must leave Active")
	}
}

type successfulDeleteRaceGateway struct {
	*fakeGateway
	statusCalls   int32
	pollBlocked   chan struct{}
	releasePoll   chan struct{}
	deleteStarted chan struct{}
	releaseDelete chan struct{}
}

func (g *successfulDeleteRaceGateway) VideoStatus(ctx context.Context, _ string) (string, int, error) {
	if atomic.AddInt32(&g.statusCalls, 1) == 2 {
		select {
		case g.pollBlocked <- struct{}{}:
		default:
		}
		select {
		case <-g.releasePoll:
			return "", 0, &PermanentError{Err: errors.New("gateway 404")}
		case <-ctx.Done():
			return "", 0, ctx.Err()
		}
	}
	return "running", 20, nil
}

func (g *successfulDeleteRaceGateway) CancelVideo(ctx context.Context, _ string) error {
	select {
	case g.deleteStarted <- struct{}{}:
	default:
	}
	select {
	case <-g.releaseDelete:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestCancelDeleteSuccessDoesNotRaceIntoFailedEvent(t *testing.T) {
	gateway := &successfulDeleteRaceGateway{
		fakeGateway:   newFakeGateway(),
		pollBlocked:   make(chan struct{}, 1),
		releasePoll:   make(chan struct{}),
		deleteStarted: make(chan struct{}, 1),
		releaseDelete: make(chan struct{}),
	}
	tracker := New(gateway, t.TempDir())
	tracker.SetPollInterval(time.Millisecond)
	collector := newEventCollector()
	failedSeen := make(chan struct{}, 1)
	tracker.SetNotify(func(event Event) {
		collector.sink(event)
		if event.Kind == EventFailed {
			select {
			case failedSeen <- struct{}{}:
			default:
			}
		}
	})
	t.Cleanup(tracker.Close)
	if err := tracker.TrackVideo("job-delete-race", "m", "M", "p", 5, "720p", "1.00"); err != nil {
		t.Fatalf("TrackVideo: %v", err)
	}
	select {
	case <-gateway.pollBlocked:
	case <-time.After(5 * time.Second):
		t.Fatal("polling never reached the blocked status call")
	}
	cancelCtx, stopCancel := context.WithCancel(context.Background())
	defer stopCancel()
	cancelDone := make(chan error, 1)
	go func() {
		cancelDone <- tracker.Cancel(cancelCtx, "job-delete-race")
	}()
	select {
	case <-gateway.deleteStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("DELETE never started")
	}
	close(gateway.releasePoll)
	failedDuringDelete := false
	select {
	case <-failedSeen:
		failedDuringDelete = true
	case <-time.After(50 * time.Millisecond):
	}
	close(gateway.releaseDelete)
	select {
	case err := <-cancelDone:
		if err != nil {
			t.Fatalf("Cancel: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Cancel never returned")
	}
	if failedDuringDelete {
		t.Fatal("polling reported a failed job while its DELETE was succeeding")
	}
	cancelled := collector.waitKind(t, EventCancelled)
	if cancelled.JobID != "job-delete-race" {
		t.Fatalf("cancelled = %#v, want job-delete-race", cancelled)
	}
}

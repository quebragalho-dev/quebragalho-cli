package yieldnow

import (
	"sync"
	"testing"
	"time"
)

func TestRequestWakesParkedWaiter(t *testing.T) {
	s := New()
	wake, release := s.Park()
	defer release()
	done := make(chan struct{})
	go func() {
		defer close(done)
		select {
		case <-wake:
		case <-time.After(10 * time.Second):
			t.Error("parked waiter was not woken by Request")
		}
	}()
	time.Sleep(50 * time.Millisecond)
	if !s.Request() {
		t.Fatal("Request must report a woken wait")
	}
	<-done
}

func TestRequestWithoutWaiterIsFalse(t *testing.T) {
	s := New()
	if s.Request() {
		t.Fatal("Request with no parked waiter must return false")
	}
	wake, release := s.Park()
	release()
	_ = wake
	if s.Request() {
		t.Fatal("Request after every waiter left must return false")
	}
}

func TestNilSignalIsSafe(t *testing.T) {
	var s *Signal
	if s.Request() {
		t.Fatal("Request on nil Signal must return false")
	}
	wake, release := s.Park()
	release()
	select {
	case <-wake:
		t.Fatal("nil Signal must never wake")
	case <-time.After(20 * time.Millisecond):
	}
}

func TestFiredSignalDoesNotLeakIntoNextRun(t *testing.T) {
	old := New()
	wake, release := old.Park()
	release()
	_ = wake

	next := New()
	nextWake, nextRelease := next.Park()
	defer nextRelease()
	if old.Request() {
		t.Fatal("old run with no waiter must not report a wake")
	}
	select {
	case <-nextWake:
		t.Fatal("firing the old run's Signal woke the next run")
	case <-time.After(50 * time.Millisecond):
	}
}

func TestConcurrentParkAndRequest(t *testing.T) {
	s := New()
	const waiters = 16
	parked := make(chan struct{}, waiters)
	woken := make(chan struct{}, waiters)
	var wg sync.WaitGroup
	for i := 0; i < waiters; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			wake, release := s.Park()
			defer release()
			parked <- struct{}{}
			select {
			case <-wake:
				woken <- struct{}{}
			case <-time.After(10 * time.Second):
			}
		}()
	}
	for i := 0; i < waiters; i++ {
		select {
		case <-parked:
		case <-time.After(10 * time.Second):
			t.Fatal("waiter did not park")
		}
	}
	if !s.Request() {
		t.Fatal("Request must report the woken waits")
	}
	wg.Wait()
	close(woken)
	n := 0
	for range woken {
		n++
	}
	if n != waiters {
		t.Fatalf("%d waiters woken, want %d", n, waiters)
	}
	if s.Request() {
		t.Fatal("Request after every waiter left must return false")
	}
}

func TestContextCarriesSignal(t *testing.T) {
	if FromContext(t.Context()) != nil {
		t.Fatal("empty context must carry no Signal")
	}
	s := New()
	ctx := WithSignal(t.Context(), s)
	if FromContext(ctx) != s {
		t.Fatal("context must carry the run's Signal")
	}
	if FromContext(WithSignal(t.Context(), nil)) != nil {
		t.Fatal("a nil Signal must not attach to the context")
	}
}

func TestDoubleReleaseKeepsRequestFalse(t *testing.T) {
	s := New()
	wake, release := s.Park()
	_ = wake
	release()
	release()
	if s.Request() {
		t.Fatal("Request after a double release must return false, the waiter is gone")
	}
}

func TestSecondRequestBeforeReleaseIsStaleTrue(t *testing.T) {
	s := New()
	_, release := s.Park()
	if !s.Request() {
		t.Fatal("first Request must report the parked waiter")
	}
	if !s.Request() {
		t.Fatal("second Request before release reports stale true")
	}
	release()
	if s.Request() {
		t.Fatal("Request after release must return false")
	}
}

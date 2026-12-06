//go:build !windows

package tui

import (
	"os/signal"
	"syscall"
	"testing"
	"time"
)

func TestSighupWatcherStaysOutWhenIgnored(t *testing.T) {
	signal.Ignore(syscall.SIGHUP)
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		watchStatuslineHangup(nil, stop)
	}()
	defer func() {
		close(stop)
		<-done
		signal.Reset(syscall.SIGHUP)
	}()
	time.Sleep(100 * time.Millisecond)
	if !signal.Ignored(syscall.SIGHUP) {
		t.Fatal("watcher installed a SIGHUP handler over an ignored SIGHUP")
	}
}

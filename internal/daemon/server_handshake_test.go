package daemon

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"
)

func unusedLauncher(context.Context, WorkerSpec) (WorkerHandle, error) {
	return nil, errors.New("unused")
}

func TestHandleConnBoundsHandshake(t *testing.T) {
	orig := handshakeTimeout
	handshakeTimeout = 100 * time.Millisecond
	defer func() { handshakeTimeout = orig }()

	srv, _ := newTestServer(t, unusedLauncher)
	client, server := net.Pipe()
	defer client.Close()

	done := make(chan struct{})
	go func() { srv.handleConn(server); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("handleConn ignored the handshake deadline — an idle peer would pin the goroutine")
	}
}

func TestServeConnClosedByShutdown(t *testing.T) {
	srv, _ := newTestServer(t, unusedLauncher)
	client, server := net.Pipe()
	defer client.Close()

	served := make(chan struct{})
	go func() { srv.ServeConn(server); close(served) }()

	srv.Shutdown()
	select {
	case <-served:
	case <-time.After(2 * time.Second):
		t.Fatal("Shutdown did not close a ServeConn (bridge) connection")
	}
}

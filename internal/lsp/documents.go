package lsp

import (
	"context"
	"encoding/json"
	"sync"
	"time"
)

type lspServer interface {
	Client() *Client
	Shutdown(ctx context.Context) error
}

type session struct {
	server       lspServer
	client       *Client
	catchUpGrace time.Duration

	mu          sync.Mutex
	open        map[string]bool
	versions    map[string]int
	diagnostics map[string][]Diagnostic
	lastPublish map[string]time.Time
	publishSeq  map[string]int64
	waiters     map[string][]chan struct{}
	fileLocks   map[string]*sync.Mutex
}

func newSession(server lspServer) *session {
	s := &session{
		server:       server,
		client:       server.Client(),
		catchUpGrace: notificationCatchUpGrace,

		open:        map[string]bool{},
		versions:    map[string]int{},
		diagnostics: map[string][]Diagnostic{},
		lastPublish: map[string]time.Time{},
		publishSeq:  map[string]int64{},
		waiters:     map[string][]chan struct{}{},
		fileLocks:   map[string]*sync.Mutex{},
	}
	s.client.SetNotificationHandler(s.handleNotification)
	return s
}

func (s *session) handleNotification(method string, params json.RawMessage, seq int64) {
	if method != "textDocument/publishDiagnostics" {
		return
	}
	var payload PublishDiagnosticsParams
	if err := json.Unmarshal(params, &payload); err != nil {
		return
	}
	s.mu.Lock()
	if payload.Version > 0 && s.versions[payload.URI] > payload.Version {
		s.mu.Unlock()
		return
	}
	s.diagnostics[payload.URI] = payload.Diagnostics
	s.lastPublish[payload.URI] = time.Now()
	s.publishSeq[payload.URI] = seq
	waiters := s.waiters[payload.URI]
	delete(s.waiters, payload.URI)
	s.mu.Unlock()
	for _, ch := range waiters {
		close(ch)
	}
}

func (s *session) sync(ctx context.Context, absPath, languageID, text string) error {
	uri := PathToURI(absPath)
	lock := s.fileLock(uri)
	lock.Lock()
	defer lock.Unlock()

	s.mu.Lock()
	first := !s.open[uri]
	nextVersion := 1
	if !first {
		nextVersion = s.versions[uri] + 1
	}
	s.mu.Unlock()

	var err error
	if first {
		err = s.client.Notify(ctx, "textDocument/didOpen", map[string]any{
			"textDocument": TextDocumentItem{URI: uri, LanguageID: languageID, Version: nextVersion, Text: text},
		})
	} else {
		err = s.client.Notify(ctx, "textDocument/didChange", map[string]any{
			"textDocument":   map[string]any{"uri": uri, "version": nextVersion},
			"contentChanges": []any{map[string]any{"text": text}},
		})
	}
	if err != nil {
		return err
	}

	s.mu.Lock()
	s.open[uri] = true
	s.versions[uri] = nextVersion
	s.mu.Unlock()
	return nil
}

func (s *session) fileLock(uri string) *sync.Mutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	lock, ok := s.fileLocks[uri]
	if !ok {
		lock = &sync.Mutex{}
		s.fileLocks[uri] = lock
	}
	return lock
}

func (s *session) diagnosticsFor(uri string) []Diagnostic {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Diagnostic(nil), s.diagnostics[uri]...)
}

func (s *session) publishBaseline() int64 {
	return s.client.ReceiptSeq()
}

const notificationCatchUpGrace = 50 * time.Millisecond

func (s *session) waitForDiagnostics(ctx context.Context, uri string, debounce time.Duration, baseline int64) bool {
	for {
		s.mu.Lock()
		ch := make(chan struct{})
		s.waiters[uri] = append(s.waiters[uri], ch)
		seq := s.publishSeq[uri]
		last := s.lastPublish[uri]
		s.mu.Unlock()

		if seq <= baseline {
			select {
			case <-ctx.Done():
				s.cancelWaiter(uri, ch)
				return s.freshAfterCatchUp(uri, baseline)
			case <-s.client.closed:
				s.cancelWaiter(uri, ch)
				return s.freshAfterCatchUp(uri, baseline)
			case <-ch:
				continue
			}
		}

		remaining := debounce - time.Since(last)
		if remaining <= 0 {
			s.cancelWaiter(uri, ch)
			s.catchUpNotifications()
			return true
		}
		timer := time.NewTimer(remaining)
		select {
		case <-ctx.Done():
			timer.Stop()
			s.cancelWaiter(uri, ch)
			s.catchUpNotifications()
			return true
		case <-s.client.closed:
			timer.Stop()
			s.cancelWaiter(uri, ch)
			s.catchUpNotifications()
			return true
		case <-ch:
			timer.Stop()
			continue
		case <-timer.C:
			s.cancelWaiter(uri, ch)
			s.catchUpNotifications()
			return true
		}
	}
}

func (s *session) freshAfterCatchUp(uri string, baseline int64) bool {
	s.catchUpNotifications()
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.publishSeq[uri] > baseline
}

func (s *session) catchUpNotifications() {
	drained := s.client.notificationsDone()
	if drained == nil {
		return
	}
	if s.client.IsClosed() {
		<-drained
		return
	}
	timer := time.NewTimer(s.catchUpGrace)
	defer timer.Stop()
	for {
		handled, advanced := s.client.handledThrough()
		if handled >= s.client.acceptedNotificationSeq() {
			return
		}
		select {
		case <-advanced:
		case <-drained:
			return
		case <-timer.C:
			return
		}
	}
}

func (s *session) cancelWaiter(uri string, target chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	list := s.waiters[uri]
	for i, ch := range list {
		if ch == target {
			s.waiters[uri] = append(list[:i], list[i+1:]...)
			return
		}
	}
}

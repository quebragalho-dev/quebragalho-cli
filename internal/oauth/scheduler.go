package oauth

import (
	"context"
	"sync"
	"time"
)

const maxSchedulerLoadErrors = 5

type RefreshScheduler struct {
	mu      sync.Mutex
	cancel  context.CancelFunc
	done    chan struct{}
	started bool
}

func NewRefreshScheduler() *RefreshScheduler {
	return &RefreshScheduler{}
}

func (s *RefreshScheduler) Start(ctx context.Context, m *Manager, key string) {
	s.mu.Lock()
	if s.started {
		s.mu.Unlock()
		return
	}
	runCtx, cancel := context.WithCancel(ctx)
	s.cancel = cancel
	s.done = make(chan struct{})
	s.started = true
	done := s.done
	s.mu.Unlock()

	go s.loop(runCtx, m, key, done)
}

func (s *RefreshScheduler) loop(ctx context.Context, m *Manager, key string, done chan struct{}) {
	defer close(done)
	loadErrors := 0
	for {
		token, err := m.loadToken(key)
		if err != nil {
			loadErrors++
			if loadErrors >= maxSchedulerLoadErrors {
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(m.buffer):
			}
			continue
		}
		loadErrors = 0
		if token.RefreshToken == "" || token.ExpiresAt.IsZero() {
			return
		}
		delay := s.delayUntilRefresh(token.ExpiresAt, m.buffer, m.now())
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		if _, err := m.GetFresh(ctx, key); err != nil {
			select {
			case <-ctx.Done():
				return
			case <-time.After(m.buffer):
			}
		}
	}
}

func (s *RefreshScheduler) delayUntilRefresh(expiresAt time.Time, buffer time.Duration, now time.Time) time.Duration {
	target := expiresAt.Add(-buffer)
	delay := target.Sub(now)
	if delay < 0 {
		delay = 0
	}
	if buffer > 0 {
		jitter := time.Duration(expiresAt.UnixNano()%int64(buffer/10+1)) % (buffer/10 + 1)
		delay += jitter
	}
	return delay
}

func (s *RefreshScheduler) Stop() {
	s.mu.Lock()
	cancel := s.cancel
	done := s.done
	s.cancel = nil
	s.started = false
	s.done = nil
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}
}

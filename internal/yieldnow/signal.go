package yieldnow

import (
	"context"
	"sync"
)

type Signal struct {
	mu      sync.Mutex
	waiting int
	wake    chan struct{}
}

func New() *Signal {
	return &Signal{wake: make(chan struct{})}
}

func (s *Signal) Request() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.waiting == 0 {
		return false
	}
	close(s.wake)
	s.wake = make(chan struct{})
	return true
}

func (s *Signal) Park() (<-chan struct{}, func()) {
	if s == nil {
		return nil, func() {}
	}
	s.mu.Lock()
	s.waiting++
	wake := s.wake
	s.mu.Unlock()
	var once sync.Once
	return wake, func() {
		once.Do(func() {
			s.mu.Lock()
			s.waiting--
			s.mu.Unlock()
		})
	}
}

type ctxKey struct{}

func WithSignal(ctx context.Context, s *Signal) context.Context {
	if s == nil {
		return ctx
	}
	return context.WithValue(ctx, ctxKey{}, s)
}

func FromContext(ctx context.Context) *Signal {
	if ctx == nil {
		return nil
	}
	s, _ := ctx.Value(ctxKey{}).(*Signal)
	return s
}

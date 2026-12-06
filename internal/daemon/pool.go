package daemon

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

const (
	ExitTempfail  = 75
	ExitPermanent = 76
)

const (
	defaultPoolSize    = 4
	defaultMaxAttempts = 5
	defaultKillTimeout = 5 * time.Second
)

var ErrPoolDraining = errors.New("daemon: o pool está encerrando")

var ErrPermanent = errors.New("daemon: o worker falhou em definitivo")

type WorkerSpec struct {
	Session string
	Cwd     string
	Args    []string
}

type WorkerHandle interface {
	Stdout() Lines
	Wait() (int, error)
	Kill() error
	Pid() int
}

type Lines interface {
	Next() (line string, ok bool, err error)
}

type Launcher func(ctx context.Context, spec WorkerSpec) (WorkerHandle, error)

type PoolOptions struct {
	Size          int
	Launcher      Launcher
	MaxAttempts   int
	KillTimeout   time.Duration
	Backoff       func(attempt int) time.Duration
	TempfailDelay time.Duration
	Log           func(string)
}

type Pool struct {
	opts  PoolOptions
	slots chan struct{}

	mu       sync.Mutex
	draining bool
	active   map[int]WorkerHandle
	nextID   int

	drainOnce sync.Once
	drained   chan struct{}

	preSelectHook func()
}

type workerStat struct {
	id       int
	restarts int
}

func NewPool(opts PoolOptions) (*Pool, error) {
	if opts.Launcher == nil {
		return nil, errors.New("daemon: o pool exige um Launcher")
	}
	if opts.Size <= 0 {
		opts.Size = defaultPoolSize
	}
	if opts.MaxAttempts <= 0 {
		opts.MaxAttempts = defaultMaxAttempts
	}
	if opts.KillTimeout <= 0 {
		opts.KillTimeout = defaultKillTimeout
	}
	if opts.TempfailDelay <= 0 {
		opts.TempfailDelay = 30 * time.Second
	}
	if opts.Backoff == nil {
		opts.Backoff = BackoffWithJitter
	}
	return &Pool{
		opts:    opts,
		slots:   make(chan struct{}, opts.Size),
		active:  map[int]WorkerHandle{},
		drained: make(chan struct{}),
	}, nil
}

func (p *Pool) Size() int { return p.opts.Size }

func (p *Pool) logf(format string, args ...any) {
	if p.opts.Log != nil {
		p.opts.Log(fmt.Sprintf(format, args...))
	}
}

func (p *Pool) acquire(ctx context.Context) error {
	p.mu.Lock()
	draining := p.draining
	p.mu.Unlock()
	if draining {
		return ErrPoolDraining
	}
	if p.preSelectHook != nil {
		p.preSelectHook()
	}
	select {
	case p.slots <- struct{}{}:
		p.mu.Lock()
		draining = p.draining
		p.mu.Unlock()
		if draining {
			<-p.slots
			return ErrPoolDraining
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-p.drained:
		return ErrPoolDraining
	}
}

func (p *Pool) release() { <-p.slots }

func (p *Pool) QueueDepth() int { return len(p.slots) }

type Sink interface {
	Line(line string)
}

func (p *Pool) Run(ctx context.Context, spec WorkerSpec, sink Sink) (int, error) {
	if err := p.acquire(ctx); err != nil {
		return 0, err
	}
	defer p.release()

	if s, ok := sink.(interface{ Started() }); ok {
		s.Started()
	}

	stat := p.newStat()
	var lastErr error
	for attempt := 1; attempt <= p.opts.MaxAttempts; attempt++ {
		if p.isDraining() {
			return 0, ErrPoolDraining
		}
		code, err := p.runOnce(ctx, stat.id, spec, sink)
		switch {
		case err != nil:
			lastErr = err
			if ctx.Err() != nil {
				return 0, ctx.Err()
			}
			p.logf("worker %d launch/run error: %v", stat.id, err)
		case code == 0:
			return 0, nil
		case code == ExitPermanent:
			p.logf("worker %d exited permanently (code=%d) — not retrying", stat.id, code)
			return code, ErrPermanent
		case code == ExitTempfail:
			lastErr = fmt.Errorf("worker %d tempfail (code=%d)", stat.id, code)
			p.logf("worker %d tempfail — retry after %s", stat.id, p.opts.TempfailDelay)
			if !p.sleep(ctx, p.opts.TempfailDelay) {
				return 0, ctx.Err()
			}
			continue
		default:
			lastErr = fmt.Errorf("worker %d exited code=%d", stat.id, code)
		}

		if attempt == p.opts.MaxAttempts {
			break
		}
		stat.restarts++
		delay := p.opts.Backoff(stat.restarts)
		p.logf("worker %d restart %d after backoff %s", stat.id, stat.restarts, delay)
		if !p.sleep(ctx, delay) {
			return 0, ctx.Err()
		}
	}
	if lastErr == nil {
		lastErr = ErrPermanent
	}
	return ExitPermanent, fmt.Errorf("%w: %v", ErrPermanent, lastErr)
}

func (p *Pool) runOnce(ctx context.Context, id int, spec WorkerSpec, sink Sink) (int, error) {
	handle, err := p.opts.Launcher(ctx, spec)
	if err != nil {
		return 0, err
	}
	p.track(id, handle)
	defer p.untrack(id)

	lines := handle.Stdout()
	var readErr error
	for {
		line, ok, lerr := lines.Next()
		if lerr != nil {
			readErr = lerr
			break
		}
		if !ok {
			break
		}
		if sink != nil {
			sink.Line(line)
		}
	}
	if readErr != nil {
		_ = handle.Kill()
		_, _ = handle.Wait()
		return -1, fmt.Errorf("daemon: falha ao ler o stdout do worker %d: %w", id, readErr)
	}
	return handle.Wait()
}

func (p *Pool) newStat() *workerStat {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.nextID++
	return &workerStat{id: p.nextID}
}

func (p *Pool) track(id int, h WorkerHandle) {
	p.mu.Lock()
	p.active[id] = h
	p.mu.Unlock()
}

func (p *Pool) untrack(id int) {
	p.mu.Lock()
	delete(p.active, id)
	p.mu.Unlock()
}

func (p *Pool) isDraining() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.draining
}

func (p *Pool) sleep(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		return false
	}
}

func (p *Pool) Drain() {
	p.drainOnce.Do(func() {
		p.mu.Lock()
		p.draining = true
		p.mu.Unlock()
		close(p.drained)

		deadline := time.Now().Add(p.opts.KillTimeout)
		for time.Now().Before(deadline) {
			p.mu.Lock()
			n := len(p.active)
			p.mu.Unlock()
			if n == 0 {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}

		p.mu.Lock()
		handles := make([]WorkerHandle, 0, len(p.active))
		for _, h := range p.active {
			handles = append(handles, h)
		}
		p.mu.Unlock()
		for _, h := range handles {
			p.logf("drain: killing straggler worker pid=%d", h.Pid())
			_ = h.Kill()
		}
	})
}

func (p *Pool) WorkerStats() []WorkerStatus {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]WorkerStatus, 0, len(p.active))
	for _, h := range p.active {
		out = append(out, WorkerStatus{PID: h.Pid(), State: "busy"})
	}
	return out
}

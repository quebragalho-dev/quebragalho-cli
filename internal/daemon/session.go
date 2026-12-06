package daemon

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
)

type SessionState string

const (
	SessionQueued  SessionState = "queued"
	SessionRunning SessionState = "running"
	SessionDone    SessionState = "done"
	SessionFailed  SessionState = "failed"
)

var ErrSessionExists = errors.New("daemon: a sessão já existe")

var ErrSessionNotFound = errors.New("daemon: sessão não encontrada")

const defaultSessionBuffer = 1024

type Session struct {
	id  string
	cwd string

	mu          sync.Mutex
	state       SessionState
	buffer      []string
	maxBuffer   int
	lines       int
	finished    bool
	err         error
	exitCode    int
	subscribers map[int]*subscriber
	nextSub     int
	done        chan struct{}
}

type subscriber struct {
	ch      chan string
	dropped int
}

func gapNotice(dropped int) string {
	return fmt.Sprintf(`{"type":"daemon_gap","dropped":%d}`, dropped)
}

func newSession(id, cwd string, maxBuffer int) *Session {
	if maxBuffer <= 0 {
		maxBuffer = defaultSessionBuffer
	}
	return &Session{
		id:          id,
		cwd:         cwd,
		state:       SessionQueued,
		maxBuffer:   maxBuffer,
		subscribers: map[int]*subscriber{},
		done:        make(chan struct{}),
	}
}

func (s *Session) ID() string { return s.id }

func (s *Session) Done() <-chan struct{} { return s.done }

func (s *Session) Err() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.err
}

func (s *Session) State() SessionState {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state
}

func (s *Session) Started() {
	_, _, _ = s.transition(sessEventStart, 0, nil)
}

func (s *Session) Line(line string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lines++
	s.buffer = append(s.buffer, line)
	if len(s.buffer) > s.maxBuffer {
		s.buffer = s.buffer[len(s.buffer)-s.maxBuffer:]
	}
	for _, sub := range s.subscribers {
		if sub.dropped > 0 {
			select {
			case sub.ch <- gapNotice(sub.dropped):
				sub.dropped = 0
			default:
				sub.dropped++
				continue
			}
		}
		select {
		case sub.ch <- line:
		default:
			sub.dropped++
		}
	}
}

func (s *Session) transition(event sessEvent, code int, err error) (subs map[int]*subscriber, closeDone bool, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next, legal := legalSessTransition(s.state, event)
	if !legal {
		return nil, false, false
	}
	if (s.state == SessionRunning && event == sessEventStart) ||
		((s.state == SessionDone || s.state == SessionFailed) &&
			(event == sessEventFinishDone || event == sessEventFinishFailed)) {
		return nil, false, true
	}
	if event == sessEventStart {
		s.state = next
		return nil, false, true
	}
	s.finished = true
	s.exitCode = code
	s.err = err
	s.state = next
	subs = s.subscribers
	s.subscribers = map[int]*subscriber{}
	return subs, true, true
}

func (s *Session) finish(exitCode int, err error) {
	event := sessEventFinishDone
	if err != nil {
		event = sessEventFinishFailed
	}
	subs, closeDone, ok := s.transition(event, exitCode, err)
	if !ok {
		return
	}
	if subs == nil && !closeDone {
		return
	}
	for _, sub := range subs {
		close(sub.ch)
	}
	if closeDone {
		close(s.done)
	}
}

func (s *Session) Subscribe() (buffered []string, live <-chan string, cancel func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	buffered = append([]string(nil), s.buffer...)
	if s.finished {
		ch := make(chan string)
		close(ch)
		return buffered, ch, func() {}
	}
	id := s.nextSub
	s.nextSub++
	sub := &subscriber{ch: make(chan string, 256)}
	s.subscribers[id] = sub
	cancel = func() {
		s.mu.Lock()
		if c, ok := s.subscribers[id]; ok {
			delete(s.subscribers, id)
			close(c.ch)
		}
		s.mu.Unlock()
	}
	return buffered, sub.ch, cancel
}

func (s *Session) status() SessionStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	return SessionStatus{ID: s.id, State: string(s.state), Lines: s.lines}
}

func (s *Session) isFinished() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.finished
}

const defaultMaxSessions = 256

type SessionManager struct {
	pool        *Pool
	maxBuffer   int
	maxSessions int

	mu       sync.Mutex
	sessions map[string]*Session
	order    []string
}

type SessionManagerOptions struct {
	Pool        *Pool
	MaxBuffer   int
	MaxSessions int
}

func NewSessionManager(opts SessionManagerOptions) (*SessionManager, error) {
	if opts.Pool == nil {
		return nil, errors.New("daemon: o gerenciador de sessões exige um Pool")
	}
	maxSessions := opts.MaxSessions
	if maxSessions <= 0 {
		maxSessions = defaultMaxSessions
	}
	return &SessionManager{
		pool:        opts.Pool,
		maxBuffer:   opts.MaxBuffer,
		maxSessions: maxSessions,
		sessions:    map[string]*Session{},
	}, nil
}

func (m *SessionManager) Start(ctx context.Context, spec WorkerSpec) (*Session, error) {
	m.mu.Lock()
	if _, exists := m.sessions[spec.Session]; exists {
		m.mu.Unlock()
		return nil, ErrSessionExists
	}
	sess := newSession(spec.Session, spec.Cwd, m.maxBuffer)
	m.sessions[spec.Session] = sess
	m.order = append(m.order, spec.Session)
	m.pruneLocked()
	m.mu.Unlock()

	go func() {
		code, err := m.pool.Run(ctx, spec, sess)
		sess.finish(code, err)
	}()
	return sess, nil
}

func (m *SessionManager) pruneLocked() {
	if len(m.sessions) <= m.maxSessions {
		return
	}
	kept := m.order[:0]
	for _, id := range m.order {
		s, ok := m.sessions[id]
		if !ok {
			continue
		}
		if len(m.sessions) > m.maxSessions && s.isFinished() {
			delete(m.sessions, id)
			continue
		}
		kept = append(kept, id)
	}
	m.order = kept
}

func (m *SessionManager) Get(id string) (*Session, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[id]
	return s, ok
}

func (m *SessionManager) Attach(id string) (buffered []string, live <-chan string, cancel func(), err error) {
	s, ok := m.Get(id)
	if !ok {
		return nil, nil, nil, ErrSessionNotFound
	}
	b, l, c := s.Subscribe()
	return b, l, c, nil
}

func (m *SessionManager) Statuses() []SessionStatus {
	m.mu.Lock()
	sessions := make([]*Session, 0, len(m.sessions))
	for _, s := range m.sessions {
		sessions = append(sessions, s)
	}
	m.mu.Unlock()
	out := make([]SessionStatus, 0, len(sessions))
	for _, s := range sessions {
		out = append(out, s.status())
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

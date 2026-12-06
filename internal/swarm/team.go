package swarm

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const defaultMaxTeamSize = 8

const defaultHandoffStopTimeout = 30 * time.Second

const maxMemberRestarts = 2

type Options struct {
	BaseDir     string
	Launcher    MemberLauncher
	Registry    *Registry
	Coordinator *Coordinator
	MaxTeamSize int
	Definitions []Definition
	Context     context.Context
}

type Policy struct {
	Model          string
	PermissionMode string
}

type Swarm struct {
	registry           *Registry
	coord              *Coordinator
	mailbox            *Mailbox
	launcher           MemberLauncher
	maxTeamSize        int
	handoffStopTimeout time.Duration

	baseCtx context.Context
	cancel  context.CancelFunc

	lifecycleMu   sync.RWMutex
	closed        bool
	lifecycleWork sync.WaitGroup
	watchers      sync.WaitGroup
	closeOnce     sync.Once

	mu        sync.Mutex
	teams     map[string]*Team
	taskCwd   map[string]string
	taskRuns  map[string]*taskRun
	scheduler *Scheduler
	idSeq     atomic.Uint64
}

type Team struct {
	Name string

	mu      sync.Mutex
	members map[string]*Member
	queue   []MemberSpec
	running int
	maxSize int
}

type Member struct {
	ID        string
	AgentType string
	TaskID    string
	handle    MemberHandle
	restarts  int
}

type taskRun struct {
	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}
	once   sync.Once
}

func newTaskRun(parent context.Context) *taskRun {
	ctx, cancel := context.WithCancel(parent)
	return &taskRun{ctx: ctx, cancel: cancel, done: make(chan struct{})}
}

func (r *taskRun) stop() { r.cancel() }

func (r *taskRun) stopped() bool {
	select {
	case <-r.ctx.Done():
		return true
	default:
		return false
	}
}

func (r *taskRun) finish() {
	r.once.Do(func() {
		r.cancel()
		close(r.done)
	})
}

func (r *taskRun) finished() bool {
	select {
	case <-r.done:
		return true
	default:
		return false
	}
}

func New(opts Options) (*Swarm, error) {
	if opts.Launcher == nil {
		return nil, errors.New("swarm: a MemberLauncher is required")
	}
	mb, err := NewMailbox(opts.BaseDir)
	if err != nil {
		return nil, err
	}
	registry := opts.Registry
	if registry == nil {
		registry = NewRegistry()
	}
	for _, def := range opts.Definitions {
		if err := registry.Register(def); err != nil {
			return nil, err
		}
	}
	coord := opts.Coordinator
	if coord == nil {
		coord = NewCoordinator()
	}
	maxTeam := opts.MaxTeamSize
	if maxTeam <= 0 {
		maxTeam = defaultMaxTeamSize
	}
	parent := opts.Context
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)
	return &Swarm{
		registry:           registry,
		coord:              coord,
		mailbox:            mb,
		launcher:           opts.Launcher,
		maxTeamSize:        maxTeam,
		handoffStopTimeout: defaultHandoffStopTimeout,
		baseCtx:            ctx,
		cancel:             cancel,
		teams:              map[string]*Team{},
		taskCwd:            map[string]string{},
		taskRuns:           map[string]*taskRun{},
	}, nil
}

func (s *Swarm) Close() {
	s.closeOnce.Do(func() {
		s.lifecycleMu.Lock()
		s.closed = true
		s.mu.Lock()
		sched := s.scheduler
		s.mu.Unlock()
		s.lifecycleMu.Unlock()

		if s.cancel != nil {
			s.cancel()
		}
		if sched != nil {
			sched.Close()
		}
		s.lifecycleWork.Wait()
		s.mu.Lock()
		teams := make([]*Team, 0, len(s.teams))
		for _, team := range s.teams {
			teams = append(teams, team)
		}
		s.mu.Unlock()
		for _, team := range teams {
			for _, spec := range team.clearQueue() {
				_ = s.coord.Fail(spec.TaskID, ErrSwarmClosed.Error())
				s.finishTaskRun(spec.TaskID)
			}
		}
		s.watchers.Wait()
	})
}

func (s *Swarm) Scheduler() *Scheduler {
	s.lifecycleMu.RLock()
	closed := s.closed
	s.mu.Lock()
	if s.scheduler == nil {
		s.scheduler = newScheduler(s)
	}
	sched := s.scheduler
	s.mu.Unlock()
	s.lifecycleMu.RUnlock()
	if closed {
		sched.Close()
	}
	return sched
}

var ErrSwarmClosed = errors.New("swarm: closed")

var ErrHandoffStopTimeout = errors.New("swarm: handoff source did not stop before timeout")

func (s *Swarm) rememberCwd(taskID, cwd string) {
	s.mu.Lock()
	s.taskCwd[taskID] = cwd
	s.mu.Unlock()
}

func (s *Swarm) cwdFor(taskID string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.taskCwd[taskID]
}

func (s *Swarm) startTaskRun(taskID string) *taskRun {
	run := newTaskRun(s.baseCtx)
	s.mu.Lock()
	s.taskRuns[taskID] = run
	s.mu.Unlock()
	return run
}

func (s *Swarm) ensureTaskRun(taskID string) *taskRun {
	s.mu.Lock()
	defer s.mu.Unlock()
	if run := s.taskRuns[taskID]; run != nil {
		return run
	}
	run := newTaskRun(s.baseCtx)
	s.taskRuns[taskID] = run
	return run
}

func (s *Swarm) taskRun(taskID string) *taskRun {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.taskRuns[taskID]
}

func (s *Swarm) finishTaskRun(taskID string) {
	if run := s.taskRun(taskID); run != nil {
		run.finish()
	}
}

func (s *Swarm) Registry() *Registry { return s.registry }

func (s *Swarm) Coordinator() *Coordinator { return s.coord }

func (s *Swarm) Mailbox() *Mailbox { return s.mailbox }

func (s *Swarm) team(name string) *Team {
	key := sanitizeName(name)
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.teams[key]
	if !ok {
		t = &Team{Name: key, members: map[string]*Member{}, maxSize: s.maxTeamSize}
		s.teams[key] = t
	}
	return t
}

func (s *Swarm) nextID(agentType string) string {
	n := s.idSeq.Add(1)
	return sanitizeName(agentType) + "-" + strconv.FormatUint(n, 10)
}

func resolveModel(pol Policy, def Definition) string {
	if def.Model == "" || def.Model == modelInherit {
		return pol.Model
	}
	return def.Model
}

func resolvePermissionMode(pol Policy, def Definition) string {
	if def.PermissionMode == "" {
		return pol.PermissionMode
	}
	if permissionRank(def.PermissionMode) > permissionRank(pol.PermissionMode) {
		return pol.PermissionMode
	}
	return def.PermissionMode
}

const (
	permissionModeAsk       = "ask"
	permissionModeSpecDraft = "spec-draft"
	permissionModeAuto      = "auto"
	permissionModeUnsafe    = "unsafe"
)

func permissionRank(mode string) int {
	switch strings.TrimSpace(mode) {
	case permissionModeSpecDraft:
		return 1
	case permissionModeAsk:
		return 2
	case permissionModeAuto:
		return 3
	case permissionModeUnsafe:
		return 4
	default:
		return 0
	}
}

func (t *Team) admit(spec MemberSpec) (launchNow bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.running < t.maxSize {
		t.running++
		return true
	}
	t.queue = append(t.queue, spec)
	return false
}

func (t *Team) onExit() (MemberSpec, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.running > 0 {
		t.running--
	}
	if len(t.queue) > 0 && t.running < t.maxSize {
		next := t.queue[0]
		t.queue = t.queue[1:]
		t.running++
		return next, true
	}
	return MemberSpec{}, false
}

func (t *Team) releaseSlot() {
	t.mu.Lock()
	if t.running > 0 {
		t.running--
	}
	t.mu.Unlock()
}

func (t *Team) clearQueue() []MemberSpec {
	t.mu.Lock()
	defer t.mu.Unlock()
	queued := t.queue
	t.queue = nil
	return queued
}

func (t *Team) removeQueuedTask(taskID string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	for i := range t.queue {
		if t.queue[i].TaskID != taskID {
			continue
		}
		copy(t.queue[i:], t.queue[i+1:])
		t.queue[len(t.queue)-1] = MemberSpec{}
		t.queue = t.queue[:len(t.queue)-1]
		return true
	}
	return false
}

func (t *Team) addMember(m *Member) {
	t.mu.Lock()
	t.members[m.ID] = m
	t.mu.Unlock()
}

func (t *Team) removeMember(id string) {
	t.mu.Lock()
	delete(t.members, id)
	t.mu.Unlock()
}

func (t *Team) liveAgents() map[string]struct{} {
	t.mu.Lock()
	defer t.mu.Unlock()
	live := make(map[string]struct{}, len(t.members)+len(t.queue))
	for _, m := range t.members {
		live[m.ID] = struct{}{}
	}
	for _, spec := range t.queue {
		live[spec.ID] = struct{}{}
	}
	return live
}

func (t *Team) QueueDepth() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.queue)
}

func (t *Team) Running() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.running
}

var ErrMemberTemporary = errors.New("swarm: temporary member failure")

func isRetryable(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrMemberTemporary) {
		return true
	}
	var t interface{ Temporary() bool }
	if errors.As(err, &t) {
		return t.Temporary()
	}
	return false
}

func (s *Swarm) buildSpec(pol Policy, memberID, taskID, team string, def Definition, task, cwd string) MemberSpec {
	prompt := ""
	if def.SystemPrompt != nil {
		prompt = def.SystemPrompt(PromptContext{Team: team, Task: task})
	}
	return MemberSpec{
		ID:             memberID,
		TaskID:         taskID,
		AgentType:      def.AgentType,
		Team:           team,
		Task:           task,
		Cwd:            cwd,
		Model:          resolveModel(pol, def),
		PermissionMode: resolvePermissionMode(pol, def),
		SystemPrompt:   prompt,
	}
}

func memberError(err error) string {
	if err == nil {
		return ""
	}
	return fmt.Sprintf("%v", err)
}

func nowRFC3339() string { return time.Now().UTC().Format(time.RFC3339) }

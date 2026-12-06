package swarm

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"
)

type TaskStatus string

const (
	StatusPending   TaskStatus = "pending"
	StatusRunning   TaskStatus = "running"
	StatusDone      TaskStatus = "done"
	StatusFailed    TaskStatus = "failed"
	StatusHandedOff TaskStatus = "handed-off"
)

func (s TaskStatus) terminal() bool {
	return s == StatusDone || s == StatusFailed || s == StatusHandedOff
}

func (s TaskStatus) valid() bool {
	switch s {
	case StatusPending, StatusRunning, StatusDone, StatusFailed, StatusHandedOff:
		return true
	default:
		return false
	}
}

type Task struct {
	ID          string
	AgentID     string
	Team        string
	Description string
	Status      TaskStatus
	Result      string
	Err         string
	SessionID   string
	CreatedAt   time.Time
	UpdatedAt   time.Time
	handoff     bool
}

var agentColors = []string{"cyan", "magenta", "green", "yellow", "blue", "red"}

type Coordinator struct {
	mu                  sync.RWMutex
	tasks               map[string]*Task
	handoffReservations map[string]string
	colors              map[string]string
	colorIndex          int
	now                 func() time.Time
	changed             chan struct{}
}

func NewCoordinator() *Coordinator {
	return &Coordinator{
		tasks:               map[string]*Task{},
		handoffReservations: map[string]string{},
		colors:              map[string]string{},
		now:                 time.Now,
		changed:             make(chan struct{}),
	}
}

func (c *Coordinator) notifyChangeLocked() {
	if c.changed != nil {
		close(c.changed)
	}
	c.changed = make(chan struct{})
}

func (c *Coordinator) transitionLocked(t *Task, ev taskEvent) (taskPhase, bool) {
	cur, ok := phaseOf(t.Status, t.handoff)
	if !ok {
		return phasePending, false
	}
	next, ok := taskNext(cur, ev)
	if !ok {
		return cur, false
	}
	t.Status, t.handoff = next.status(), next.claimed()
	return next, true
}

var ErrTaskExists = errors.New("swarm: task already registered")

var ErrUnknownTask = errors.New("swarm: unknown task")

func (c *Coordinator) Register(id, agentID, team, description string) (Task, error) {
	if id == "" {
		return Task{}, errors.New("swarm: task id is required")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.tasks[id]; ok {
		return Task{}, fmt.Errorf("%w: %s", ErrTaskExists, id)
	}
	if _, reserved := c.handoffReservations[id]; reserved {
		return Task{}, fmt.Errorf("%w: %s is reserved for handoff", ErrTaskExists, id)
	}
	now := c.now()
	t := &Task{
		ID:          id,
		AgentID:     agentID,
		Team:        team,
		Description: description,
		Status:      StatusPending,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	c.tasks[id] = t
	c.assignColorLocked(agentID)
	c.notifyChangeLocked()
	return *t, nil
}

func (c *Coordinator) SetStatus(id string, status TaskStatus) error {
	if !status.valid() {
		return fmt.Errorf("swarm: invalid task status %q", status)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	t, ok := c.tasks[id]
	if !ok {
		return fmt.Errorf("%w: %s", ErrUnknownTask, id)
	}
	ev, ok := setStatusEvent(status)
	if !ok {
		return fmt.Errorf("swarm: invalid task status %q", status)
	}
	if _, ok := c.transitionLocked(t, ev); !ok {
		if t.Status.terminal() && t.Status != status {
			return fmt.Errorf("swarm: task %s is %s (terminal); cannot move to %s", id, t.Status, status)
		}
		if t.handoff {
			return fmt.Errorf("swarm: task %s is being handed off; cannot move to %s", id, status)
		}
		return fmt.Errorf("swarm: task %s cannot move directly from %s to %s; use CommitHandoff", id, t.Status, status)
	}
	t.UpdatedAt = c.now()
	c.notifyChangeLocked()
	return nil
}

func (c *Coordinator) BeginHandoff(id string) (Task, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	t, ok := c.tasks[id]
	if !ok {
		return Task{}, fmt.Errorf("%w: %s", ErrUnknownTask, id)
	}
	if _, ok := c.transitionLocked(t, evBegin); !ok {
		if t.Status.terminal() {
			return Task{}, fmt.Errorf("swarm: task %s already %s; cannot hand off", id, t.Status)
		}
		return Task{}, fmt.Errorf("swarm: task %s is already being handed off", id)
	}
	return *t, nil
}

func (c *Coordinator) AbortHandoff(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if t, ok := c.tasks[id]; ok {
		c.transitionLocked(t, evAbort)
	}
	for successorID, sourceID := range c.handoffReservations {
		if sourceID == id {
			delete(c.handoffReservations, successorID)
		}
	}
}

func (c *Coordinator) ReserveHandoffSuccessor(sourceID, successorID string) error {
	if successorID == "" {
		return errors.New("swarm: successor task id is required")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	source, ok := c.tasks[sourceID]
	if !ok {
		return fmt.Errorf("%w: %s", ErrUnknownTask, sourceID)
	}
	if cur, ok := phaseOf(source.Status, source.handoff); !ok {
		return fmt.Errorf("swarm: task %s has no active handoff claim", sourceID)
	} else if _, ok := taskNext(cur, evReserve); !ok {
		return fmt.Errorf("swarm: task %s has no active handoff claim", sourceID)
	}
	if _, exists := c.tasks[successorID]; exists {
		return fmt.Errorf("%w: %s", ErrTaskExists, successorID)
	}
	if _, reserved := c.handoffReservations[successorID]; reserved {
		return fmt.Errorf("%w: %s is reserved for handoff", ErrTaskExists, successorID)
	}
	if c.handoffReservations == nil {
		c.handoffReservations = map[string]string{}
	}
	c.handoffReservations[successorID] = sourceID
	return nil
}

func (c *Coordinator) CommitHandoff(sourceID, successorID, successorAgentID, team, description string) (Task, error) {
	if successorID == "" {
		return Task{}, errors.New("swarm: successor task id is required")
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	source, ok := c.tasks[sourceID]
	if !ok {
		return Task{}, fmt.Errorf("%w: %s", ErrUnknownTask, sourceID)
	}
	if cur, ok := phaseOf(source.Status, source.handoff); !ok {
		if !source.handoff {
			return Task{}, fmt.Errorf("swarm: task %s has no handoff in progress", sourceID)
		}
		return Task{}, fmt.Errorf("swarm: task %s already %s", sourceID, source.Status)
	} else if _, ok := taskNext(cur, evCommit); !ok {
		if !source.handoff {
			return Task{}, fmt.Errorf("swarm: task %s has no handoff in progress", sourceID)
		}
		return Task{}, fmt.Errorf("swarm: task %s already %s", sourceID, source.Status)
	}
	if reservedFor, ok := c.handoffReservations[successorID]; !ok || reservedFor != sourceID {
		return Task{}, fmt.Errorf("swarm: successor task %s is not reserved for handoff from %s", successorID, sourceID)
	}
	if _, exists := c.tasks[successorID]; exists {
		return Task{}, fmt.Errorf("%w: %s", ErrTaskExists, successorID)
	}

	now := c.now()
	successor := &Task{
		ID:          successorID,
		AgentID:     successorAgentID,
		Team:        team,
		Description: description,
		Status:      StatusPending,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	c.tasks[successorID] = successor
	delete(c.handoffReservations, successorID)
	c.assignColorLocked(successorAgentID)
	if _, ok := c.transitionLocked(source, evCommit); !ok {
		return Task{}, fmt.Errorf("swarm: task %s has no handoff in progress", sourceID)
	}
	source.UpdatedAt = now
	c.notifyChangeLocked()
	return *successor, nil
}

func (c *Coordinator) Complete(id, result string) error {
	return c.finish(id, StatusDone, result, "", "")
}

func (c *Coordinator) CompleteWithSession(id, result, sessionID string) error {
	return c.finish(id, StatusDone, result, "", sessionID)
}

func (c *Coordinator) Fail(id, errMsg string) error {
	return c.finish(id, StatusFailed, "", errMsg, "")
}

func (c *Coordinator) FailWithSession(id, errMsg, sessionID string) error {
	return c.finish(id, StatusFailed, "", errMsg, sessionID)
}

func (c *Coordinator) finish(id string, status TaskStatus, result, errMsg, sessionID string) error {
	ev := evFinishDone
	if status == StatusFailed {
		ev = evFinishFailed
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	t, ok := c.tasks[id]
	if !ok {
		return fmt.Errorf("%w: %s", ErrUnknownTask, id)
	}
	if _, ok := c.transitionLocked(t, ev); !ok {
		if t.Status.terminal() {
			return fmt.Errorf("swarm: task %s already %s", id, t.Status)
		}
		return fmt.Errorf("swarm: task %s is being handed off", id)
	}
	t.Result = result
	t.Err = errMsg
	if sessionID != "" {
		t.SessionID = sessionID
	}
	t.UpdatedAt = c.now()
	c.notifyChangeLocked()
	return nil
}

func (c *Coordinator) Reassign(id, newAgentID string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	t, ok := c.tasks[id]
	if !ok {
		return fmt.Errorf("%w: %s", ErrUnknownTask, id)
	}
	if _, ok := c.transitionLocked(t, evReassign); !ok {
		if t.Status.terminal() {
			return fmt.Errorf("swarm: task %s already %s; cannot reassign", id, t.Status)
		}
		return fmt.Errorf("swarm: task %s is being handed off; cannot reassign", id)
	}
	t.AgentID = newAgentID
	t.UpdatedAt = c.now()
	c.assignColorLocked(newAgentID)
	c.notifyChangeLocked()
	return nil
}

func (c *Coordinator) Get(id string) (Task, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	t, ok := c.tasks[id]
	if !ok {
		return Task{}, false
	}
	return *t, true
}

func (c *Coordinator) List() []Task {
	c.mu.RLock()
	out := make([]Task, 0, len(c.tasks))
	for _, t := range c.tasks {
		out = append(out, *t)
	}
	c.mu.RUnlock()
	sortTasksByCreation(out)
	return out
}

func sortTasksByCreation(tasks []Task) {
	sort.Slice(tasks, func(i, j int) bool {
		if tasks[i].CreatedAt.Equal(tasks[j].CreatedAt) {
			return tasks[i].ID < tasks[j].ID
		}
		return tasks[i].CreatedAt.Before(tasks[j].CreatedAt)
	})
}

func (c *Coordinator) WaitSettled(ctx context.Context, team string) []Task {
	for {
		c.mu.RLock()
		settled := true
		snapshot := make([]Task, 0, len(c.tasks))
		for _, t := range c.tasks {
			if team != "" && t.Team != team {
				continue
			}
			snapshot = append(snapshot, *t)
			if !t.Status.terminal() {
				settled = false
			}
		}
		ch := c.changed
		c.mu.RUnlock()
		if settled || ch == nil {
			sortTasksByCreation(snapshot)
			return snapshot
		}
		select {
		case <-ctx.Done():
			sortTasksByCreation(snapshot)
			return snapshot
		case <-ch:
		}
	}
}

func (c *Coordinator) Color(agentID string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.assignColorLocked(agentID)
}

func (c *Coordinator) assignColorLocked(agentID string) string {
	if agentID == "" {
		return ""
	}
	if color, ok := c.colors[agentID]; ok {
		return color
	}
	color := agentColors[c.colorIndex%len(agentColors)]
	c.colors[agentID] = color
	c.colorIndex++
	return color
}

type Summary struct {
	Total     int
	Pending   int
	Running   int
	Done      int
	Failed    int
	HandedOff int
}

func (c *Coordinator) Summarize() Summary {
	c.mu.RLock()
	defer c.mu.RUnlock()
	s := Summary{Total: len(c.tasks)}
	for _, t := range c.tasks {
		switch t.Status {
		case StatusPending:
			s.Pending++
		case StatusRunning:
			s.Running++
		case StatusDone:
			s.Done++
		case StatusFailed:
			s.Failed++
		case StatusHandedOff:
			s.HandedOff++
		}
	}
	return s
}

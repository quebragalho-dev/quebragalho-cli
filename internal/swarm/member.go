package swarm

import (
	"context"
	"errors"
	"fmt"
)

type MemberSpec struct {
	ID             string
	TaskID         string
	AgentType      string
	Team           string
	Task           string
	Cwd            string
	Model          string
	PermissionMode string
	SystemPrompt   string
}

type MemberResult struct {
	Result    string
	SessionID string
}

type MemberHandle interface {
	ID() string
	Wait() (MemberResult, error)
}

type MemberLauncher interface {
	Launch(ctx context.Context, spec MemberSpec) (MemberHandle, error)
}

type RunFunc func(ctx context.Context, spec MemberSpec) (MemberResult, error)

type FuncLauncher struct {
	Run RunFunc
}

func (l FuncLauncher) Launch(ctx context.Context, spec MemberSpec) (MemberHandle, error) {
	if l.Run == nil {
		return nil, errors.New("swarm: FuncLauncher requires a Run func")
	}
	h := &funcHandle{id: spec.ID, done: make(chan struct{})}
	go func() {
		defer close(h.done)
		defer func() {
			if r := recover(); r != nil {
				h.res = MemberResult{}
				h.err = fmt.Errorf("swarm: member %s panicked: %v", spec.ID, r)
			}
		}()
		h.res, h.err = l.Run(ctx, spec)
	}()
	return h, nil
}

type funcHandle struct {
	id   string
	done chan struct{}
	res  MemberResult
	err  error
}

func (h *funcHandle) ID() string { return h.id }

func (h *funcHandle) Wait() (MemberResult, error) {
	<-h.done
	return h.res, h.err
}

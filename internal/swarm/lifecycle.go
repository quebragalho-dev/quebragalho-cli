package swarm

import (
	"context"
	"fmt"
	"time"
)

func (s *Swarm) Spawn(pol Policy, teamName, agentType, task, cwd string) (string, error) {
	release, err := s.beginLifecycleAdmission()
	if err != nil {
		return "", err
	}
	defer release()

	def, err := s.registry.Lookup(agentType)
	if err != nil {
		return "", err
	}
	team := sanitizeName(teamName)
	id := s.nextID(agentType)
	if _, err := s.coord.Register(id, id, team, task); err != nil {
		return "", err
	}
	s.rememberCwd(id, cwd)
	s.startTaskRun(id)
	spec := s.buildSpec(pol, id, id, team, def, task, cwd)
	s.dispatchAdmitted(spec)
	return id, nil
}

func (s *Swarm) beginLifecycleAdmission() (func(), error) {
	s.lifecycleMu.RLock()
	defer s.lifecycleMu.RUnlock()
	if s.closed {
		return nil, ErrSwarmClosed
	}
	s.lifecycleWork.Add(1)
	return s.lifecycleWork.Done, nil
}

func (s *Swarm) dispatchAdmitted(spec MemberSpec) {
	t := s.team(spec.Team)
	if t.admit(spec) {
		s.launchAdmitted(t, spec)
	}
}

func (s *Swarm) launchAdmitted(t *Team, spec MemberSpec) {
	run := s.ensureTaskRun(spec.TaskID)
	handle, err := s.launchMemberAdmitted(spec, run)
	if err != nil {
		_ = s.coord.Fail(spec.TaskID, "launch: "+err.Error())
		run.finish()
		if err == ErrSwarmClosed {
			t.releaseSlot()
			return
		}
		s.afterExitAdmitted(t)
		return
	}

	committed := s.commitLaunch(handle, run, func() {
		m := &Member{ID: spec.ID, AgentType: spec.AgentType, TaskID: spec.TaskID, handle: handle}
		t.addMember(m)
		_ = s.coord.SetStatus(spec.TaskID, StatusRunning)
		s.watchers.Add(1)
		go func() {
			defer s.watchers.Done()
			s.watch(t, m, spec, run)
		}()
	})
	if !committed {
		_ = s.coord.Fail(spec.TaskID, "launch: "+ErrSwarmClosed.Error())
		run.finish()
		s.lifecycleMu.RLock()
		closed := s.closed
		s.lifecycleMu.RUnlock()
		if closed {
			t.releaseSlot()
		} else {
			s.afterExitAdmitted(t)
		}
	}
}

func (s *Swarm) commitLaunch(handle MemberHandle, run *taskRun, adopt func()) bool {
	s.lifecycleMu.RLock()
	if s.closed || run.stopped() {
		s.lifecycleMu.RUnlock()
		_, _ = handle.Wait()
		return false
	}
	defer s.lifecycleMu.RUnlock()
	adopt()
	return true
}

func (s *Swarm) launchMemberAdmitted(spec MemberSpec, run *taskRun) (MemberHandle, error) {
	s.lifecycleMu.RLock()
	closed := s.closed
	s.lifecycleMu.RUnlock()
	if closed {
		return nil, ErrSwarmClosed
	}
	if run.stopped() {
		return nil, context.Canceled
	}
	return s.launcher.Launch(run.ctx, spec)
}

func (s *Swarm) watch(t *Team, m *Member, spec MemberSpec, run *taskRun) {
	for {
		res, err := m.handle.Wait()
		if err != nil {
			if isRetryable(err) && m.restarts < maxMemberRestarts && s.relaunchAdmitted(m, spec, run) {
				continue
			}
			_ = s.coord.FailWithSession(m.TaskID, memberError(err), res.SessionID)
		} else {
			_ = s.coord.CompleteWithSession(m.TaskID, res.Result, res.SessionID)
		}
		break
	}
	t.removeMember(m.ID)
	run.finish()
	s.afterExit(t)
}

func (s *Swarm) relaunchAdmitted(m *Member, spec MemberSpec, run *taskRun) bool {
	release, err := s.beginLifecycleAdmission()
	if err != nil {
		return false
	}
	defer release()
	handle, err := s.launchMemberAdmitted(spec, run)
	if err != nil {
		return false
	}
	return s.commitLaunch(handle, run, func() {
		m.restarts++
		m.handle = handle
	})
}

func (s *Swarm) afterExit(t *Team) {
	release, err := s.beginLifecycleAdmission()
	if err != nil {
		t.releaseSlot()
		return
	}
	defer release()
	s.afterExitAdmitted(t)
}

func (s *Swarm) afterExitAdmitted(t *Team) {
	next, ok := t.onExit()
	if !ok {
		return
	}
	s.lifecycleMu.RLock()
	closed := s.closed
	s.lifecycleMu.RUnlock()
	if closed {
		t.releaseSlot()
		_ = s.coord.Fail(next.TaskID, ErrSwarmClosed.Error())
		s.finishTaskRun(next.TaskID)
		return
	}
	s.launchAdmitted(t, next)
}

func (s *Swarm) Handoff(pol Policy, teamName, taskID, toAgentType, note string) (string, error) {
	release, err := s.beginLifecycleAdmission()
	if err != nil {
		return "", err
	}
	defer release()

	task, ok := s.coord.Get(taskID)
	if !ok {
		return "", fmt.Errorf("%w: %s", ErrUnknownTask, taskID)
	}
	if task.Status.terminal() {
		return "", fmt.Errorf("swarm: task %s already %s; cannot hand off", taskID, task.Status)
	}
	def, err := s.registry.Lookup(toAgentType)
	if err != nil {
		return "", err
	}
	team := sanitizeName(teamName)
	if task.Team != team {
		return "", fmt.Errorf("swarm: task %s belongs to team %s, not %s", taskID, task.Team, team)
	}
	task, err = s.coord.BeginHandoff(taskID)
	if err != nil {
		return "", err
	}
	run := s.taskRun(taskID)
	if run == nil {
		s.coord.AbortHandoff(taskID)
		return "", fmt.Errorf("swarm: task %s has no local execution boundary; refusing handoff", taskID)
	}
	newID := s.nextID(toAgentType)
	if err := s.coord.ReserveHandoffSuccessor(taskID, newID); err != nil {
		s.coord.AbortHandoff(taskID)
		return "", fmt.Errorf("swarm: reserve handoff successor: %w", err)
	}
	handoffTask := task.Description
	if note != "" {
		handoffTask += "\n\nHandoff note: " + note
	}
	if note != "" {
		if mbErr := s.mailbox.Send(team, newID, Message{
			From: task.AgentID, Subject: "handoff", Body: note, Type: "handoff", Time: nowRFC3339(),
		}); mbErr != nil {
			s.coord.AbortHandoff(taskID)
			return "", fmt.Errorf("swarm: deliver handoff note: %w", mbErr)
		}
	}
	cwd := s.cwdFor(taskID)
	run.stop()
	if s.team(team).removeQueuedTask(taskID) {
		run.finish()
	}
	if err := s.waitForHandoffSource(taskID, run); err != nil {
		s.coord.AbortHandoff(taskID)
		if run.finished() {
			_ = s.coord.Fail(taskID, "handoff aborted after source stopped: "+err.Error())
		}
		return "", err
	}
	if _, err := s.coord.CommitHandoff(taskID, newID, newID, team, handoffTask); err != nil {
		s.coord.AbortHandoff(taskID)
		failErr := s.coord.Fail(taskID, "handoff successor registration failed after source stopped: "+err.Error())
		if failErr != nil {
			return "", fmt.Errorf("swarm: register handoff successor: %w (source recovery failed: %v)", err, failErr)
		}
		return "", fmt.Errorf("swarm: register handoff successor: %w", err)
	}
	s.rememberCwd(newID, cwd)
	s.startTaskRun(newID)
	spec := s.buildSpec(pol, newID, newID, team, def, handoffTask, cwd)
	s.dispatchAdmitted(spec)
	return newID, nil
}

func (s *Swarm) waitForHandoffSource(taskID string, run *taskRun) error {
	timeout := s.handoffStopTimeout
	if timeout <= 0 {
		timeout = defaultHandoffStopTimeout
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-run.done:
		return nil
	case <-s.baseCtx.Done():
		if run.finished() {
			return nil
		}
		return fmt.Errorf("swarm: stop handoff source %s: %w", taskID, s.baseCtx.Err())
	case <-timer.C:
		if run.finished() {
			return nil
		}
		return fmt.Errorf("%w: task %s after %s", ErrHandoffStopTimeout, taskID, timeout)
	}
}

func (s *Swarm) AdoptOrphans(pol Policy, teamName, toAgentType string) ([]string, error) {
	release, err := s.beginLifecycleAdmission()
	if err != nil {
		return nil, err
	}
	defer release()

	def, err := s.registry.Lookup(toAgentType)
	if err != nil {
		return nil, err
	}
	team := sanitizeName(teamName)
	t := s.team(team)
	live := t.liveAgents()
	var adopted []string
	for _, task := range s.coord.List() {
		if task.Team != team || task.Status.terminal() {
			continue
		}
		if _, ok := live[task.AgentID]; ok {
			continue
		}
		newAgent := s.nextID(toAgentType)
		if err := s.coord.Reassign(task.ID, newAgent); err != nil {
			continue
		}
		cwd := s.cwdFor(task.ID)
		s.rememberCwd(task.ID, cwd)
		s.startTaskRun(task.ID)
		spec := s.buildSpec(pol, newAgent, task.ID, team, def, task.Description, cwd)
		s.dispatchAdmitted(spec)
		adopted = append(adopted, task.ID)
	}
	return adopted, nil
}

func (s *Swarm) Collect(teamName string) []Task {
	team := sanitizeName(teamName)
	var out []Task
	for _, task := range s.coord.List() {
		if task.Team == team {
			out = append(out, task)
		}
	}
	return out
}

func (s *Swarm) CollectWait(ctx context.Context, teamName string) []Task {
	return s.coord.WaitSettled(ctx, sanitizeName(teamName))
}

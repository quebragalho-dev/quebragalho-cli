package swarm

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const minScheduleInterval = time.Second

type Schedule struct {
	Every      time.Duration
	FirstDelay time.Duration
	MaxRuns    int
	Daily      bool
	Hour       int
	Minute     int
}

func (sch Schedule) validate() error {
	if sch.Every < minScheduleInterval {
		return fmt.Errorf("swarm: schedule interval must be >= %s", minScheduleInterval)
	}
	if sch.MaxRuns < 0 {
		return errors.New("swarm: schedule max_runs must be >= 0")
	}
	return nil
}

type tickerFunc func(d time.Duration) (<-chan time.Time, func())

func realTicker(d time.Duration) (<-chan time.Time, func()) {
	t := time.NewTimer(d)
	return t.C, func() { t.Stop() }
}

type JobStatus struct {
	ID        string
	Team      string
	AgentType string
	Task      string
	Every     time.Duration
	MaxRuns   int
	Runs      int
	Skipped   int
}

type scheduledJob struct {
	id        string
	schedule  Schedule
	policy    Policy
	team      string
	agentType string
	task      string
	cwd       string

	ctx    context.Context
	cancel context.CancelFunc

	mu       sync.Mutex
	runs     int
	skipped  int
	lastTask string
}

func (j *scheduledJob) snapshot() JobStatus {
	j.mu.Lock()
	defer j.mu.Unlock()
	return JobStatus{
		ID:        j.id,
		Team:      j.team,
		AgentType: j.agentType,
		Task:      j.task,
		Every:     j.schedule.Every,
		MaxRuns:   j.schedule.MaxRuns,
		Runs:      j.runs,
		Skipped:   j.skipped,
	}
}

type Scheduler struct {
	sw        *Swarm
	newTicker tickerFunc
	now       func() time.Time

	ctx    context.Context
	cancel context.CancelFunc

	mu        sync.Mutex
	jobs      map[string]*scheduledJob
	closed    bool
	seq       atomic.Uint64
	wg        sync.WaitGroup
	closeOnce sync.Once
}

func newScheduler(sw *Swarm) *Scheduler {
	ctx, cancel := context.WithCancel(sw.baseCtx)
	return &Scheduler{
		sw:        sw,
		newTicker: realTicker,
		now:       time.Now,
		ctx:       ctx,
		cancel:    cancel,
		jobs:      map[string]*scheduledJob{},
	}
}

func (s *Scheduler) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

func (s *Scheduler) Add(pol Policy, teamName, agentType, task, cwd string, sch Schedule) (string, error) {
	if err := sch.validate(); err != nil {
		return "", err
	}
	if _, err := s.sw.registry.Lookup(agentType); err != nil {
		return "", err
	}
	task = strings.TrimSpace(task)
	if task == "" {
		return "", errors.New("swarm: schedule requires a task")
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return "", errors.New("swarm: scheduler is closed")
	}
	select {
	case <-s.ctx.Done():
		return "", errors.New("swarm: scheduler is closed")
	default:
	}
	id := fmt.Sprintf("sched-%d", s.seq.Add(1))
	ctx, cancel := context.WithCancel(s.ctx)
	job := &scheduledJob{
		id:        id,
		schedule:  sch,
		policy:    pol,
		team:      sanitizeName(teamName),
		agentType: agentType,
		task:      task,
		cwd:       cwd,
		ctx:       ctx,
		cancel:    cancel,
	}
	s.jobs[id] = job
	s.wg.Add(1)
	go s.run(job)
	return id, nil
}

func (s *Scheduler) Cancel(id string) bool {
	s.mu.Lock()
	job, ok := s.jobs[id]
	if ok {
		delete(s.jobs, id)
	}
	s.mu.Unlock()
	if ok {
		job.cancel()
	}
	return ok
}

func (s *Scheduler) List() []JobStatus {
	s.mu.Lock()
	jobs := make([]*scheduledJob, 0, len(s.jobs))
	for _, j := range s.jobs {
		jobs = append(jobs, j)
	}
	s.mu.Unlock()
	out := make([]JobStatus, 0, len(jobs))
	for _, j := range jobs {
		out = append(out, j.snapshot())
	}
	return out
}

func (s *Scheduler) Close() {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.closed = true
		s.cancel()
		s.mu.Unlock()
		s.wg.Wait()
	})
}

func (s *Scheduler) run(job *scheduledJob) {
	defer s.wg.Done()
	defer s.forget(job.id)
	defer job.cancel()

	delay := job.schedule.FirstDelay
	if delay <= 0 {
		delay = job.schedule.Every
	}
	for {
		ch, stop := s.newTicker(delay)
		select {
		case <-job.ctx.Done():
			stop()
			return
		case <-ch:
			stop()
		}
		select {
		case <-job.ctx.Done():
			return
		default:
		}
		if job.schedule.Daily {
			delay = nextDailyDelay(s.clock(), job.schedule.Hour, job.schedule.Minute)
		} else {
			delay = job.schedule.Every
		}
		if !s.fireIfIdle(job) {
			continue
		}
		runs := job.incRuns()
		if max := job.schedule.MaxRuns; max > 0 && runs >= max {
			return
		}
	}
}

func (s *Scheduler) fireIfIdle(job *scheduledJob) bool {
	job.mu.Lock()
	last := job.lastTask
	job.mu.Unlock()

	if last != "" {
		if t, ok := s.sw.coord.Get(last); ok && !t.Status.terminal() {
			job.incSkipped()
			return false
		}
	}

	id, err := s.sw.Spawn(job.policy, job.team, job.agentType, job.task, job.cwd)
	if err != nil {
		job.incSkipped()
		return false
	}
	job.mu.Lock()
	job.lastTask = id
	job.mu.Unlock()
	return true
}

func (j *scheduledJob) incRuns() int {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.runs++
	return j.runs
}

func (j *scheduledJob) incSkipped() {
	j.mu.Lock()
	j.skipped++
	j.mu.Unlock()
}

func (s *Scheduler) forget(id string) {
	s.mu.Lock()
	delete(s.jobs, id)
	s.mu.Unlock()
}

func nextDailyDelay(now time.Time, hour, minute int) time.Duration {
	next := time.Date(now.Year(), now.Month(), now.Day(), hour, minute, 0, 0, now.Location())
	if !next.After(now) {
		next = time.Date(now.Year(), now.Month(), now.Day()+1, hour, minute, 0, 0, now.Location())
	}
	return next.Sub(now)
}

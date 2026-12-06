package tui

import (
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/tools"
)

type planStep struct {
	content     string
	status      string
	notes       string
	startedAt   time.Time
	completedAt time.Time
}

type planPanelState struct {
	steps       []planStep
	completedAt time.Time
	startedAt   time.Time
	frozenAt    time.Time
}

func (s *planPanelState) updateFromItems(items []tools.PlanItem, now time.Time) {
	if len(items) == 0 {
		s.steps = nil
		s.completedAt = time.Time{}
		return
	}

	if s.startedAt.IsZero() {
		s.startedAt = now
	}

	prev := s.steps
	prevUsed := make([]bool, len(prev))
	sameCount := len(prev) == len(items)
	next := make([]planStep, 0, len(items))
	for i, item := range items {
		step := planStep{
			content: item.Content,
			status:  item.Status,
			notes:   item.Notes,
		}
		matched := false
		for pi := range prev {
			if !prevUsed[pi] && prev[pi].content == step.content {
				step.startedAt = prev[pi].startedAt
				step.completedAt = prev[pi].completedAt
				prevUsed[pi] = true
				matched = true
				break
			}
		}
		if !matched && sameCount && i < len(prev) && !prevUsed[i] {
			step.startedAt = prev[i].startedAt
			step.completedAt = prev[i].completedAt
			prevUsed[i] = true
		}
		switch step.status {
		case "in_progress":
			step.completedAt = time.Time{}
			if step.startedAt.IsZero() {
				step.startedAt = now
			}
		case "completed", "failed":
			if step.startedAt.IsZero() {
				step.startedAt = now
			}
			if step.completedAt.IsZero() {
				step.completedAt = now
			}
		default:
			step.completedAt = time.Time{}
		}
		next = append(next, step)
	}
	s.steps = next

	if s.isComplete() {
		if s.completedAt.IsZero() {
			s.completedAt = now
		}
	} else {
		s.completedAt = time.Time{}
	}
}

func (s *planPanelState) clear() {
	s.steps = nil
	s.completedAt = time.Time{}
	s.startedAt = time.Time{}
	s.frozenAt = time.Time{}
}

func (s planPanelState) isEmpty() bool {
	return len(s.steps) == 0
}

func (s planPanelState) isComplete() bool {
	if len(s.steps) == 0 {
		return false
	}
	for _, step := range s.steps {
		if step.status != "completed" && step.status != "failed" {
			return false
		}
	}
	return true
}

func (s *planPanelState) completeRemaining(now time.Time) {
	if len(s.steps) == 0 || s.isComplete() {
		return
	}
	for i := range s.steps {
		switch s.steps[i].status {
		case "completed", "failed":
			if s.steps[i].startedAt.IsZero() {
				s.steps[i].startedAt = now
			}
			if s.steps[i].completedAt.IsZero() {
				s.steps[i].completedAt = now
			}
		default:
			s.steps[i].status = "completed"
			if s.steps[i].startedAt.IsZero() {
				s.steps[i].startedAt = now
			}
			s.steps[i].completedAt = now
		}
	}
	if s.completedAt.IsZero() {
		s.completedAt = now
	}
}

func (m model) planNow() time.Time {
	if m.activeRunID == 0 && !m.plan.frozenAt.IsZero() {
		return m.plan.frozenAt
	}
	return m.now()
}

func currentStepContent(steps []planStep) string {
	for _, step := range steps {
		if step.status == "in_progress" {
			return step.content
		}
	}
	for _, step := range steps {
		if step.status != "completed" && step.status != "failed" {
			return step.content
		}
	}
	if len(steps) > 0 {
		return steps[0].content
	}
	return ""
}

func truncateStep(s string, max int) string {
	if max <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	if max <= 1 {
		return "…"
	}
	return string(r[:max-1]) + "…"
}

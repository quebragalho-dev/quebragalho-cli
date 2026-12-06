package tui

import (
	"fmt"
	"strings"
	"time"
)

type retryWaitState struct {
	attempt  int
	max      int
	summary  string
	deadline time.Time
}

type agentRetryWaitMsg struct {
	runID     int
	attempt   int
	max       int
	wait      time.Duration
	summary   string
	discarded bool
}

type agentRetryClearMsg struct {
	runID int
}

func formatRetryCountdown(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	return fmt.Sprintf("%dm %02ds", int(d/time.Minute), int(d.Seconds())%60)
}

func (m model) retryWaitSegment() string {
	wait := m.retryWait
	if wait == nil || m.activeRunID == 0 {
		return ""
	}
	summary := strings.TrimSpace(wait.summary)
	if summary == "" {
		summary = "modelo"
	}
	return fmt.Sprintf("%s · tentando novamente em %s… %d/%d",
		summary, formatRetryCountdown(wait.deadline.Sub(m.now())), wait.attempt, wait.max)
}

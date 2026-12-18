package tui

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"

	"github.com/quebragalho-dev/quebragalho-cli/internal/errhint"
	"github.com/quebragalho-dev/quebragalho-cli/internal/i18n"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
	"github.com/quebragalho-dev/quebragalho-cli/internal/sessions"
	"github.com/quebragalho-dev/quebragalho-cli/internal/tools"
)

const goalContinuationPrompt = "Continue the active goal from where you stopped. Your earlier work and tool results are in the context above: do not re-read files or re-run checks you already did unless something changed since. If the objective is already achieved and verified, call update_goal with complete now. Otherwise make concrete progress and call update_goal when the objective is complete or genuinely blocked."

func (m model) handleGoalCommand(args string) (model, tea.Cmd) {
	action, rest := splitGoalCommand(args)
	if rest != "" && (action == "status" || action == "pause" || action == "resume" || action == "clear") {
		return m.appendGoalError(i18n.T(i18n.KeyTUIGoalUsageAction, action)), nil
	}
	switch action {
	case "status":
		return m.appendGoalStatus(), nil
	case "pause":
		if m.activeSession.Goal == nil {
			return m.appendGoalError(i18n.T(i18n.KeyTUIGoalNoGoal)), nil
		}
		if m.pending {
			m.cancelRun()
			return m, nil
		}
		return m.setGoalStatus(sessions.GoalStatusPaused, "paused by user"), nil
	case "resume":
		if m.pending {
			return m.appendGoalError(i18n.T(i18n.KeyTUIGoalRunInProgress)), nil
		}
		if m.activeSession.Goal == nil {
			return m.appendGoalError(i18n.T(i18n.KeyTUIGoalNoGoal)), nil
		}
		if m.activeSession.Goal.TokenBudget > 0 &&
			m.activeSession.Goal.TokensUsed >= m.activeSession.Goal.TokenBudget {
			if m.activeSession.Goal.Status != sessions.GoalStatusBudgetLimited && m.sessionStore != nil {
				if updated, event, err := m.sessionStore.UpdateGoal(m.activeSession.SessionID, sessions.GoalStatusBudgetLimited, "token budget reached"); err == nil {
					m.activeSession = updated
					m.sessionEvents = append(m.sessionEvents, event)
				}
			}
			return m.appendGoalError(i18n.T(i18n.KeyTUIGoalBudgetExhaustedResume)), nil
		}
		m = m.setGoalStatus(sessions.GoalStatusActive, "")
		return m.launchGoalContinuationIfReady()
	case "clear":
		if m.activeSession.Goal == nil {
			return m.appendGoalError(i18n.T(i18n.KeyTUIGoalNoGoal)), nil
		}
		if m.pending {
			m.cancelRun()
		}
		updated, event, err := m.sessionStore.ClearGoal(m.activeSession.SessionID)
		if err != nil {
			return m.appendGoalError(err.Error()), nil
		}
		m.activeSession = updated
		m.sessionEvents = append(m.sessionEvents, event)
		m.transcript = appendTranscriptRow(m.transcript, transcriptRow{kind: rowSystem, text: i18n.T(i18n.KeyTUIGoalDeleted)})
		return m, nil
	case "edit":
		objective, budget, err := parseGoalObjective(rest)
		if err != nil {
			return m.appendGoalError(err.Error()), nil
		}
		if m.activeSession.Goal == nil {
			return m.appendGoalError(i18n.T(i18n.KeyTUIGoalNoGoal)), nil
		}
		if m.pending {
			return m.appendGoalError(i18n.T(i18n.KeyTUIGoalPauseBeforeEdit)), nil
		}
		if !goalBudgetSpecified(rest) {
			budget = m.activeSession.Goal.TokenBudget
		}
		updated, event, err := m.sessionStore.EditGoal(m.activeSession.SessionID, objective, budget)
		if err != nil {
			return m.appendGoalError(err.Error()), nil
		}
		m.activeSession = updated
		m.sessionEvents = append(m.sessionEvents, event)
		message := i18n.T(i18n.KeyTUIGoalUpdatedResumed, objective)
		if updated.Goal.Status == sessions.GoalStatusBudgetLimited {
			message = i18n.T(i18n.KeyTUIGoalUpdatedBudget)
		}
		m.transcript = appendTranscriptRow(m.transcript, transcriptRow{kind: rowSystem, text: message})
		return m.launchGoalContinuationIfReady()
	case "create":
		if m.pending {
			return m.appendGoalError(i18n.T(i18n.KeyTUIGoalRunInProgress)), nil
		}
		objective, budget, err := parseGoalObjective(rest)
		if err != nil {
			return m.appendGoalError(err.Error()), nil
		}
		if m.activeSession.Goal != nil {
			return m.appendGoalError(i18n.T(i18n.KeyTUIGoalAlreadyExists)), nil
		}
		m, err = m.ensureActiveSession(objective)
		if err != nil {
			return m.appendGoalError(i18n.T(i18n.KeyTUIGoalSessionCreateFailed, err.Error())), nil
		}
		updated, event, err := m.sessionStore.CreateGoal(m.activeSession.SessionID, objective, budget)
		if err != nil {
			return m.appendGoalError(err.Error()), nil
		}
		m.activeSession = updated
		m.sessionEvents = append(m.sessionEvents, event)
		return m.launchPrompt(objective)
	default:
		return m.appendGoalError(i18n.T(i18n.KeyTUIGoalUnknownAction)), nil
	}
}

func splitGoalCommand(args string) (string, string) {
	trimmed := strings.TrimSpace(args)
	if trimmed == "" || strings.EqualFold(trimmed, "status") {
		return "status", ""
	}
	first, rest, _ := strings.Cut(trimmed, " ")
	switch strings.ToLower(first) {
	case "status", "pause", "resume", "clear":
		return strings.ToLower(first), strings.TrimSpace(rest)
	case "edit":
		return "edit", strings.TrimSpace(rest)
	default:
		return "create", trimmed
	}
}

func parseGoalObjective(input string) (string, int, error) {
	input = strings.TrimSpace(input)
	if input == "" {
		return "", 0, fmt.Errorf("%s", i18n.T(i18n.KeyTUIGoalObjectiveRequired))
	}
	budget := 0
	if strings.HasPrefix(input, "--tokens") {
		fields := strings.Fields(input)
		if len(fields) < 3 || fields[0] != "--tokens" {
			return "", 0, fmt.Errorf("%s", i18n.T(i18n.KeyTUIGoalUsageTokens))
		}
		value, err := strconv.Atoi(fields[1])
		if err != nil || value < 0 {
			return "", 0, fmt.Errorf("%s", i18n.T(i18n.KeyTUIGoalBudgetInvalid))
		}
		budget = value
		input = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(input[len("--tokens"):]), fields[1]))
	}
	if input == "" {
		return "", 0, fmt.Errorf("%s", i18n.T(i18n.KeyTUIGoalObjectiveRequired))
	}
	if count := utf8.RuneCountInString(input); count > sessions.GoalObjectiveMaxLength {
		return "", 0, fmt.Errorf(
			"%s", i18n.T(i18n.KeyTUIGoalObjectiveTooLong,
				i18n.FormatInt(int64(count)),
				i18n.FormatInt(int64(sessions.GoalObjectiveMaxLength))),
		)
	}
	return input, budget, nil
}

func goalBudgetSpecified(input string) bool {
	return strings.HasPrefix(strings.TrimSpace(input), "--tokens")
}

func goalContinuationSummary(objective string) string {
	for _, line := range strings.Split(objective, "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			runes := []rune(trimmed)
			if len(runes) <= 80 {
				return trimmed
			}
			return string(runes[:80]) + "…"
		}
	}
	return strings.TrimSpace(objective)
}

func (m model) appendGoalStatus() model {
	goal := m.activeSession.Goal
	if goal == nil {
		m.transcript = appendTranscriptRow(m.transcript, transcriptRow{
			kind: rowSystem,
			text: i18n.T(i18n.KeyTUIGoalStatusNone),
		})
		return m
	}
	budget := i18n.T(i18n.KeyTUIGoalBudgetUnlimited)
	if goal.TokenBudget > 0 {
		budget = fmt.Sprintf("%d / %d tokens", goal.TokensUsed, goal.TokenBudget)
	} else if goal.TokensUsed > 0 {
		budget = i18n.T(i18n.KeyTUIGoalBudgetUsedTokens, goal.TokensUsed)
	}
	lines := []string{
		i18n.T(i18n.KeyTUIGoalTitle),
		i18n.T(i18n.KeyTUIGoalStateLine, goalStatusDisplay(goal.Status)),
		i18n.T(i18n.KeyTUIGoalObjectiveLine, goal.Objective),
		i18n.T(i18n.KeyTUIGoalBudgetLine, budget),
		i18n.T(i18n.KeyTUIGoalContinuationsLine,
			goal.ContinuationCount,
			goalContinuationLimit(goal),
		),
	}
	if goal.StatusReason != "" {
		lines = append(lines, i18n.T(i18n.KeyTUIGoalReasonLine, goal.StatusReason))
	}
	m.transcript = appendTranscriptRow(m.transcript, transcriptRow{kind: rowSystem, text: strings.Join(lines, "\n")})
	return m
}

func goalContinuationLimit(goal *sessions.Goal) int {
	if goal != nil && goal.ContinuationLimit > 0 {
		return goal.ContinuationLimit
	}
	return sessions.GoalMaxConsecutiveContinuations
}

func (m model) goalFooterSummary() string {
	if m.activeSession.Goal == nil {
		return ""
	}
	return i18n.T(i18n.KeyTUIGoalFooter, goalStatusDisplay(m.activeSession.Goal.Status))
}

func goalStatusDisplay(status sessions.GoalStatus) string {
	switch status {
	case sessions.GoalStatusActive:
		return i18n.T(i18n.KeyTUIGoalStatusActive)
	case sessions.GoalStatusPaused:
		return i18n.T(i18n.KeyTUIGoalStatusPaused)
	case sessions.GoalStatusBlocked:
		return i18n.T(i18n.KeyTUIGoalStatusBlocked)
	case sessions.GoalStatusBudgetLimited:
		return i18n.T(i18n.KeyTUIGoalStatusBudgetLimited)
	case sessions.GoalStatusUsageLimited:
		return i18n.T(i18n.KeyTUIGoalStatusUsageLimited)
	case sessions.GoalStatusComplete:
		return i18n.T(i18n.KeyTUIGoalStatusComplete)
	default:
		return string(status)
	}
}

func goalStatusSentence(status sessions.GoalStatus) string {
	switch status {
	case sessions.GoalStatusActive:
		return i18n.T(i18n.KeyTUIGoalSentenceActive)
	case sessions.GoalStatusPaused:
		return i18n.T(i18n.KeyTUIGoalSentencePaused)
	case sessions.GoalStatusBlocked:
		return i18n.T(i18n.KeyTUIGoalSentenceBlocked)
	case sessions.GoalStatusBudgetLimited:
		return i18n.T(i18n.KeyTUIGoalSentenceBudgetLimited)
	case sessions.GoalStatusUsageLimited:
		return i18n.T(i18n.KeyTUIGoalSentenceUsageLimited)
	case sessions.GoalStatusComplete:
		return i18n.T(i18n.KeyTUIGoalSentenceComplete)
	default:
		return "Meta " + string(status) + "."
	}
}

func (m model) appendGoalError(message string) model {
	m.transcript = appendTranscriptRow(m.transcript, transcriptRow{kind: rowError, text: i18n.T(i18n.KeyTUIGoalErrorPrefix, message)})
	return m
}

func (m model) setGoalStatus(status sessions.GoalStatus, reason string) model {
	if m.sessionStore == nil || m.activeSession.SessionID == "" || m.activeSession.Goal == nil {
		return m.appendGoalError(i18n.T(i18n.KeyTUIGoalStateUnavailable))
	}
	updated, event, err := m.sessionStore.UpdateGoal(m.activeSession.SessionID, status, reason)
	if err != nil {
		return m.appendGoalError(err.Error())
	}
	m.activeSession = updated
	m.sessionEvents = append(m.sessionEvents, event)
	m.transcript = appendTranscriptRow(m.transcript, transcriptRow{
		kind: rowSystem,
		text: goalStatusSentence(status),
	})
	return m
}

func (m model) goalRegistry() *tools.Registry {
	registry := cloneToolRegistry(m.registry)
	if m.activeSession.SessionID == "" {
		return registry
	}
	for _, tool := range tools.NewGoalTools(m.sessionStore, m.activeSession.SessionID) {
		registry.Register(tool)
	}
	return registry
}

func (m model) goalSystemPrompt(base string) string {
	goal := m.activeSession.Goal
	if goal == nil {
		return base
	}
	instruction := fmt.Sprintf(
		"Persistent goal for this session:\nObjective: %s\nStatus: %s\n"+
			"When the status is active, keep pursuing this objective across turns. "+
			"As soon as the objective is achieved and verified, call update_goal with status complete in that same turn, before your final answer; "+
			"ending a turn without update_goal makes the session send you an automatic continuation. "+
			"Call update_goal with blocked and a concrete reason only when progress requires user input or an external change.",
		goal.Objective,
		goal.Status,
	)
	if strings.TrimSpace(base) == "" {
		return instruction
	}
	return base + "\n\n" + instruction
}

func (m model) launchGoalContinuationIfReady() (model, tea.Cmd) {
	goal := m.activeSession.Goal
	if goal == nil || goal.Status != sessions.GoalStatusActive || m.pending ||
		m.compactInFlight || m.exiting || m.provider == nil ||
		m.goalContinuationsSuspended {
		return m, nil
	}
	updated, event, reserved, err := m.sessionStore.ReserveGoalContinuation(m.activeSession.SessionID)
	if err != nil {
		return m.appendGoalError("reserve automatic continuation: " + err.Error()), nil
	}
	m.activeSession = updated
	if event != nil {
		m.sessionEvents = append(m.sessionEvents, *event)
	}
	if !reserved {
		if event != nil && updated.Goal != nil && updated.Goal.Status == sessions.GoalStatusPaused {
			m.transcript = appendTranscriptRow(m.transcript, transcriptRow{
				kind: rowSystem,
				text: i18n.T(i18n.KeyTUIGoalPausedAfterContinuations,
					goalContinuationLimit(updated.Goal),
				),
			})
		}
		return m, nil
	}
	goal = updated.Goal
	m.transcript = appendTranscriptRow(m.transcript, transcriptRow{
		kind: rowSystem,
		text: i18n.T(i18n.KeyTUIGoalContinuing, goalContinuationSummary(goal.Objective)),
	})
	prompt := m.sessionPrompt(goalContinuationPrompt)
	m, err = m.appendSessionEvent(sessions.EventMessage, map[string]any{
		"role":    "goal",
		"content": goalContinuationPrompt,
	})
	if err != nil {
		return m.appendGoalError(i18n.T(i18n.KeyTUISessionWriteFailed, err.Error())), nil
	}
	runCtx, cancel := context.WithCancel(m.ctx)
	m = m.beginRun(cancel)
	return m, tea.Batch(m.runAgentWithOptions(m.activeRunID, runCtx, prompt, nil, tuiAgentRunOptions{goalContinuation: true}), m.spinner.Tick)
}

func (m model) reconcileGoalAfterRun(usageEvents []qgruntime.Usage, runErr error) model {
	if m.sessionStore == nil || m.activeSession.SessionID == "" {
		return m
	}
	loaded, err := m.sessionStore.Get(m.activeSession.SessionID)
	if err != nil || loaded == nil {
		if err != nil {
			return m.appendGoalError("reload after run: " + err.Error())
		}
		return m
	}
	if loaded.Goal == nil {
		return m
	}
	tokens := 0
	for _, event := range usageEvents {
		tokens += event.TotalTokens()
	}
	if tokens > 0 {
		updated, _, addErr := m.sessionStore.AddGoalUsage(loaded.SessionID, tokens)
		if addErr != nil {
			return m.appendGoalError("account usage: " + addErr.Error())
		}
		loaded = &updated
	}
	if runErr != nil && loaded.Goal.Status == sessions.GoalStatusActive {
		status := sessions.GoalStatusPaused
		reason := "run stopped after an error"
		if errhint.Classify(runErr) == errhint.RateLimit {
			status = sessions.GoalStatusUsageLimited
			reason = "provider usage limit reached"
		}
		updated, _, updateErr := m.sessionStore.UpdateGoal(
			loaded.SessionID,
			status,
			reason,
		)
		if updateErr != nil {
			return m.appendGoalError(i18n.T(i18n.KeyTUIGoalPauseAfterError, updateErr.Error()))
		}
		loaded = &updated
		message := i18n.T(i18n.KeyTUIGoalPausedAfterError)
		if status == sessions.GoalStatusUsageLimited {
			message = i18n.T(i18n.KeyTUIGoalPausedUsageLimit)
		}
		m.transcript = appendTranscriptRow(m.transcript, transcriptRow{kind: rowSystem, text: message})
	}
	m.activeSession = *loaded
	if events, readErr := m.sessionStore.ReadEvents(loaded.SessionID); readErr == nil {
		m.sessionEvents = events
	}
	return m
}

func (m model) accountGoalTokens(tokens int) (model, bool) {
	if tokens <= 0 || m.sessionStore == nil || m.activeSession.SessionID == "" || !sessions.IsResumableKind(m.activeSession.SessionKind) {
		return m, false
	}
	loaded, err := m.sessionStore.Get(m.activeSession.SessionID)
	if err != nil || loaded == nil || loaded.Goal == nil {
		if err != nil {
			return m.appendGoalError("reload after usage: " + err.Error()), false
		}
		return m, false
	}
	updated, goalEvent, addErr := m.sessionStore.AddGoalUsage(loaded.SessionID, tokens)
	if addErr != nil {
		return m.appendGoalError("account usage: " + addErr.Error()), false
	}
	m.activeSession = updated
	if goalEvent != nil {
		m.sessionEvents = append(m.sessionEvents, *goalEvent)
		return m, true
	}
	return m, false
}

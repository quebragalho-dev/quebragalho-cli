package tui

import (
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/quebragalho-dev/quebragalho-cli/internal/agent"
)

const askUserTypeMyOwnLabel = "Digite outra resposta"

type askUserAnswerState struct {
	cursor   int    // selector index over [options..., type-my-own]
	typing   bool   // free-text mode for this question
	typed    string // free-text preserved across tab switches
	answer   string // committed answer ("" until answered)
	answered bool
}

func newAskUserStates(questions []agent.AskUserQuestion) []askUserAnswerState {
	states := make([]askUserAnswerState, len(questions))
	for index, question := range questions {
		if len(question.Options) == 0 || question.MultiSelect {
			states[index].typing = true
			continue
		}
		states[index].cursor = recommendedAskUserIndex(question)
	}
	return states
}

func recommendedAskUserIndex(question agent.AskUserQuestion) int {
	if question.Recommended == "" {
		return 0
	}
	for index, option := range question.Options {
		if option == question.Recommended {
			return index
		}
	}
	return 0
}

func askUserSelectableCount(question agent.AskUserQuestion) int {
	return len(question.Options) + 1
}

func clampAskUserCursor(cursor, n int) int {
	if n <= 0 {
		return 0
	}
	if cursor < 0 {
		return 0
	}
	if cursor >= n {
		return n - 1
	}
	return cursor
}

func (p *pendingAskUserPrompt) confirmTabIndex() int {
	return len(p.request.Questions)
}

func (p *pendingAskUserPrompt) onConfirmTab() bool {
	return p.active >= len(p.request.Questions)
}

func (p *pendingAskUserPrompt) activeQuestion() (agent.AskUserQuestion, *askUserAnswerState, bool) {
	if p == nil || p.active < 0 || p.active >= len(p.request.Questions) || p.active >= len(p.states) {
		return agent.AskUserQuestion{}, nil, false
	}
	return p.request.Questions[p.active], &p.states[p.active], true
}

func (m model) askUserSwitchTab(target int) model {
	pending := m.pendingAskUser
	if pending == nil {
		return m
	}
	confirm := pending.confirmTabIndex()
	switch {
	case target < 0:
		target = confirm
	case target > confirm:
		target = 0
	}
	if _, state, ok := pending.activeQuestion(); ok && state.typing {
		state.typed = m.input.Value()
	}
	pending.active = target
	if target < confirm && pending.states[target].typing {
		m.input.SetValue(pending.states[target].typed)
	} else {
		m.input.SetValue("")
	}
	return m
}

func (m model) moveAskUserTab(delta int) model {
	if m.pendingAskUser == nil || len(m.pendingAskUser.request.Questions) <= 1 {
		return m
	}
	return m.askUserSwitchTab(m.pendingAskUser.active + delta)
}

func (m model) moveAskUserCursor(delta int) model {
	pending := m.pendingAskUser
	if pending == nil {
		return m
	}
	question, state, ok := pending.activeQuestion()
	if !ok || state.typing {
		return m
	}
	n := askUserSelectableCount(question)
	cursor := (clampAskUserCursor(state.cursor, n) + delta) % n
	if cursor < 0 {
		cursor += n
	}
	state.cursor = cursor
	return m
}

func (m model) confirmAskUser() (tea.Model, tea.Cmd) {
	pending := m.pendingAskUser
	if pending == nil {
		return m, nil
	}
	if pending.onConfirmTab() {
		return m.submitAskUser()
	}
	question, state, _ := pending.activeQuestion()
	if state.typing {
		m.recordActiveAnswer(strings.TrimSpace(m.input.Value()))
		return m.afterAskUserAnswer()
	}
	cursor := clampAskUserCursor(state.cursor, askUserSelectableCount(question))
	if cursor >= len(question.Options) {
		state.typing = true
		m.input.SetValue(state.typed)
		return m, nil
	}
	m.recordActiveAnswer(question.Options[cursor])
	return m.afterAskUserAnswer()
}

func (m model) afterAskUserAnswer() (tea.Model, tea.Cmd) {
	if m.pendingAskUser == nil {
		return m, nil
	}
	if len(m.pendingAskUser.request.Questions) <= 1 {
		return m.submitAskUser()
	}
	return m.advanceAskUserTab(), nil
}

func (m model) recordActiveAnswer(answer string) {
	if _, state, ok := m.pendingAskUser.activeQuestion(); ok {
		state.answer = answer
		state.answered = true
	}
}

func (m model) advanceAskUserTab() model {
	if m.pendingAskUser == nil {
		return m
	}
	return m.askUserSwitchTab(m.pendingAskUser.active + 1)
}

func (m model) escapeAskUser() (tea.Model, tea.Cmd) {
	pending := m.pendingAskUser
	if pending == nil {
		return m, nil
	}
	if question, state, ok := pending.activeQuestion(); ok && state.typing && !question.MultiSelect && len(question.Options) > 0 {
		state.typing = false
		state.typed = ""
		state.cursor = clampAskUserCursor(state.cursor, askUserSelectableCount(question))
		m.input.SetValue("")
		return m, nil
	}
	return m.submitAskUser()
}

func (m model) submitAskUser() (tea.Model, tea.Cmd) {
	pending := m.pendingAskUser
	if pending == nil {
		return m, nil
	}
	answers := make([]string, len(pending.states))
	for index, state := range pending.states {
		answers[index] = state.answer
	}
	_ = m.promptTransition(PromptEvResolveAskUser, promptArgs{answers: answers, askHuman: true})
	return m, nil
}

func askUserTabTitle(question agent.AskUserQuestion, index int) string {
	if title := strings.TrimSpace(question.Header); title != "" {
		return title
	}
	question.Question = strings.TrimSpace(question.Question)
	if question.Question == "" {
		return "Pergunta " + strconv.Itoa(index+1)
	}
	const maxLen = 18
	runes := []rune(question.Question)
	if len(runes) > maxLen {
		return strings.TrimSpace(string(runes[:maxLen])) + "…"
	}
	return question.Question
}

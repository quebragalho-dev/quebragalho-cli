package tui

import (
	"context"
	"errors"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/quebragalho-dev/quebragalho-cli/internal/agent"
	"github.com/quebragalho-dev/quebragalho-cli/internal/modelregistry"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
	"github.com/quebragalho-dev/quebragalho-cli/internal/sessions"
)

const (
	sessionTitleMaxMessageChars = 320
	sessionTitleMaxDigestChars  = 1600
	sessionTitleWordCap         = 8
	sessionTitleTimeout         = 30 * time.Second
	maxSessionTitleAttempts     = 2
)

const titleTrimCutset = " \t\r\n\"'`*#.,:;!"

const sessionTitleSystemPrompt = "You write a short, specific title for a coding-assistant conversation so a user can tell it apart from others in a list. " +
	"Reply with ONLY the title and nothing else: 3 to 6 words, Title Case, naming the concrete task or topic. " +
	"No surrounding quotes, no trailing punctuation, no preamble, no explanation."

var errSessionTitleNoContent = errors.New("session has no content to title")

type sessionTitleGeneratedMsg struct {
	sessionID string
	title     string
	applied   bool
	err       error
}

func sessionTitleDigest(events []sessions.Event) string {
	var builder strings.Builder
	total := 0
	add := func(label, content string) bool {
		content = strings.Join(strings.Fields(content), " ")
		if content == "" {
			return true
		}
		content = cutRunes(content, sessionTitleMaxMessageChars)
		line := label + ": " + content + "\n"
		if total > 0 && total+len(line) > sessionTitleMaxDigestChars {
			return false
		}
		builder.WriteString(line)
		total += len(line)
		return true
	}
	for _, event := range events {
		payload := sessionPayload(event)
		switch event.Type {
		case sessions.EventMessage:
			content := payloadString(payload, "content")
			if agent.IsNoProgressStop(content) {
				continue
			}
			switch strings.ToLower(strings.TrimSpace(payloadString(payload, "role"))) {
			case "user":
				if !add("User", content) {
					return strings.TrimSpace(builder.String())
				}
			case "assistant":
				if !add("Assistant", content) {
					return strings.TrimSpace(builder.String())
				}
			}
		case sessions.EventToolCall:
			if name := strings.TrimSpace(payloadString(payload, "name")); name != "" {
				if !add("Tool", name) {
					return strings.TrimSpace(builder.String())
				}
			}
		}
	}
	return strings.TrimSpace(builder.String())
}

func cleanGeneratedTitle(raw string) string {
	title := strings.TrimSpace(raw)
	if title == "" {
		return ""
	}
	for _, line := range strings.Split(title, "\n") {
		if trimmed := strings.Trim(line, titleTrimCutset); trimmed != "" {
			title = trimmed
			break
		}
	}
	title = strings.Trim(title, titleTrimCutset)
	if idx := strings.IndexAny(title, ":-"); idx > 0 && idx <= 6 {
		if strings.EqualFold(strings.TrimSpace(title[:idx]), "title") {
			title = strings.TrimSpace(title[idx+1:])
		}
	}
	title = strings.Trim(title, titleTrimCutset)
	fields := strings.Fields(title)
	if len(fields) == 0 {
		return ""
	}
	if len(fields) > sessionTitleWordCap {
		fields = fields[:sessionTitleWordCap]
	}
	return cutRunes(strings.Join(fields, " "), tuiSessionTitleLimit)
}

func titleReasoningEffortRank(effort modelregistry.ReasoningEffort) int {
	switch effort {
	case modelregistry.ReasoningEffortNone:
		return 0
	case modelregistry.ReasoningEffortMinimal:
		return 1
	case modelregistry.ReasoningEffortLow:
		return 2
	case modelregistry.ReasoningEffortMedium:
		return 3
	case modelregistry.ReasoningEffortHigh:
		return 4
	case modelregistry.ReasoningEffortXHigh:
		return 5
	case modelregistry.ReasoningEffortMax:
		return 6
	case modelregistry.ReasoningEffortUltra:
		return 7
	default:
		return 8
	}
}

func titleReasoningEffort(modelID string) string {
	registry, err := modelregistry.DefaultRegistry()
	if err != nil {
		return ""
	}
	efforts := registry.ReasoningEfforts(modelID)
	if len(efforts) == 0 {
		return ""
	}
	best := efforts[0]
	for _, effort := range efforts[1:] {
		if titleReasoningEffortRank(effort) < titleReasoningEffortRank(best) {
			best = effort
		}
	}
	return string(best)
}

func generateSessionTitle(ctx context.Context, provider qgruntime.Provider, modelID string, digest string) (string, error) {
	if provider == nil {
		return "", errors.New("no provider configured")
	}
	if strings.TrimSpace(digest) == "" {
		return "", errSessionTitleNoContent
	}
	request := qgruntime.CompletionRequest{
		Messages: []qgruntime.Message{
			{Role: qgruntime.MessageRoleSystem, Content: sessionTitleSystemPrompt},
			{Role: qgruntime.MessageRoleUser, Content: "Conversation:\n\n" + digest + "\n\nTitle:"},
		},
		ReasoningEffort: titleReasoningEffort(modelID),
	}
	stream, err := provider.StreamCompletion(ctx, request)
	if err != nil {
		return "", err
	}
	collected := qgruntime.CollectStreamWithOptions(ctx, stream, qgruntime.CollectOptions{})
	if collected.Error != "" {
		return "", errors.New(collected.Error)
	}
	title := cleanGeneratedTitle(collected.Text)
	if title == "" {
		return "", errors.New("model returned no usable title")
	}
	return title, nil
}

func (m model) generateSessionTitleCmd(sessionID string, digest string) tea.Cmd {
	provider := m.provider
	store := m.sessionStore
	originalTitle := m.activeSession.Title
	modelID := m.modelName
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), sessionTitleTimeout)
		defer cancel()
		title, err := generateSessionTitle(ctx, provider, modelID, digest)
		if err != nil {
			return sessionTitleGeneratedMsg{sessionID: sessionID, err: err}
		}
		updated, applied, err := store.UpdateTitleIfCurrent(sessionID, originalTitle, title)
		if err != nil {
			return sessionTitleGeneratedMsg{sessionID: sessionID, title: title, err: err}
		}
		return sessionTitleGeneratedMsg{sessionID: sessionID, title: updated.Title, applied: applied}
	}
}

func firstUserMessageTitle(events []sessions.Event) string {
	for _, event := range events {
		if event.Type != sessions.EventMessage {
			continue
		}
		payload := sessionPayload(event)
		if !strings.EqualFold(payloadString(payload, "role"), "user") {
			continue
		}
		if content := strings.TrimSpace(payloadString(payload, "content")); content != "" {
			return tuiSessionTitle(content)
		}
	}
	return ""
}

func sessionTitleIsAuto(currentTitle string, events []sessions.Event) bool {
	trimmed := strings.TrimSpace(currentTitle)
	if trimmed == "" || trimmed == tuiSessionTitle("") || trimmed == "QG TUI session" {
		return true
	}
	if first := firstUserMessageTitle(events); first != "" && trimmed == first {
		return true
	}
	return false
}

func (m model) maybeAutoTitleActiveSession() (model, tea.Cmd) {
	if m.provider == nil || m.sessionStore == nil {
		return m, nil
	}
	sessionID := m.activeSession.SessionID
	if sessionID == "" || m.titledSessions[sessionID] {
		return m, nil
	}
	if !sessionTitleIsAuto(m.activeSession.Title, m.sessionEvents) {
		return m, nil
	}
	digest := sessionTitleDigest(m.sessionEvents)
	if digest == "" {
		return m, nil
	}
	if m.titledSessions == nil {
		m.titledSessions = map[string]bool{}
	}
	if m.titleAttempts == nil {
		m.titleAttempts = map[string]int{}
	}
	if m.titleAttempts[sessionID] >= maxSessionTitleAttempts {
		m.titledSessions[sessionID] = true
		return m, nil
	}
	m.titleAttempts[sessionID]++
	m.titledSessions[sessionID] = true
	return m, m.generateSessionTitleCmd(sessionID, digest)
}

func (m model) handleSessionTitleGenerated(msg sessionTitleGeneratedMsg) (model, tea.Cmd) {
	titleOK := msg.err == nil && msg.title != "" && msg.applied
	if titleOK {
		if msg.sessionID == m.activeSession.SessionID {
			m.activeSession.Title = msg.title
			m = m.syncPeerIdentity()
		}
	} else if msg.err != nil || msg.title == "" {
		delete(m.titledSessions, msg.sessionID)
	}
	return m, nil
}

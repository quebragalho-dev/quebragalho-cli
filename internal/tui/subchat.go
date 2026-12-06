package tui

import (
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/sessions"
)

type subchatState struct {
	active             bool
	childSessionID     string
	childSessionTitle  string
	parentScrollOffset int
	childRows          []transcriptRow
	lastPoll           time.Time
	lastEventCount     int
	lastUpdatedAt      string
	panelOrder         []string
	panelIndex         int
}

func (s *subchatState) enter(store *sessions.Store, childSessionID, title string, parentScrollOffset int) string {
	if store == nil || childSessionID == "" {
		return "No session store available."
	}
	events, err := store.ReadEvents(childSessionID)
	if err != nil {
		return "Could not load subagent session: " + err.Error()
	}
	s.active = true
	s.childSessionID = childSessionID
	s.childSessionTitle = title
	s.parentScrollOffset = parentScrollOffset
	s.childRows = transcriptRowsFromSessionEvents(events)
	s.recordFingerprint(store)
	return ""
}

func (s *subchatState) recordFingerprint(store *sessions.Store) {
	if store == nil || s.childSessionID == "" {
		return
	}
	if meta, err := store.Get(s.childSessionID); err == nil && meta != nil {
		s.lastEventCount = meta.EventCount
		s.lastUpdatedAt = meta.UpdatedAt
	}
}

func (s *subchatState) reload(store *sessions.Store) {
	if store == nil || !s.active || s.childSessionID == "" {
		return
	}
	events, err := store.ReadEvents(s.childSessionID)
	if err != nil {
		return
	}
	s.childRows = transcriptRowsFromSessionEvents(events)
	s.recordFingerprint(store)
}

func (s *subchatState) pollReload(store *sessions.Store, now time.Time) {
	if store == nil || !s.active || s.childSessionID == "" {
		return
	}
	if !s.lastPoll.IsZero() && !now.After(s.lastPoll.Add(time.Second)) {
		return
	}
	s.lastPoll = now
	meta, err := store.Get(s.childSessionID)
	if err != nil || meta == nil {
		return
	}
	if meta.EventCount == s.lastEventCount && meta.UpdatedAt == s.lastUpdatedAt {
		return
	}
	s.reload(store)
}

func (s *subchatState) exit() int {
	offset := s.parentScrollOffset
	s.active = false
	s.childSessionID = ""
	s.childSessionTitle = ""
	s.parentScrollOffset = 0
	s.childRows = nil
	s.panelOrder = nil
	s.panelIndex = 0
	return offset
}

func renderSubchatNavBar(title string, width int) string {
	nav := "← Back to main chat (ArrowUp/Esc)"
	if title != "" {
		nav += "  ·  " + truncateRunes(title, width-40)
	}
	return qgTheme.accent.Render(nav)
}

package tui

import tea "charm.land/bubbletea/v2"

func (m model) moveModalSelection(delta int) (model, tea.Cmd, bool) {
	if delta == 0 {
		return m, nil, false
	}
	if m.pendingPermission != nil {
		return m.movePermissionCursor(delta), nil, true
	}
	if m.pendingAskUser != nil {
		return m.moveAskUserCursor(delta), nil, true
	}
	if m.mcpAddWizard != nil {
		m.burstCount = 0
		next, cmd := m.handleMCPAddWizardKey(syntheticArrowKey(delta))
		return next, cmd, true
	}
	if m.mcpManager != nil {
		m.burstCount = 0
		next, cmd := m.handleMCPManagerKey(syntheticArrowKey(delta))
		return next, cmd, true
	}
	if m.picker != nil {
		if m.modelPickerIsLoading() {
			return m, nil, true
		}
		m, cmd := m.pickerMoved(delta)
		return m, cmd, true
	}
	if m.suggestionsActive() {
		m.moveSuggestion(delta)
		return m, nil, true
	}
	return m, nil, false
}

func syntheticArrowKey(delta int) tea.KeyPressMsg {
	code := tea.KeyDown
	if delta < 0 {
		code = tea.KeyUp
	}
	return tea.KeyPressMsg(tea.Key{Code: code})
}

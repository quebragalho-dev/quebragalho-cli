package tui

import (
	"errors"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/atotto/clipboard"
	"github.com/quebragalho-dev/quebragalho-cli/internal/imageinput"
)

type clipboardReadMsg struct {
	content string
	err     error
}

type clipboardImageMsg struct {
	data      []byte
	mediaType string
	files     []string
	err       error
}

var (
	readClipboardContent  = imageinput.ReadClipboardContent
	saveClipboardTempFile = imageinput.WriteClipboardTemp
)

func clipboardNoticeText(err error) string {
	if imageinput.IsClipboardTimeout(err) ||
		errors.Is(err, imageinput.ErrClipboardToolMissing) ||
		errors.Is(err, imageinput.ErrClipboardImageUnreadable) {
		return err.Error()
	}
	return "Falha ao ler a imagem da área de transferência: " + err.Error()
}

func readClipboardImageCmd() tea.Cmd {
	return func() tea.Msg {
		content, err := readClipboardContent()
		if err != nil {
			return clipboardImageMsg{err: err}
		}
		if content.Image == nil && len(content.Files) == 0 {
			return nil // nothing to attach — silent no-op
		}
		return clipboardImageMsg{data: content.Image, mediaType: content.MediaType, files: content.Files}
	}
}

func pasteFromClipboardCmd() tea.Cmd {
	return func() tea.Msg {
		content, err := clipboard.ReadAll()
		return clipboardReadMsg{content: content, err: err}
	}
}

func (m model) routePaste(content string) (tea.Model, tea.Cmd) {
	m = m.disarmCancelConfirmation()
	m.lastCharTime = m.now()
	m.composerCursorVisible = true
	if m.autoCompactPrompt != nil {
		if content != "" {
			m.autoCompactPrompt.appendInput(strings.TrimSpace(content))
		}
		return m, nil
	}
	if m.renamePrompt != nil {
		if content == "" {
			return m, nil
		}
		var cmd tea.Cmd
		m.input, cmd = m.input.Update(tea.PasteMsg{Content: sanitizeComposerInput(content)})
		return m, cmd
	}
	if content == "" {
		return m, readClipboardImageCmd()
	}
	if m.setup.visible {
		return m.handleSetupPaste(tea.PasteMsg{Content: content})
	}
	if m.pendingAskUser != nil {
		var cmd tea.Cmd
		m.input, cmd = m.input.Update(tea.PasteMsg{Content: content})
		return m, cmd
	}
	if m.picker != nil {
		if m.picker.kind == pickerEffort || m.picker.kind == pickerUsage {
			return m, nil
		}
		if m.modelPickerIsLoading() {
			return m, nil
		}
		m.picker.appendQuery([]rune(sanitizeComposerInput(content)))
		return m, nil
	}
	if m.transcriptDetailed || m.pendingSpecReview != nil || m.pendingPermission != nil || m.mcpAddWizard != nil || m.mcpManager != nil {
		return m, nil
	}
	if path, ok := droppedAttachmentPath(content, m.cwd); ok {
		return m.handleImageCommand(path)
	}
	state := m.currentComposerState()
	m = m.applyComposerText(state, content, true)
	m.recomputeSuggestions()
	return m, nil
}

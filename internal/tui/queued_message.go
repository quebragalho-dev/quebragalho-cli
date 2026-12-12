package tui

import (
	"fmt"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
)

const queuedEditHint = "Pressione ↑ para editar a última da fila"

type sendNowSignal interface {
	Request() bool
}

type deliveredInterleave struct {
	id   string
	text string
}

type interleaveBuffer struct {
	mu        sync.Mutex
	texts     []string
	delivered []deliveredInterleave
}

func (b *interleaveBuffer) push(text string) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return
	}
	b.mu.Lock()
	b.texts = append(b.texts, trimmed)
	b.mu.Unlock()
}

func (b *interleaveBuffer) pushAllIfRequested(texts []string, signal sendNowSignal) bool {
	if signal == nil {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	originalLen := len(b.texts)
	for _, text := range texts {
		trimmed := strings.TrimSpace(text)
		if trimmed != "" {
			b.texts = append(b.texts, trimmed)
		}
	}
	if len(b.texts) == 0 {
		return false
	}
	if signal.Request() {
		return true
	}
	b.texts = b.texts[:originalLen]
	if originalLen == 0 {
		b.texts = nil
	}
	return false
}

func (b *interleaveBuffer) popLast() (string, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.texts) == 0 {
		return "", false
	}
	text := b.texts[len(b.texts)-1]
	b.texts = b.texts[:len(b.texts)-1]
	return text, true
}

func (b *interleaveBuffer) pendingCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.texts)
}

func (b *interleaveBuffer) noteDelivered(items []deliveredInterleave) {
	b.mu.Lock()
	b.delivered = append(b.delivered, items...)
	b.mu.Unlock()
}

func (b *interleaveBuffer) takeDelivered() []deliveredInterleave {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.delivered) == 0 {
		return nil
	}
	out := append([]deliveredInterleave(nil), b.delivered...)
	b.delivered = nil
	return out
}

func (b *interleaveBuffer) snapshot() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.texts) == 0 {
		return nil
	}
	return append([]string(nil), b.texts...)
}

func (b *interleaveBuffer) drain() []qgruntime.Message {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.texts) == 0 {
		return nil
	}
	out := make([]qgruntime.Message, len(b.texts))
	for i, text := range b.texts {
		out[i] = qgruntime.Message{Role: qgruntime.MessageRoleUser, Content: text}
	}
	b.texts = nil
	return out
}

const literalPinnedPrefix = "\x00"

func pinnedLiteralSkill(name, wire string) string {
	flat := strings.ReplaceAll(strings.ReplaceAll(name, "\x00", " "), "\n", " ")
	return literalPinnedPrefix + flat + "\n" + wire
}

func parsePinnedLiteral(text string) (name, wire string, ok bool) {
	if !strings.HasPrefix(text, literalPinnedPrefix) {
		return "", "", false
	}
	body := text[len(literalPinnedPrefix):]
	name, rest, found := strings.Cut(body, "\n")
	if !found {
		return "", body, true
	}
	return name, rest, true
}

func pinnedLiteralName(text string) (string, bool) {
	name, _, ok := parsePinnedLiteral(text)
	return name, ok
}

func pinnedSkillExitedNotice(name string) string {
	return fmt.Sprintf("skill «%s» saiu da fila — escolha de novo pela lista para reenviar", name)
}

func (m model) queueMessage(text string) model {
	text = strings.TrimSpace(text)
	if text == "" {
		return m
	}
	pinned := strings.HasPrefix(text, literalPinnedPrefix)
	m.queuedMessages = append(m.queuedMessages, text)
	if !pinned {
		m.rememberInput(text)
	}
	m.clearComposer()
	m.clearSuggestions()
	return m
}

func (m model) returnTextsToComposer(text string) model {
	previews := m.historyPastes[text]
	if draft := m.composerValue(); strings.TrimSpace(draft) != "" {
		draftPreviews := m.pastePreviewsFor(draft)
		previews = append(append([]composerPastePreview(nil), previews...), shiftComposerPastePreviews(draftPreviews, utf8.RuneCountInString(text)+1)...)
		text += "\n" + draft
	}
	m = m.restoreComposerText(text, previews)
	m.recomputeSuggestions()
	return m
}

func (m model) popQueuedMessageForEdit() model {
	if !m.hasQueuedMessage() {
		return m
	}
	text := m.queuedMessages[len(m.queuedMessages)-1]
	m.queuedMessages = m.queuedMessages[:len(m.queuedMessages)-1]
	if name, pinned := pinnedLiteralName(text); pinned {
		return m.appendSystemNotice(pinnedSkillExitedNotice(name))
	}
	return m.returnTextsToComposer(text)
}

func (m model) popInterleaveForEdit() (model, bool) {
	if n := len(m.pendingSendNow); n > 0 {
		text := m.pendingSendNow[n-1]
		m.pendingSendNow = m.pendingSendNow[:n-1]
		if len(m.pendingSendNow) == 0 && m.activeRunID == 0 {
			m.pending = false
		}
		return m.returnTextsToComposer(text), true
	}
	if m.interleave == nil {
		return m, false
	}
	text, ok := m.interleave.popLast()
	if !ok {
		return m, false
	}
	return m.returnTextsToComposer(text), true
}

func (m model) returnQueuedMessagesToComposer() model {
	combinedAll := append(append([]string(nil), m.pendingSendNow...), m.queuedMessages...)
	if len(combinedAll) == 0 {
		return m
	}
	m.pendingSendNow = nil
	m.queuedMessages = nil
	rest := make([]string, 0, len(combinedAll))
	notices := []string{}
	for _, text := range combinedAll {
		if name, pinned := pinnedLiteralName(text); pinned {
			notices = append(notices, name)
			continue
		}
		rest = append(rest, text)
	}
	for _, name := range notices {
		m = m.appendSystemNotice(pinnedSkillExitedNotice(name))
	}
	combined := strings.Join(rest, "\n")
	if draft := m.composerValue(); strings.TrimSpace(draft) != "" {
		combined += "\n" + draft
	}
	m.setComposerState(composerState{text: combined, cursor: len([]rune(combined))})
	m.recomputeSuggestions()
	return m
}

func (m model) hasQueuedMessage() bool {
	return len(m.queuedMessages) > 0
}

func (m model) requeueStrandedInterleaves() model {
	if m.interleave == nil {
		return m
	}
	stranded := []string{}
	for _, message := range m.interleave.drain() {
		if text := strings.TrimSpace(message.Content); text != "" {
			stranded = append(stranded, text)
		}
	}
	if len(stranded) == 0 {
		return m
	}
	m.queuedMessages = append(append([]string{}, stranded...), m.queuedMessages...)
	return m
}

func (m model) sendNowShortcut() string {
	if m.keyboardDisambiguation {
		return "Ctrl+Enter"
	}
	return "Ctrl+X Ctrl+S"
}

func (m model) queuedSendHint() string {
	return m.sendNowShortcut() + " envia agora"
}

func flattenQueueText(text string, width int) string {
	if name, pinned := pinnedLiteralName(text); pinned {
		return truncateRunes("skill: "+name, width)
	}
	return strings.Join(strings.Fields(text), " ")
}

func renderSussurroRows(text string, wrapWidth int) []string {
	glyph := qgTheme.ink.Render("❯")
	wrapped := wrapPlainText(text, maxInt(1, wrapWidth))
	lines := make([]string, 0, len(wrapped))
	for index, line := range wrapped {
		if index == 0 {
			lines = append(lines, " "+glyph+" "+qgTheme.muted.Render(line))
			continue
		}
		lines = append(lines, "   "+qgTheme.muted.Render(line))
	}
	return lines
}

func (m model) renderQueuedTranscriptBlock(width int) string {
	if width <= 0 {
		return ""
	}
	wrapWidth := maxInt(1, width-4)
	queued := []string{}
	if m.interleave != nil {
		for _, text := range m.interleave.snapshot() {
			if flattened := flattenQueueText(text, wrapWidth); flattened != "" {
				queued = append(queued, flattened)
			}
		}
	}
	for _, text := range m.pendingSendNow {
		if flattened := flattenQueueText(text, wrapWidth); flattened != "" {
			queued = append(queued, flattened)
		}
	}
	for _, text := range m.queuedMessages {
		if flattened := flattenQueueText(text, wrapWidth); flattened != "" {
			queued = append(queued, flattened)
		}
	}
	if len(queued) == 0 {
		return ""
	}
	lines := make([]string, 0, len(queued)*2+1)
	for _, text := range queued {
		lines = append(lines, renderSussurroRows(text, wrapWidth)...)
	}
	lines = append(lines, "   "+qgTheme.faint.Render(fmt.Sprintf("na fila (%d) — %s · ↑ edita a última", len(queued), m.queuedSendHint())))
	return strings.Join(lines, "\n")
}

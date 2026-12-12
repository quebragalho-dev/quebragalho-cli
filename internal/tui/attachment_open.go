package tui

import (
	"os"
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/quebragalho-dev/quebragalho-cli/internal/media"
)

func (m model) attachmentChipAtMouse(msg tea.MouseMsg) (attachmentChip, bool) {
	if m.attachmentClickBlocked() {
		return attachmentChip{}, false
	}
	width := m.chatColumnWidth()
	if width < 8 {
		return attachmentChip{}, false
	}
	frame := m.scrollableTranscriptFrame(m.pinnedTitleBar(width), m.footerView(width))
	localX, localY, ok := frame.composerRect.local(mouseX(msg), mouseY(msg))
	if !ok {
		return attachmentChip{}, false
	}
	chips := attachmentChipList(m.pendingImageLabels, m.pendingDocuments, m.pendingVideoInfos)
	chipRow := 1
	if m.attachmentThumbnailVisible(width) {
		if localY >= 1 && localY <= attachmentPreviewRows {
			return m.attachmentThumbnailChipAt(localX, width, chips)
		}
		if m.attachmentThumbnailSupplementalChips() == "" {
			return attachmentChip{}, false
		}
		chipRow = attachmentPreviewRows + 1
	}
	if localY != chipRow {
		return attachmentChip{}, false
	}
	return chipAtColumn(chips, localX-2, width-4)
}

func (m model) attachmentThumbnailChipAt(localX, width int, chips []attachmentChip) (attachmentChip, bool) {
	slotOffset := localX - 2
	if slotOffset < 0 {
		return attachmentChip{}, false
	}
	slot := slotOffset / (attachmentPreviewCols + 1)
	if slotOffset%(attachmentPreviewCols+1) >= attachmentPreviewCols ||
		slot >= m.attachmentThumbnailSlots(width) || m.pendingThumbnail(slot) == nil {
		return attachmentChip{}, false
	}
	return chipCoveringImage(chips, slot)
}

func chipAtColumn(chips []attachmentChip, column, innerWidth int) (attachmentChip, bool) {
	if column < 0 {
		return attachmentChip{}, false
	}
	pos := 0
	for _, chip := range chips {
		if pos >= innerWidth {
			break
		}
		w := lipgloss.Width(chip.text)
		end := min(pos+w, innerWidth)
		if column >= pos && column < end {
			return chip, true
		}
		pos += w + 1
	}
	return attachmentChip{}, false
}

func chipCoveringImage(chips []attachmentChip, index int) (attachmentChip, bool) {
	for _, chip := range chips {
		if chip.images > 0 && index >= chip.first && index < chip.first+chip.images {
			return chip, true
		}
	}
	return attachmentChip{}, false
}

func (m model) attachmentClickBlocked() bool {
	return !m.altScreen || m.height <= 0 || m.composerMouseSelectionBlocked() ||
		m.pendingPermission != nil || m.pendingAskUser != nil || m.pendingSpecReview != nil ||
		m.sttKeyPrompt != nil || m.providerPanel != nil || m.autoCompactPrompt != nil || m.terminalAttach != nil ||
		m.helpOverlay || m.leaderHelpOverlay
}

func (m model) openAttachment(chip attachmentChip) (model, tea.Cmd) {
	switch chip.kind {
	case attachmentChipImage:
		return m.openPendingImage(chip.index)
	case attachmentChipVideo:
		if chip.index >= len(m.pendingVideoInfos) {
			return m, nil
		}
		info := m.pendingVideoInfos[chip.index]
		if info.gif {
			return m.openOriginalFile("o GIF", info.label, info.source, gifOriginalExt)
		}
		return m.openOriginalFile("o vídeo", info.label, info.source, videoOriginalExt)
	case attachmentChipDocument:
		if chip.index >= len(m.pendingDocuments) {
			return m, nil
		}
		doc := m.pendingDocuments[chip.index]
		noun := "o documento"
		if attachmentExt(doc.path) == ".pdf" {
			noun = "o PDF"
		}
		return m.openOriginalFile(noun, doc.label, doc.path, documentOriginalExt)
	}
	return m, nil
}

func (m model) openPendingImage(index int) (model, tea.Cmd) {
	if index < 0 || index >= len(m.pendingImages) {
		return m, nil
	}
	if index < len(m.pendingImageOrigins) {
		if resolved, ok := resolveAttachmentOriginal(m.pendingImageOrigins[index]); ok && imageOriginalExt(attachmentExt(resolved)) {
			return m, openAttachmentCmd(resolved)
		}
	}
	if index < len(m.pendingImageTemps) && attachmentFileExists(m.pendingImageTemps[index]) {
		return m, openAttachmentCmd(m.pendingImageTemps[index])
	}
	if len(m.pendingImageTemps) != len(m.pendingImages) {
		return m.appendImageNotice("Não foi possível abrir a imagem: o anexo está fora de sincronia."), nil
	}
	block := m.pendingImages[index]
	copyPath, err := saveClipboardTempFile(block.Data, clipboardMediaTypeExt(block.MediaType))
	if err != nil {
		return m.appendImageNotice("Não foi possível abrir a imagem: falha ao gravar uma cópia temporária."), nil
	}
	m.pendingImageTemps[index] = copyPath
	return m, openAttachmentCmd(copyPath)
}

func (m model) openOriginalFile(noun, label, path string, allowed func(ext string) bool) (model, tea.Cmd) {
	resolved, ok := resolveAttachmentOriginal(path)
	if !ok {
		return m.appendImageNotice("Não foi possível abrir " + noun + " " + label + ": o arquivo original não existe mais."), nil
	}
	if !allowed(attachmentExt(resolved)) {
		return m.appendImageNotice("Não foi possível abrir " + noun + " " + label + ": a extensão do arquivo original não é aceita para abrir."), nil
	}
	return m, openAttachmentCmd(resolved)
}

func resolveAttachmentOriginal(path string) (string, bool) {
	if path == "" {
		return "", false
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil || !attachmentFileExists(resolved) {
		return "", false
	}
	return resolved, true
}

func attachmentExt(path string) string {
	return strings.ToLower(filepath.Ext(path))
}

func imageOriginalExt(ext string) bool { return droppableImageExts[ext] }
func gifOriginalExt(ext string) bool   { return ext == ".gif" }
func documentOriginalExt(ext string) bool {
	return ext == ".pdf" || ext == ".docx" || ext == ".xlsx"
}
func videoOriginalExt(ext string) bool { return media.VideoExtensions[ext] }

type attachmentOpenFailedMsg struct {
	err error
}

func openAttachmentCmd(path string) tea.Cmd {
	return openWithViewerCmd(path, func(err error) tea.Msg {
		return attachmentOpenFailedMsg{err: err}
	})
}

func attachmentFileExists(path string) bool {
	if path == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

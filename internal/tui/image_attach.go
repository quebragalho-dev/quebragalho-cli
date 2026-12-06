package tui

import (
	"bytes"
	"context"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/quebragalho-dev/quebragalho-cli/internal/imageinput"
	"github.com/quebragalho-dev/quebragalho-cli/internal/media"
	"github.com/quebragalho-dev/quebragalho-cli/internal/modelregistry"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
	"github.com/quebragalho-dev/quebragalho-cli/internal/termimage"
	_ "golang.org/x/image/webp"
)

const attachmentThumbnailMaxPixels = 16 << 20

var (
	tuiFFmpegGOOS   = runtime.GOOS
	tuiFFmpegGOARCH = runtime.GOARCH
)

var droppableImageExts = map[string]bool{
	".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true,
}

func droppedAttachmentPath(content, cwd string) (string, bool) {
	s := strings.TrimSpace(content)
	if s == "" || strings.ContainsAny(s, "\n\r") {
		return "", false // empty or multi-line: not a single dropped file
	}
	if len(s) >= 7 && strings.EqualFold(s[:7], "file://") {
		decoded, ok := imageinput.ClipboardFileURLToPath(s)
		if !ok {
			return "", false
		}
		s = decoded
	}
	if unq, quoted := stripMatchingQuotes(s); quoted {
		s = unq // a quoted path is literal — do not unescape inside it
	} else {
		s = unescapeDroppedPath(s)
	}
	if s == "" {
		return "", false
	}
	resolved := s
	if !filepath.IsAbs(resolved) {
		resolved = filepath.Join(cwd, resolved)
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.Mode().IsRegular() {
		return "", false
	}
	ext := strings.ToLower(filepath.Ext(s))
	if droppableImageExts[ext] || media.IsVideoPath(s) || ext == ".pdf" || imageinput.LooksLikeDocumentFile(s, cwd) {
		return s, true
	}
	return "", false
}

func unescapeDroppedPath(s string) string {
	if runtime.GOOS == "windows" {
		return s
	}
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func stripMatchingQuotes(s string) (string, bool) {
	if len(s) >= 2 {
		q := s[0]
		if (q == '"' || q == '\'') && s[len(s)-1] == q {
			return s[1 : len(s)-1], true
		}
	}
	return s, false
}

func (m model) modelSupportsVisionTUI() bool {
	trimmed := strings.TrimSpace(m.modelName)
	if trimmed == "" {
		return false
	}
	if entry, known := m.modelCatalog.Resolve(trimmed); known {
		return entry.Supports(modelregistry.ModelCapabilityVision)
	}
	for _, models := range m.modelPickerLiveByProvider {
		for _, dm := range models {
			if strings.EqualFold(strings.TrimSpace(dm.ID), trimmed) {
				if len(dm.InputModalities) == 0 {
					continue
				}
				for _, modality := range dm.InputModalities {
					if strings.EqualFold(strings.TrimSpace(modality), "image") {
						return true
					}
				}
				return false // found the model in discovered list, no image modality
			}
		}
	}
	return modelregistry.VisionCapableByName(trimmed)
}

func (m model) attachClipboardImage(data []byte, mediaType string) (model, tea.Cmd) {
	if !m.modelSupportsVisionTUI() {
		name := displayValue(m.modelName, "o modelo atual")
		return m.appendImageNotice("O modelo " + name + " não suporta imagens; imagem da área de transferência recusada."), nil
	}
	if len(data) > imageinput.MaxImageBytes {
		return m.appendImageNotice("A imagem da área de transferência passa do limite de 10 MiB."), nil
	}
	tempPath := ""
	if p, err := saveClipboardTempFile(data, clipboardMediaTypeExt(mediaType)); err == nil {
		tempPath = p
	}
	m.appendPendingImage(qgruntime.ImageBlock{MediaType: mediaType, Data: data}, "clipboard", tempPath, "")
	cmd := m.refreshPendingImageThumbnail()
	return m, cmd
}

func clipboardMediaTypeExt(mediaType string) string {
	switch mediaType {
	case "image/jpeg":
		return ".jpg"
	case "image/gif":
		return ".gif"
	case "image/webp":
		return ".webp"
	default:
		return ".png"
	}
}

func (m *model) appendPendingImage(block qgruntime.ImageBlock, label, tempPath, origin string) {
	m.pendingImages = append(m.pendingImages, block)
	m.pendingImageLabels = append(m.pendingImageLabels, label)
	m.pendingImageTemps = append(m.pendingImageTemps, tempPath)
	m.pendingImageOrigins = append(m.pendingImageOrigins, origin)
}

func attachmentOriginPath(path, cwd string) string {
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	if cwd != "" {
		return filepath.Join(cwd, path)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return path
	}
	return abs
}

func (m *model) discardPendingImageTemps() {
	for _, p := range m.pendingImageTemps {
		if p != "" {
			_ = os.Remove(p)
		}
	}
	m.pendingImageTemps = nil
}

func (m model) attachClipboardFiles(paths []string) (model, tea.Cmd) {
	attached := 0
	videoFailed := false
	var cmds []tea.Cmd
	for _, p := range paths {
		if media.IsVideoPath(p) || media.IsAnimatedGIFFile(p, m.cwd) {
			before := len(m.pendingImages)
			var cmd tea.Cmd
			m, cmd = m.handleVideoAttach(p)
			if cmd != nil {
				cmds = append(cmds, cmd)
			}
			if len(m.pendingImages) > before {
				attached++
			} else {
				videoFailed = true
			}
			continue
		}
		before := len(m.pendingImages) + len(m.pendingDocuments)
		if _, ok := droppedAttachmentPath(p, m.cwd); !ok {
			continue
		}
		var cmd tea.Cmd
		m, cmd = m.handleImageCommand(p)
		if cmd != nil {
			cmds = append(cmds, cmd)
		}
		if len(m.pendingImages)+len(m.pendingDocuments) > before {
			attached++
		}
	}
	switch {
	case attached > 0:
	case videoFailed:
	default:
		m = m.appendImageNotice("Nenhum arquivo copiado pôde ser anexado — o qg anexa imagens, PDFs e vídeos.")
	}
	if len(cmds) == 0 {
		return m, nil
	}
	return m, tea.Batch(cmds...)
}

func (m model) handleImageCommand(arg string) (model, tea.Cmd) {
	trimmed := strings.TrimSpace(arg)
	switch {
	case trimmed == "":
		return m.appendImageNotice("Usage: /image <path>  (image or PDF; or /image clear)"), nil
	case strings.EqualFold(trimmed, "clear"):
		m.discardPendingImageTemps()
		m.cancelPendingVideoExtractions()
		m.pendingImages = nil
		m.pendingImageLabels = nil
		m.pendingImageOrigins = nil
		m.attachmentThumbs = nil
		m.pendingDocuments = nil
		m.pendingVideoInfos = nil
		return m.appendImageNotice("Cleared pending attachments."), nil
	}

	if media.IsVideoPath(trimmed) || media.IsAnimatedGIFFile(trimmed, m.cwd) {
		return m.handleVideoAttach(trimmed)
	}

	if imageinput.IsProbablyDocumentPath(trimmed) || imageinput.LooksLikeDocumentFile(trimmed, m.cwd) {
		return m.handleDocumentAttach(trimmed)
	}

	if !m.modelSupportsVisionTUI() {
		name := displayValue(m.modelName, "o modelo atual")
		return m.appendImageNotice("O modelo " + name + " não suporta imagens; anexo recusado."), nil
	}

	block, err := imageinput.LoadFile(trimmed, m.cwd)
	if err != nil {
		return m.appendImageNotice(err.Error()), nil
	}

	m.appendPendingImage(block, filepath.Base(trimmed), "", attachmentOriginPath(trimmed, m.cwd))
	thumbCmd := m.refreshPendingImageThumbnail()
	return m, thumbCmd
}

type pendingDocument struct {
	label string
	text  string
	path  string
}

func (m model) handleDocumentAttach(path string) (model, tea.Cmd) {
	doc, err := imageinput.LoadDocument(path, m.cwd, imageinput.DocumentOptions{
		Vision: m.modelSupportsVisionTUI(),
	})
	if err != nil {
		return m.appendImageNotice(err.Error()), nil
	}

	label := filepath.Base(path)
	origin := attachmentOriginPath(path, m.cwd)
	if strings.TrimSpace(doc.Text) != "" {
		m.pendingDocuments = append(m.pendingDocuments, pendingDocument{label: label, text: doc.Text, path: origin})
	}
	for _, block := range doc.Images {
		m.appendPendingImage(block, label, "", origin)
	}
	cmd := m.refreshPendingImageThumbnail()
	return m, cmd
}

func (m model) blockWhileExtracting() (model, bool) {
	if _, ext, ok := m.newestPendingVideoExtraction(); ok {
		return m.appendSystemNotice(extractWaitNotice(ext.label)), true
	}
	return m, false
}

func extractWaitNotice(label string) string {
	return "Aguarde: extraindo quadros de " + label + "…"
}

type pendingVideoExtraction struct {
	label  string
	cancel context.CancelFunc
}

func (m model) newestPendingVideoExtraction() (uint64, pendingVideoExtraction, bool) {
	var best uint64
	var bestExt pendingVideoExtraction
	found := false
	for id, ext := range m.pendingVideoExtractions {
		if !found || id > best {
			best, bestExt, found = id, ext, true
		}
	}
	return best, bestExt, found
}

func (m *model) cancelPendingVideoExtractions() {
	for id, ext := range m.pendingVideoExtractions {
		ext.cancel()
		delete(m.pendingVideoExtractions, id)
	}
}

type pendingVideoInfo struct {
	label  string
	text   string
	frames int
	gif    bool
	source string
}

type videoFramesMsg struct {
	id       uint64
	label    string
	source   string
	frames   []media.Frame
	duration float64
	err      error
}

func extractVideoFramesCmd(ctx context.Context, path, cwd, ffmpegPath, ffprobePath string, id uint64) tea.Cmd {
	return func() tea.Msg {
		tctx, cancel := context.WithTimeout(ctx, media.VideoAttachTimeout)
		defer cancel()
		frames, duration, err := media.ExtractAttachmentFrames(tctx, ffmpegPath, ffprobePath, path, cwd, media.ExtractOptions{})
		return videoFramesMsg{id: id, label: filepath.Base(path), source: attachmentOriginPath(path, cwd), frames: frames, duration: duration, err: err}
	}
}

func (m model) handleVideoAttach(path string) (model, tea.Cmd) {
	if !m.modelSupportsVisionTUI() {
		return m.appendImageNotice("O modelo " + displayValue(m.modelName, "o modelo atual") + " não suporta imagens; anexo de vídeo recusado."), nil
	}
	label := filepath.Base(path)
	if media.IsVideoPath(path) {
		ffmpegPath, ffprobePath, ok := media.ResolveFFmpeg()
		if !ok {
			return m.appendImageNotice("ffmpeg não encontrado para extrair os quadros do vídeo. " + media.FFmpegMissingHint(tuiFFmpegGOOS, tuiFFmpegGOARCH) + "."), nil
		}
		m = m.showTransientNoticeInline("Extraindo quadros de "+label+"…", transientNoticeInfo)
		m.videoExtractSeq++
		id := m.videoExtractSeq
		ctx, cancel := context.WithCancel(context.Background())
		if m.pendingVideoExtractions == nil {
			m.pendingVideoExtractions = map[uint64]pendingVideoExtraction{}
		}
		m.pendingVideoExtractions[id] = pendingVideoExtraction{label: label, cancel: cancel}
		return m, extractVideoFramesCmd(ctx, path, m.cwd, ffmpegPath, ffprobePath, id)
	}
	frames, duration, err := media.ExtractAttachmentFrames(context.Background(), "", "", path, m.cwd, media.ExtractOptions{})
	if err != nil {
		return m.appendImageNotice(err.Error()), nil
	}
	return m.stageVideoFrames(label, attachmentOriginPath(path, m.cwd), frames, duration, true)
}

func (m model) stageVideoFrames(label, source string, frames []media.Frame, duration float64, animatedGIF bool) (model, tea.Cmd) {
	for _, frame := range frames {
		m.appendPendingImage(qgruntime.ImageBlock{MediaType: "image/jpeg", Data: frame.Data}, label, "", "")
	}
	m.pendingVideoInfos = append(m.pendingVideoInfos, pendingVideoInfo{
		label:  label,
		text:   media.SummarizeFrames(label, duration, frames),
		frames: len(frames),
		gif:    animatedGIF,
		source: source,
	})
	cmd := m.refreshPendingImageThumbnail()
	return m, cmd
}

func (m *model) consumePendingVideoPreamble() string {
	if !m.modelSupportsVisionTUI() {
		m.pendingVideoInfos = nil
		return ""
	}
	return m.consumePendingVideos()
}

func (m *model) consumePendingVideos() string {
	if len(m.pendingVideoInfos) == 0 {
		return ""
	}
	var b strings.Builder
	for _, info := range m.pendingVideoInfos {
		if info.frames <= 0 || strings.TrimSpace(info.text) == "" {
			continue
		}
		b.WriteString(info.text)
		b.WriteString("\n")
	}
	m.pendingVideoInfos = nil
	return b.String()
}

func (m *model) consumePendingDocuments() string {
	if len(m.pendingDocuments) == 0 {
		return ""
	}
	var b strings.Builder
	for _, doc := range m.pendingDocuments {
		b.WriteString("Attached document: ")
		b.WriteString(doc.label)
		b.WriteString("\n")
		b.WriteString(doc.text)
		b.WriteString("\n\n")
	}
	m.pendingDocuments = nil
	return b.String()
}

func (m model) appendImageNotice(text string) model {
	row := transcriptRow{
		kind: rowError,
		text: text,
	}
	m.transcript = appendTranscriptRow(m.transcript, row)
	return m
}

func (m model) removeLastAttachment() (model, tea.Cmd, bool) {
	if n := len(m.pendingDocuments); n > 0 {
		m.pendingDocuments = m.pendingDocuments[:n-1]
		return m, nil, true
	}
	if n := len(m.pendingVideoInfos); n > 0 {
		info := m.pendingVideoInfos[n-1]
		removed := 0
		for removed < info.frames && len(m.pendingImageLabels) > 0 && m.pendingImageLabels[len(m.pendingImageLabels)-1] == info.label {
			m.pendingImageLabels = m.pendingImageLabels[:len(m.pendingImageLabels)-1]
			if len(m.pendingImages) > 0 {
				m.pendingImages = m.pendingImages[:len(m.pendingImages)-1]
			}
			if len(m.pendingImageTemps) > 0 {
				m.pendingImageTemps = m.pendingImageTemps[:len(m.pendingImageTemps)-1]
			}
			if len(m.pendingImageOrigins) > 0 {
				m.pendingImageOrigins = m.pendingImageOrigins[:len(m.pendingImageOrigins)-1]
			}
			removed++
		}
		if removed > 0 {
			m.pendingVideoInfos = m.pendingVideoInfos[:n-1]
			cmd := m.refreshPendingImageThumbnail()
			return m, cmd, true
		}
	}
	if n := len(m.pendingImageLabels); n > 0 {
		if len(m.pendingImageTemps) == len(m.pendingImageLabels) && m.pendingImageTemps[n-1] != "" {
			_ = os.Remove(m.pendingImageTemps[n-1])
		}
		m.pendingImageLabels = m.pendingImageLabels[:n-1]
		if len(m.pendingImages) > 0 {
			m.pendingImages = m.pendingImages[:len(m.pendingImages)-1]
		}
		if len(m.pendingImageTemps) > 0 {
			m.pendingImageTemps = m.pendingImageTemps[:len(m.pendingImageTemps)-1]
		}
		if len(m.pendingImageOrigins) > 0 {
			m.pendingImageOrigins = m.pendingImageOrigins[:len(m.pendingImageOrigins)-1]
		}
		cmd := m.refreshPendingImageThumbnail()
		return m, cmd, true
	}
	if id, ext, ok := m.newestPendingVideoExtraction(); ok {
		ext.cancel()
		delete(m.pendingVideoExtractions, id)
		m = m.showTransientNoticeInline("Extração de vídeo cancelada: "+ext.label, transientNoticeInfo)
		return m, nil, true
	}
	return m, nil, false
}

type attachmentThumbKey struct {
	data *byte
	size int
}

func attachmentKeyOf(block qgruntime.ImageBlock) (attachmentThumbKey, bool) {
	if len(block.Data) == 0 {
		return attachmentThumbKey{}, false
	}
	return attachmentThumbKey{data: &block.Data[0], size: len(block.Data)}, true
}

type attachmentThumb struct {
	anim  *termimage.Animation
	ready bool
}

type attachmentThumbnailMsg struct {
	key  attachmentThumbKey
	anim *termimage.Animation
}

var decodeAttachmentThumbnail = attachmentThumbnail

func thumbnailDecodeCmd(key attachmentThumbKey, block qgruntime.ImageBlock) tea.Cmd {
	return func() tea.Msg {
		anim, _ := decodeAttachmentThumbnail(block)
		return attachmentThumbnailMsg{key: key, anim: anim}
	}
}

func (m model) pendingThumbnail(index int) *termimage.Animation {
	if index < 0 || index >= len(m.pendingImages) {
		return nil
	}
	key, ok := attachmentKeyOf(m.pendingImages[index])
	if !ok {
		return nil
	}
	return m.attachmentThumbs[key].anim
}

func (m *model) refreshPendingImageThumbnail() tea.Cmd {
	previous := m.attachmentThumbs
	next := make(map[attachmentThumbKey]attachmentThumb, len(previous))
	for _, block := range m.lastImages {
		if key, ok := attachmentKeyOf(block); ok && previous[key].ready {
			next[key] = previous[key]
		}
	}
	var cmds []tea.Cmd
	for index, block := range m.pendingImages {
		key, ok := attachmentKeyOf(block)
		if !ok {
			continue
		}
		if thumb, seen := previous[key]; seen {
			next[key] = thumb
			continue
		}
		if index < attachmentPreviewMaxImages {
			next[key] = attachmentThumb{}
			cmds = append(cmds, thumbnailDecodeCmd(key, block))
		}
	}
	m.attachmentThumbs = next
	return tea.Batch(cmds...)
}

func (m model) storeAttachmentThumbnail(msg attachmentThumbnailMsg) model {
	thumb, requested := m.attachmentThumbs[msg.key]
	if !requested || thumb.ready {
		return m
	}
	next := maps.Clone(m.attachmentThumbs)
	if m.hasPendingImage(msg.key) {
		next[msg.key] = attachmentThumb{anim: msg.anim, ready: true}
	} else {
		delete(next, msg.key)
	}
	m.attachmentThumbs = next
	return m
}

func (m model) hasPendingImage(key attachmentThumbKey) bool {
	for _, block := range m.pendingImages {
		if k, ok := attachmentKeyOf(block); ok && k == key {
			return true
		}
	}
	return false
}

func attachmentThumbnail(block qgruntime.ImageBlock) (*termimage.Animation, error) {
	config, _, err := image.DecodeConfig(bytes.NewReader(block.Data))
	if err != nil {
		return nil, err
	}
	if config.Width < 1 || config.Height < 1 || config.Width > attachmentThumbnailMaxPixels/config.Height {
		return nil, fmt.Errorf("image is too large for an inline thumbnail")
	}
	decoded, _, err := image.Decode(bytes.NewReader(block.Data))
	if err != nil {
		return nil, err
	}
	return termimage.ThumbnailAnimation(termimage.ShrinkToFit(decoded, attachmentThumbnailMaxWidth, attachmentThumbnailMaxHeight))
}

func (m model) visionDropWarning() string {
	if len(m.pendingImages) == 0 || m.modelSupportsVisionTUI() {
		return ""
	}
	return fmt.Sprintf("⚠ %d imagem(ns) na fila serão descartadas — %s não tem suporte a visão.",
		len(m.pendingImages), displayValue(m.modelName, "o modelo atual"))
}

func renderAttachmentChips(imageLabels []string, docs []pendingDocument, videos []pendingVideoInfo) string {
	chips := attachmentChipList(imageLabels, docs, videos)
	texts := make([]string, len(chips))
	for i, chip := range chips {
		texts[i] = chip.text
	}
	return strings.Join(texts, " ")
}

type attachmentChipKind int

const (
	attachmentChipImage attachmentChipKind = iota
	attachmentChipVideo
	attachmentChipDocument
)

type attachmentChip struct {
	text   string
	kind   attachmentChipKind
	index  int
	first  int
	images int
}

func attachmentChipList(imageLabels []string, docs []pendingDocument, videos []pendingVideoInfo) []attachmentChip {
	chips := make([]attachmentChip, 0, len(imageLabels)+len(docs)+len(videos))
	imageNum, videoNum, gifNum := 0, 0, 0
	nextVideo := 0
	index := 0
	for index < len(imageLabels) {
		if nextVideo < len(videos) && videos[nextVideo].frames > 0 &&
			hasVideoRun(imageLabels, index, videos[nextVideo]) {
			info := videos[nextVideo]
			chip := attachmentChip{kind: attachmentChipVideo, index: nextVideo, first: index, images: info.frames}
			if info.gif {
				gifNum++
				chip.text = fmt.Sprintf("[GIF #%d · %s]", gifNum, quadroLabel(info.frames))
			} else {
				videoNum++
				chip.text = fmt.Sprintf("[Vídeo #%d · %s]", videoNum, quadroLabel(info.frames))
			}
			chips = append(chips, chip)
			index += info.frames
			nextVideo++
			continue
		}
		imageNum++
		chips = append(chips, attachmentChip{
			text: fmt.Sprintf("[Image #%d]", imageNum), kind: attachmentChipImage,
			index: index, first: index, images: 1,
		})
		index++
	}
	for i := range docs {
		chips = append(chips, attachmentChip{text: fmt.Sprintf("[Doc #%d]", i+1), kind: attachmentChipDocument, index: i})
	}
	return chips
}

func hasVideoRun(imageLabels []string, start int, info pendingVideoInfo) bool {
	if info.frames <= 0 || start+info.frames > len(imageLabels) {
		return false
	}
	for _, label := range imageLabels[start : start+info.frames] {
		if label != info.label {
			return false
		}
	}
	return true
}

func quadroLabel(frames int) string {
	if frames == 1 {
		return "1 quadro"
	}
	return fmt.Sprintf("%d quadros", frames)
}

func pendingVideoFrameCount(videos []pendingVideoInfo) int {
	total := 0
	for _, info := range videos {
		if info.frames > 0 {
			total += info.frames
		}
	}
	return total
}

func pendingVideoSummaries(videos []pendingVideoInfo) []videoAttachmentSummary {
	var out []videoAttachmentSummary
	for _, info := range videos {
		if info.frames <= 0 {
			continue
		}
		out = append(out, videoAttachmentSummary{frames: info.frames, gif: info.gif})
	}
	return out
}

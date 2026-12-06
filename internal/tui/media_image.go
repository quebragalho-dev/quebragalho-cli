package tui

import (
	"bytes"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/quebragalho-dev/quebragalho-cli/internal/imageinput"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
	"github.com/quebragalho-dev/quebragalho-cli/internal/termimage"
	"github.com/quebragalho-dev/quebragalho-cli/internal/tools"
)

const (
	mediaImageSlots      = 4
	mediaImageIDBase     = uint32(0xC1E0)
	mediaImageMaxRows    = 12
	mediaImageMaxCols    = 30
	mediaImageMinWidth   = 40
	mediaImageMaxPixelsW = mediaImageMaxCols * 18
	mediaImageMaxPixelsH = mediaImageMaxRows * 36
	mediaImageMaxPixels  = 16 << 20
)

func mediaPreviewImageIDs() []uint32 {
	ids := make([]uint32, mediaImageSlots)
	for index := range ids {
		ids[index] = mediaImageIDBase + uint32(index)
	}
	return ids
}

func (m model) mediaImagesSupported() bool {
	for _, renderer := range m.mediaRenderers {
		if renderer != nil && renderer.Support().Supported() {
			return true
		}
	}
	return false
}

func mediaThumbnailFromBytes(data []byte) (*termimage.Animation, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("imagem vazia")
	}
	if len(data) > imageinput.MaxImageBytes {
		return nil, fmt.Errorf("imagem maior que o limite de %d bytes", imageinput.MaxImageBytes)
	}
	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("não foi possível ler a imagem: %v", err)
	}
	if config.Width < 1 || config.Height < 1 || config.Width > mediaImageMaxPixels/config.Height {
		return nil, fmt.Errorf("imagem grande demais para a miniatura")
	}
	decoded, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("não foi possível decodificar a imagem: %v", err)
	}
	return termimage.ThumbnailAnimation(termimage.ShrinkToFit(decoded, mediaImageMaxPixelsW, mediaImageMaxPixelsH))
}

func mediaThumbnailFileBytes(workspaceRoot, relPath string) ([]byte, error) {
	cleaned := filepath.Clean(strings.TrimSpace(relPath))
	if cleaned == "" || cleaned == "." || filepath.IsAbs(cleaned) {
		return nil, fmt.Errorf("caminho de mídia fora do workspace: %q", relPath)
	}
	if cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, `..\`) {
		return nil, fmt.Errorf("caminho de mídia fora do workspace: %q", relPath)
	}
	root, err := os.OpenRoot(strings.TrimSpace(workspaceRoot))
	if err != nil {
		return nil, fmt.Errorf("não foi possível abrir a pasta de trabalho: %v", err)
	}
	defer func() { _ = root.Close() }()
	file, err := root.Open(cleaned)
	if err != nil {
		return nil, fmt.Errorf("não foi possível abrir a imagem salva: %v", err)
	}
	defer func() { _ = file.Close() }()
	if info, err := file.Stat(); err == nil {
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("a imagem salva não é um arquivo regular: %q", cleaned)
		}
		if info.Size() > imageinput.MaxImageBytes {
			return nil, fmt.Errorf("imagem maior que o limite de %d bytes", imageinput.MaxImageBytes)
		}
	}
	data, err := io.ReadAll(io.LimitReader(file, imageinput.MaxImageBytes+1))
	if err != nil {
		return nil, fmt.Errorf("não foi possível ler a imagem salva: %v", err)
	}
	if len(data) > imageinput.MaxImageBytes {
		return nil, fmt.Errorf("imagem maior que o limite de %d bytes", imageinput.MaxImageBytes)
	}
	return data, nil
}

func mediaImageRow(mediaID string, runID int, toolName string, status tools.Status, meta map[string]string, images []qgruntime.ImageBlock, workspaceRoot string) (transcriptRow, bool) {
	if toolName != tools.GenerateImageToolName || status != tools.StatusOK {
		return transcriptRow{}, false
	}
	if _, ok := mediaCaptionFromMeta(meta); !ok {
		return transcriptRow{}, false
	}
	var data []byte
	if len(images) > 0 && len(images[0].Data) > 0 {
		data = images[0].Data
	} else {
		loaded, err := mediaThumbnailFileBytes(workspaceRoot, meta[tools.MediaPathMetaKey])
		if err != nil {
			return transcriptRow{}, false
		}
		data = loaded
	}
	anim, err := mediaThumbnailFromBytes(data)
	if err != nil {
		return transcriptRow{}, false
	}
	return transcriptRow{
		kind:       rowMediaImage,
		id:         mediaID,
		tool:       toolName,
		runID:      runID,
		mediaImage: anim,
	}, true
}

func (m model) mediaImageBlock(anim *termimage.Animation, width int) (cols, rows int, ok bool) {
	if anim == nil || !m.altScreen || !m.mediaImagesSupported() {
		return 0, 0, false
	}
	if width < mediaImageMinWidth {
		return 0, 0, false
	}
	frame := anim.Frame(termimage.Idle, 0)
	if frame == nil {
		return 0, 0, false
	}
	bounds := frame.Bounds()
	imgW, imgH := bounds.Dx(), bounds.Dy()
	if imgW < 1 || imgH < 1 {
		return 0, 0, false
	}
	const cellW, cellH = 18.0, 36.0
	colsF := float64(imgW) / cellW
	rowsF := float64(imgH) / cellH
	scale := 1.0
	if colsF > mediaImageMaxCols {
		scale = math.Min(scale, mediaImageMaxCols/colsF)
	}
	if rowsF > mediaImageMaxRows {
		scale = math.Min(scale, mediaImageMaxRows/rowsF)
	}
	cols = maxInt(1, int(math.Round(colsF*scale)))
	rows = maxInt(1, int(math.Round(rowsF*scale)))
	if avail := width - 4; cols > avail {
		if avail < 8 {
			return 0, 0, false
		}
		shrink := float64(avail) / float64(cols)
		cols = avail
		rows = maxInt(1, int(math.Round(float64(rows)*shrink)))
	}
	return cols, rows, true
}

func (m model) renderMediaImageRow(row transcriptRow, width int) string {
	cols, rows, ok := m.mediaImageBlock(row.mediaImage, width)
	if !ok {
		return ""
	}
	blank := strings.Repeat(" ", cols)
	lines := make([]string, rows)
	for index := range lines {
		lines[index] = blank
	}
	return strings.Join(lines, "\n")
}

func (m model) placeMediaDraws(width int, frame transcriptFrameLayout, items []transcriptBodyItem, metrics transcriptBodyLayout, window transcriptViewportWindow, overlay string) {
	for _, renderer := range m.mediaRenderers {
		if renderer != nil {
			renderer.Set(nil)
		}
	}
	if m.subchat.active || m.fileView.active || !m.altScreen || !m.mediaImagesSupported() {
		return
	}
	if strings.TrimSpace(overlay) != "" {
		return
	}
	slot := 0
	for _, draw := range m.mediaImageDraws(width, frame, items, metrics, window) {
		if slot >= len(m.mediaRenderers) {
			break
		}
		if renderer := m.mediaRenderers[slot]; renderer != nil {
			draw.ID = mediaImageIDBase + uint32(slot)
			renderer.Set(draw)
		}
		slot++
	}
}

func (m model) mediaImageDraws(width int, frame transcriptFrameLayout, items []transcriptBodyItem, metrics transcriptBodyLayout, window transcriptViewportWindow) []*termimage.ImageDraw {
	var draws []*termimage.ImageDraw
	count := minInt(len(items), metrics.spanCount())
	for index := 0; index < count && len(draws) < mediaImageSlots; index++ {
		span := metrics.spanAt(index)
		if span.startY < window.start || span.startY+span.height > window.end {
			continue
		}
		item := items[index]
		if item.kind != transcriptBodyItemRow || item.rowIndex < 0 || item.rowIndex >= len(m.transcript) {
			continue
		}
		row := m.transcript[item.rowIndex]
		if row.kind != rowMediaImage || row.mediaImage == nil {
			continue
		}
		cols, rows, ok := m.mediaImageBlock(row.mediaImage, width)
		if !ok {
			continue
		}
		draws = append(draws, &termimage.ImageDraw{
			Animation:    row.mediaImage,
			State:        termimage.Idle,
			X:            2,
			Y:            len(frame.headerLines) + (span.startY - window.start),
			Columns:      cols,
			Rows:         rows,
			HeightPixels: rows * 16,
		})
	}
	return draws
}

func withMediaImageRows(rows []transcriptRow, cwd string) []transcriptRow {
	out := make([]transcriptRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, row)
		if row.kind != rowToolResult || row.tool != tools.GenerateImageToolName || row.status != tools.StatusOK {
			continue
		}
		mediaRow, ok := mediaImageRow(row.id+"/img", row.runID, row.tool, row.status, row.meta, nil, cwd)
		if !ok {
			continue
		}
		out = append(out, mediaRow)
	}
	return out
}

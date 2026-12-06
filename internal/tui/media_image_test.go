package tui

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/quebragalho-dev/quebragalho-cli/internal/agent"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
	"github.com/quebragalho-dev/quebragalho-cli/internal/termimage"
	"github.com/quebragalho-dev/quebragalho-cli/internal/tools"
)

func testSizedPNGBytes(t *testing.T, width, height int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			img.Set(x, y, color.NRGBA{R: uint8(x % 256), G: uint8(y % 256), B: 128, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

func mediaTestMeta() map[string]string {
	return map[string]string{
		tools.MediaPathMetaKey:    "qg-media/20261204-120301-cena.png",
		tools.MediaModelMetaKey:   "GPT Image 2.6",
		tools.MediaCostBRLMetaKey: "0.42",
	}
}

func kittyImageModel() model {
	m := newModel(context.Background(), Options{})
	m.altScreen = true
	m.mediaRenderers = []*termimage.ImageRenderer{
		termimage.NewImageRenderer(termimage.ImageSupport{Protocol: termimage.ImageProtocolKitty}),
	}
	return m
}

func newModelForMediaTest() model {
	return newModel(context.Background(), Options{})
}

func TestMediaImageRowFromLiveBytes(t *testing.T) {
	data := testSizedPNGBytes(t, 64, 32)
	result := agent.ToolResult{
		ToolCallID: "call-media",
		Name:       tools.GenerateImageToolName,
		Status:     tools.StatusOK,
		Meta:       mediaTestMeta(),
		Images:     []qgruntime.ImageBlock{{MediaType: "image/png", Data: data}},
	}
	row, ok := mediaImageRow(result.ToolCallID+"/img", 7, result.Name, result.Status, result.Meta, result.Images, t.TempDir())
	if !ok {
		t.Fatal("expected a thumbnail row from live bytes")
	}
	if row.kind != rowMediaImage || row.mediaImage == nil {
		t.Fatalf("row = %#v, want media row with animation", row)
	}
	if row.runID != 7 || row.tool != tools.GenerateImageToolName {
		t.Fatalf("row = %#v, want run and tool carried", row)
	}
}

func TestMediaImageRowGeometryKeepsAspect(t *testing.T) {
	m := kittyImageModel()
	anim, err := mediaThumbnailFromBytes(testSizedPNGBytes(t, 64, 32))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	cols, rows, ok := m.mediaImageBlock(anim, 100)
	if !ok {
		t.Fatal("expected geometry for supported terminal")
	}
	if cols != 4 || rows != 1 {
		t.Fatalf("geometry = %dx%d, want 4x1 (aspect kept)", cols, rows)
	}
	anim, err = mediaThumbnailFromBytes(testSizedPNGBytes(t, 30, 300))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	_, rows, ok = m.mediaImageBlock(anim, 100)
	if !ok || rows > mediaImageMaxRows {
		t.Fatalf("rows = %d, ok = %v; want at most %d", rows, ok, mediaImageMaxRows)
	}
}

func TestMediaImageCaptionOnlyWithoutSupport(t *testing.T) {
	m := newModelForMediaTest()
	m.altScreen = true
	anim, err := mediaThumbnailFromBytes(testSizedPNGBytes(t, 64, 32))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if _, _, ok := m.mediaImageBlock(anim, 100); ok {
		t.Fatal("geometry must fail without image support")
	}
	row := transcriptRow{kind: rowMediaImage, id: "x/img", mediaImage: anim}
	if got := m.renderMediaImageRow(row, 100); got != "" {
		t.Fatalf("rendered %q without support, want empty", got)
	}
}

func TestMediaImageRenderBlankBlock(t *testing.T) {
	m := kittyImageModel()
	anim, err := mediaThumbnailFromBytes(testSizedPNGBytes(t, 64, 32))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	row := transcriptRow{kind: rowMediaImage, id: "x/img", mediaImage: anim}
	got := m.renderMediaImageRow(row, 100)
	lines := strings.Split(got, "\n")
	if len(lines) != 1 || strings.TrimSpace(strings.Join(lines, "")) != "" {
		t.Fatalf("rendered %q, want one blank line", got)
	}
	if lipgloss.Width(lines[0]) != 4 {
		t.Fatalf("blank width = %d, want the 4 thumbnail columns", lipgloss.Width(lines[0]))
	}
}

func TestMediaImageRowRejected(t *testing.T) {
	data := testSizedPNGBytes(t, 16, 16)
	good := mediaTestMeta()
	cases := map[string]struct {
		tool   string
		status tools.Status
		meta   map[string]string
		images []qgruntime.ImageBlock
		cwd    string
	}{
		"other tool":       {tool: "view_image", status: tools.StatusOK, meta: good, images: []qgruntime.ImageBlock{{MediaType: "image/png", Data: data}}, cwd: t.TempDir()},
		"error result":     {tool: tools.GenerateImageToolName, status: tools.StatusError, meta: good, images: []qgruntime.ImageBlock{{MediaType: "image/png", Data: data}}, cwd: t.TempDir()},
		"no meta path":     {tool: tools.GenerateImageToolName, status: tools.StatusOK, meta: map[string]string{tools.MediaModelMetaKey: "m"}, images: []qgruntime.ImageBlock{{MediaType: "image/png", Data: data}}, cwd: t.TempDir()},
		"bad bytes":        {tool: tools.GenerateImageToolName, status: tools.StatusOK, meta: good, images: []qgruntime.ImageBlock{{MediaType: "image/png", Data: []byte("not an image")}}, cwd: t.TempDir()},
		"oversized":        {tool: tools.GenerateImageToolName, status: tools.StatusOK, meta: good, images: []qgruntime.ImageBlock{{MediaType: "image/png", Data: bytes.Repeat([]byte{1}, 11<<20)}}, cwd: t.TempDir()},
		"no bytes no file": {tool: tools.GenerateImageToolName, status: tools.StatusOK, meta: good, cwd: t.TempDir()},
	}
	for name, tc := range cases {
		if _, ok := mediaImageRow("id/img", 1, tc.tool, tc.status, tc.meta, tc.images, tc.cwd); ok {
			t.Fatalf("%s: unexpectedly built a thumbnail row", name)
		}
	}
}

func TestMediaImageResumeFromWorkspaceFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "qg-media"), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	rel := filepath.Join("qg-media", "20261204-120301-cena.png")
	if err := os.WriteFile(filepath.Join(dir, rel), testSizedPNGBytes(t, 48, 24), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	rows := []transcriptRow{{
		kind: rowToolResult, id: "call-1", tool: tools.GenerateImageToolName,
		status: tools.StatusOK, meta: map[string]string{
			tools.MediaPathMetaKey: rel, tools.MediaModelMetaKey: "GPT Image 2.6",
		},
	}}
	out := withMediaImageRows(rows, dir)
	if len(out) != 2 || out[1].kind != rowMediaImage || out[1].mediaImage == nil {
		t.Fatalf("resume rows = %#v, want tool row + thumbnail", out)
	}
	if out[1].id != "call-1/img" {
		t.Fatalf("media id = %q, want derived from tool row", out[1].id)
	}
}

func TestMediaImageResumeMissingFileIsCaptionOnly(t *testing.T) {
	dir := t.TempDir()
	rows := []transcriptRow{{
		kind: rowToolResult, id: "call-1", tool: tools.GenerateImageToolName,
		status: tools.StatusOK, meta: map[string]string{tools.MediaPathMetaKey: "qg-media/sumiu.png"},
	}}
	if out := withMediaImageRows(rows, dir); len(out) != 1 {
		t.Fatalf("missing file must stay caption-only, got %#v", out)
	}
}

func TestMediaImageResumeRefusesOutsideWorkspace(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(dir, "fora.png")
	if err := os.WriteFile(outside, testSizedPNGBytes(t, 16, 16), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	cases := map[string]string{
		"absolute": filepath.Join(dir, "fora.png"),
		"dotdot":   "../fora.png",
	}
	for name, path := range cases {
		rows := []transcriptRow{{
			kind: rowToolResult, id: "call-1", tool: tools.GenerateImageToolName,
			status: tools.StatusOK, meta: map[string]string{tools.MediaPathMetaKey: path},
		}}
		if out := withMediaImageRows(rows, dir); len(out) != 1 {
			t.Fatalf("%s path must stay caption-only, got %#v", name, out)
		}
	}
}

func TestMediaImageResumeRefusesEscapingSymlink(t *testing.T) {
	dir := t.TempDir()
	workspace := filepath.Join(dir, "ws")
	if err := os.MkdirAll(filepath.Join(workspace, "qg-media"), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	secret := filepath.Join(dir, "segredo.png")
	if err := os.WriteFile(secret, testSizedPNGBytes(t, 16, 16), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if err := os.Symlink(secret, filepath.Join(workspace, "qg-media", "saida.png")); err != nil {
		t.Skipf("symlinks indisponíveis: %v", err)
	}
	rows := []transcriptRow{{
		kind: rowToolResult, id: "call-1", tool: tools.GenerateImageToolName,
		status: tools.StatusOK, meta: map[string]string{tools.MediaPathMetaKey: "qg-media/saida.png"},
	}}
	if out := withMediaImageRows(rows, workspace); len(out) != 1 {
		t.Fatalf("escaping symlink must stay caption-only, got %#v", out)
	}
}

func TestMediaImageSkipsVideoResults(t *testing.T) {
	data := testSizedPNGBytes(t, 16, 16)
	rows := []transcriptRow{{
		kind: rowToolResult, id: "call-9", tool: "generate_video",
		status: tools.StatusOK, meta: map[string]string{
			tools.MediaPathMetaKey: "qg-media/v.mp4", tools.MediaModelMetaKey: "Veo",
		},
	}}
	if out := withMediaImageRows(rows, t.TempDir()); len(out) != 1 {
		t.Fatalf("video results never gain thumbnails, got %#v", out)
	}
	if _, ok := mediaImageRow("x", 1, "generate_video", tools.StatusOK, rows[0].meta, []qgruntime.ImageBlock{{MediaType: "image/png", Data: data}}, t.TempDir()); ok {
		t.Fatal("video tool must not build a thumbnail row")
	}
}

func TestMediaImageDrawGeometry(t *testing.T) {
	m := kittyImageModel()
	m.height = 24
	anim, err := mediaThumbnailFromBytes(testSizedPNGBytes(t, 64, 32))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	m.transcript = []transcriptRow{
		{kind: rowToolResult, id: "call-1", tool: tools.GenerateImageToolName, text: "tool result", detail: "Imagem salva em x"},
		{kind: rowMediaImage, id: "call-1/img", mediaImage: anim},
	}
	width := 100
	items := m.transcriptBodyItems(width, "", false)
	metrics := measureTranscriptBodyItems(items, m.transcriptBodyHeights)
	frame := m.scrollableTranscriptFrame("HDR", "FTR")
	window := transcriptViewportForLayout(metrics, frame, 0).window()
	draws := m.mediaImageDraws(width, frame, items, metrics, window)
	if len(draws) != 1 {
		t.Fatalf("draws = %d, want exactly the media row", len(draws))
	}
	draw := draws[0]
	if draw.Y <= len(frame.headerLines) {
		t.Fatalf("draw Y = %d, want below the tool card", draw.Y)
	}
	if draw.Columns != 4 || draw.Rows != 1 {
		t.Fatalf("draw = %dx%d, want 4x1", draw.Columns, draw.Rows)
	}
	windowPast := transcriptViewportWindow{start: metrics.totalLines(), end: metrics.totalLines() + 10}
	if draws := m.mediaImageDraws(width, frame, items, metrics, windowPast); len(draws) != 0 {
		t.Fatalf("scrolled-past draws = %d, want none", len(draws))
	}
}

func TestMediaImageRowDedupesLikeToolRows(t *testing.T) {
	anim, err := mediaThumbnailFromBytes(testSizedPNGBytes(t, 8, 8))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	row := transcriptRow{kind: rowMediaImage, id: "call-1/img", runID: 3, mediaImage: anim}
	rows := appendTranscriptRow(nil, row)
	if rows = appendTranscriptRowsDedup(rows, []transcriptRow{row}); len(rows) != 1 {
		t.Fatalf("media row duplicated on reconcile: %#v", rows)
	}
}

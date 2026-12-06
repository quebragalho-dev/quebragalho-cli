package tui

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

func TestTypedPathBurstAttachesImage(t *testing.T) {
	dir := t.TempDir()
	img := writeTestPNG(t, dir, "Captura de Tela teste.png")
	m := newModel(context.Background(), Options{Cwd: dir, ModelName: "muse-spark-1.3-contributor"})

	next, cmd := typeBurst(m, img, time.Unix(100, 0))
	if len(next.pendingImages) != 0 {
		t.Fatalf("anexou no meio da rajada: %d pendentes", len(next.pendingImages))
	}
	if next.composerValue() != img {
		t.Fatalf("o texto da rajada deveria estar no composer, veio %q", next.composerValue())
	}
	check := typedPathCheckOf(t, cmd)

	checked, _ := next.Update(check)
	attached := checked.(model)
	if len(attached.pendingImages) != 1 {
		t.Fatalf("rajada com caminho de PNG deveria anexar, pendentes = %d", len(attached.pendingImages))
	}
	if attached.composerValue() != "" {
		t.Fatalf("o composer deveria ficar limpo depois do anexo, veio %q", attached.composerValue())
	}
	if chips := renderAttachmentChips(attached.pendingImageLabels, attached.pendingDocuments, attached.pendingVideoInfos); !strings.Contains(chips, "[Image #1]") {
		t.Fatalf("sem chip de prévia: %q", chips)
	}
}

func TestTypedPathWithHumanPaceStaysText(t *testing.T) {
	dir := t.TempDir()
	img := writeTestPNG(t, dir, "Captura de Tela teste.png")
	m := newModel(context.Background(), Options{Cwd: dir, ModelName: "muse-spark-1.3-contributor"})

	now := time.Unix(100, 0)
	m.now = func() time.Time { return now }
	var cmd tea.Cmd
	for _, r := range img {
		var next tea.Model
		next, cmd = m.Update(testKeyText(string(r)))
		m = next.(model)
		now = now.Add(120 * time.Millisecond)
	}
	if _, ok := typedPathCheckOfOK(cmd); ok {
		t.Fatal("digitação lenta não deveria agendar a checagem de caminho")
	}
	if len(m.pendingImages) != 0 {
		t.Fatalf("digitação lenta virou anexo: %d pendentes", len(m.pendingImages))
	}
	if m.composerValue() != img {
		t.Fatalf("composer = %q, want o caminho digitado", m.composerValue())
	}
}

func TestPlainTextBurstStaysText(t *testing.T) {
	dir := t.TempDir()
	m := newModel(context.Background(), Options{Cwd: dir, ModelName: "muse-spark-1.3-contributor"})

	next, cmd := typeBurst(m, "corrige o bug do login", time.Unix(100, 0))
	if check, ok := typedPathCheckOfOK(cmd); ok {
		checked, _ := next.Update(check)
		next = checked.(model)
	}
	if next.composerValue() != "corrige o bug do login" {
		t.Fatalf("composer = %q", next.composerValue())
	}
	if len(next.pendingImages) != 0 || len(next.pendingDocuments) != 0 {
		t.Fatal("texto comum virou anexo")
	}
}

func TestTypedPathBurstWithoutExistingFileStaysText(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "nao existe.png")
	m := newModel(context.Background(), Options{Cwd: dir, ModelName: "muse-spark-1.3-contributor"})

	next, cmd := typeBurst(m, missing, time.Unix(100, 0))
	if check, ok := typedPathCheckOfOK(cmd); ok {
		checked, _ := next.Update(check)
		next = checked.(model)
	}
	if next.composerValue() != missing {
		t.Fatalf("composer = %q, want o caminho colado", next.composerValue())
	}
	if len(next.pendingImages) != 0 {
		t.Fatal("caminho inexistente virou anexo")
	}
}

func TestTypedPathBurstAttachesPDF(t *testing.T) {
	dir := t.TempDir()
	doc := writeTestPDF(t, dir, "relatorio.pdf", "conteúdo do relatório")
	m := newModel(context.Background(), Options{Cwd: dir, ModelName: "muse-spark-1.3-contributor"})

	next, cmd := typeBurst(m, doc, time.Unix(100, 0))
	check := typedPathCheckOf(t, cmd)
	checked, _ := next.Update(check)
	attached := checked.(model)
	if len(attached.pendingDocuments) != 1 {
		t.Fatalf("PDF colado como rajada deveria anexar, documentos = %d", len(attached.pendingDocuments))
	}
	if attached.composerValue() != "" {
		t.Fatalf("composer deveria ficar limpo, veio %q", attached.composerValue())
	}
}

func TestTypedPathCheckFiresAfterTheDelay(t *testing.T) {
	dir := t.TempDir()
	img := writeTestPNG(t, dir, "print.png")
	m := newModel(context.Background(), Options{Cwd: dir, ModelName: "muse-spark-1.3-contributor"})

	next, cmd := typeBurst(m, img, time.Unix(100, 0))
	check := typedPathCheckOf(t, cmd)

	later := next.typedPathLastAt.Add(typedPathCheckDelay + 5*time.Second)
	next.now = func() time.Time { return later }

	checked, _ := next.Update(check)
	attached := checked.(model)
	if len(attached.pendingImages) != 1 {
		t.Fatalf("a checagem adiada deveria anexar mesmo rodando depois do atraso, pendentes = %d", len(attached.pendingImages))
	}
	if attached.composerValue() != "" {
		t.Fatalf("composer deveria ficar limpo, veio %q", attached.composerValue())
	}
}

func TestTypedPathCheckCancelledByLaterKey(t *testing.T) {
	dir := t.TempDir()
	img := writeTestPNG(t, dir, "print.png")
	m := newModel(context.Background(), Options{Cwd: dir, ModelName: "muse-spark-1.3-contributor"})

	next, cmd := typeBurst(m, img, time.Unix(100, 0))
	check := typedPathCheckOf(t, cmd)

	now := time.Unix(100, 0).Add(5 * time.Millisecond)
	next.now = func() time.Time { return now }
	typed, _ := next.Update(testKeyText("x"))
	next = typed.(model)

	checked, _ := next.Update(check)
	after := checked.(model)
	if len(after.pendingImages) != 0 {
		t.Fatal("tecla posterior à rajada deveria cancelar a checagem")
	}
	if after.composerValue() != img+"x" {
		t.Fatalf("composer = %q, want o caminho mais o caractere", after.composerValue())
	}
}

func typeBurst(m model, text string, at time.Time) (model, tea.Cmd) {
	now := at
	m.now = func() time.Time { return now }
	var cmd tea.Cmd
	for i, r := range text {
		if i > 0 {
			now = now.Add(2 * time.Millisecond)
		}
		var next tea.Model
		next, cmd = m.Update(testKeyText(string(r)))
		m = next.(model)
	}
	return m, cmd
}

func typedPathCheckOfOK(cmd tea.Cmd) (typedPathCheckMsg, bool) {
	if cmd == nil {
		return typedPathCheckMsg{}, false
	}
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, sub := range batch {
			if check, ok := typedPathCheckOfOK(sub); ok {
				return check, true
			}
		}
		return typedPathCheckMsg{}, false
	}
	check, ok := msg.(typedPathCheckMsg)
	return check, ok
}
func typedPathCheckOf(t *testing.T, cmd tea.Cmd) typedPathCheckMsg {
	t.Helper()
	check, ok := typedPathCheckOfOK(cmd)
	if !ok {
		t.Fatal("a rajada de um caminho deveria agendar a checagem adiada")
	}
	return check
}

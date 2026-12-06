package tui

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type tuiOfficeZipEntry struct {
	name string
	body string
}

func buildTUIOfficeZip(t *testing.T, entries []tuiOfficeZipEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, entry := range entries {
		w, err := zw.Create(entry.name)
		if err != nil {
			t.Fatalf("create %s: %v", entry.name, err)
		}
		if _, err := w.Write([]byte(entry.body)); err != nil {
			t.Fatalf("write %s: %v", entry.name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	return buf.Bytes()
}

func escapeTUIOfficeXML(t *testing.T, text string) string {
	t.Helper()
	var buf bytes.Buffer
	if err := xml.EscapeText(&buf, []byte(text)); err != nil {
		t.Fatalf("escape xml: %v", err)
	}
	return buf.String()
}

func writeTestDOCX(t *testing.T, dir, name, text string) string {
	t.Helper()
	escaped := escapeTUIOfficeXML(t, text)
	document := `<?xml version="1.0"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t xml:space="preserve">` + escaped + `</w:t></w:r></w:p></w:body></w:document>`
	data := buildTUIOfficeZip(t, []tuiOfficeZipEntry{
		{name: "[Content_Types].xml", body: `<?xml version="1.0"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"/>`},
		{name: "word/document.xml", body: document},
	})
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("write docx: %v", err)
	}
	return path
}

func writeTestXLSX(t *testing.T, dir, name, text string) string {
	t.Helper()
	escaped := escapeTUIOfficeXML(t, text)
	sheet := `<?xml version="1.0"?><worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData><row r="1"><c r="A1" t="inlineStr"><is><t>` + escaped + `</t></is></c></row></sheetData></worksheet>`
	workbook := `<?xml version="1.0"?><workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets><sheet name="Plan1" sheetId="1" r:id="rId1"/></sheets></workbook>`
	rels := `<?xml version="1.0"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/></Relationships>`
	data := buildTUIOfficeZip(t, []tuiOfficeZipEntry{
		{name: "[Content_Types].xml", body: `<?xml version="1.0"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"/>`},
		{name: "xl/workbook.xml", body: workbook},
		{name: "xl/_rels/workbook.xml.rels", body: rels},
		{name: "xl/worksheets/sheet1.xml", body: sheet},
	})
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("write xlsx: %v", err)
	}
	return path
}

func TestImageCommandAttachesDOCXTextOnNonVisionModel(t *testing.T) {
	root := t.TempDir()
	writeTestDOCX(t, root, "plano.docx", "texto do plano docx")
	m := newModel(context.Background(), Options{Cwd: root, ModelName: "totally-unknown-custom"})

	next, _ := m.handleImageCommand("plano.docx")
	got := next
	if len(got.pendingDocuments) != 1 {
		t.Fatalf("DOCX deveria virar documento pendente, veio %d; aviso %q", len(got.pendingDocuments), lastTranscriptText(got))
	}
	if !strings.Contains(got.pendingDocuments[0].text, "texto do plano docx") {
		t.Fatalf("texto do documento %q sem conteúdo esperado", got.pendingDocuments[0].text)
	}
	if chips := renderAttachmentChips(got.pendingImageLabels, got.pendingDocuments, got.pendingVideoInfos); !strings.Contains(chips, "[Doc #1]") {
		t.Fatalf("sem chip de documento: %q", chips)
	}
}

func TestImageCommandAttachesXLSXText(t *testing.T) {
	root := t.TempDir()
	writeTestXLSX(t, root, "planilha.xlsx", "valor da planilha")
	m := newModel(context.Background(), Options{Cwd: root, ModelName: "totally-unknown-custom"})

	next, _ := m.handleImageCommand("planilha.xlsx")
	got := next
	if len(got.pendingDocuments) != 1 {
		t.Fatalf("XLSX deveria virar documento pendente, veio %d; aviso %q", len(got.pendingDocuments), lastTranscriptText(got))
	}
	if !strings.Contains(got.pendingDocuments[0].text, "valor da planilha") || !strings.Contains(got.pendingDocuments[0].text, "Sheet: Plan1") {
		t.Fatalf("texto da planilha inesperado: %q", got.pendingDocuments[0].text)
	}
}

func TestImageCommandAttachesRenamedDOCXByContent(t *testing.T) {
	root := t.TempDir()
	writeTestDOCX(t, root, "rotulo.txt", "docx sem extensão")
	m := newModel(context.Background(), Options{Cwd: root, ModelName: "totally-unknown-custom"})

	next, _ := m.handleImageCommand("rotulo.txt")
	got := next
	if len(got.pendingDocuments) != 1 {
		t.Fatalf("DOCX renomeado deveria anexar por conteúdo, documentos = %d; aviso %q", len(got.pendingDocuments), lastTranscriptText(got))
	}
	if !strings.Contains(got.pendingDocuments[0].text, "docx sem extensão") {
		t.Fatalf("texto extraído inesperado: %q", got.pendingDocuments[0].text)
	}
}

func TestTypedPathBurstAttachesDOCX(t *testing.T) {
	dir := t.TempDir()
	doc := writeTestDOCX(t, dir, "relatorio.docx", "conteúdo do docx")
	m := newModel(context.Background(), Options{Cwd: dir, ModelName: "muse-spark-1.3-contributor"})

	next, cmd := typeBurst(m, doc, time.Unix(100, 0))
	check := typedPathCheckOf(t, cmd)
	checked, _ := next.Update(check)
	attached := checked.(model)
	if len(attached.pendingDocuments) != 1 {
		t.Fatalf("DOCX colado como rajada deveria anexar, documentos = %d", len(attached.pendingDocuments))
	}
	if attached.composerValue() != "" {
		t.Fatalf("composer deveria ficar limpo, veio %q", attached.composerValue())
	}
}

func TestClickOnDocumentChipOpensOriginalDOCX(t *testing.T) {
	root := t.TempDir()
	docx := writeTestDOCX(t, root, "plano.docx", "texto do plano")
	opened := recordAttachmentOpens(t)
	m := attachmentClickModel(t, root)
	m, _ = m.handleImageCommand(docx)
	if len(m.pendingDocuments) != 1 {
		t.Fatalf("setup: DOCX deveria virar documento pendente, veio %d", len(m.pendingDocuments))
	}

	m = clickChipAndRun(t, m, 3, 1)
	wantOpenedResolved(t, opened, docx)
}

func TestClickOnMacroEnabledOriginalDoesNotOpen(t *testing.T) {
	root := t.TempDir()
	docx := writeTestDOCX(t, root, "macros.docm", "texto com macros ao lado")
	opened := recordAttachmentOpens(t)
	m := attachmentClickModel(t, root)
	m, _ = m.handleImageCommand(docx)
	if len(m.pendingDocuments) != 1 {
		t.Fatalf("setup: conteúdo DOCX deveria anexar mesmo com nome .docm, veio %d", len(m.pendingDocuments))
	}

	m = clickChipAndRun(t, m, 3, 1)
	wantNothingOpened(t, opened)
	if text := lastTranscriptText(m); !strings.Contains(text, "extensão") {
		t.Fatalf("aviso deveria explicar a extensão recusada, veio %q", text)
	}
}

package imageinput

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ledongthuc/pdf"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
)

const MaxDocumentBytes = 32 << 20

const MaxDocumentTextBytes = 256 << 10

const documentTruncatedMarker = "\n\n[... document text truncated at the size limit ...]"

const defaultMaxRasterPages = 10

const popplerTimeout = 30 * time.Second

var pdfMagic = []byte("%PDF-")

type Document struct {
	Text      string
	Images    []qgruntime.ImageBlock
	Pages     int
	Truncated bool
}

type DocumentOptions struct {
	Vision   bool
	MaxPages int

	disableExternalTools bool
}

func isPDF(data []byte) bool {
	return bytes.HasPrefix(data, pdfMagic)
}

func IsProbablyDocumentPath(path string) bool {
	ext := filepath.Ext(path)
	return strings.EqualFold(ext, ".pdf") || strings.EqualFold(ext, ".docx") || strings.EqualFold(ext, ".xlsx")
}

func LooksLikeDocumentFile(path string, workspaceRoot string) bool {
	resolved := path
	if !filepath.IsAbs(resolved) {
		resolved = filepath.Join(workspaceRoot, resolved)
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.Mode().IsRegular() || info.Size() > MaxDocumentBytes {
		return false
	}
	file, err := os.Open(resolved)
	if err != nil {
		return false
	}
	header := make([]byte, len(pdfMagic))
	n, readErr := io.ReadFull(file, header)
	_ = file.Close()
	if readErr != nil && n < len(pdfMagic) {
		return false
	}
	if isPDF(header) {
		return true
	}
	if !isZipContainer(header) {
		return false
	}
	data, err := readDocumentBytes(path, workspaceRoot)
	if err != nil {
		return false
	}
	_, err = openOfficePackage(data)
	return err == nil
}

func LoadDocument(path string, workspaceRoot string, opts DocumentOptions) (Document, error) {
	data, err := readDocumentBytes(path, workspaceRoot)
	if err != nil {
		return Document{}, err
	}
	if isPDF(data) {
		return loadPDFDocument(path, data, opts)
	}
	if isZipContainer(data) {
		pkg, err := openOfficePackage(data)
		if err != nil {
			return Document{}, err
		}
		switch pkg.kind {
		case officePackageDOCX:
			return extractDOCX(pkg)
		case officePackageXLSX:
			return extractXLSX(pkg)
		}
	}
	if isOLE2Container(data) {
		if isEncryptedOfficeContainer(data) {
			return Document{}, fmt.Errorf("%s is password-protected; encrypted Office documents are not supported", path)
		}
		return Document{}, fmt.Errorf("%s is a legacy .doc/.xls file; only DOCX and XLSX are supported", path)
	}
	ext := strings.ToLower(filepath.Ext(path))
	if ext == ".pdf" {
		return Document{}, fmt.Errorf("%s is not a PDF (expected a %%PDF- file)", path)
	}
	if ext == ".docx" || ext == ".xlsx" {
		return Document{}, fmt.Errorf("%s is not a valid Office document (expected a zip-based DOCX or XLSX file)", path)
	}
	return Document{}, fmt.Errorf("%s is not a supported document (PDF, DOCX or XLSX)", path)
}

func loadPDFDocument(path string, data []byte, opts DocumentOptions) (Document, error) {
	useExternal := !opts.disableExternalTools

	var images []qgruntime.ImageBlock
	if opts.Vision && useExternal {
		if rendered, rerr := rasterizeWithPoppler(data, opts.maxPages()); rerr == nil {
			images = rendered
		}
	}

	text, pages := "", 0
	if useExternal {
		if t, ok := extractTextWithPoppler(data); ok {
			text = t
			pages = pdfPageCount(data)
		}
	}
	if strings.TrimSpace(text) == "" {
		t, p, terr := extractTextPureGo(data)
		if terr != nil {
			if len(images) == 0 {
				return Document{}, terr
			}
		} else {
			text, pages = t, p
		}
	}

	text, truncated := capDocumentText(text)

	if strings.TrimSpace(text) == "" && len(images) == 0 {
		return Document{}, fmt.Errorf("%s has no extractable text; OCR is not available (install poppler's pdftotext/pdftoppm for image-only PDFs)", path)
	}

	return Document{Text: text, Images: images, Pages: pages, Truncated: truncated}, nil
}

func readDocumentBytes(path string, workspaceRoot string) ([]byte, error) {
	resolved := path
	if !filepath.IsAbs(resolved) {
		resolved = filepath.Join(workspaceRoot, resolved)
	}

	info, err := os.Stat(resolved)
	if err != nil {
		return nil, fmt.Errorf("document file not found: %s", path)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("document file must be a regular file: %s", path)
	}
	if info.Size() > MaxDocumentBytes {
		return nil, fmt.Errorf("document %s is larger than the 32 MiB limit", path)
	}

	file, err := os.Open(resolved)
	if err != nil {
		return nil, fmt.Errorf("cannot open document %s: %w", path, err)
	}
	defer file.Close()

	data, err := io.ReadAll(io.LimitReader(file, MaxDocumentBytes+1))
	if err != nil {
		return nil, fmt.Errorf("cannot read document %s: %w", path, err)
	}
	if len(data) > MaxDocumentBytes {
		return nil, fmt.Errorf("document %s is larger than the 32 MiB limit", path)
	}
	return data, nil
}

// ledongthuc/pdf panics (not errors) on malformed input, so this is recover-wrapped.
func extractTextPureGo(data []byte) (text string, pages int, err error) {
	defer func() {
		if rec := recover(); rec != nil {
			text, pages = "", 0
			err = fmt.Errorf("could not parse PDF (malformed or unsupported): %v", rec)
		}
	}()

	reader, rerr := pdf.NewReader(bytes.NewReader(data), int64(len(data)))
	if rerr != nil {
		return "", 0, fmt.Errorf("could not parse PDF: %w", rerr)
	}
	pages = reader.NumPage()

	var buf strings.Builder
	plain, perr := reader.GetPlainText()
	if perr != nil {
		return "", pages, fmt.Errorf("could not extract PDF text: %w", perr)
	}
	if _, cerr := io.Copy(&buf, plain); cerr != nil {
		return "", pages, fmt.Errorf("could not read PDF text: %w", cerr)
	}
	return strings.TrimSpace(buf.String()), pages, nil
}

// Like extractTextPureGo: the parser panics on malformed input, so recover here too.
func pdfPageCount(data []byte) (pages int) {
	defer func() {
		if recover() != nil {
			pages = 0
		}
	}()
	reader, err := pdf.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return 0
	}
	return reader.NumPage()
}

func capDocumentText(text string) (string, bool) {
	if len(text) <= MaxDocumentTextBytes {
		return text, false
	}
	cut := MaxDocumentTextBytes - len(documentTruncatedMarker)
	if cut < 0 {
		cut = 0
	}
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut] + documentTruncatedMarker, true
}

func (o DocumentOptions) maxPages() int {
	if o.MaxPages > 0 {
		return o.MaxPages
	}
	return defaultMaxRasterPages
}

func popplerAvailable(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

func extractTextWithPoppler(data []byte) (string, bool) {
	if !popplerAvailable("pdftotext") {
		return "", false
	}
	ctx, cancel := context.WithTimeout(context.Background(), popplerTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, "pdftotext", "-layout", "-enc", "UTF-8", "-", "-")
	cmd.Stdin = bytes.NewReader(data)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", false
	}
	return strings.TrimSpace(stdout.String()), true
}

func rasterizeWithPoppler(data []byte, maxPages int) ([]qgruntime.ImageBlock, error) {
	if !popplerAvailable("pdftoppm") {
		return nil, fmt.Errorf("pdftoppm not available")
	}
	if maxPages <= 0 {
		maxPages = defaultMaxRasterPages
	}

	dir, err := os.MkdirTemp("", "qg-pdf-raster-")
	if err != nil {
		return nil, fmt.Errorf("cannot create temp dir for rasterization: %w", err)
	}
	defer os.RemoveAll(dir)

	ctx, cancel := context.WithTimeout(context.Background(), popplerTimeout)
	defer cancel()

	prefix := filepath.Join(dir, "page")
	cmd := exec.CommandContext(ctx, "pdftoppm", "-png", "-r", "150", "-f", "1", "-l", fmt.Sprintf("%d", maxPages), "-", prefix)
	cmd.Stdin = bytes.NewReader(data)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("pdftoppm failed: %w", err)
	}

	entries, err := filepath.Glob(prefix + "*.png")
	if err != nil {
		return nil, fmt.Errorf("cannot list rendered pages: %w", err)
	}
	if len(entries) == 0 {
		return nil, fmt.Errorf("rasterization produced no pages")
	}
	sort.Strings(entries)

	images := make([]qgruntime.ImageBlock, 0, len(entries))
	for _, name := range entries {
		if len(images) >= maxPages {
			break
		}
		block, err := loadRenderedPage(name)
		if err != nil {
			continue
		}
		images = append(images, block)
	}
	if len(images) == 0 {
		return nil, fmt.Errorf("no rendered pages could be loaded")
	}
	return images, nil
}

func loadRenderedPage(name string) (qgruntime.ImageBlock, error) {
	info, err := os.Stat(name)
	if err != nil {
		return qgruntime.ImageBlock{}, err
	}
	if info.Size() > MaxImageBytes {
		return qgruntime.ImageBlock{}, fmt.Errorf("rendered page %s exceeds the per-image limit", filepath.Base(name))
	}
	data, err := os.ReadFile(name)
	if err != nil {
		return qgruntime.ImageBlock{}, err
	}
	if len(data) > MaxImageBytes {
		return qgruntime.ImageBlock{}, fmt.Errorf("rendered page %s exceeds the per-image limit", filepath.Base(name))
	}
	sniffLen := len(data)
	if sniffLen > 512 {
		sniffLen = 512
	}
	mediaType := qgruntime.NormalizeImageMediaType(http.DetectContentType(data[:sniffLen]))
	if mediaType == "" {
		return qgruntime.ImageBlock{}, fmt.Errorf("rendered page %s has an unsupported image type", filepath.Base(name))
	}
	return qgruntime.ImageBlock{MediaType: mediaType, Data: data}, nil
}

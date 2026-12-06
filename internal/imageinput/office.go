package imageinput

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

const maxOfficeZipEntries = 4096
const maxOfficeEntryUncompressedBytes = 16 << 20
const maxOfficeTotalUncompressedBytes = 64 << 20
const maxOfficeXMLDepth = 256
const maxXLSXSharedStrings = 32768
const maxXLSXRowsPerSheet = 1000
const maxXLSXCellsPerSheet = 10000
const maxXLSXSheets = 1024

var zipMagic = []byte{'P', 'K', 0x03, 0x04}
var ole2Magic = []byte{0xd0, 0xcf, 0x11, 0xe0, 0xa1, 0xb1, 0x1a, 0xe1}

type officePackageKind int

const (
	officePackageDOCX officePackageKind = iota
	officePackageXLSX
)

type officePackage struct {
	files map[string]*zip.File
	kind  officePackageKind
	total int64
}

var errOfficeSizeLimit = errors.New("office document exceeds the decompressed size limit")

func isZipContainer(data []byte) bool {
	return bytes.HasPrefix(data, zipMagic)
}

func isOLE2Container(data []byte) bool {
	return bytes.HasPrefix(data, ole2Magic)
}

func isEncryptedOfficeContainer(data []byte) bool {
	encoded := utf16.Encode([]rune("EncryptedPackage"))
	needle := make([]byte, 0, len(encoded)*2)
	for _, value := range encoded {
		needle = append(needle, byte(value), byte(value>>8))
	}
	return bytes.Contains(data, needle)
}

func zipEntryCount(data []byte) (int, error) {
	if len(data) < 22 {
		return 0, fmt.Errorf("corrupt Office document: zip end record is missing")
	}
	start := len(data) - 22 - 65535
	if start < 0 {
		start = 0
	}
	pos := -1
	for at := len(data) - 22; at >= start; at-- {
		if !bytes.Equal(data[at:at+4], []byte{'P', 'K', 0x05, 0x06}) {
			continue
		}
		commentLen := int(binary.LittleEndian.Uint16(data[at+20 : at+22]))
		if at+22+commentLen == len(data) {
			pos = at
			break
		}
	}
	if pos < 0 {
		return 0, fmt.Errorf("corrupt Office document: zip end record is missing")
	}
	entries := int(binary.LittleEndian.Uint16(data[pos+10 : pos+12]))
	directorySize := uint64(binary.LittleEndian.Uint32(data[pos+12 : pos+16]))
	directoryOffset := uint64(binary.LittleEndian.Uint32(data[pos+16 : pos+20]))
	if entries == 0xffff || directorySize == 0xffffffff || directoryOffset == 0xffffffff {
		return 0, fmt.Errorf("corrupt or unsupported Office document: zip64 containers are not supported")
	}
	if directoryOffset+directorySize > uint64(len(data)) {
		return 0, fmt.Errorf("corrupt Office document: zip central directory is invalid")
	}
	if directorySize == 0 {
		if entries != 0 {
			return 0, fmt.Errorf("corrupt Office document: zip entry count is inconsistent")
		}
		return 0, nil
	}
	actual := 0
	for at, end := int(directoryOffset), int(directoryOffset+directorySize); at < end; {
		if actual > maxOfficeZipEntries {
			return actual, nil
		}
		if at+46 > end || binary.LittleEndian.Uint32(data[at:at+4]) != 0x02014b50 {
			return 0, fmt.Errorf("corrupt Office document: zip central directory is invalid")
		}
		nameLen := int(binary.LittleEndian.Uint16(data[at+28 : at+30]))
		extraLen := int(binary.LittleEndian.Uint16(data[at+30 : at+32]))
		commentLen := int(binary.LittleEndian.Uint16(data[at+32 : at+34]))
		next := at + 46 + nameLen + extraLen + commentLen
		if next <= at || next > end {
			return 0, fmt.Errorf("corrupt Office document: zip central directory is invalid")
		}
		actual++
		at = next
	}
	if actual != entries {
		return 0, fmt.Errorf("corrupt Office document: zip entry count is inconsistent")
	}
	return actual, nil
}

func openOfficePackage(data []byte) (*officePackage, error) {
	entries, err := zipEntryCount(data)
	if err != nil {
		return nil, err
	}
	if entries > maxOfficeZipEntries {
		return nil, fmt.Errorf("office document has too many zip entries (limit %d)", maxOfficeZipEntries)
	}
	reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("corrupt Office document: %w", err)
	}
	if len(reader.File) > maxOfficeZipEntries {
		return nil, fmt.Errorf("office document has too many zip entries (limit %d)", maxOfficeZipEntries)
	}
	pkg := &officePackage{files: make(map[string]*zip.File, len(reader.File))}
	for _, file := range reader.File {
		if _, exists := pkg.files[file.Name]; !exists {
			pkg.files[file.Name] = file
		}
	}
	switch {
	case pkg.files["word/document.xml"] != nil:
		pkg.kind = officePackageDOCX
	case pkg.files["xl/workbook.xml"] != nil:
		pkg.kind = officePackageXLSX
	default:
		return nil, fmt.Errorf("zip container is not a supported Office document")
	}
	return pkg, nil
}

type officePart struct {
	rc     io.ReadCloser
	pkg    *officePackage
	count  int64
	closed bool
}

func (p *officePackage) openPart(name string) (*officePart, error) {
	file, ok := p.files[name]
	if !ok {
		return nil, fmt.Errorf("corrupt Office document: missing %s", name)
	}
	if file.Flags&1 != 0 {
		return nil, fmt.Errorf("encrypted Office documents are not supported")
	}
	rc, err := file.Open()
	if err != nil {
		return nil, fmt.Errorf("corrupt Office document: cannot read %s", name)
	}
	return &officePart{rc: rc, pkg: p}, nil
}

func (p *officePart) Read(buf []byte) (int, error) {
	n, err := p.rc.Read(buf)
	if n > 0 {
		p.count += int64(n)
		if p.count > maxOfficeEntryUncompressedBytes || p.pkg.total+p.count > maxOfficeTotalUncompressedBytes {
			return 0, errOfficeSizeLimit
		}
	}
	return n, err
}

func (p *officePart) Close() error {
	if p.closed {
		return nil
	}
	p.closed = true
	_, copyErr := io.Copy(io.Discard, p)
	closeErr := p.rc.Close()
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return fmt.Errorf("corrupt Office document: %w", closeErr)
	}
	p.pkg.total += p.count
	return nil
}

func (p *officePackage) readPart(name string) ([]byte, error) {
	part, err := p.openPart(name)
	if err != nil {
		return nil, err
	}
	data, readErr := io.ReadAll(part)
	closeErr := part.Close()
	if readErr != nil {
		return nil, readErr
	}
	if closeErr != nil {
		return nil, closeErr
	}
	return data, nil
}

type xmlScanner struct {
	decoder *xml.Decoder
	depth   int
}

func newXMLScanner(reader io.Reader) *xmlScanner {
	return &xmlScanner{decoder: xml.NewDecoder(reader)}
}

func (s *xmlScanner) next() (xml.Token, error) {
	token, err := s.decoder.Token()
	if err != nil {
		return nil, err
	}
	switch token.(type) {
	case xml.StartElement:
		s.depth++
		if s.depth > maxOfficeXMLDepth {
			return nil, fmt.Errorf("XML nested too deep (limit %d)", maxOfficeXMLDepth)
		}
	case xml.EndElement:
		s.depth--
	}
	return token, nil
}

func skipXMLElement(s *xmlScanner) error {
	depth := 1
	for depth > 0 {
		token, err := s.next()
		if err != nil {
			return err
		}
		switch token.(type) {
		case xml.StartElement:
			depth++
		case xml.EndElement:
			depth--
		}
	}
	return nil
}

func readXMLTextElement(s *xmlScanner, name xml.Name) (string, error) {
	var text strings.Builder
	for {
		token, err := s.next()
		if err != nil {
			return "", err
		}
		switch value := token.(type) {
		case xml.CharData:
			text.Write(value)
		case xml.StartElement:
			if err := skipXMLElement(s); err != nil {
				return "", err
			}
		case xml.EndElement:
			if value.Name == name {
				return text.String(), nil
			}
		}
	}
}

func xmlAttr(start xml.StartElement, local string) string {
	for _, attr := range start.Attr {
		if attr.Name.Local == local {
			return attr.Value
		}
	}
	return ""
}

func xmlOnAttr(start xml.StartElement, local string) bool {
	value := strings.ToLower(strings.TrimSpace(xmlAttr(start, local)))
	switch value {
	case "0", "false", "off", "no":
		return false
	default:
		return true
	}
}

func truncateOfficeUTF8(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut]
}

type documentTextBudget struct {
	text      strings.Builder
	remaining int
	truncated bool
}

func newDocumentTextBudget() *documentTextBudget {
	return &documentTextBudget{remaining: MaxDocumentTextBytes}
}

func (b *documentTextBudget) write(text string) {
	if b.truncated || text == "" {
		return
	}
	if len(text) > b.remaining {
		limit := MaxDocumentTextBytes - len(documentTruncatedMarker)
		if limit < 0 {
			limit = 0
		}
		current := b.text.String()
		if len(current) > limit {
			current = truncateOfficeUTF8(current, limit)
			b.text.Reset()
			b.text.WriteString(current)
		} else if space := limit - len(current); space > 0 {
			part := truncateOfficeUTF8(text, space)
			b.text.WriteString(part)
		}
		b.remaining = 0
		b.truncated = true
		return
	}
	b.text.WriteString(text)
	b.remaining -= len(text)
}

func (b *documentTextBudget) writeLine(text string) {
	if text == "" {
		return
	}
	b.write(text)
	if !b.truncated && b.remaining > 0 {
		b.write("\n")
	}
}

func (b *documentTextBudget) finish() (string, bool) {
	if !b.truncated {
		return strings.TrimSpace(b.text.String()), false
	}
	return strings.TrimSpace(b.text.String()) + documentTruncatedMarker, true
}

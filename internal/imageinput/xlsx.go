package imageinput

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"math"
	"path"
	"strconv"
	"strings"
	"time"
)

type xlsxSheetInfo struct {
	name  string
	relID string
	state string
}

type xlsxRelationship struct {
	id         string
	target     string
	targetMode string
	relType    string
}

type xlsxCellData struct {
	column  int
	typeOf  string
	style   int
	formula string
	value   string
	inline  string
}

func extractXLSX(pkg *officePackage) (Document, error) {
	workbookData, err := pkg.readPart("xl/workbook.xml")
	if err != nil {
		return Document{}, err
	}
	sheets, date1904, err := parseXLSXWorkbook(workbookData)
	if err != nil {
		return Document{}, err
	}
	if len(sheets) == 0 {
		return Document{}, fmt.Errorf("corrupt Office document: workbook has no sheets")
	}
	relsData, err := pkg.readPart("xl/_rels/workbook.xml.rels")
	if err != nil {
		return Document{}, err
	}
	rels, err := parseXLSXRelationships(relsData)
	if err != nil {
		return Document{}, err
	}
	worksheetRels := xlsxWorksheetRelationshipIndex(rels)
	var shared []string
	if pkg.files["xl/sharedStrings.xml"] != nil {
		data, err := pkg.readPart("xl/sharedStrings.xml")
		if err != nil {
			return Document{}, err
		}
		shared, err = parseXLSXSharedStrings(data)
		if err != nil {
			return Document{}, err
		}
	}
	dateStyles := map[int]bool{}
	if pkg.files["xl/styles.xml"] != nil {
		data, err := pkg.readPart("xl/styles.xml")
		if err != nil {
			return Document{}, err
		}
		dateStyles, err = parseXLSXStyles(data)
		if err != nil {
			return Document{}, err
		}
	}

	budget := newDocumentTextBudget()
	for i, sheet := range sheets {
		target, err := xlsxWorksheetTarget(pkg, sheet, worksheetRels)
		if err != nil {
			return Document{}, err
		}
		label := "Sheet: " + sheet.name
		if sheet.state != "" && !strings.EqualFold(sheet.state, "visible") {
			label += " (hidden)"
		}
		budget.writeLine(label)
		part, err := pkg.openPart(target)
		if err != nil {
			return Document{}, err
		}
		extractErr := error(nil)
		if !budget.truncated {
			scanner := newXMLScanner(part)
			extractErr = scanXLSXWorksheet(scanner, budget, shared, dateStyles, date1904)
		}
		closeErr := part.Close()
		if extractErr != nil {
			return Document{}, fmt.Errorf("could not extract XLSX sheet %d: %w", i+1, extractErr)
		}
		if closeErr != nil {
			return Document{}, closeErr
		}
		if i+1 < len(sheets) {
			budget.write("\n")
		}
	}
	text, truncated := budget.finish()
	if strings.TrimSpace(text) == "" {
		return Document{}, fmt.Errorf("XLSX document has no extractable text")
	}
	return Document{Text: text, Truncated: truncated}, nil
}

func parseXLSXWorkbook(data []byte) ([]xlsxSheetInfo, bool, error) {
	scanner := newXMLScanner(bytes.NewReader(data))
	sheets := []xlsxSheetInfo{}
	date1904 := false
	for {
		token, err := scanner.next()
		if err != nil {
			if err == io.EOF {
				return sheets, date1904, nil
			}
			return nil, false, err
		}
		start, ok := token.(xml.StartElement)
		if !ok {
			continue
		}
		switch start.Name.Local {
		case "workbookPr":
			value := strings.ToLower(strings.TrimSpace(xmlAttr(start, "date1904")))
			date1904 = value == "1" || value == "true" || value == "on"
		case "sheet":
			if len(sheets) >= maxXLSXSheets {
				return nil, false, fmt.Errorf("XLSX workbook has too many sheets (limit %d)", maxXLSXSheets)
			}
			sheets = append(sheets, xlsxSheetInfo{
				name:  xmlAttr(start, "name"),
				relID: xmlAttr(start, "id"),
				state: xmlAttr(start, "state"),
			})
		}
	}
}

func parseXLSXRelationships(data []byte) ([]xlsxRelationship, error) {
	scanner := newXMLScanner(bytes.NewReader(data))
	var rels []xlsxRelationship
	for {
		token, err := scanner.next()
		if err != nil {
			if err == io.EOF {
				return rels, nil
			}
			return nil, err
		}
		start, ok := token.(xml.StartElement)
		if !ok || start.Name.Local != "Relationship" {
			continue
		}
		rels = append(rels, xlsxRelationship{
			id:         xmlAttr(start, "Id"),
			target:     xmlAttr(start, "Target"),
			targetMode: xmlAttr(start, "TargetMode"),
			relType:    xmlAttr(start, "Type"),
		})
	}
}

func xlsxWorksheetRelationshipIndex(rels []xlsxRelationship) map[string]xlsxRelationship {
	index := make(map[string]xlsxRelationship, len(rels))
	for _, rel := range rels {
		if !strings.HasSuffix(rel.relType, "/worksheet") {
			continue
		}
		if _, exists := index[rel.id]; !exists {
			index[rel.id] = rel
		}
	}
	return index
}

func xlsxWorksheetTarget(pkg *officePackage, sheet xlsxSheetInfo, rels map[string]xlsxRelationship) (string, error) {
	rel, ok := rels[sheet.relID]
	if !ok {
		return "", fmt.Errorf("corrupt Office document: worksheet relationship is missing")
	}
	if strings.EqualFold(rel.targetMode, "External") || strings.Contains(rel.target, "://") || strings.HasPrefix(rel.target, "//") {
		return "", fmt.Errorf("external Office relationships are not supported")
	}
	target := rel.target
	if target == "" {
		return "", fmt.Errorf("corrupt Office document: worksheet target is empty")
	}
	var clean string
	if strings.HasPrefix(target, "/") {
		clean = path.Clean(strings.TrimPrefix(target, "/"))
	} else {
		clean = path.Clean("xl/" + target)
	}
	for _, segment := range strings.Split(clean, "/") {
		if segment == ".." {
			return "", fmt.Errorf("corrupt Office document: worksheet target escapes the package")
		}
	}
	if !strings.HasPrefix(clean, "xl/") {
		return "", fmt.Errorf("corrupt Office document: worksheet target escapes the package")
	}
	if pkg.files[clean] == nil {
		return "", fmt.Errorf("corrupt Office document: worksheet part is missing")
	}
	return clean, nil
}

func parseXLSXSharedStrings(data []byte) ([]string, error) {
	scanner := newXMLScanner(bytes.NewReader(data))
	shared := []string{}
	for {
		token, err := scanner.next()
		if err != nil {
			if err == io.EOF {
				return shared, nil
			}
			return nil, err
		}
		start, ok := token.(xml.StartElement)
		if !ok || start.Name.Local != "si" {
			continue
		}
		if len(shared) >= maxXLSXSharedStrings {
			return nil, fmt.Errorf("XLSX shared string table exceeds the limit of %d entries", maxXLSXSharedStrings)
		}
		value, err := readXLSXStringItem(scanner, start.Name)
		if err != nil {
			return nil, err
		}
		shared = append(shared, value)
	}
}

func readXLSXStringItem(s *xmlScanner, end xml.Name) (string, error) {
	var text strings.Builder
	for {
		token, err := s.next()
		if err != nil {
			return "", err
		}
		switch value := token.(type) {
		case xml.StartElement:
			if value.Name.Local == "t" {
				part, err := readXMLTextElement(s, value.Name)
				if err != nil {
					return "", err
				}
				text.WriteString(part)
			}
		case xml.EndElement:
			if value.Name == end {
				return text.String(), nil
			}
		}
	}
}

func parseXLSXStyles(data []byte) (map[int]bool, error) {
	scanner := newXMLScanner(bytes.NewReader(data))
	custom := map[int]string{}
	dateStyles := map[int]bool{}
	inCellXfs := false
	styleIndex := 0
	for {
		token, err := scanner.next()
		if err != nil {
			if err == io.EOF {
				return dateStyles, nil
			}
			return nil, err
		}
		switch value := token.(type) {
		case xml.StartElement:
			switch value.Name.Local {
			case "numFmt":
				id, err := strconv.Atoi(xmlAttr(value, "numFmtId"))
				if err == nil {
					custom[id] = xmlAttr(value, "formatCode")
				}
			case "cellXfs":
				inCellXfs = true
				styleIndex = 0
			case "xf":
				if inCellXfs {
					id, err := strconv.Atoi(xmlAttr(value, "numFmtId"))
					if err == nil && isXLSXDateFormat(id, custom) {
						dateStyles[styleIndex] = true
					}
					styleIndex++
				}
			}
		case xml.EndElement:
			if value.Name.Local == "cellXfs" {
				inCellXfs = false
			}
		}
	}
}

func isXLSXDateFormat(id int, custom map[int]string) bool {
	if id >= 14 && id <= 22 || id >= 27 && id <= 36 || id >= 45 && id <= 47 {
		return true
	}
	code, ok := custom[id]
	if !ok {
		return false
	}
	return xlsxDateFormatCode(code)
}

func xlsxDateFormatCode(code string) bool {
	var clean strings.Builder
	inQuote := false
	inBracket := false
	lower := strings.ToLower(code)
	for i := 0; i < len(lower); i++ {
		ch := lower[i]
		switch {
		case ch == '\\' && i+1 < len(lower):
			i++
		case ch == '"':
			inQuote = !inQuote
		case ch == '[' && !inQuote:
			inBracket = true
		case ch == ']' && inBracket:
			inBracket = false
		case !inQuote && !inBracket:
			clean.WriteByte(ch)
		}
	}
	text := clean.String()
	return strings.ContainsAny(text, "ydh")
}

func scanXLSXWorksheet(s *xmlScanner, budget *documentTextBudget, shared []string, dateStyles map[int]bool, date1904 bool) error {
	rows := 0
	cells := 0
	omittedRows := 0
	omittedCells := 0
	for {
		token, err := s.next()
		if err != nil {
			if err == io.EOF {
				return fmt.Errorf("corrupt Office document: worksheet data is missing")
			}
			return err
		}
		switch value := token.(type) {
		case xml.StartElement:
			if value.Name.Local != "row" {
				continue
			}
			row, count, err := readXLSXRow(s, shared, dateStyles, date1904)
			if err != nil {
				return err
			}
			rows++
			if rows <= maxXLSXRowsPerSheet && cells+count <= maxXLSXCellsPerSheet {
				cells += count
				if writeXLSXRow(budget, row) && budget.truncated {
					return nil
				}
			} else {
				omittedRows++
				omittedCells += count
			}
		case xml.EndElement:
			if value.Name.Local == "sheetData" {
				if omittedRows > 0 {
					budget.writeLine(fmt.Sprintf("[... %d rows and %d cells omitted ...]", omittedRows, omittedCells))
				}
				return nil
			}
		}
	}
}

func readXLSXRow(s *xmlScanner, shared []string, dateStyles map[int]bool, date1904 bool) (map[int]string, int, error) {
	row := map[int]string{}
	count := 0
	nextColumn := 1
	for {
		token, err := s.next()
		if err != nil {
			return nil, 0, err
		}
		switch value := token.(type) {
		case xml.StartElement:
			if value.Name.Local != "c" {
				continue
			}
			cell, err := readXLSXCell(s, value)
			if err != nil {
				return nil, 0, err
			}
			column := cell.column
			if column == 0 {
				column = nextColumn
			}
			if column > 16384 {
				return nil, 0, fmt.Errorf("corrupt Office document: worksheet column is out of range")
			}
			nextColumn = column + 1
			count++
			formatted, err := formatXLSXCell(cell, shared, dateStyles, date1904)
			if err != nil {
				return nil, 0, err
			}
			row[column] = formatted
		case xml.EndElement:
			if value.Name.Local == "row" {
				return row, count, nil
			}
		}
	}
}

func readXLSXCell(s *xmlScanner, start xml.StartElement) (xlsxCellData, error) {
	cell := xlsxCellData{
		column: xlsxColumnFromRef(xmlAttr(start, "r")),
		typeOf: xmlAttr(start, "t"),
	}
	if style := xmlAttr(start, "s"); style != "" {
		if value, err := strconv.Atoi(style); err == nil {
			cell.style = value
		}
	}
	for {
		token, err := s.next()
		if err != nil {
			return xlsxCellData{}, err
		}
		switch value := token.(type) {
		case xml.StartElement:
			switch value.Name.Local {
			case "v":
				text, err := readXMLTextElement(s, value.Name)
				if err != nil {
					return xlsxCellData{}, err
				}
				cell.value = strings.TrimSpace(text)
			case "f":
				text, err := readXMLTextElement(s, value.Name)
				if err != nil {
					return xlsxCellData{}, err
				}
				cell.formula = strings.TrimSpace(text)
			case "is":
				text, err := readXLSXStringItem(s, value.Name)
				if err != nil {
					return xlsxCellData{}, err
				}
				cell.inline = text
			}
		case xml.EndElement:
			if value.Name.Local == "c" {
				return cell, nil
			}
		}
	}
}

func xlsxColumnFromRef(ref string) int {
	column := 0
	seen := false
	for _, ch := range ref {
		if ch >= 'a' && ch <= 'z' {
			ch -= 'a' - 'A'
		}
		if ch < 'A' || ch > 'Z' {
			break
		}
		seen = true
		column = column*26 + int(ch-'A'+1)
		if column > 16384 {
			return column
		}
	}
	if !seen {
		return 0
	}
	return column
}

func formatXLSXCell(cell xlsxCellData, shared []string, dateStyles map[int]bool, date1904 bool) (string, error) {
	if cell.typeOf == "inlineStr" {
		return cell.inline, nil
	}
	raw := cell.value
	if raw == "" {
		if cell.formula != "" {
			return "=" + cell.formula, nil
		}
		return "", nil
	}
	switch cell.typeOf {
	case "s":
		index, err := strconv.Atoi(raw)
		if err != nil || index < 0 || index >= len(shared) {
			return "", fmt.Errorf("corrupt Office document: shared string index is out of range")
		}
		return shared[index], nil
	case "b":
		return map[bool]string{true: "TRUE", false: "FALSE"}[raw != "0" && !strings.EqualFold(raw, "false")], nil
	case "str", "e":
		return raw, nil
	default:
		if dateStyles[cell.style] {
			if formatted, ok := excelSerialDate(raw, date1904); ok {
				return formatted, nil
			}
		}
		return raw, nil
	}
}

func excelSerialDate(raw string, date1904 bool) (string, bool) {
	days, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(days) || math.IsInf(days, 0) || days < 0 || days > 2958465 {
		return "", false
	}
	whole := math.Floor(days)
	fraction := days - whole
	base := time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC)
	if date1904 {
		base = time.Date(1904, 1, 1, 0, 0, 0, 0, time.UTC)
	} else if whole < 60 {
		whole++
	}
	date := base.AddDate(0, 0, int(whole))
	seconds := int(math.Round(fraction * 86400))
	if seconds == 86400 {
		date = date.AddDate(0, 0, 1)
		seconds = 0
	}
	instant := date.Add(time.Duration(seconds) * time.Second)
	if seconds == 0 {
		return instant.Format("2006-01-02"), true
	}
	return instant.Format("2006-01-02 15:04:05"), true
}

func writeXLSXRow(budget *documentTextBudget, row map[int]string) bool {
	if len(row) == 0 {
		return false
	}
	maxColumn := 0
	nonEmpty := false
	for column, value := range row {
		if column > maxColumn {
			maxColumn = column
		}
		if value != "" {
			nonEmpty = true
		}
	}
	if !nonEmpty {
		return false
	}
	for column := 1; column <= maxColumn; column++ {
		if column > 1 {
			budget.write("\t")
			if budget.truncated {
				return true
			}
		}
		if value := row[column]; value != "" {
			budget.write(value)
			if budget.truncated {
				return true
			}
		}
	}
	if !budget.truncated && budget.remaining > 0 {
		budget.write("\n")
	}
	return true
}

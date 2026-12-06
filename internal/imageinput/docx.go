package imageinput

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"strings"
)

func extractDOCX(pkg *officePackage) (Document, error) {
	hiddenStyles := map[string]bool{}
	if pkg.files["word/styles.xml"] != nil {
		data, err := pkg.readPart("word/styles.xml")
		if err != nil {
			return Document{}, err
		}
		hiddenStyles, err = parseDOCXHiddenStyles(data)
		if err != nil {
			return Document{}, err
		}
	}
	part, err := pkg.openPart("word/document.xml")
	if err != nil {
		return Document{}, err
	}
	scanner := newXMLScanner(part)
	budget := newDocumentTextBudget()
	extractErr := scanDOCXDocument(scanner, budget, hiddenStyles)
	closeErr := part.Close()
	if extractErr != nil {
		return Document{}, fmt.Errorf("could not extract DOCX text: %w", extractErr)
	}
	if closeErr != nil {
		return Document{}, closeErr
	}
	text, truncated := budget.finish()
	if strings.TrimSpace(text) == "" {
		return Document{}, fmt.Errorf("DOCX document has no extractable text")
	}
	return Document{Text: text, Truncated: truncated}, nil
}

type docxStyleInfo struct {
	hidden  bool
	basedOn string
}

func parseDOCXHiddenStyles(data []byte) (map[string]bool, error) {
	scanner := newXMLScanner(bytes.NewReader(data))
	styles := map[string]docxStyleInfo{}
	current := ""
	for {
		token, err := scanner.next()
		if err != nil {
			if err == io.EOF {
				return resolveDOCXHiddenStyles(styles), nil
			}
			return nil, err
		}
		switch value := token.(type) {
		case xml.StartElement:
			switch value.Name.Local {
			case "style":
				current = xmlAttr(value, "styleId")
			case "basedOn":
				if current != "" {
					info := styles[current]
					info.basedOn = xmlAttr(value, "val")
					styles[current] = info
				}
			case "vanish", "webHidden":
				if current != "" && xmlOnAttr(value, "val") {
					info := styles[current]
					info.hidden = true
					styles[current] = info
				}
			}
		case xml.EndElement:
			if value.Name.Local == "style" {
				current = ""
			}
		}
	}
}

func resolveDOCXHiddenStyles(styles map[string]docxStyleInfo) map[string]bool {
	resolved := make(map[string]bool, len(styles))
	state := make(map[string]uint8, len(styles))
	hidden := make(map[string]bool)
	for id := range styles {
		if state[id] == 2 {
			continue
		}
		path := []string{}
		current := id
		result := false
		for {
			if state[current] == 2 {
				result = resolved[current]
				break
			}
			if state[current] == 1 {
				break
			}
			info, ok := styles[current]
			if !ok {
				break
			}
			state[current] = 1
			path = append(path, current)
			if info.hidden {
				result = true
				break
			}
			if info.basedOn == "" || info.basedOn == current {
				break
			}
			current = info.basedOn
		}
		for _, item := range path {
			state[item] = 2
			resolved[item] = result
			if result {
				hidden[item] = true
			}
		}
	}
	return hidden
}

func scanDOCXDocument(s *xmlScanner, budget *documentTextBudget, hiddenStyles map[string]bool) error {
	for {
		token, err := s.next()
		if err != nil {
			if err == io.EOF {
				return fmt.Errorf("corrupt Office document: missing document body")
			}
			return err
		}
		if start, ok := token.(xml.StartElement); ok && start.Name.Local == "body" {
			return scanDOCXBody(s, budget, hiddenStyles)
		}
	}
}

func scanDOCXBody(s *xmlScanner, budget *documentTextBudget, hiddenStyles map[string]bool) error {
	for {
		token, err := s.next()
		if err != nil {
			return err
		}
		switch value := token.(type) {
		case xml.StartElement:
			switch {
			case value.Name.Local == "p":
				text, err := readDOCXParagraph(s, hiddenStyles)
				if err != nil {
					return err
				}
				budget.writeLine(strings.TrimSpace(text))
				if budget.truncated {
					return nil
				}
			case value.Name.Local == "tbl":
				if err := writeDOCXTable(s, budget, hiddenStyles); err != nil {
					return err
				}
				if budget.truncated {
					return nil
				}
			case skipDOCXElement(value.Name.Local):
				if err := skipXMLElement(s); err != nil {
					return err
				}
			}
		case xml.EndElement:
			if value.Name.Local == "body" {
				return nil
			}
		}
	}
}

func skipDOCXElement(local string) bool {
	switch local {
	case "Fallback", "altChunk", "control", "del", "drawing", "moveFrom", "object", "pict":
		return true
	default:
		return false
	}
}

func readDOCXParagraph(s *xmlScanner, hiddenStyles map[string]bool) (string, error) {
	var text strings.Builder
	for {
		token, err := s.next()
		if err != nil {
			return "", err
		}
		switch value := token.(type) {
		case xml.StartElement:
			switch {
			case value.Name.Local == "r":
				if err := readDOCXRun(s, &text, hiddenStyles); err != nil {
					return "", err
				}
			case skipDOCXElement(value.Name.Local):
				if err := skipXMLElement(s); err != nil {
					return "", err
				}
			}
		case xml.EndElement:
			if value.Name.Local == "p" {
				return text.String(), nil
			}
		}
	}
}

func readDOCXRun(s *xmlScanner, text *strings.Builder, hiddenStyles map[string]bool) error {
	hidden := false
	for {
		token, err := s.next()
		if err != nil {
			return err
		}
		switch value := token.(type) {
		case xml.StartElement:
			switch value.Name.Local {
			case "vanish", "webHidden":
				if xmlOnAttr(value, "val") {
					hidden = true
				}
			case "rStyle":
				if hiddenStyles[xmlAttr(value, "val")] {
					hidden = true
				}
			case "t":
				part, err := readXMLTextElement(s, value.Name)
				if err != nil {
					return err
				}
				if !hidden {
					text.WriteString(part)
				}
			case "delText", "instrText":
				if _, err := readXMLTextElement(s, value.Name); err != nil {
					return err
				}
			case "tab":
				if !hidden {
					text.WriteByte('\t')
				}
			case "br", "cr":
				if !hidden {
					text.WriteByte('\n')
				}
			case "noBreakHyphen":
				if !hidden {
					text.WriteByte('-')
				}
			case "softHyphen":
				if !hidden {
					text.WriteByte('-')
				}
			default:
				if skipDOCXElement(value.Name.Local) {
					if err := skipXMLElement(s); err != nil {
						return err
					}
				}
			}
		case xml.EndElement:
			if value.Name.Local == "r" {
				return nil
			}
		}
	}
}

func writeDOCXTable(s *xmlScanner, budget *documentTextBudget, hiddenStyles map[string]bool) error {
	text, err := readDOCXTable(s, hiddenStyles)
	if err != nil {
		return err
	}
	budget.writeLine(text)
	return nil
}

func readDOCXTable(s *xmlScanner, hiddenStyles map[string]bool) (string, error) {
	lines := []string{}
	for {
		token, err := s.next()
		if err != nil {
			return "", err
		}
		switch value := token.(type) {
		case xml.StartElement:
			switch {
			case value.Name.Local == "tr":
				row, err := readDOCXRow(s, hiddenStyles)
				if err != nil {
					return "", err
				}
				if row != "" {
					lines = append(lines, row)
				}
			case skipDOCXElement(value.Name.Local):
				if err := skipXMLElement(s); err != nil {
					return "", err
				}
			}
		case xml.EndElement:
			if value.Name.Local == "tbl" {
				return strings.Join(lines, "\n"), nil
			}
		}
	}
}

func readDOCXRow(s *xmlScanner, hiddenStyles map[string]bool) (string, error) {
	cells := make([]string, 0, 4)
	for {
		token, err := s.next()
		if err != nil {
			return "", err
		}
		switch value := token.(type) {
		case xml.StartElement:
			switch {
			case value.Name.Local == "tc":
				cell, err := readDOCXCell(s, hiddenStyles)
				if err != nil {
					return "", err
				}
				cells = append(cells, cell)
			case skipDOCXElement(value.Name.Local):
				if err := skipXMLElement(s); err != nil {
					return "", err
				}
			}
		case xml.EndElement:
			if value.Name.Local == "tr" {
				return strings.Join(cells, " | "), nil
			}
		}
	}
}

func readDOCXCell(s *xmlScanner, hiddenStyles map[string]bool) (string, error) {
	parts := make([]string, 0, 2)
	for {
		token, err := s.next()
		if err != nil {
			return "", err
		}
		switch value := token.(type) {
		case xml.StartElement:
			switch {
			case value.Name.Local == "p":
				text, err := readDOCXParagraph(s, hiddenStyles)
				if err != nil {
					return "", err
				}
				if trimmed := strings.TrimSpace(text); trimmed != "" {
					parts = append(parts, trimmed)
				}
			case value.Name.Local == "tbl":
				table, err := readDOCXTable(s, hiddenStyles)
				if err != nil {
					return "", err
				}
				if table != "" {
					parts = append(parts, table)
				}
			case skipDOCXElement(value.Name.Local):
				if err := skipXMLElement(s); err != nil {
					return "", err
				}
			}
		case xml.EndElement:
			if value.Name.Local == "tc" {
				return strings.Join(parts, "\n"), nil
			}
		}
	}
}

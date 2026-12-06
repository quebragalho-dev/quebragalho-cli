package tools

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func referenceReadFileStats(path string) (int, int, string, error) {
	file, err := os.Open(path)
	if err != nil {
		return 0, 0, "", err
	}
	defer file.Close()
	hasher := sha256.New()
	reader := bufio.NewReader(file)
	lines := 0
	totalBytes := 0
	for {
		raw, _, err := readRawLine(reader)
		if err == io.EOF {
			break
		}
		if err != nil {
			return 0, 0, "", err
		}
		_, _ = hasher.Write(raw)
		totalBytes += len(raw)
		lines++
	}
	if lines == 0 {
		lines = 1
	}
	return lines, totalBytes, hex.EncodeToString(hasher.Sum(nil)), nil
}

func referenceAppendReadFileRange(output *outputBudgetBuilder, path string, startLine int, selectedLines int) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	reader := bufio.NewReader(file)
	lineNumber := 1
	emitted := 0
	for emitted < selectedLines {
		raw, ended, err := readRawLine(reader)
		if err == io.EOF {
			raw = nil
			ended = false
		} else if err != nil {
			return err
		}
		if lineNumber >= startLine {
			if emitted > 0 {
				output.WriteString("\n")
			}
			output.WriteString(strconv.Itoa(lineNumber))
			output.WriteString(readFileLinePrefixSeparator)
			output.WriteString(string(trimLineBreak(raw, ended)))
			emitted++
		}
		if err == io.EOF {
			break
		}
		lineNumber++
	}
	return nil
}

func referenceRenderReadFileRange(absolutePath string, relativePath string, total int, startLine int, endLine int, maxLines int, maxBytes int) Result {
	if startLine > total {
		return okResult(fmt.Sprintf("File: %s\n(offset %d is past the end of the file, which has %d lines)", relativePath, startLine, total))
	}
	if endLine == 0 || endLine > total {
		endLine = total
	}
	rangeNote := ""
	if endLine < startLine {
		rangeNote = fmt.Sprintf("(note: end_line %d was before start_line %d, so only line %d was read — pass end_line >= start_line to read a wider range)", endLine, startLine, startLine)
		endLine = startLine
	}
	truncated := false
	selectedLines := endLine - startLine + 1
	if maxLines > 0 && selectedLines > maxLines {
		selectedLines = maxLines
		truncated = true
	}
	lastLine := startLine + selectedLines - 1
	header := fmt.Sprintf("File: %s (%d lines)", relativePath, total)
	if startLine != 1 || endLine != total || maxLines > 0 {
		header = fmt.Sprintf("File: %s (lines %d-%d of %d)", relativePath, startLine, lastLine, total)
	}
	var budgetedOutput *outputBudgetBuilder
	if maxBytes > 0 {
		budgetedOutput = newOutputBudgetBuilder(maxBytes, "use offset/limit to request a smaller line range")
	} else {
		budgetedOutput = newHeadTailOutputBudgetBuilder(readOutputBudgetBytes, "use offset/limit to request a smaller line range")
	}
	budgetedOutput.WriteString(header)
	budgetedOutput.WriteString("\n")
	if rangeNote != "" {
		budgetedOutput.WriteString(rangeNote)
		budgetedOutput.WriteString("\n")
	}
	budgetedOutput.WriteString("\n")
	if err := referenceAppendReadFileRange(budgetedOutput, absolutePath, startLine, selectedLines); err != nil {
		return errorResult("Error reading file " + relativePath + ": " + err.Error())
	}
	if truncated {
		budgetedOutput.WriteString(fmt.Sprintf("\n\n[truncated: %d more line(s) in the requested range not shown; set offset=%d to continue]", endLine-lastLine, lastLine+1))
	}
	budgeted := budgetedOutput.Result()
	meta := map[string]string{}
	if maxBytes > 0 || budgeted.Truncated {
		for key, value := range outputBudgetMeta(budgeted) {
			meta[key] = value
		}
	}
	if truncated || budgeted.Truncated {
		meta["truncated"] = "true"
		if budgeted.Truncated {
			meta["truncation_reason"] = "byte_budget"
		} else {
			meta["truncation_reason"] = "limit"
		}
	}
	return Result{Status: StatusOK, Output: budgeted.Output, Truncated: truncated || budgeted.Truncated, Meta: meta}
}

func TestReadFileRangeMatchesReferenceImplementation(t *testing.T) {
	root := t.TempDir()
	longLine := strings.Repeat("x", 40*1024)
	files := map[string]string{
		"empty.txt":        "",
		"simple.txt":       "one\ntwo\nthree\n",
		"unterminated.txt": "one\ntwo\nthree",
		"crlf.txt":         "um\r\ndois\r\ntrês\r\n",
		"lone-cr.txt":      "one\rtwo\nthree\r",
		"unicode.txt":      "αβγ 🚀\nlinha válida \nfim\n",
		"blank.txt":        "\n\n\nlast\n",
		"nul.txt":          "a\x00b\nç\x00d\n",
		"invalid-utf8.txt": "ok\n\xff\xfe binary\nend",
		"long-line.txt":    "before\n" + longLine + "\nafter\n",
		"chunk-edge-a.txt": strings.Repeat("a", 32767) + "\nedge\n" + strings.Repeat("b", 32768) + "\nend",
		"chunk-edge-b.txt": strings.Repeat("a", 32768) + "\nedge\n" + strings.Repeat("b", 32769) + "\nend",
		"many.txt":         buildNumberedLines(300),
		"budget.txt":       buildWideNumberedLines(240, 700),
	}
	ranges := []struct {
		name     string
		start    int
		end      int
		maxLines int
		maxBytes int
	}{
		{"full", 1, 0, 0, 0},
		{"first", 1, 1, 0, 0},
		{"middle", 2, 3, 0, 0},
		{"last", 3, 0, 0, 0},
		{"past-end", 99, 0, 0, 0},
		{"backwards", 3, 2, 0, 0},
		{"max-one", 1, 0, 1, 0},
		{"max-two-middle", 2, 0, 2, 0},
		{"direct-budget", 1, 0, 0, readOutputBudgetBytes},
		{"direct-small-budget", 1, 0, 0, 256},
	}
	for name, content := range files {
		path := filepath.Join(root, name)
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		refLines, refBytes, refHash, err := referenceReadFileStats(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, tc := range ranges {
			t.Run(name+"/"+tc.name, func(t *testing.T) {
				stats, err := scanReadFileStatsWithRange(path, tc.start, readRangeEndOrdinal(tc.start, tc.end, tc.maxLines))
				if err != nil {
					t.Fatal(err)
				}
				if stats.lines != refLines || stats.bytes != refBytes || stats.hash != refHash {
					t.Fatalf("stats=(lines %d bytes %d hash %s), reference=(%d %d %s)", stats.lines, stats.bytes, stats.hash, refLines, refBytes, refHash)
				}
				got := renderReadFileRange(path, name, stats, tc.start, tc.end, tc.maxLines, tc.maxBytes)
				want := referenceRenderReadFileRange(path, name, refLines, tc.start, tc.end, tc.maxLines, tc.maxBytes)
				if got.Status != want.Status || got.Output != want.Output || got.Truncated != want.Truncated || !reflect.DeepEqual(got.Meta, want.Meta) {
					t.Fatalf("result differs\nstatus %q/%q truncated %v/%v meta %#v/%#v\nwant:\n%s\ngot:\n%s", got.Status, want.Status, got.Truncated, want.Truncated, got.Meta, want.Meta, want.Output, got.Output)
				}
			})
		}
	}
}

func TestReadFileToolOutputMatchesReferenceImplementation(t *testing.T) {
	root := t.TempDir()
	content := "α\n" + strings.Repeat("x", 40*1024) + "\r\nlast"
	path := filepath.Join(root, "sample.txt")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	lines, _, _, err := referenceReadFileStats(path)
	if err != nil {
		t.Fatal(err)
	}
	tool := NewScopedReadFileTool(root, nil)
	for _, args := range []map[string]any{
		{"path": "sample.txt"},
		{"path": "sample.txt", "offset": 2, "limit": 1},
		{"path": "sample.txt", "offset": 3, "limit": 5},
	} {
		result := tool.Run(context.Background(), args)
		start := 1
		end := 0
		maxLines := 0
		if value, ok := args["offset"].(int); ok {
			start = value
		}
		if value, ok := args["limit"].(int); ok {
			end = start + value - 1
		}
		want := referenceRenderReadFileRange(path, "sample.txt", lines, start, end, maxLines, readOutputBudgetBytes)
		if result.Output != want.Output {
			t.Fatalf("args %#v output differs\nwant:\n%s\ngot:\n%s", args, want.Output, result.Output)
		}
	}
}

func buildWideNumberedLines(count int, width int) string {
	var b strings.Builder
	for i := 1; i <= count; i++ {
		prefix := fmt.Sprintf("wide line %03d ", i)
		b.WriteString(prefix)
		b.WriteString(strings.Repeat("x", width-len(prefix)-1))
		b.WriteByte('\n')
	}
	return b.String()
}

func buildNumberedLines(count int) string {
	var b strings.Builder
	for i := 1; i <= count; i++ {
		fmt.Fprintf(&b, "line %03d\n", i)
	}
	return b.String()
}

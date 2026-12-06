package minify

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/scanner"
	"go/token"
	"path/filepath"
	"strings"
)

type Result struct {
	Content  string
	Language string
	Applied  bool
}

func File(path string, content []byte) Result {
	ext := strings.ToLower(filepath.Ext(path))
	if ext == ".go" {
		if out, ok := minifyGo(content); ok {
			return Result{Content: out, Language: "go", Applied: true}
		}
		if out, ok := minifyGoFragment(content); ok {
			return Result{Content: out, Language: "go-fragment", Applied: true}
		}
	} else if style, ok := commentStyles[ext]; ok {
		stripped := stripComments(string(content), style)
		return Result{Content: minifyGeneric([]byte(stripped)), Language: style.name, Applied: true}
	}
	return Result{Content: minifyGeneric(content), Language: "text", Applied: false}
}

func Fragment(path string, content []byte) Result {
	if strings.EqualFold(filepath.Ext(path), ".go") {
		if out, ok := minifyGo(content); ok {
			return Result{Content: out, Language: "go", Applied: true}
		}
		if out, ok := minifyGoFragment(content); ok {
			return Result{Content: out, Language: "go-fragment", Applied: true}
		}
	}
	return Result{Content: minifyGeneric(content), Language: "text", Applied: false}
}

func ContextualFragment(path string, source, content []byte, startOffset int) Result {
	if strings.EqualFold(filepath.Ext(path), ".go") && goFragmentStartsInsideToken(source, startOffset) {
		return Result{Content: minifyGeneric(content), Language: "text", Applied: false}
	}
	return Fragment(path, content)
}

func goFragmentStartsInsideToken(source []byte, startOffset int) bool {
	if startOffset <= 0 || startOffset >= len(source) {
		return false
	}
	fset := token.NewFileSet()
	file := fset.AddFile("", fset.Base(), len(source))
	var lexer scanner.Scanner
	lexer.Init(file, source, nil, scanner.ScanComments)
	for {
		position, kind, literal := lexer.Scan()
		if kind == token.EOF {
			return false
		}
		if kind != token.STRING && kind != token.COMMENT {
			continue
		}
		start := file.Offset(position)
		if startOffset > start && startOffset < start+len(literal) {
			return true
		}
	}
}

func minifyGoFragment(content []byte) (string, bool) {
	lines := strings.Split(strings.ReplaceAll(string(content), "\r\n", "\n"), "\n")
	if len(lines) > 1 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) > 512 {
		return "", false
	}
	for end := len(lines); end > 0; end-- {
		prefix := strings.Join(lines[:end], "\n")
		if compact, ok := parseGoDeclarations(prefix); ok {
			return joinCompactPrefix(compact, lines[end:]), true
		}
		if compact, ok := parseGoStatements(prefix); ok {
			return joinCompactPrefix(compact, lines[end:]), true
		}
	}
	return "", false
}

func parseGoDeclarations(fragment string) (string, bool) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "", "package compact\n"+fragment, parser.SkipObjectResolution)
	if err != nil || len(file.Decls) == 0 {
		return "", false
	}
	nodes := make([]ast.Node, len(file.Decls))
	for i, declaration := range file.Decls {
		nodes[i] = declaration
	}
	return printGoNodes(fset, nodes)
}

func parseGoStatements(fragment string) (string, bool) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "", "package compact\nfunc _(){\n"+fragment+"\n}", parser.SkipObjectResolution)
	if err != nil || len(file.Decls) != 1 {
		return "", false
	}
	function, ok := file.Decls[0].(*ast.FuncDecl)
	if !ok || function.Body == nil || len(function.Body.List) == 0 {
		return "", false
	}
	nodes := make([]ast.Node, len(function.Body.List))
	for i, statement := range function.Body.List {
		nodes[i] = statement
	}
	return printGoNodes(fset, nodes)
}

func printGoNodes(fset *token.FileSet, nodes []ast.Node) (string, bool) {
	var buf bytes.Buffer
	cfg := printer.Config{Mode: printer.TabIndent, Tabwidth: 1}
	for i, node := range nodes {
		if i > 0 {
			buf.WriteByte('\n')
		}
		if err := cfg.Fprint(&buf, fset, node); err != nil {
			return "", false
		}
	}
	return strings.TrimSpace(buf.String()), true
}

func joinCompactPrefix(compact string, remainder []string) string {
	tail := minifyGeneric([]byte(strings.Join(remainder, "\n")))
	if tail == "" {
		return compact
	}
	return compact + "\n" + tail
}

func minifyGo(content []byte) (string, bool) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "", content, parser.SkipObjectResolution)
	if err != nil {
		return "", false
	}
	var buf bytes.Buffer
	cfg := printer.Config{Mode: printer.TabIndent, Tabwidth: 1}
	if err := cfg.Fprint(&buf, fset, file); err != nil {
		return "", false
	}
	return strings.TrimRight(buf.String(), "\n"), true
}

func minifyGeneric(content []byte) string {
	normalized := strings.ReplaceAll(string(content), "\r\n", "\n")
	lines := strings.Split(normalized, "\n")
	out := make([]string, 0, len(lines))
	blankRun := 0
	for _, line := range lines {
		trimmed := strings.TrimRight(line, " \t")
		if trimmed == "" {
			blankRun++
			if blankRun > 1 {
				continue
			}
		} else {
			blankRun = 0
		}
		out = append(out, trimmed)
	}
	return strings.TrimRight(strings.Join(out, "\n"), "\n")
}

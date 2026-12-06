package repoinfo

import (
	"path"
	"strings"

	"github.com/quebragalho-dev/quebragalho-cli/internal/workspaceindex"
)

var extToLanguage = map[string]string{
	"go": "Go", "ts": "TypeScript", "tsx": "TypeScript", "js": "JavaScript",
	"jsx": "JavaScript", "mjs": "JavaScript", "cjs": "JavaScript",
	"py": "Python", "rs": "Rust", "java": "Java", "kt": "Kotlin", "kts": "Kotlin",
	"c": "C", "h": "C", "cc": "C++", "cpp": "C++", "cxx": "C++", "hpp": "C++", "hh": "C++",
	"cs": "C#", "rb": "Ruby", "php": "PHP", "swift": "Swift", "scala": "Scala",
	"sh": "Shell", "bash": "Shell", "zsh": "Shell",
	"sql": "SQL", "html": "HTML", "htm": "HTML", "css": "CSS", "scss": "SCSS", "sass": "SCSS",
	"proto": "Protobuf", "lua": "Lua", "dart": "Dart", "ex": "Elixir", "exs": "Elixir",
	"clj": "Clojure", "hs": "Haskell", "ml": "OCaml", "r": "R", "jl": "Julia",
	"vue": "Vue", "svelte": "Svelte", "pl": "Perl", "pm": "Perl", "groovy": "Groovy",
	"tf": "Terraform", "zig": "Zig", "nim": "Nim",
}

func languageForExt(ext string) (string, bool) {
	lang, ok := extToLanguage[ext]
	return lang, ok
}

func languageForPath(filePath string) (string, bool) {
	if lang := workspaceindex.LanguageForPath(filePath); lang != "" {
		switch lang {
		case "JSON", "Markdown", "TOML", "YAML":
			return "", false
		default:
			return lang, true
		}
	}
	return languageForExt(extForPath(filePath))
}

func extForPath(filePath string) string {
	return strings.ToLower(strings.TrimPrefix(path.Ext(path.Base(filePath)), "."))
}

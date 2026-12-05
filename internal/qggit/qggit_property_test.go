package qggit

import (
	"math/rand"
	"strings"
	"testing"
)

func TestParseNameStatusPreservesArbitraryNonNULPathsProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(20261205))
	statuses := []string{"M", "A", "D", "T", "U", "R100", "C75"}
	for iteration := 0; iteration < 160; iteration++ {
		count := 1 + rng.Intn(4)
		var encoded strings.Builder
		wantPaths := []string{}
		wantStatuses := []string{}
		for index := 0; index < count; index++ {
			code := statuses[rng.Intn(len(statuses))]
			encoded.WriteString(code)
			encoded.WriteByte(0)
			if code[0] == 'R' || code[0] == 'C' {
				encoded.WriteString(randomGitPath(rng, iteration))
				encoded.WriteByte(0)
			}
			path := randomGitPath(rng, iteration+index+1)
			encoded.WriteString(path)
			encoded.WriteByte(0)
			wantPaths = append(wantPaths, path)
			wantStatuses = append(wantStatuses, nameStatusName(code[:1]))
		}
		files := parseNameStatus(encoded.String())
		if len(files) != len(wantPaths) {
			t.Fatalf("iteration %d: parsed %d files, want %d; input %q files %#v", iteration, len(files), len(wantPaths), encoded.String(), files)
		}
		for index, file := range files {
			if file.Path != wantPaths[index] || file.Status != wantStatuses[index] {
				t.Fatalf("iteration %d file %d: got (%q, %q), want (%q, %q); input %q", iteration, index, file.Path, file.Status, wantPaths[index], wantStatuses[index], encoded.String())
			}
		}
	}
}

func randomGitPath(rng *rand.Rand, iteration int) string {
	alphabet := []rune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789._- /\\'\"éñ")
	length := 1 + rng.Intn(28)
	path := make([]rune, length)
	for index := range path {
		path[index] = alphabet[rng.Intn(len(alphabet))]
	}
	breakChar := '\n'
	if iteration%2 == 1 {
		breakChar = '\t'
	}
	position := rng.Intn(len(path))
	path[position] = breakChar
	return string(path)
}

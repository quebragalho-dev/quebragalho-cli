package sandbox

import (
	"math/rand"
	"strings"
	"testing"
)

func TestUnsafeCommandPrefixRejectsLauncherSpellingVariantsProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(20261205))
	for iteration := 0; iteration < 240; iteration++ {
		program := randomLauncherSpelling(rng)
		if !unsafeCommandPrefix([]string{program}) {
			t.Fatalf("iteration %d: unsafeCommandPrefix([%q]) = false, want true", iteration, program)
		}
	}
}

func TestUnsafeCommandPrefixKeepsOrdinaryExecutableNamesGrantableProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(20261206))
	ordinary := []string{
		"cargo", "go", "ls", "rg", "7z", "base64", "kubectl", "docker", "sha256sum",
		"gcc-13", "node-gyp", "python3-config", "s3cmd", "cat", "zstd", "sqlite3",
		"yt-dlp", "perl-doc", "php-fpm", "ruby-lsp", "lua-language-server", "nodemon",
	}
	for iteration := 0; iteration < 160; iteration++ {
		program := ordinary[rng.Intn(len(ordinary))]
		prefix := []string{program, "arg"}
		if unsafeCommandPrefix(prefix) {
			t.Fatalf("iteration %d: unsafeCommandPrefix(%q) = true, want false", iteration, prefix)
		}
	}
}

func randomLauncherSpelling(rng *rand.Rand) string {
	families := []struct {
		base     string
		versions []string
		channels []string
		abis     []string
	}{
		{"python", []string{"", "2", "2.7", "3", "3.11", "3.12", "3.13", "3.13.1"}, []string{"", "-dbg", "-debug"}, []string{"", "m", "d", "t", "td", "dm"}},
		{"pythonw", []string{"", "3", "3.11"}, []string{""}, []string{"", "m", "t"}},
		{"pypy", []string{"", "3", "3.10"}, []string{""}, []string{""}},
		{"node", []string{"", "18", "20", "22"}, []string{"", "-nightly", "-beta", "-debug"}, []string{""}},
		{"nodejs", []string{"", "20"}, []string{""}, []string{""}},
		{"bash", []string{"", "5"}, []string{"", "-static", "-beta"}, []string{""}},
		{"pwsh", []string{"", "7"}, []string{"", "-preview", "-beta"}, []string{""}},
		{"powershell", []string{""}, []string{""}, []string{""}},
		{"perl", []string{"", "5", "5.36"}, []string{""}, []string{""}},
		{"ruby", []string{"", "3", "3.2"}, []string{""}, []string{""}},
		{"php", []string{"", "8", "8.3"}, []string{""}, []string{""}},
		{"lua", []string{"", "5", "5.4"}, []string{""}, []string{""}},
	}
	family := families[rng.Intn(len(families))]
	version := family.versions[rng.Intn(len(family.versions))]
	abi := ""
	if version != "" {
		abi = family.abis[rng.Intn(len(family.abis))]
	}
	program := family.base + version + abi + family.channels[rng.Intn(len(family.channels))]
	if rng.Intn(3) == 0 {
		program += []string{".exe", ".cmd", ".bat", ".com", ".ps1"}[rng.Intn(5)]
	}
	if rng.Intn(4) == 0 {
		program += strings.Repeat(".", 1+rng.Intn(2))
	}
	if rng.Intn(4) == 0 {
		program += " "
	}
	if rng.Intn(2) == 0 {
		program = mixedLauncherCase(rng, program)
	}
	return program
}

func mixedLauncherCase(rng *rand.Rand, value string) string {
	runes := []rune(value)
	for index, r := range runes {
		if r >= 'a' && r <= 'z' && rng.Intn(2) == 0 {
			runes[index] = r - 'a' + 'A'
		}
	}
	return string(runes)
}

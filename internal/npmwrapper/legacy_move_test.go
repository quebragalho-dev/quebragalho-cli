package npmwrapper

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const (
	legacyPackageName  = "@quebragalho-dev/cli"
	currentPackageName = "@quebragalho/cli"
	bridgeVersion      = "0.0.16"
)

type moveFixture struct {
	prefix string
	// Node resolves the script path (/var is /private/var on macOS).
	canonicalPrefix string
	legacyRoot      string
	currentRoot     string
	npmLog          string
	runLog          string
}

func fakeBinary(label string, runLog string) string {
	return "#!/bin/sh\n" +
		"echo \"" + label + " just=$QG_UPDATE_JUST_INSTALLED tried=$QG_NPM_MOVE_TRIED $*\" >> " + shellQuote(runLog) + "\n" +
		"if [ -z \"$QG_UPDATE_JUST_INSTALLED\" ] && [ \"$1\" = upgrade ]; then\n" +
		"  printf '{\"version\":\"" + bridgeVersion + "\"}' > \"$QG_NPM_UPDATE_HANDOFF\"\n" +
		"fi\n" +
		"exit 0\n"
}

func writeInstallTemplate(t *testing.T, dir string, name string, binary string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	wrapper, err := os.ReadFile(filepath.Join(repoRoot(t), "bin", "qg.js"))
	if err != nil {
		t.Fatalf("ReadFile wrapper: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bin", "qg.js"), wrapper, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `{"name":"` + name + `","version":"` + bridgeVersion + `","bin":{"qg":"bin/qg.js"}}`
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "qg"), []byte(binary), 0o755); err != nil {
		t.Fatal(err)
	}
}

func newMoveFixture(t *testing.T) moveFixture {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("move fixtures are POSIX shell scripts; Windows is covered by E2E VMs")
	}
	prefix := t.TempDir()
	canonical, err := filepath.EvalSymlinks(prefix)
	if err != nil {
		t.Fatal(err)
	}
	f := moveFixture{
		prefix:          prefix,
		canonicalPrefix: canonical,
		legacyRoot:      filepath.Join(prefix, "lib", "node_modules", "@quebragalho-dev", "cli"),
		currentRoot:     filepath.Join(prefix, "lib", "node_modules", "@quebragalho", "cli"),
		npmLog:          filepath.Join(prefix, "npm-calls.log"),
		runLog:          filepath.Join(prefix, "qg-runs.log"),
	}
	legacyTemplate := filepath.Join(prefix, "templates", "legacy")
	currentTemplate := filepath.Join(prefix, "templates", "current")
	writeInstallTemplate(t, legacyTemplate, legacyPackageName, fakeBinary("legacy", f.runLog))
	writeInstallTemplate(t, currentTemplate, currentPackageName, fakeBinary("current", f.runLog))
	if err := os.MkdirAll(filepath.Dir(f.legacyRoot), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(legacyTemplate, f.legacyRoot); err != nil {
		t.Fatal(err)
	}
	writeInstallTemplate(t, legacyTemplate, legacyPackageName, fakeBinary("legacy", f.runLog))

	npm := "#!/bin/sh\n" +
		"echo \"$*\" >> " + shellQuote(f.npmLog) + "\n" +
		"case \"$1:$5\" in\n" +
		"  uninstall:" + legacyPackageName + ")\n" +
		"    rm -rf " + shellQuote(f.legacyRoot) + "; exit 0 ;;\n" +
		"  install:" + currentPackageName + "@*)\n" +
		"    [ -n \"$QG_FAKE_NPM_FAIL_CURRENT\" ] && exit 1\n" +
		"    mkdir -p " + shellQuote(filepath.Dir(f.currentRoot)) + " && cp -R " + shellQuote(currentTemplate) + " " + shellQuote(f.currentRoot) + "; exit 0 ;;\n" +
		"  install:" + legacyPackageName + "@*)\n" +
		"    cp -R " + shellQuote(legacyTemplate) + " " + shellQuote(f.legacyRoot) + "; exit 0 ;;\n" +
		"esac\n" +
		"exit 1\n"
	shimDir := filepath.Join(prefix, "shims")
	if err := os.MkdirAll(shimDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(shimDir, "npm"), []byte(npm), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", shimDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("QG_UPDATE_JUST_INSTALLED", "")
	t.Setenv("QG_NPM_MOVE_TRIED", "")
	t.Setenv("QG_FAKE_NPM_FAIL_CURRENT", "")
	return f
}

func (f moveFixture) legacyWrapper() string {
	return filepath.Join(f.legacyRoot, "bin", "qg.js")
}

func (f moveFixture) npmCalls(t *testing.T) []string {
	t.Helper()
	if _, err := os.Stat(f.npmLog); os.IsNotExist(err) {
		return nil
	}
	return readLines(t, f.npmLog)
}

func (f moveFixture) uninstallLegacy() string {
	return "uninstall -g --prefix " + f.canonicalPrefix + " " + legacyPackageName
}

func (f moveFixture) install(spec string) string {
	return "install -g --prefix " + f.canonicalPrefix + " " + spec
}

func assertLines(t *testing.T, what string, got []string, want []string) {
	t.Helper()
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("%s =\n  %s\nwant\n  %s", what, strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

func TestWrapperLegacyUpgradeMovesToTheCurrentName(t *testing.T) {
	f := newMoveFixture(t)
	_, stderr, exitCode := runWrapperFixtureWithEnv(t, f.legacyWrapper(), nil, "upgrade")
	if exitCode != wrapperExitSuccess {
		t.Fatalf("exit = %d, want 0; stderr=%q", exitCode, stderr)
	}
	assertLines(t, "npm calls", f.npmCalls(t), []string{
		f.uninstallLegacy(),
		f.install(currentPackageName + "@" + bridgeVersion),
	})
	assertLines(t, "qg runs", readLines(t, f.runLog), []string{
		"legacy just= tried= upgrade",
		"current just=" + bridgeVersion + " tried= upgrade",
	})
	if _, err := os.Stat(f.legacyRoot); !os.IsNotExist(err) {
		t.Fatalf("the legacy install must be gone, stat err = %v", err)
	}
	if !strings.Contains(stderr, "trocando "+legacyPackageName+" por "+currentPackageName) {
		t.Fatalf("stderr = %q, want the move announced", stderr)
	}
}

func TestWrapperLegacyMovesRightAfterAnUpdate(t *testing.T) {
	f := newMoveFixture(t)
	_, stderr, exitCode := runWrapperFixtureWithEnv(t, f.legacyWrapper(), []string{"QG_UPDATE_JUST_INSTALLED=" + bridgeVersion}, "--version")
	if exitCode != wrapperExitSuccess {
		t.Fatalf("exit = %d, want 0; stderr=%q", exitCode, stderr)
	}
	assertLines(t, "npm calls", f.npmCalls(t), []string{
		f.uninstallLegacy(),
		f.install(currentPackageName + "@" + bridgeVersion),
	})
	assertLines(t, "qg runs", readLines(t, f.runLog), []string{
		"current just=" + bridgeVersion + " tried= --version",
	})
}

func TestWrapperLegacyMoveFailurePutsTheOldNameBack(t *testing.T) {
	f := newMoveFixture(t)
	_, stderr, exitCode := runWrapperFixtureWithEnv(t, f.legacyWrapper(), []string{"QG_FAKE_NPM_FAIL_CURRENT=1"}, "upgrade")
	if exitCode != wrapperExitSuccess {
		t.Fatalf("exit = %d, want 0 (the old install opens again); stderr=%q", exitCode, stderr)
	}
	assertLines(t, "npm calls", f.npmCalls(t), []string{
		f.uninstallLegacy(),
		f.install(currentPackageName + "@" + bridgeVersion),
		f.install(legacyPackageName + "@" + bridgeVersion),
	})
	assertLines(t, "qg runs", readLines(t, f.runLog), []string{
		"legacy just= tried= upgrade",
		"legacy just=" + bridgeVersion + " tried= upgrade",
	})
	if _, err := os.Stat(f.legacyRoot); err != nil {
		t.Fatalf("the legacy install must be back: %v", err)
	}
	for _, want := range []string{
		"o qg continua em " + legacyPackageName,
		"\n  npm uninstall -g --prefix \"" + f.canonicalPrefix + "\" " + legacyPackageName + "\n",
		"\n  npm install -g --prefix \"" + f.canonicalPrefix + "\" " + currentPackageName + "\n",
	} {
		if !strings.Contains(stderr, want) {
			t.Fatalf("stderr = %q, want %q", stderr, want)
		}
	}
}

func TestWrapperCurrentNameNeverMoves(t *testing.T) {
	f := newMoveFixture(t)
	if err := os.MkdirAll(filepath.Dir(f.currentRoot), 0o755); err != nil {
		t.Fatal(err)
	}
	writeInstallTemplate(t, f.currentRoot, currentPackageName, fakeBinary("current", f.runLog))
	_, stderr, exitCode := runWrapperFixtureWithEnv(t, filepath.Join(f.currentRoot, "bin", "qg.js"), []string{"QG_UPDATE_JUST_INSTALLED=" + bridgeVersion}, "--version")
	if exitCode != wrapperExitSuccess {
		t.Fatalf("exit = %d, want 0; stderr=%q", exitCode, stderr)
	}
	if calls := f.npmCalls(t); len(calls) != 0 {
		t.Fatalf("npm calls = %q, want none", calls)
	}
	assertLines(t, "qg runs", readLines(t, f.runLog), []string{
		"current just=" + bridgeVersion + " tried= --version",
	})
}

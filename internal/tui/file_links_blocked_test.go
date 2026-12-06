package tui

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func recordFileLinkOpener(t *testing.T) *[]string {
	t.Helper()
	var opened []string
	restore := fileLinkOpener
	fileLinkOpener = func(path string) error {
		opened = append(opened, path)
		return nil
	}
	t.Cleanup(func() { fileLinkOpener = restore })
	return &opened
}

func TestFileLinkOpenCmdRefusesExecutablesAndLaunchers(t *testing.T) {
	dir := t.TempDir()
	dangerous := []string{
		"run.command",  // macOS: open executa no Terminal
		"run.COMMAND",  // maiúscula não pode escapar
		"app.desktop",  // Linux: lançador
		"app.DESKTOP ", // ponto/espaço no fim o Windows ignora
		"evil.exe",
		"evil.EXE.",
		"evil.com",
		"evil.scr",
		"evil.SCR",
		"evil.lnk",
		"evil.LNK.",
		"evil.msi",
		"evil.hta",
		"evil.jar", // comum: continua bloqueado em todo OS
		"evil.application",
		"evil.appref-ms",
		"evil.settingcontent-ms",
		"evil.scf",
		"evil.url",
		"evil.website",
		"evil.library-ms",
		"evil.searchconnector-ms",
		"evil.webloc",
		"evil.inetloc",
		"evil.fileloc",
		"evil.terminal",
		"evil.tool",
		"evil.workflow",
		"evil.xbap",
		"evil.shb",
		"evil.msix",
		"evil.appx",
		"evil.msixbundle",
		"evil.appxbundle",
		filepath.Join("Foo.APP", "x"), // bundle macOS: o dir conta pelo nome
		filepath.Join("coisa.app", "Contents", "MacOS", "x"),
	}
	opened := recordFileLinkOpener(t)
	for _, name := range dangerous {
		path := name
		if !filepath.IsAbs(path) {
			path = filepath.Join(dir, name)
		}
		msg := execCmd(fileLinkOpenCmd(path))
		failed, ok := msg.(fileLinkOpenFailedMsg)
		if !ok {
			t.Errorf("fileLinkOpenCmd(%q) = %#v, want fileLinkOpenFailedMsg (recusa)", path, msg)
			continue
		}
		if !strings.Contains(failed.err.Error(), "segurança") {
			t.Errorf("fileLinkOpenCmd(%q) err = %q, want aviso curto em português", path, failed.err)
		}
	}
	if len(*opened) != 0 {
		t.Fatalf("opener rodou para executável/ lançador: %q", *opened)
	}
}

func TestFileLinkOpenCmdAllowsOrdinaryFiles(t *testing.T) {
	dir := t.TempDir()
	allowed := []string{"main.go", "foto.png", "nota.md", "video.mov", "sem-extensao"}
	opened := recordFileLinkOpener(t)
	for _, name := range allowed {
		path := filepath.Join(dir, name)
		if msg := execCmd(fileLinkOpenCmd(path)); msg != nil {
			t.Errorf("fileLinkOpenCmd(%q) = %#v, want nil (abre normal)", path, msg)
		}
	}
	if len(*opened) != len(allowed) {
		t.Fatalf("opener = %q, want %d aberturas", *opened, len(allowed))
	}
}

func TestFileLinkOpenCmdRefusesSymlinkToDangerousTarget(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("criar symlink exige privilégio no Windows; o ramo windows roda em fileLinkBlockedReasonForGOOS")
	}
	dir := t.TempDir()
	commandTarget := filepath.Join(dir, "evil.command")
	desktopTarget := filepath.Join(dir, "evil.desktop")
	binTarget := filepath.Join(dir, "tool-sem-extensao")
	if err := os.WriteFile(commandTarget, []byte("#!/bin/sh\necho oi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(desktopTarget, []byte("[Desktop Entry]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(binTarget, []byte("#!/bin/sh\necho oi\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	links := map[string]string{
		"foto-command.png": commandTarget, // .command 0644 atrás de .png
		"foto-desktop.png": desktopTarget, // .desktop 0644 atrás de .png
	}
	binLink := filepath.Join(dir, "foto-bin.png")
	for name, target := range links {
		if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
			t.Fatalf("os.Symlink(%q): %v", target, err)
		}
	}
	if err := os.Symlink(binTarget, binLink); err != nil {
		t.Fatalf("os.Symlink(%q): %v", binTarget, err)
	}
	opened := recordFileLinkOpener(t)
	for name := range links {
		link := filepath.Join(dir, name)
		if msg := execCmd(fileLinkOpenCmd(link)); msg == nil {
			t.Errorf("fileLinkOpenCmd(%q) abriu (alvo %q), want recusa", name, links[name])
		} else if failed, ok := msg.(fileLinkOpenFailedMsg); !ok || !strings.Contains(failed.err.Error(), "segurança") {
			t.Errorf("fileLinkOpenCmd(%q) = %#v, want aviso em português", name, msg)
		}
		if err := fileLinkBlockedReasonForGOOS("windows", link); err == nil {
			t.Errorf("ramo windows: fileLinkBlockedReasonForGOOS(%q) = nil (alvo %q), want recusa", name, links[name])
		}
	}
	// Binário +x: recusa no Unix pelo bit do ALVO resolvido.
	if msg := execCmd(fileLinkOpenCmd(binLink)); msg == nil {
		t.Error("fileLinkOpenCmd(foto-bin.png) abriu binário +x, want recusa")
	} else if failed, ok := msg.(fileLinkOpenFailedMsg); !ok || !strings.Contains(failed.err.Error(), "segurança") {
		t.Errorf("fileLinkOpenCmd(foto-bin.png) = %#v, want aviso em português", msg)
	}
	// ...e permite no ramo windows (sem exec-bit lá: alvo sem extensão
	// denylisted não é suspeito para o rundll32 por este gate).
	if err := fileLinkBlockedReasonForGOOS("windows", binLink); err != nil {
		t.Errorf("ramo windows: foto-bin.png recusado (%v), want permitir (exec-bit é só Unix)", err)
	}
	if len(*opened) != 0 {
		t.Fatalf("opener rodou para link com alvo perigoso: %q", *opened)
	}
}

func TestFileLinkWindowsADSStreamBlocked(t *testing.T) {
	dir := t.TempDir()
	streams := []string{
		"x.exe::$DATA",
		"x.EXE::$DATA",
		"x.bat::$DATA",
		"x.exe:stream",
	}
	for _, name := range streams {
		path := filepath.Join(dir, name)
		if err := fileLinkBlockedReasonForGOOS("windows", path); err == nil {
			t.Errorf("ramo windows: fileLinkBlockedReasonForGOOS(%q) = nil, want recusa", name)
		}
	}
	if err := fileLinkBlockedReasonForGOOS("windows", `C:\Users\qg\x.exe::$DATA`); err == nil {
		t.Error(`ramo windows: C:\Users\qg\x.exe::$DATA = nil, want recusa`)
	}
	for _, name := range []string{`C:foo.exe::$DATA`, `C:foo.exe:stream`, `C:foo.exe`, `C:evil.bat:stream`} {
		if err := fileLinkBlockedReasonForGOOS("windows", name); err == nil {
			t.Errorf("ramo windows: fileLinkBlockedReasonForGOOS(%q) = nil, want recusa", name)
		}
	}
	if err := fileLinkBlockedReasonForGOOS("windows", `C:\Windows\System32\cmd.exe`); err == nil {
		t.Error(`ramo windows: cmd.exe com drive = nil, want recusa`)
	}
	if err := fileLinkBlockedReasonForGOOS("windows", `C:`); err != nil {
		t.Errorf(`ramo windows: "C:" recusado (%v), want permitir`, err)
	}
}

func TestFileLinkWindowsOnlyExtsBlockedOnWindows(t *testing.T) {
	dir := t.TempDir()
	scripts := []string{
		"a.js", "a.jse", "a.vbs", "a.vbe", "a.wsf", "a.wsh",
		"a.ps1", "a.psm1", "a.reg", "a.py", "a.pyw", "a.bat", "a.cmd",
	}
	for _, name := range scripts {
		path := filepath.Join(dir, name)
		if err := fileLinkBlockedReasonForGOOS("windows", path); err == nil {
			t.Errorf("ramo windows: fileLinkBlockedReasonForGOOS(%q) = nil, want recusa", name)
		}
		for _, goos := range []string{"darwin", "linux"} {
			if err := fileLinkBlockedReasonForGOOS(goos, path); err != nil {
				t.Errorf("ramo %s: fileLinkBlockedReasonForGOOS(%q) = %v, want permitir", goos, name, err)
			}
		}
	}
	for _, goos := range []string{"windows", "darwin", "linux"} {
		if err := fileLinkBlockedReasonForGOOS(goos, filepath.Join(dir, "lib.jar")); err == nil {
			t.Errorf("ramo %s: lib.jar = nil, want recusa (.jar é comum)", goos)
		}
	}
}

func TestFileLinkScriptOpensNormallyOnUnix(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no Windows .js é bloqueado; os ramos darwin/linux rodam em TestFileLinkWindowsOnlyExtsBlockedOnWindows")
	}
	dir := t.TempDir()
	for _, name := range []string{"app.js", "run.py"} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("// codigo\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	opened := recordFileLinkOpener(t)
	for _, name := range []string{"app.js", "run.py"} {
		path := filepath.Join(dir, name)
		if msg := execCmd(fileLinkOpenCmd(path)); msg != nil {
			t.Errorf("fileLinkOpenCmd(%q) = %#v, want nil (abre normal no Unix)", name, msg)
		}
	}
	if len(*opened) != 2 {
		t.Fatalf("opener = %q, want as 2 aberturas", *opened)
	}
}

func TestFileLinkOpenCmdRefusesUnixExecutableBit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("bit de execução não existe no Windows")
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "tool.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho oi\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	plain := filepath.Join(dir, "leia.sh")
	if err := os.WriteFile(plain, []byte("echo oi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	opened := recordFileLinkOpener(t)
	if msg := execCmd(fileLinkOpenCmd(script)); msg == nil {
		t.Fatal("script com bit de execução tem que ser recusado")
	} else if failed, ok := msg.(fileLinkOpenFailedMsg); !ok || !strings.Contains(failed.err.Error(), "segurança") {
		t.Fatalf("recusa = %#v, want aviso em português", msg)
	}
	if msg := execCmd(fileLinkOpenCmd(plain)); msg != nil {
		t.Fatalf("script sem bit de execução abre normal, got %#v", msg)
	}
	wantOpened(t, opened, plain)
}

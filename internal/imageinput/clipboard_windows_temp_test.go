package imageinput

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func fakeWindowsPowershell(t *testing.T, capturePath string) {
	t.Helper()
	dir := t.TempDir()
	body := "#!/bin/sh\n" +
		"script=\"$3\"\n" +
		"case \"$script\" in\n" +
		"*ContainsImage*) printf 'True'; exit 0;;\n" +
		"esac\n" +
		"dest=$(printf '%s' \"$script\" | sed -n \"s/.*Save('\\\\(.*\\\\)', \\\\[System.*/\\\\1/p\")\n" +
		"dest=$(printf '%s' \"$dest\" | sed \"s/''/'/g\")\n" +
		"printf '\\211PNG\\r\\n\\032\\nPADPAD' > \"$dest\"\n" +
		"printf '%s' \"$dest\" > \"" + capturePath + "\"\n"
	if err := os.WriteFile(filepath.Join(dir, "powershell"), []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestReadClipboardImageWindowsApplies0600(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("helper falso é um script POSIX")
	}
	root := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", root)
	t.Setenv("HOME", root)

	capture := filepath.Join(root, "dest.txt")
	fakeWindowsPowershell(t, capture)

	var gotMode os.FileMode
	called := false
	restore := clipboardChmod
	clipboardChmod = func(name string, mode os.FileMode) error {
		called = true
		gotMode = mode
		return os.Chmod(name, mode)
	}
	t.Cleanup(func() { clipboardChmod = restore })

	data, err := readClipboardImageWindows()
	if err != nil {
		t.Fatalf("readClipboardImageWindows: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("readClipboardImageWindows devolveu vazio, want o PNG do falso")
	}
	if !called {
		t.Fatal("clipboardChmod não foi chamado: o 0600 pós-escrita sumiu")
	}
	if gotMode != 0o600 {
		t.Fatalf("chmod com modo %o, want 0600", gotMode)
	}
}

func TestReadClipboardImageWindowsUsesPrivateTempDir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("helper falso é um script POSIX")
	}
	root := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", root)
	t.Setenv("HOME", root)

	capture := filepath.Join(root, "dest.txt")
	fakeWindowsPowershell(t, capture)

	data, err := readClipboardImageWindows()
	if err != nil {
		t.Fatalf("readClipboardImageWindows: %v", err)
	}
	wantPNG := append([]byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}, "PADPAD"...)
	if !bytes.Equal(data, wantPNG) {
		t.Fatalf("bytes = %q, want o PNG que o falso salvou", data)
	}
	raw, err := os.ReadFile(capture)
	if err != nil {
		t.Fatalf("o falso não registrou o destino: %v", err)
	}
	dest := strings.TrimSpace(string(raw))
	wantDir := mustClipboardTempDir(t)
	if got := filepath.Dir(dest); got != wantDir {
		t.Fatalf("PNG do clipboard em %q, want a pasta privada %q", dest, wantDir)
	}
	if info, err := os.Stat(wantDir); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("pasta privada com permissão aberta: %v (err=%v)", info, err)
	}
}

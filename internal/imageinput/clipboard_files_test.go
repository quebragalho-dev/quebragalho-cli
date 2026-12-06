package imageinput

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestClipboardFileURLToPath(t *testing.T) {
	type urlCase struct {
		name   string
		uri    string
		want   string
		wantOK bool
	}
	cases := []urlCase{
		{name: "http nao e arquivo", uri: "https://example.com/foto.png"},
		{name: "texto puro nao e uri", uri: "/home/u/foto.png"},
		{name: "vazio", uri: ""},
	}
	if runtime.GOOS == "windows" {
		cases = append(cases,
			urlCase{name: "unidade simples", uri: "file:///C:/Users/u/foto.png", want: "C:/Users/u/foto.png", wantOK: true},
			urlCase{name: "espaco escapado", uri: "file:///C:/Users/u/foto%20nova.png", want: "C:/Users/u/foto nova.png", wantOK: true},
			urlCase{name: "localhost", uri: "file://localhost/C:/Users/u/foto.png", want: "C:/Users/u/foto.png", wantOK: true},
		)
	} else {
		cases = append(cases,
			urlCase{name: "uri simples", uri: "file:///home/u/foto.png", want: "/home/u/foto.png", wantOK: true},
			urlCase{name: "espaco escapado", uri: "file:///home/u/foto%20nova.png", want: "/home/u/foto nova.png", wantOK: true},
			urlCase{name: "localhost", uri: "file://localhost/home/u/foto.png", want: "/home/u/foto.png", wantOK: true},
		)
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := ClipboardFileURLToPath(tc.uri)
			if ok != tc.wantOK || got != tc.want {
				t.Fatalf("ClipboardFileURLToPath(%q) = (%q, %v), want (%q, %v)",
					tc.uri, got, ok, tc.want, tc.wantOK)
			}
		})
	}
}

func TestWriteClipboardTempPrivateDir(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		t.Setenv("HOME", dir)
	}

	png := []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A, 0x00}
	path, err := WriteClipboardTemp(png, ".png")
	if err != nil {
		t.Fatalf("WriteClipboardTemp: %v", err)
	}
	defer os.Remove(path)

	if got := filepath.Dir(path); got != mustClipboardTempDir(t) {
		t.Fatalf("temporário fora da pasta privada do qg: %q", got)
	}
	if runtime.GOOS != "windows" {
		if info, err := os.Stat(path); err != nil || info.Mode().Perm()&0o077 != 0 {
			t.Fatalf("temporário com permissão aberta: %v (err=%v)", info, err)
		}
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != string(png) {
		t.Fatalf("conteúdo do temporário divergiu (err=%v)", err)
	}
}

func mustClipboardTempDir(t *testing.T) string {
	t.Helper()
	dir, err := ClipboardTempDir()
	if err != nil {
		t.Fatalf("ClipboardTempDir: %v", err)
	}
	return dir
}

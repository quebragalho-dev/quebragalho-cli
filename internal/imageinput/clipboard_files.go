package imageinput

import (
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/quebragalho-dev/quebragalho-cli/internal/config"
)

var ErrClipboardToolMissing error = clipboardNotice(
	"Para colar imagens no Linux, instale wl-clipboard (Wayland) ou xclip (X11).")

func ClipboardFileURLToPath(uri string) (string, bool) {
	uri = strings.TrimSpace(uri)
	if uri == "" {
		return "", false
	}
	rest, ok := strings.CutPrefix(uri, "file://")
	if !ok {
		return "", false
	}
	if strings.HasPrefix(rest, "localhost") {
		rest = strings.TrimPrefix(rest, "localhost")
		if rest != "" && !strings.HasPrefix(rest, "/") {
			return "", false
		}
	}
	decoded, err := url.PathUnescape(rest)
	if err != nil {
		return "", false
	}
	if runtime.GOOS == "windows" {
		if len(decoded) >= 3 && decoded[0] == '/' && decoded[2] == ':' && isDriveLetter(decoded[1]) {
			decoded = decoded[1:]
		}
	}
	if decoded == "" || !filepath.IsAbs(decoded) {
		return "", false
	}
	return decoded, true
}

func isDriveLetter(c byte) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z'
}

func ClipboardTempDir() (string, error) {
	base, err := config.UserConfigDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(base, "qg", "clipboard")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return dir, nil
}

func WriteClipboardTemp(data []byte, ext string) (string, error) {
	dir, err := ClipboardTempDir()
	if err != nil {
		return "", err
	}
	if ext == "" || ext[0] != '.' {
		ext = ".png"
	}
	f, err := os.CreateTemp(dir, "paste-*"+ext)
	if err != nil {
		return "", err
	}
	name := f.Name()
	if _, err := f.Write(data); err != nil {
		f.Close()
		os.Remove(name)
		return "", err
	}
	if err := f.Close(); err != nil {
		os.Remove(name)
		return "", err
	}
	if err := os.Chmod(name, 0o600); err != nil {
		os.Remove(name)
		return "", err
	}
	return name, nil
}

type ClipboardContent struct {
	Image     []byte
	MediaType string
	Files     []string
}

var (
	clipboardImageReader = ReadClipboardImage
	clipboardFilesReader = ReadClipboardFiles
)

func ReadClipboardContent() (ClipboardContent, error) {
	if runtime.GOOS == "darwin" {
		return readClipboardContentDarwin(false)
	}
	return readClipboardContentSeparately()
}

func readClipboardContentSeparately() (ClipboardContent, error) {
	var out ClipboardContent
	data, mediaType, err := clipboardImageReader()
	if err != nil {
		return ClipboardContent{}, err
	}
	if data != nil {
		out.Image, out.MediaType = data, mediaType
	}
	files, ferr := clipboardFilesReader()
	if ferr != nil {
		if data == nil {
			return ClipboardContent{}, ferr
		}
	} else {
		out.Files = files
	}
	return out, nil
}

func ReadClipboardFiles() ([]string, error) {
	switch runtime.GOOS {
	case "windows":
		return windowsClipboardFileList()
	case "darwin":
		return darwinClipboardFileURLs()
	case "linux":
		return linuxClipboardFileList()
	default:
		return nil, nil
	}
}

var (
	darwinClipboardFileURLs  = readClipboardFilesDarwin
	windowsClipboardFileList = readClipboardFilesWindows
	linuxClipboardFileList   = readClipboardFilesLinux
)

func readClipboardFilesDarwin() ([]string, error) {
	content, err := readClipboardContentDarwin(false)
	if err != nil {
		if IsClipboardTimeout(err) {
			return nil, err
		}
		return nil, nil
	}
	return content.Files, nil
}

func readClipboardFilesWindows() ([]string, error) {
	if out, err := runClipboardStdout("powershell", "-NoProfile", "-Command",
		"(Get-Clipboard -Format FileDropList) -join \"`n\""); err == nil {
		return splitClipboardLines(string(out)), nil
	} else if IsClipboardTimeout(err) {
		return nil, err
	}
	out, err := runClipboardStdout("powershell", "-NoProfile", "-Command",
		`Add-Type -AssemblyName System.Windows.Forms; $f = [System.Windows.Forms.Clipboard]::GetFileDropList(); if ($f -ne $null) { $f | ForEach-Object { $_.FullName } }`)
	if err != nil {
		if IsClipboardTimeout(err) {
			return nil, err
		}
		return nil, nil
	}
	return splitClipboardLines(string(out)), nil
}

func readClipboardFilesLinux() ([]string, error) {
	_, wlErr := exec.LookPath("wl-paste")
	_, xclipErr := exec.LookPath("xclip")
	if wlErr != nil && xclipErr != nil {
		return nil, ErrClipboardToolMissing
	}
	if wlErr == nil {
		if types, err := runClipboardStdout("wl-paste", "--list-types"); err == nil {
			for _, line := range strings.Split(string(types), "\n") {
				if strings.TrimSpace(line) == "text/uri-list" {
					data, err := runClipboardStdout("wl-paste", "--type", "text/uri-list")
					if err == nil {
						return parseClipboardURIList(data), nil
					}
					if IsClipboardTimeout(err) {
						return nil, err
					}
				}
			}
		} else if IsClipboardTimeout(err) {
			return nil, err
		}
	}
	if xclipErr == nil {
		if types, err := runClipboardStdout("xclip", "-selection", "clipboard", "-t", "TARGETS", "-o"); err == nil {
			for _, line := range strings.Split(string(types), "\n") {
				if strings.TrimSpace(line) == "text/uri-list" {
					data, err := runClipboardStdout("xclip", "-selection", "clipboard", "-t", "text/uri-list", "-o")
					if err == nil {
						return parseClipboardURIList(data), nil
					}
					if IsClipboardTimeout(err) {
						return nil, err
					}
				}
			}
		} else if IsClipboardTimeout(err) {
			return nil, err
		}
	}
	return nil, nil
}

func parseClipboardURIList(data []byte) []string {
	var paths []string
	for _, line := range strings.Split(string(data), "\n") {
		if p, ok := ClipboardFileURLToPath(line); ok {
			paths = append(paths, p)
		}
	}
	return paths
}

func splitClipboardLines(out string) []string {
	var paths []string
	for _, line := range strings.Split(out, "\n") {
		if p := strings.TrimSpace(strings.TrimSuffix(line, "\r")); p != "" {
			paths = append(paths, p)
		}
	}
	return paths
}

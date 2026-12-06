package tui

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

func fileLinkAtClick(lineText string, col int, cwd string) (string, bool) {
	if col < 0 {
		return "", false
	}
	for _, span := range findFileLinks(lineText, cwd) {
		startCol := lipgloss.Width(lineText[:span.start])
		endCol := lipgloss.Width(lineText[:span.end])
		if col >= startCol && col < endCol {
			return span.abs, true
		}
	}
	return "", false
}

func fileLinkClickModifier(mod tea.KeyMod) bool {
	return mod.Contains(tea.ModCtrl) || mod.Contains(tea.ModAlt) || mod.Contains(tea.ModMeta)
}

func fileLinkClickTarget(rows []transcriptSelectableLine, index int, col int, cwd string, mod tea.KeyMod) (string, bool) {
	if !fileLinkClickModifier(mod) || index < 0 || index >= len(rows) {
		return "", false
	}
	if abs, ok := fileLinkAtClick(rows[index].text, col, cwd); ok {
		return abs, true
	}
	lo, hi := index, index
	for lo-1 >= 0 && lo-1 >= index-2 && rows[lo-1].bodyY+1 == rows[lo].bodyY {
		lo--
	}
	for hi+1 < len(rows) && hi+1 <= index+2 && rows[hi].bodyY+1 == rows[hi+1].bodyY {
		hi++
	}
	if hi == lo {
		return "", false
	}
	windowTexts := make([]string, 0, hi-lo+1)
	for _, line := range rows[lo : hi+1] {
		windowTexts = append(windowTexts, line.text)
	}
	_, multis := planFileLinks(windowTexts, cwd)
	for _, multi := range multis {
		for _, part := range multi.parts {
			if part.line != index-lo {
				continue
			}
			startCol := lipgloss.Width(rows[index].text[:part.start])
			endCol := lipgloss.Width(rows[index].text[:part.end])
			if col >= startCol && col < endCol {
				return multi.abs, true
			}
		}
	}
	return "", false
}

func fileLinkOpenCmd(path string) tea.Cmd {
	if err := fileLinkBlockedReason(path); err != nil {
		return func() tea.Msg {
			return fileLinkOpenFailedMsg{err: err}
		}
	}
	return openWithViewerCmd(path, func(err error) tea.Msg {
		return fileLinkOpenFailedMsg{err: err}
	})
}

var errFileLinkUnsafeType = errors.New("tipo de arquivo não é aberto por segurança")

var fileLinkCommonDangerousExts = map[string]bool{
	".exe": true, ".com": true, ".scr": true, ".pif": true,
	".lnk": true, ".cpl": true, ".msc": true, ".msi": true,
	".msp": true, ".mst": true, ".hta": true, ".jar": true,
	".gadget": true, ".command": true, ".desktop": true, ".app": true,
	".application": true, ".appref-ms": true, ".settingcontent-ms": true,
	".scf": true, ".url": true, ".website": true, ".library-ms": true,
	".searchconnector-ms": true, ".webloc": true, ".inetloc": true,
	".fileloc": true, ".terminal": true, ".tool": true,
	".workflow": true, ".xbap": true, ".shb": true, ".msix": true,
	".appx": true, ".msixbundle": true, ".appxbundle": true,
}

var fileLinkWindowsOnlyDangerousExts = map[string]bool{
	".js": true, ".jse": true, ".vbs": true, ".vbe": true,
	".wsf": true, ".wsh": true, ".ps1": true, ".psm1": true,
	".reg": true, ".py": true, ".pyw": true, ".bat": true, ".cmd": true,
}

func fileLinkNormExtForGOOS(goos, path string) string {
	base := path
	if goos == "windows" {
		if i := strings.LastIndexAny(base, `/\`); i >= 0 {
			base = base[i+1:]
		} else if len(base) >= 2 && base[1] == ':' && isASCIIDriveLetter(base[0]) {
			base = base[2:]
		}
		if i := strings.Index(base, ":"); i >= 0 {
			base = base[:i]
		}
	} else {
		base = filepath.Base(base)
	}
	base = strings.TrimRight(base, " .")
	return strings.ToLower(filepath.Ext(base))
}

func isASCIIDriveLetter(c byte) bool {
	c |= 0x20
	return c >= 'a' && c <= 'z'
}

func fileLinkBlockedReason(path string) error {
	return fileLinkBlockedReasonForGOOS(runtime.GOOS, path)
}

func fileLinkBlockedReasonForGOOS(goos, path string) error {
	candidates := []string{path}
	resolved, err := filepath.EvalSymlinks(path)
	if err == nil && resolved != path {
		candidates = append(candidates, resolved)
	}
	for _, candidate := range candidates {
		if fileLinkExtBlockedForGOOS(goos, candidate) {
			return errFileLinkUnsafeType
		}
		if fileLinkInAppBundleForGOOS(goos, candidate) {
			return errFileLinkUnsafeType
		}
	}
	if goos != "windows" {
		target := path
		if err == nil {
			target = resolved
		}
		if info, statErr := os.Stat(target); statErr == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0 {
			return errFileLinkUnsafeType
		}
	}
	return nil
}

func fileLinkExtBlockedForGOOS(goos, path string) bool {
	ext := fileLinkNormExtForGOOS(goos, path)
	if fileLinkCommonDangerousExts[ext] {
		return true
	}
	return goos == "windows" && fileLinkWindowsOnlyDangerousExts[ext]
}

func fileLinkInAppBundleForGOOS(goos, path string) bool {
	for _, part := range strings.FieldsFunc(path, func(r rune) bool { return r == '/' || r == '\\' }) {
		if fileLinkNormExtForGOOS(goos, part) == ".app" {
			return true
		}
	}
	return false
}

type fileLinkOpenFailedMsg struct {
	err error
}

func openWithViewerCmd(path string, failed func(error) tea.Msg) tea.Cmd {
	return func() tea.Msg {
		if err := fileLinkOpener(path); err != nil {
			return failed(err)
		}
		return nil
	}
}

var fileLinkOpener = func(path string) error {
	name, args := fileLinkOpenCommand(runtime.GOOS, path)
	return runFileLinkOpener(name, args...)
}

var runFileLinkOpener = func(name string, args ...string) error {
	return exec.Command(name, args...).Run()
}

func fileLinkOpenCommand(goos string, absPath string) (string, []string) {
	switch goos {
	case "darwin":
		return "open", []string{absPath}
	case "windows":
		return "rundll32", []string{"url.dll,FileProtocolHandler", fileLinkURL(absPath)}
	default:
		return "xdg-open", []string{absPath}
	}
}

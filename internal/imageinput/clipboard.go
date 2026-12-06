package imageinput

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
)

const defaultClipboardTimeout = 5 * time.Second

const clipboardWaitDelay = 500 * time.Millisecond

var clipboardTimeout = defaultClipboardTimeout

type ClipboardTimeoutError struct {
	Tool string
}

func (e *ClipboardTimeoutError) Error() string {
	return "A área de transferência não respondeu (" + e.Tool + "); tente de novo."
}

func IsClipboardTimeout(err error) bool {
	var timeoutErr *ClipboardTimeoutError
	return errors.As(err, &timeoutErr)
}

type clipboardNotice string

func (n clipboardNotice) Error() string { return string(n) }

var ErrClipboardImageUnreadable error = clipboardNotice(
	"A área de transferência tem uma imagem, mas o qg não conseguiu lê-la.")

func ReadClipboardImage() ([]byte, string, error) {
	data, err := readClipboardImageBytes()
	if err != nil {
		return nil, "", err
	}
	if data == nil {
		return nil, "", nil
	}
	sniffLen := len(data)
	if sniffLen > 512 {
		sniffLen = 512
	}
	mediaType := qgruntime.NormalizeImageMediaType(http.DetectContentType(data[:sniffLen]))
	if mediaType == "" {
		return nil, "", fmt.Errorf("clipboard image is not a supported type (allowed: png, jpeg, gif, webp)")
	}
	return data, mediaType, nil
}

func readClipboardImageBytes() ([]byte, error) {
	switch runtime.GOOS {
	case "windows":
		return readClipboardImageWindows()
	case "darwin":
		return readClipboardImageDarwin()
	case "linux":
		return readClipboardImageLinux()
	default:
		return nil, nil
	}
}

func readClipboardImageWindows() ([]byte, error) {
	check := `Add-Type -AssemblyName System.Windows.Forms; Add-Type -AssemblyName System.Drawing; [System.Windows.Forms.Clipboard]::ContainsImage()`
	out, err := runClipboardStdout("powershell", "-NoProfile", "-Command", check)
	if err != nil {
		if IsClipboardTimeout(err) {
			return nil, err
		}
		return nil, nil
	}
	if strings.TrimSpace(string(out)) != "True" {
		return nil, nil
	}
	// PowerShell stdout cannot carry raw binary: $ms.ToArray() prints space-separated text.
	dir, err := ClipboardTempDir()
	if err != nil {
		return nil, nil
	}
	tmpFile, err := os.CreateTemp(dir, "qg-clipboard-*.png")
	if err != nil {
		return nil, nil
	}
	tmpPath := tmpFile.Name()
	tmpFile.Close()
	defer os.Remove(tmpPath)

	// Stay on -Command: -File is subject to script execution policy (default
	// Restricted on Windows clients) and Windows PowerShell decodes BOM-less
	// UTF-8 .ps1 files as ANSI. Doubling single quotes is all the escaping the
	// single-quoted PowerShell literal needs.
	escapedTmpPath := strings.ReplaceAll(tmpPath, "'", "''")
	script := `Add-Type -AssemblyName System.Windows.Forms; Add-Type -AssemblyName System.Drawing; $img = [System.Windows.Forms.Clipboard]::GetImage(); if ($img -ne $null) { $img.Save('` + escapedTmpPath + `', [System.Drawing.Imaging.ImageFormat]::Png) }`
	if _, err := runClipboardStdout("powershell", "-NoProfile", "-Command", script); err != nil {
		if IsClipboardTimeout(err) {
			return nil, err
		}
		return nil, nil
	}
	if err := clipboardChmod(tmpPath, 0o600); err != nil {
		return nil, nil
	}
	data, err := os.ReadFile(tmpPath)
	if err != nil || len(data) == 0 {
		return nil, nil
	}
	return data, nil
}

var clipboardChmod = os.Chmod

func readClipboardImageDarwin() ([]byte, error) {
	content, err := readClipboardContentDarwin(true)
	if err != nil {
		return nil, err
	}
	return content.Image, nil
}

const darwinClipboardContentScript = `ObjC.import('AppKit');
function nilObj(x) { return !x || x.isNil(); }
function run(argv) {
	var dest = argv[0];
	if (!dest) { throw new Error('destino ausente'); }
	var imageWithFiles = argv[1] === '1';
	var pb = $.NSPasteboard.generalPasteboard;
	var out = { files: [], image: false, written: false };
	var items = pb.readObjectsForClassesOptions($([$.NSURL]), $({}));
	if (items) { for (var i = 0; i < items.count; i++) { var u = items.objectAtIndex(i); if (u.isFileURL) out.files.push(u.path.js); } }
	if (out.files.length > 0 && !imageWithFiles) { return JSON.stringify(out); }
	var imageTypes = ['public.png', 'public.tiff', 'public.jpeg', 'com.compuserve.gif'];
	var offered = null;
	for (var k = 0; k < imageTypes.length && offered === null; k++) {
		if (pb.types.containsObject(imageTypes[k])) { offered = imageTypes[k]; }
	}
	if (offered !== null) {
		out.image = true;
		var data = pb.dataForType(offered);
		if (!nilObj(data)) {
			var png = data;
			if (offered !== 'public.png') {
				var rep = $.NSBitmapImageRep.imageRepWithData(data);
				png = nilObj(rep) ? null : rep.representationUsingTypeProperties($.NSBitmapImageFileTypePNG, $({}));
			}
			if (!nilObj(png)) { out.written = png.writeToFileAtomically(dest, true); }
		}
	}
	return JSON.stringify(out);
}`

var darwinClipboardContentRunner = func(script string, args ...string) ([]byte, error) {
	return runClipboardStdout("osascript", append([]string{"-l", "JavaScript", "-e", script}, args...)...)
}

type darwinClipboardReport struct {
	Files   []string `json:"files"`
	Image   bool     `json:"image"`
	Written bool     `json:"written"`
}

var errNativeClipboardUnavailable = errors.New("leitura nativa da área de transferência indisponível")

var clipboardNativeReader = readClipboardContentNative

func readClipboardContentDarwin(imageWithFiles bool) (ClipboardContent, error) {
	content, err := clipboardNativeReader(imageWithFiles)
	if errors.Is(err, errNativeClipboardUnavailable) {
		return readClipboardContentOsascript(imageWithFiles)
	}
	return content, err
}

var nativeReadInFlight = make(chan struct{}, 1)

const nativeClipboardTool = "macOS"

func runClipboardRead(read func() (ClipboardContent, error)) (ClipboardContent, error) {
	timer := time.NewTimer(clipboardTimeout)
	defer timer.Stop()
	select {
	case nativeReadInFlight <- struct{}{}:
	case <-timer.C:
		return ClipboardContent{}, &ClipboardTimeoutError{Tool: nativeClipboardTool}
	}
	select {
	case <-timer.C:
		<-nativeReadInFlight
		return ClipboardContent{}, &ClipboardTimeoutError{Tool: nativeClipboardTool}
	default:
	}
	type result struct {
		content ClipboardContent
		err     error
	}
	done := make(chan result, 1)
	go func() {
		defer func() { <-nativeReadInFlight }()
		defer func() {
			if recover() != nil {
				done <- result{err: errNativeClipboardUnavailable}
			}
		}()
		content, err := read()
		done <- result{content: content, err: err}
	}()
	select {
	case r := <-done:
		return r.content, r.err
	case <-timer.C:
		return ClipboardContent{}, &ClipboardTimeoutError{Tool: nativeClipboardTool}
	}
}

func imageContentFromBytes(data []byte) (ClipboardContent, error) {
	if len(data) == 0 {
		return ClipboardContent{}, ErrClipboardImageUnreadable
	}
	mediaType := qgruntime.NormalizeImageMediaType(http.DetectContentType(data))
	if mediaType == "" {
		return ClipboardContent{}, ErrClipboardImageUnreadable
	}
	return ClipboardContent{Image: data, MediaType: mediaType}, nil
}

func readClipboardContentOsascript(imageWithFiles bool) (ClipboardContent, error) {
	dir, err := ClipboardTempDir()
	if err != nil {
		return ClipboardContent{}, err
	}
	tmp, err := os.CreateTemp(dir, "clipboard-*.png")
	if err != nil {
		return ClipboardContent{}, err
	}
	tmpPath := tmp.Name()
	tmp.Close()
	defer os.Remove(tmpPath)

	flag := "0"
	if imageWithFiles {
		flag = "1"
	}
	out, err := darwinClipboardContentRunner(darwinClipboardContentScript, tmpPath, flag)
	if err != nil {
		if IsClipboardTimeout(err) {
			return ClipboardContent{}, err
		}
		return ClipboardContent{}, nil
	}
	var report darwinClipboardReport
	if err := json.Unmarshal(out, &report); err != nil {
		return ClipboardContent{}, nil
	}
	content := ClipboardContent{Files: report.Files}
	if !report.Image {
		return content, nil
	}
	if !report.Written {
		return ClipboardContent{}, ErrClipboardImageUnreadable
	}
	data, err := os.ReadFile(tmpPath)
	if err != nil {
		return ClipboardContent{}, ErrClipboardImageUnreadable
	}
	img, err := imageContentFromBytes(data)
	if err != nil {
		return ClipboardContent{}, err
	}
	img.Files = content.Files
	return img, nil
}

func readClipboardImageLinux() ([]byte, error) {
	if types, err := runClipboardStdout("wl-paste", "--list-types"); err == nil {
		for _, t := range imageMIMETypes(types) {
			data, err := runClipboardStdout("wl-paste", "--type", t)
			if err == nil && len(data) > 0 {
				return data, nil
			}
			if IsClipboardTimeout(err) {
				return nil, err
			}
		}
	} else if IsClipboardTimeout(err) {
		return nil, err
	}
	if types, err := runClipboardStdout("xclip", "-selection", "clipboard", "-t", "TARGETS", "-o"); err == nil {
		for _, t := range imageMIMETypes(types) {
			data, err := runClipboardStdout("xclip", "-selection", "clipboard", "-t", t, "-o")
			if err == nil && len(data) > 0 {
				return data, nil
			}
			if IsClipboardTimeout(err) {
				return nil, err
			}
		}
	} else if IsClipboardTimeout(err) {
		return nil, err
	}
	return nil, nil
}

func runClipboardStdout(name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), clipboardTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = clipboardWaitDelay
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, &ClipboardTimeoutError{Tool: name}
		}
		return nil, err
	}
	return stdout.Bytes(), nil
}

func imageMIMETypes(list []byte) []string {
	var out []string
	for _, line := range strings.Split(string(list), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "image/") {
			out = append(out, line)
		}
	}
	return out
}

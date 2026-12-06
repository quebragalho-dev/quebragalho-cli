//go:build windows

package sandbox

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

func windowsFinalPathByHandle(handle windows.Handle) (string, error) {
	buffer := make([]uint16, windows.MAX_LONG_PATH)
	n, err := windows.GetFinalPathNameByHandle(handle, &buffer[0], uint32(len(buffer)), 0)
	if err != nil {
		return "", err
	}
	if int(n) > len(buffer) {
		buffer = make([]uint16, n)
		n, err = windows.GetFinalPathNameByHandle(handle, &buffer[0], uint32(len(buffer)), 0)
		if err != nil {
			return "", err
		}
	}
	return windows.UTF16ToString(buffer[:n]), nil
}

func windowsFinalPathOf(path string) (string, error) {
	utf16Path, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", fmt.Errorf("encode windows path %s: %w", path, err)
	}
	handle, err := windows.CreateFile(
		utf16Path,
		windows.READ_CONTROL,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT,
		0,
	)
	if err != nil {
		return "", fmt.Errorf("open windows path %s: %w", path, err)
	}
	defer func() { _ = windows.CloseHandle(handle) }()
	final, err := windowsFinalPathByHandle(handle)
	if err != nil {
		return "", fmt.Errorf("resolve windows path %s: %w", path, err)
	}
	return final, nil
}

func windowsACLTailUnderAnchor(anchor, target string) (string, bool) {
	relative, err := filepath.Rel(filepath.Clean(anchor), filepath.Clean(target))
	if err != nil {
		return "", false
	}
	if relative == "." {
		return "", true
	}
	if relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return "", false
	}
	return relative, true
}

type windowsACLContainmentError struct {
	Anchor string
	Target string
	Actual string
}

func (err windowsACLContainmentError) Error() string {
	return fmt.Sprintf(
		"refusing to apply ACL to %s: it resolves to %s, outside the write root %s; "+
			"a reparse point on the way down redirects an elevated ACL write out of the sandbox",
		err.Target, err.Actual, err.Anchor)
}

func verifyWindowsACLHandleUnderAnchor(handle windows.Handle, anchor, target string) error {
	if strings.TrimSpace(anchor) == "" {
		return nil
	}
	tail, ok := windowsACLTailUnderAnchor(anchor, target)
	if !ok {
		return windowsACLContainmentError{Anchor: anchor, Target: target, Actual: target}
	}
	anchorFinal, err := windowsFinalPathOf(anchor)
	if err != nil {
		return fmt.Errorf("resolve write root %s: %w", anchor, err)
	}
	targetFinal, err := windowsFinalPathByHandle(handle)
	if err != nil {
		return fmt.Errorf("resolve windows ACL target %s: %w", target, err)
	}
	expected := anchorFinal
	if tail != "" {
		expected = filepath.Join(anchorFinal, tail)
	}
	if !strings.EqualFold(filepath.Clean(targetFinal), filepath.Clean(expected)) {
		return windowsACLContainmentError{Anchor: anchor, Target: target, Actual: targetFinal}
	}
	return nil
}

// See #808.
func verifyWindowsACLPathUnderAnchor(anchor, target string) error {
	if strings.TrimSpace(anchor) == "" {
		return nil
	}
	if _, ok := windowsACLTailUnderAnchor(anchor, target); !ok {
		return windowsACLContainmentError{Anchor: anchor, Target: target, Actual: target}
	}
	existing := filepath.Clean(target)
	for {
		if _, err := os.Lstat(existing); err == nil {
			break
		} else if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("inspect windows ACL target %s: %w", existing, err)
		}
		parent := filepath.Dir(existing)
		if parent == existing {
			return nil
		}
		existing = parent
	}
	tail, ok := windowsACLTailUnderAnchor(anchor, existing)
	if !ok || tail == "" {
		return nil
	}
	handle, err := windowsACLOpenForContainment(existing)
	if err != nil {
		return err
	}
	defer func() { _ = windows.CloseHandle(handle) }()
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &info); err != nil {
		return fmt.Errorf("inspect windows ACL target %s: %w", existing, err)
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return windowsACLContainmentError{Anchor: anchor, Target: target, Actual: existing + " (a reparse point)"}
	}
	return verifyWindowsACLHandleUnderAnchor(handle, anchor, existing)
}

func windowsACLOpenForContainment(path string) (windows.Handle, error) {
	utf16Path, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, fmt.Errorf("encode windows ACL target %s: %w", path, err)
	}
	handle, err := windows.CreateFile(
		utf16Path,
		windows.READ_CONTROL,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT,
		0,
	)
	if err != nil {
		return 0, fmt.Errorf("open windows ACL target %s: %w", path, err)
	}
	return handle, nil
}

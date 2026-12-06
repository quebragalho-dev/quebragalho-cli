package pathjail

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

func Open(root, dir string) (*os.Root, string, error) {
	if root == "" {
		return nil, "", fmt.Errorf("%w: no root to confine %q to", ErrEscapes, dir)
	}
	if dir == "" {
		dir = root
	}
	relative, err := filepath.Rel(root, dir)
	if err != nil {
		return nil, "", fmt.Errorf("%w: %q against %q: %v", ErrEscapes, dir, root, err)
	}
	if relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return nil, "", fmt.Errorf("%w: %q is outside %q", ErrEscapes, dir, root)
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, "", fmt.Errorf("create %s: %w", root, err)
	}
	handle, err := os.OpenRoot(root)
	if err != nil {
		return nil, "", fmt.Errorf("open %s: %w", root, err)
	}
	return handle, relative, nil
}

// ModeIrregular is tested alongside ModeSymlink deliberately: that is what a
// Windows junction reports, and a guard checking only ModeSymlink lets one
// straight through.
func RefuseReparse(handle *os.Root, relative string) error {
	// A trailing separator makes os.Root.Lstat resolve the terminal component on
	// Windows (doInRootAlwaysResolveTerminalSlash), so a junction named with a
	// trailing slash would be stat'd as its target and wave through as "not a
	// link". Strip it so the final component itself is the thing inspected.
	//
	// os.IsPathSeparator rather than a literal `/\` set, because backslash is a
	// separator only on Windows: on unix it is an ordinary filename character, and
	// trimming it would inspect "linked" when asked about a symlink genuinely
	// named `linked\` — reporting "not a link" for one that is.
	if trimmed := trimTrailingSeparators(relative); trimmed != "" {
		relative = trimmed
	}
	info, err := handle.Lstat(relative)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("inspect %s: %w", relative, err)
	}
	if info.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
		return fmt.Errorf("%w: %s", ErrReparse, relative)
	}
	return nil
}

func trimTrailingSeparators(path string) string {
	end := len(path)
	for end > 0 && os.IsPathSeparator(path[end-1]) {
		end--
	}
	return path[:end]
}

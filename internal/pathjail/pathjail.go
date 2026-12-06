// On Windows the same guard failed for a second, independent reason. A junction
// is a reparse point but NOT a symlink, so os.Lstat reports it as ModeIrregular
// with ModeSymlink clear, and a guard testing only ModeSymlink returns "not a
// link" when pointed straight at one. Junctions also need no privilege to
// create, unlike Windows symlinks, so this is reachable by exactly the
// unprivileged user a workspace guard is meant to contain.

package pathjail

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

var ErrEscapes = errors.New("path escapes its root")

var ErrReparse = errors.New("refusing to write through a link")

var randomBytes = rand.Read

func CreateFileExclusive(handle *os.Root, name string) (*os.File, string, error) {
	if name == "" {
		return nil, "", fmt.Errorf("%w: no file to create", ErrEscapes)
	}
	cleaned := filepath.Clean(name)
	// Lexical boundary first, before the handle is involved. filepath.IsAbs
	// misses a bare root without a volume ("\\x" on Windows), so test the
	// separator explicitly; filepath.VolumeName catches drive letters, UNC
	// shares, and drive-relative spellings. "." names the root itself,
	// which is a directory, not a file to create.
	if cleaned == "." || filepath.IsAbs(cleaned) || filepath.VolumeName(cleaned) != "" ||
		(len(cleaned) > 0 && os.IsPathSeparator(cleaned[0])) {
		return nil, "", fmt.Errorf("%w: %q is not inside the workspace", ErrEscapes, name)
	}
	if cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
		return nil, "", fmt.Errorf("%w: %q escapes the workspace", ErrEscapes, name)
	}
	dir := filepath.Dir(cleaned)
	if dir != "." {
		prefix := ""
		for _, component := range strings.Split(dir, string(filepath.Separator)) {
			if prefix == "" {
				prefix = component
			} else {
				prefix = prefix + string(filepath.Separator) + component
			}
			info, err := handle.Lstat(prefix)
			if err != nil {
				if errors.Is(err, fs.ErrNotExist) {
					break
				}
				return nil, "", fmt.Errorf("inspect %s: %w", prefix, err)
			}
			if info.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
				return nil, "", fmt.Errorf("%w: %s", ErrReparse, prefix)
			}
			if !info.IsDir() {
				return nil, "", fmt.Errorf("%w: %s is a file, not a directory", fs.ErrExist, prefix)
			}
		}
		if err := handle.MkdirAll(dir, 0o755); err != nil {
			return nil, "", fmt.Errorf("create parent directories for %s: %w", cleaned, err)
		}
	}
	if info, err := handle.Lstat(cleaned); err == nil {
		if info.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
			return nil, "", fmt.Errorf("%w: %s", ErrReparse, cleaned)
		}
		return nil, "", fmt.Errorf("%w: %s already exists", fs.ErrExist, cleaned)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, "", fmt.Errorf("inspect %s: %w", cleaned, err)
	}
	file, err := handle.OpenFile(cleaned, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		if errors.Is(err, fs.ErrExist) {
			return nil, "", fmt.Errorf("%w: %s already exists", fs.ErrExist, cleaned)
		}
		return nil, "", err
	}
	return file, cleaned, nil
}

// O_EXCL rather than a fixed name: a link planted at a predictable temp path
// between the check and the create is the same race this package exists to
// close, and O_EXCL makes the kernel refuse it rather than us.
func CreateTemp(handle *os.Root, dir, prefix, suffix string) (*os.File, string, error) {
	// prefix and suffix are NAME fragments, not path fragments. A separator or a
	// "."/".." in either would relocate the file out of dir — a prefix of
	// "../escaped", or a suffix of ".tmp/../evil" that also erases the random
	// component and with it the O_EXCL unpredictability the file relies on.
	// Reject them up front so the file lands where dir promises.
	for _, fragment := range []string{prefix, suffix} {
		if strings.ContainsAny(fragment, `/\`) || fragment == "." || fragment == ".." {
			return nil, "", fmt.Errorf("%w: temporary name fragment %q must be a single path component", ErrEscapes, fragment)
		}
	}
	for attempt := 0; attempt < 10; attempt++ {
		noise := make([]byte, 8)
		if _, err := randomBytes(noise); err != nil {
			return nil, "", fmt.Errorf("generate a temporary name: %w", err)
		}
		relative := filepath.Join(dir, prefix+"."+hex.EncodeToString(noise)+suffix)
		file, err := handle.OpenFile(relative, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
		if err == nil {
			return file, relative, nil
		}
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		return nil, "", err
	}
	return nil, "", errors.New("could not create a temporary file with an unused name")
}

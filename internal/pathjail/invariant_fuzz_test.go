package pathjail

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fuzzJailPath(data string) string {
	if len(data) > 24 {
		data = data[:24]
	}
	var parts []string
	var current strings.Builder
	flush := func() {
		if current.Len() > 0 {
			parts = append(parts, current.String())
			current.Reset()
		}
	}
	for _, b := range []byte(data) {
		switch b % 11 {
		case 0, 1:
			flush()
		case 2:
			current.WriteString("..")
		case 3:
			current.WriteByte('.')
		case 4:
			current.WriteByte('\\')
		default:
			current.WriteByte('a' + b%26)
		}
		if len(parts) >= 5 {
			break
		}
	}
	flush()
	if len(parts) == 0 {
		return "a"
	}
	return strings.Join(parts, "/")
}

func fuzzLeaf(data string) string {
	if len(data) == 0 {
		return "leaf"
	}
	var b strings.Builder
	for _, c := range []byte(data) {
		b.WriteByte('a' + c%26)
		if b.Len() >= 16 {
			break
		}
	}
	return b.String()
}

func lexicalInsideWorkspace(path string) bool {
	if path == "" || path == "." || filepath.IsAbs(path) || filepath.VolumeName(path) != "" {
		return false
	}
	if len(path) > 0 && os.IsPathSeparator(path[0]) {
		return false
	}
	clean := filepath.Clean(path)
	return clean != "." && clean != ".." && !strings.HasPrefix(clean, ".."+string(filepath.Separator)) && !filepath.IsAbs(clean)
}

func pathInside(parent, path string) bool {
	relative, err := filepath.Rel(parent, path)
	return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}

func assertNoArtifactsOutsideRoot(t *testing.T, base, root, outside string) {
	t.Helper()
	var escaped []string
	err := filepath.WalkDir(base, func(path string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if pathInside(root, path) || pathInside(path, root) || path == outside {
			return nil
		}
		escaped = append(escaped, path)
		return nil
	})
	if err != nil {
		t.Fatalf("walk artifacts: %v", err)
	}
	if len(escaped) != 0 {
		t.Fatalf("artifacts outside root: %q", escaped)
	}
}

func FuzzInvariantCreateFileExclusiveStaysInsideRoot(f *testing.F) {
	for _, seed := range []string{"a", "0link", "1plain", "../out", "a/../out", "....", "aaaaaaaaaaaaaaaaaaaaaaaa", `\..\`, ".", "\x02\x00a"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, data string) {
		name := fuzzJailPath(data)
		linked := false
		if len(data) > 0 {
			switch data[0] % 4 {
			case 0:
				name = filepath.Join("LINK-1", fuzzLeaf(data))
				linked = true
			case 1:
				name = filepath.Join("plain", fuzzLeaf(data))
			}
		}
		base, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		root := filepath.Join(base, "deep", "workspace")
		outside := filepath.Join(base, "outside")
		if err := os.MkdirAll(outside, 0o700); err != nil {
			t.Fatal(err)
		}
		handle, relative, err := Open(root, root)
		if err != nil {
			t.Fatal(err)
		}
		defer handle.Close()
		linkDir(t, outside, filepath.Join(root, "LINK-1"))

		file, cleaned, err := CreateFileExclusive(handle, filepath.Join(relative, name))
		if err != nil {
			if linked {
				if !errors.Is(err, ErrReparse) {
					t.Fatalf("linked path %q failed with %v, want ErrReparse", name, err)
				}
			} else if !lexicalInsideWorkspace(name) && !errors.Is(err, ErrEscapes) {
				t.Fatalf("escaping path %q failed with %v, want ErrEscapes", name, err)
			}
			assertNoArtifactsOutsideRoot(t, base, root, outside)
			return
		}
		if linked {
			_ = file.Close()
			t.Fatalf("creation through linked ancestor succeeded for %q", name)
		}
		if !lexicalInsideWorkspace(cleaned) {
			_ = file.Close()
			t.Fatalf("created path escapes lexically: input=%q cleaned=%q", name, cleaned)
		}
		if _, err := file.Write([]byte{'x'}); err != nil {
			t.Fatalf("write created file: %v", err)
		}
		if err := file.Close(); err != nil {
			t.Fatalf("close created file: %v", err)
		}
		resolvedRoot, err := filepath.EvalSymlinks(root)
		if err != nil {
			t.Fatalf("resolve root: %v", err)
		}
		resolvedCreated, err := filepath.EvalSymlinks(filepath.Join(root, cleaned))
		if err != nil {
			t.Fatalf("resolve created path %q: %v", cleaned, err)
		}
		if !pathInside(resolvedRoot, resolvedCreated) {
			t.Fatalf("created path escapes root: input=%q cleaned=%q resolved=%q root=%q", name, cleaned, resolvedCreated, resolvedRoot)
		}
		assertNoArtifactsOutsideRoot(t, base, root, outside)
	})
}

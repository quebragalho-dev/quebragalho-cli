package pathjail

import (
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// linkDir points link at target, using whatever kind of link this platform lets
// an unprivileged process create.
//
// On Windows that is a JUNCTION, not a symlink, and the difference is the whole
// reason this package exists twice over. A symlink needs
// SeCreateSymbolicLinkPrivilege, which an ordinary account does not hold, so a
// test written with os.Symlink silently skips on Windows and proves nothing
// there. A junction needs no privilege at all, so it is both the reachable
// attack and the only one that can be tested.
func linkDir(t *testing.T, target, link string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
			t.Skipf("cannot create a junction: %v %s", err, out)
		}
		return
	}
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("cannot create a symlink: %v", err)
	}
}

func TestAnAncestorLinkCannotRedirectAWrite(t *testing.T) {
	base := t.TempDir()
	outside := filepath.Join(base, "outside")
	workspace := filepath.Join(base, "workspace")
	for _, dir := range []string{outside, workspace} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	linkDir(t, outside, filepath.Join(workspace, ".qg"))

	handle, relative, err := Open(workspace, filepath.Join(workspace, ".qg", "store"))
	if err != nil {
		t.Fatalf("Open should confine, not refuse outright: %v", err)
	}
	defer handle.Close()

	if err := handle.MkdirAll(relative, 0o700); err == nil {
		t.Fatal("created a directory through a linked ancestor, so a write can still leave the workspace")
	}
	if _, err := os.Stat(filepath.Join(outside, "store")); !os.IsNotExist(err) {
		t.Errorf("something was created outside the workspace, stat error = %v", err)
	}
}

// RefuseReparse has to catch a junction, which is the case os.ModeSymlink alone
// misses. Asserted through the exported helper rather than by reading the mode,
// so the test fails if the predicate is ever narrowed back.
func TestRefuseReparseCatchesAJunctionNotJustASymlink(t *testing.T) {
	base := t.TempDir()
	target := filepath.Join(base, "target")
	inside := filepath.Join(base, "inside")
	for _, dir := range []string{target, inside} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	linkDir(t, target, filepath.Join(inside, "linked"))

	handle, relative, err := Open(inside, inside)
	if err != nil {
		t.Fatal(err)
	}
	defer handle.Close()

	err = RefuseReparse(handle, filepath.Join(relative, "linked"))
	if !errors.Is(err, ErrReparse) {
		t.Fatalf("RefuseReparse(link) = %v, want ErrReparse; on Windows a junction reports ModeIrregular, so a ModeSymlink-only check returns nil here", err)
	}
}

func TestRefuseReparseAllowsAnAbsentName(t *testing.T) {
	base := t.TempDir()
	handle, relative, err := Open(base, base)
	if err != nil {
		t.Fatal(err)
	}
	defer handle.Close()
	if err := RefuseReparse(handle, filepath.Join(relative, "not-there.md")); err != nil {
		t.Errorf("an absent name was refused: %v", err)
	}
	if err := RefuseReparse(handle, relative); err != nil {
		t.Errorf("an ordinary directory was refused: %v", err)
	}
}

func TestOpenRefusesATargetOutsideTheRoot(t *testing.T) {
	base := t.TempDir()
	inside := filepath.Join(base, "inside")
	if err := os.MkdirAll(inside, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{
		filepath.Join(base, "sibling"),
		filepath.Join(inside, "..", "..", "escape"),
	} {
		if _, _, err := Open(inside, target); !errors.Is(err, ErrEscapes) {
			t.Errorf("Open(%q, %q) = %v, want ErrEscapes", inside, target, err)
		}
	}
	if _, _, err := Open("", filepath.Join(base, "anything")); !errors.Is(err, ErrEscapes) {
		t.Error("an empty root was accepted; a boundary is not optional")
	}
}

func TestCreateTempIsExclusiveAndUnpredictable(t *testing.T) {
	base := t.TempDir()
	handle, relative, err := Open(base, base)
	if err != nil {
		t.Fatal(err)
	}
	defer handle.Close()

	seen := map[string]bool{}
	for i := 0; i < 8; i++ {
		file, name, err := CreateTemp(handle, relative, "note", ".tmp")
		if err != nil {
			t.Fatal(err)
		}
		file.Close()
		if seen[name] {
			t.Fatalf("CreateTemp reused the name %q, so two concurrent writes would stomp each other", name)
		}
		seen[name] = true
		if filepath.Ext(name) != ".tmp" {
			t.Errorf("temp name %q lost its suffix, so a listing may pick it up as real content", name)
		}
	}
}

// A legitimate directory whose name carries a space must be confined as spelled.
// Trimming it would open a different filesystem object.
//
// A LEADING space, deliberately: Win32 normalizes a component's trailing spaces
// and dots away, so "root " and "root" are one object there and a trailing-space
// case cannot express the bug on Windows. A leading space survives on every
// platform, so this runs everywhere rather than being gated to unix.
// The path is RELATIVE, under t.Chdir, so the leading space sits at the start of
// the whole string. An absolute filepath.Join(base, " root") would put the space
// in the middle, where TrimSpace cannot reach it — the test would then pass
// against the very guard it exists to catch, on every platform.
func TestOpenPreservesSpaceInPaths(t *testing.T) {
	base := t.TempDir()
	t.Chdir(base)
	const spaced = " root"

	handle, relative, err := Open(spaced, spaced)
	if err != nil {
		t.Fatal(err)
	}
	defer handle.Close()

	file, _, err := CreateTemp(handle, relative, "probe", ".tmp")
	if err != nil {
		t.Fatal(err)
	}
	name := file.Name()
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(base, spaced, filepath.Base(name))); err != nil {
		t.Errorf("a file created through the handle is not under %q: %v — the leading space was trimmed away", spaced, err)
	}
	if _, err := os.Stat(filepath.Join(base, "root")); err == nil {
		t.Error(`a trimmed "root" was created instead of the requested " root"`)
	}
}

func TestOpenAcceptsAWhitespaceOnlyComponent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Win32 normalizes a whitespace-only component away; the name is not expressible there")
	}
	t.Chdir(t.TempDir())
	handle, _, err := Open(" ", " ")
	if err != nil {
		t.Fatalf("a whitespace-only path was rejected as missing: %v", err)
	}
	defer handle.Close()
	if _, err := os.Stat(" "); err != nil {
		t.Errorf("the whitespace-only directory was not created as spelled: %v", err)
	}
}

// prefix and suffix are name fragments. A separator or traversal in either must
// be refused, or the file lands outside dir and (for a suffix erasing the random
// component) loses the O_EXCL unpredictability it depends on.
func TestCreateTempRejectsPathFragmentsThatEscapeTheDir(t *testing.T) {
	base := t.TempDir()
	inside := filepath.Join(base, "inside")
	if err := os.MkdirAll(inside, 0o700); err != nil {
		t.Fatal(err)
	}
	// root is base, dir is the subdirectory: a "../escaped" fragment lands in
	// base — still inside the os.Root, so os.Root does NOT catch it — but outside
	// the dir CreateTemp promised. This is the case the reviewers reproduced.
	handle, relative, err := Open(base, inside)
	if err != nil {
		t.Fatal(err)
	}
	defer handle.Close()
	cases := []struct{ prefix, suffix string }{
		{"../escaped", ".tmp"},
		{`..\sibling`, ".tmp"},
		{"note", ".tmp/../evil"},
		{"note", ".."},
		{"..", ".tmp"},
		{".", ".tmp"},
		{"note", "."},
	}
	for _, c := range cases {
		if _, _, err := CreateTemp(handle, relative, c.prefix, c.suffix); !errors.Is(err, ErrEscapes) {
			t.Errorf("CreateTemp(prefix=%q, suffix=%q) = %v, want ErrEscapes", c.prefix, c.suffix, err)
		}
	}
	entries, _ := os.ReadDir(base)
	for _, entry := range entries {
		if entry.Name() != "inside" {
			t.Errorf("a temp fragment escaped into the parent: %q", entry.Name())
		}
	}
}

// A junction named with a trailing separator must still be refused. On Windows
// os.Root.Lstat resolves the terminal component when the name ends in a
// separator, so without trimming it the link is stat'd as its target and waved
// through.
func TestRefuseReparseCatchesALinkNamedWithATrailingSeparator(t *testing.T) {
	base := t.TempDir()
	target := filepath.Join(base, "target")
	inside := filepath.Join(base, "inside")
	for _, dir := range []string{target, inside} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	linkDir(t, target, filepath.Join(inside, "linked"))
	handle, relative, err := Open(inside, inside)
	if err != nil {
		t.Fatal(err)
	}
	defer handle.Close()
	name := filepath.Join(relative, "linked") + string(filepath.Separator)
	if err := RefuseReparse(handle, name); !errors.Is(err, ErrReparse) {
		t.Fatalf("RefuseReparse(%q) = %v, want ErrReparse", name, err)
	}
}

func TestCreateTempRetriesWithoutClobberingAnExistingName(t *testing.T) {
	base := t.TempDir()
	handle, relative, err := Open(base, base)
	if err != nil {
		t.Fatal(err)
	}
	defer handle.Close()

	draws := [][]byte{
		{1, 1, 1, 1, 1, 1, 1, 1},
		{1, 1, 1, 1, 1, 1, 1, 1},
		{2, 2, 2, 2, 2, 2, 2, 2},
	}
	previous := randomBytes
	t.Cleanup(func() { randomBytes = previous })
	call := 0
	randomBytes = func(b []byte) (int, error) {
		copy(b, draws[min(call, len(draws)-1)])
		call++
		return len(b), nil
	}

	taken := filepath.Join(base, "note."+hex.EncodeToString(draws[0])+".tmp")
	if err := os.WriteFile(taken, []byte("do not clobber me"), 0o600); err != nil {
		t.Fatal(err)
	}

	file, name, err := CreateTemp(handle, relative, "note", ".tmp")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	if filepath.Base(name) == filepath.Base(taken) {
		t.Fatalf("CreateTemp returned the name that was already taken (%q), so O_EXCL did not protect it", name)
	}
	kept, err := os.ReadFile(taken)
	if err != nil {
		t.Fatal(err)
	}
	if string(kept) != "do not clobber me" {
		t.Errorf("the pre-existing file was overwritten: %q", kept)
	}
	if call < 2 {
		t.Errorf("the random source was drawn %d time(s); the collision path never ran", call)
	}
}

func TestCreateFileExclusiveHappyPathNested(t *testing.T) {
	base := t.TempDir()
	workspace := filepath.Join(base, "workspace")
	if err := os.MkdirAll(workspace, 0o700); err != nil {
		t.Fatal(err)
	}
	handle, relative, err := Open(workspace, workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer handle.Close()

	file, name, err := CreateFileExclusive(handle, filepath.Join(relative, "qg-media", "2026", "12", "img.png"))
	if err != nil {
		t.Fatal(err)
	}
	want := "PNG bytes"
	if _, err := file.WriteString(want); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if name != filepath.Join(relative, "qg-media", "2026", "12", "img.png") {
		t.Errorf("returned path %q is not the cleaned relative name asked for", name)
	}
	got, err := os.ReadFile(filepath.Join(workspace, "qg-media", "2026", "12", "img.png"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Errorf("streamed content = %q, want %q", got, want)
	}
	if runtime.GOOS != "windows" {
		if info, err := os.Stat(filepath.Join(workspace, "qg-media", "2026", "12", "img.png")); err != nil || info.Mode().Perm() != 0o644 {
			t.Errorf("file mode = %v (err=%v), want 0644", info, err)
		}
		if info, err := os.Stat(filepath.Join(workspace, "qg-media")); err != nil || info.Mode().Perm() != 0o755 {
			t.Errorf("created dir mode = %v (err=%v), want 0755", info, err)
		}
	}
}

func TestCreateFileExclusiveRefusesExisting(t *testing.T) {
	base := t.TempDir()
	workspace := filepath.Join(base, "workspace")
	if err := os.MkdirAll(workspace, 0o700); err != nil {
		t.Fatal(err)
	}
	handle, relative, err := Open(workspace, workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer handle.Close()

	scratch := filepath.Join(base, "scratch.png")
	if err := os.WriteFile(scratch, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	if f, err := os.Create(scratch); err == nil {
		_, _ = f.WriteString("clobbered")
		_ = f.Close()
	}
	if kept, _ := os.ReadFile(scratch); string(kept) != "clobbered" {
		t.Fatalf("scratch setup did not clobber (got %q): the refusal below would prove nothing", kept)
	}
	if err := os.WriteFile(scratch, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}

	existing := filepath.Join(relative, "taken.png")
	if err := os.WriteFile(filepath.Join(workspace, "taken.png"), []byte("keep me"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := CreateFileExclusive(handle, existing); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("CreateFileExclusive(existing) = %v, want an error matching fs.ErrExist so the caller can pick another name", err)
	}
	if kept, err := os.ReadFile(filepath.Join(workspace, "taken.png")); err != nil || string(kept) != "keep me" {
		t.Errorf("the pre-existing file was touched: %q (err=%v)", kept, err)
	}
}

func TestCreateFileExclusiveRefusesAbsolute(t *testing.T) {
	base := t.TempDir()
	workspace := filepath.Join(base, "workspace")
	if err := os.MkdirAll(workspace, 0o700); err != nil {
		t.Fatal(err)
	}
	handle, _, err := Open(workspace, workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer handle.Close()

	// Separator-rooted is absolute on unix; on Windows it is rooted without a
	// volume, where filepath.IsAbs misses it (hence the explicit separator
	// test in the guard). Used directly — the way an unguarded caller would
	// pass an agent-supplied path through — it lands outside the workspace.
	abs := filepath.Join(base, "abs-outside.png")
	if !filepath.IsAbs(abs) {
		t.Fatalf("test setup is not absolute (%q): the refusal below would prove nothing", abs)
	}
	if err := os.WriteFile(abs, []byte("escaped"), 0o600); err != nil {
		t.Fatalf("naive direct write failed (%v): the refusal below would prove nothing", err)
	}
	if err := os.Remove(abs); err != nil {
		t.Fatal(err)
	}
	if _, _, err := CreateFileExclusive(handle, abs); !errors.Is(err, ErrEscapes) {
		t.Errorf("CreateFileExclusive(absolute) = %v, want ErrEscapes", err)
	}
	if _, err := os.Stat(abs); !os.IsNotExist(err) {
		t.Errorf("the refused absolute path exists outside the workspace: %v", err)
	}
	if runtime.GOOS == "windows" {
		// A volume (drive letter, UNC, drive-relative) escapes on Windows and is
		// meaningless elsewhere; only expressible (and only dangerous) there, so
		// only the refusal is asserted, with no direct write.
		if _, _, err := CreateFileExclusive(handle, `C:qg-abs-test.png`); !errors.Is(err, ErrEscapes) {
			t.Errorf("CreateFileExclusive(drive-relative) = %v, want ErrEscapes", err)
		}
	}
}

func TestCreateFileExclusiveRefusesDotDot(t *testing.T) {
	base := t.TempDir()
	workspace := filepath.Join(base, "workspace")
	if err := os.MkdirAll(workspace, 0o700); err != nil {
		t.Fatal(err)
	}
	handle, _, err := Open(workspace, workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer handle.Close()

	escape := filepath.Join("..", "escape.png")
	resolved := filepath.Join(workspace, escape)
	if rel, _ := filepath.Rel(workspace, resolved); rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
	} else {
		t.Fatalf("naive join %q stayed inside the workspace: the refusal below would prove nothing", resolved)
	}
	if _, _, err := CreateFileExclusive(handle, escape); !errors.Is(err, ErrEscapes) {
		t.Errorf("CreateFileExclusive(..) = %v, want ErrEscapes", err)
	}
	if runtime.GOOS == "windows" {
		// Backslash is a separator only on Windows: there "..\\escape" climbs
		// out too, while on unix it is one confined (if odd) filename.
		if _, _, err := CreateFileExclusive(handle, `..\escape.png`); !errors.Is(err, ErrEscapes) {
			t.Errorf("CreateFileExclusive(..\\..) = %v, want ErrEscapes", err)
		}
	}
	if _, err := os.Stat(filepath.Join(base, "escape.png")); !os.IsNotExist(err) {
		t.Errorf("something was created outside the workspace: %v", err)
	}
}

func TestCreateFileExclusiveRefusesLinkedIntermediateDir(t *testing.T) {
	base := t.TempDir()
	outside := filepath.Join(base, "outside")
	workspace := filepath.Join(base, "workspace")
	for _, dir := range []string{outside, workspace} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	linkDir(t, outside, filepath.Join(workspace, "linked"))

	if err := os.WriteFile(filepath.Join(workspace, "linked", "naive.png"), []byte("escaped"), 0o600); err != nil {
		t.Fatalf("naive write through the link failed (%v): the refusal below would prove nothing", err)
	}
	if err := os.Remove(filepath.Join(outside, "naive.png")); err != nil {
		t.Fatal(err)
	}

	handle, relative, err := Open(workspace, workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer handle.Close()

	target := filepath.Join(relative, "linked", "guarded.png")
	if _, _, err := CreateFileExclusive(handle, target); !errors.Is(err, ErrReparse) {
		t.Fatalf("CreateFileExclusive through a linked dir = %v, want ErrReparse", err)
	}
	if _, err := os.Stat(filepath.Join(outside, "guarded.png")); !os.IsNotExist(err) {
		t.Errorf("the guarded create leaked outside the workspace: %v", err)
	}
}

func TestCreateFileExclusiveRefusesTerminalLink(t *testing.T) {
	base := t.TempDir()
	workspace := filepath.Join(base, "workspace")
	if err := os.MkdirAll(workspace, 0o700); err != nil {
		t.Fatal(err)
	}
	victim := filepath.Join(base, "victim.png")
	if err := os.WriteFile(victim, []byte("victim bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	linked := filepath.Join(workspace, "linked.png")
	if runtime.GOOS == "windows" {
		// A file symlink needs SeCreateSymbolicLinkPrivilege, which CI
		// runners do not hold: skip rather than prove nothing.
		if out, err := exec.Command("cmd", "/c", "mklink", linked, victim).CombinedOutput(); err != nil {
			t.Skipf("cannot create a file symlink: %v %s", err, out)
		}
	} else if err := os.Symlink(victim, linked); err != nil {
		t.Skipf("cannot create a symlink: %v", err)
	}

	if got, err := os.ReadFile(linked); err != nil || string(got) != "victim bytes" {
		t.Fatalf("naive read through the link did not reach the victim (%q, %v): the refusal below would prove nothing", got, err)
	}

	handle, relative, err := Open(workspace, workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer handle.Close()

	name := filepath.Join(relative, "linked.png")
	if _, _, err := CreateFileExclusive(handle, name); !errors.Is(err, ErrReparse) {
		t.Fatalf("CreateFileExclusive(link) = %v, want ErrReparse", err)
	}
	// Same link named with a trailing separator: Clean strips it to the
	// same component, so it must refuse identically.
	if _, _, err := CreateFileExclusive(handle, name+string(filepath.Separator)); !errors.Is(err, ErrReparse) {
		t.Fatalf("CreateFileExclusive(link + separator) = %v, want ErrReparse", err)
	}
	if kept, err := os.ReadFile(victim); err != nil || string(kept) != "victim bytes" {
		t.Errorf("the victim outside the workspace was touched: %q (err=%v)", kept, err)
	}
}

// On unix a backslash is an ordinary filename character, not a separator, so a
// link genuinely named `linked\` must still be refused. Trimming backslashes
// unconditionally would inspect "linked" instead and report "not a link" for one
// that is.
func TestRefuseReparseKeepsABackslashInAUnixName(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip(`backslash is a separator on Windows, so this name is not expressible there`)
	}
	base := t.TempDir()
	target := filepath.Join(base, "target")
	inside := filepath.Join(base, "inside")
	for _, dir := range []string{target, inside} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	linkDir(t, target, filepath.Join(inside, `linked\`))

	handle, relative, err := Open(inside, inside)
	if err != nil {
		t.Fatal(err)
	}
	defer handle.Close()

	name := filepath.Join(relative, `linked\`)
	if err := RefuseReparse(handle, name); !errors.Is(err, ErrReparse) {
		t.Fatalf("RefuseReparse(%q) = %v, want ErrReparse — the backslash is part of the name here, not a separator", name, err)
	}
}

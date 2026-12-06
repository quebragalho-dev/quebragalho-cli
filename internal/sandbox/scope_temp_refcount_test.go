package sandbox

import (
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
)

func scopeOutsideDefaults(t *testing.T) (*Scope, string) {
	t.Helper()
	workspace := t.TempDir()
	target := filepath.Join(t.TempDir(), "shared")
	if err := os.MkdirAll(target, 0o700); err != nil {
		t.Fatalf("mkdir target: %v", err)
	}
	return &Scope{workspaceRoot: workspace}, target
}

func TestReleasingATemporaryReadCannotStripALiveGrant(t *testing.T) {
	scope, target := scopeOutsideDefaults(t)

	first, releaseFirst, err := scope.AddTemporaryRead(target)
	if err != nil {
		t.Fatalf("AddTemporaryRead: %v", err)
	}
	if len(scope.tempReads) == 0 {
		t.Fatal("precondition: the grant should be refcounted, not covered by a default root")
	}

	second, releaseSecond, err := scope.AddTemporaryRead(target)
	if err != nil {
		t.Fatalf("AddTemporaryRead (second): %v", err)
	}

	releaseFirst()
	if block := scope.validateRead(second); block != nil {
		t.Fatalf("the second holder lost its grant when the first released: %v", block)
	}

	releaseSecond()
	if block := scope.validateRead(first); block == nil {
		t.Error("the root outlived its last holder")
	}
}

func TestTemporaryReadGrantsSurviveConcurrentReleases(t *testing.T) {
	scope, target := scopeOutsideDefaults(t)

	var wg sync.WaitGroup
	var mu sync.Mutex
	var failures []string

	for i := 0; i < 24; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				granted, undo, err := scope.AddTemporaryRead(target)
				if err != nil {
					mu.Lock()
					failures = append(failures, "AddTemporaryRead: "+err.Error())
					mu.Unlock()
					return
				}
				if block := scope.validateRead(granted); block != nil {
					mu.Lock()
					failures = append(failures, "root not readable while a grant was live")
					mu.Unlock()
				}
				undo()
			}
		}()
	}
	wg.Wait()

	if len(failures) > 0 {
		t.Fatalf("%d failures, first: %s", len(failures), failures[0])
	}
}

func TestAReadCoveredByATemporaryWriteSurvivesItsRelease(t *testing.T) {
	workspace := t.TempDir()
	outer := filepath.Join(t.TempDir(), "outer")
	inner := filepath.Join(outer, "inner")
	if err := os.MkdirAll(inner, 0o700); err != nil {
		t.Fatal(err)
	}
	scope := &Scope{workspaceRoot: workspace}

	_, releaseWrite, err := scope.AddTemporaryWrite(outer)
	if err != nil {
		t.Fatalf("temporary write: %v", err)
	}
	readRoot, releaseRead, err := scope.AddTemporaryRead(inner)
	if err != nil {
		t.Fatalf("temporary read: %v", err)
	}

	covered := func() bool {
		for _, root := range scope.ReadRoots() {
			if pathWithinRoot(root, readRoot) {
				return true
			}
		}
		return false
	}
	if !covered() {
		t.Fatal("the reader did not hold access before any release")
	}

	releaseWrite()
	if !covered() {
		t.Errorf("the write holder's cleanup revoked a live read grant on %s", readRoot)
	}

	releaseRead()
	if covered() {
		t.Errorf("the root outlived its last holder: %v", scope.ReadRoots())
	}
}

func hasExtraRoot(scope *Scope, root string) bool {
	for _, existing := range writeRootsBeyondWorkspace(scope) {
		if existing == root {
			return true
		}
	}
	return false
}

func TestAPermanentGrantSurvivesTheTemporaryOneItCovered(t *testing.T) {
	t.Run("write, same root", func(t *testing.T) {
		scope, _, outside := scopeOutsideRoots(t)
		_, releaseTemp, err := scope.AddTemporaryWrite(outside)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := scope.Add(outside); err != nil {
			t.Fatal(err)
		}
		releaseTemp()
		if !hasExtraRoot(scope, outside) {
			t.Error("the temporary holder's release revoked a permanent write grant")
		}
	})

	t.Run("read, same root", func(t *testing.T) {
		scope, _, outside := scopeOutsideRoots(t)
		_, releaseTemp, err := scope.AddTemporaryRead(outside)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := scope.AddRead(outside); err != nil {
			t.Fatal(err)
		}
		releaseTemp()
		if !hasReadRoot(scope, outside) {
			t.Error("the temporary holder's release revoked a permanent read grant")
		}
	})

	t.Run("broad temporary over narrow permanent", func(t *testing.T) {
		scope, _, outside := scopeOutsideRoots(t)
		inner := filepath.Join(outside, "inner")
		if err := os.MkdirAll(inner, 0o700); err != nil {
			t.Fatal(err)
		}
		_, releaseBroad, err := scope.AddTemporaryWrite(outside)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := scope.Add(inner); err != nil {
			t.Fatal(err)
		}
		releaseBroad()
		covered := false
		for _, existing := range writeRootsBeyondWorkspace(scope) {
			if pathWithinRoot(existing, inner) {
				covered = true
			}
		}
		if !covered {
			t.Error("a narrower permanent grant died with the broader temporary root it sat under")
		}
	})

	t.Run("permanent read under a temporary write", func(t *testing.T) {
		scope, _, outside := scopeOutsideRoots(t)
		_, releaseWrite, err := scope.AddTemporaryWrite(outside)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := scope.AddRead(outside); err != nil {
			t.Fatal(err)
		}
		releaseWrite()
		if !hasReadRoot(scope, outside) {
			t.Error("a temporary write holder's release revoked a permanent read grant")
		}
	})

	t.Run("broad temporary read over narrow permanent read", func(t *testing.T) {
		scope, _, outside := scopeOutsideRoots(t)
		inner := filepath.Join(outside, "inner")
		if err := os.MkdirAll(inner, 0o700); err != nil {
			t.Fatal(err)
		}
		_, releaseBroad, err := scope.AddTemporaryRead(outside)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := scope.AddRead(inner); err != nil {
			t.Fatal(err)
		}
		releaseBroad()
		if block := scope.validateRead(filepath.Join(inner, "audit-me.go")); block != nil {
			t.Errorf("a narrower permanent read died with the broader temporary read it sat under: %v", block)
		}
	})
}

func TestOneHoldersUndoIsIdempotent(t *testing.T) {
	scope, workspace, outside := scopeOutsideRoots(t)
	_, undoFirst, err := scope.AddTemporaryRead(outside)
	if err != nil {
		t.Fatal(err)
	}
	_, undoSecond, err := scope.AddTemporaryRead(outside)
	if err != nil {
		t.Fatal(err)
	}
	undoFirst()
	undoFirst()
	undoFirst()
	if !hasReadRoot(scope, outside) {
		t.Fatal("repeated calls to one holder's undo revoked a live holder's access")
	}
	undoSecond()
	if hasReadRoot(scope, outside) {
		t.Error("the root outlived its last holder")
	}

	writeScope := &Scope{workspaceRoot: workspace}
	_, undoWriteFirst, err := writeScope.AddTemporaryWrite(outside)
	if err != nil {
		t.Fatal(err)
	}
	_, undoWriteSecond, err := writeScope.AddTemporaryWrite(outside)
	if err != nil {
		t.Fatal(err)
	}
	undoWriteFirst()
	undoWriteFirst()
	if !hasExtraRoot(writeScope, outside) {
		t.Fatal("repeated calls to one write holder's undo revoked a live holder's access")
	}
	undoWriteSecond()
	if hasExtraRoot(writeScope, outside) {
		t.Error("the write root outlived its last holder")
	}
}

func temporaryWriteFixture(t *testing.T) (scope *Scope, workspace, outer, inner string) {
	t.Helper()
	outer = filepath.Join(t.TempDir(), "outer")
	inner = filepath.Join(outer, "inner")
	if err := os.MkdirAll(inner, 0o700); err != nil {
		t.Fatal(err)
	}
	workspace = resolvedFixturePath(t, t.TempDir())
	return &Scope{workspaceRoot: workspace}, workspace, resolvedFixturePath(t, outer), resolvedFixturePath(t, inner)
}

func resolvedFixturePath(t *testing.T, path string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatalf("resolve fixture %s: %v", path, err)
	}
	return resolved
}

func TestAReaderOutlivingItsWriterKeepsReadAuthorityOnly(t *testing.T) {
	t.Run("the writer releases first", func(t *testing.T) {
		scope, workspace, outer, inner := temporaryWriteFixture(t)

		writeRoot, releaseWrite, err := scope.AddTemporaryWrite(outer)
		if err != nil {
			t.Fatalf("temporary write: %v", err)
		}
		if writeRoot != outer {
			t.Fatalf("temporary write granted %q, want %q", writeRoot, outer)
		}
		readRoot, releaseRead, err := scope.AddTemporaryRead(inner)
		if err != nil {
			t.Fatalf("temporary read: %v", err)
		}
		if readRoot != inner {
			t.Fatalf("temporary read granted %q, want %q", readRoot, inner)
		}
		scope.mu.RLock()
		writeHolders := scope.tempWrites[outer]
		readHolders := scope.tempReads[inner]
		scope.mu.RUnlock()
		if writeHolders != 1 {
			t.Errorf("tempWrites[%s] = %d, want 1: the reader took a reference on the WRITE root", outer, writeHolders)
		}
		if readHolders != 1 {
			t.Errorf("tempReads[%s] = %d, want 1: the reader kept no read root of its own", inner, readHolders)
		}

		releaseWrite()

		if got := writeRootsBeyondWorkspace(scope); len(got) != 0 {
			t.Errorf("ExtraRoots() = %v, want none: the reader held the write root open", got)
		}
		if got, want := scope.ReadRoots(), []string{workspace, inner}; !slices.Equal(got, want) {
			t.Errorf("ReadRoots() = %v, want %v", got, want)
		}

		target := filepath.Join(inner, "audit-me.go")
		if block := scope.validateRead(target); block != nil {
			t.Errorf("the writer's cleanup revoked a live read grant on %q: %v", target, block)
		}
		block := scope.validate(target)
		if block == nil {
			t.Fatalf("a read-only holder may still WRITE %q after the write grant ended", target)
		}
		if block.Code != BlockOutsideWorkspace {
			t.Errorf("write block code = %q, want %q", block.Code, BlockOutsideWorkspace)
		}
		if block.Path != target {
			t.Errorf("write block path = %q, want %q", block.Path, target)
		}
		sibling := filepath.Join(outer, "sibling.txt")
		if block := scope.validate(sibling); block == nil {
			t.Errorf("a read-only holder of %q may still WRITE %q, which it never asked to read", inner, sibling)
		}

		releaseRead()
		if got, want := scope.ReadRoots(), []string{workspace}; !slices.Equal(got, want) {
			t.Errorf("ReadRoots() = %v, want %v: the read root outlived its last holder", got, want)
		}
	})

	t.Run("the reader releases first (control: passes unfixed)", func(t *testing.T) {
		scope, _, outer, inner := temporaryWriteFixture(t)

		_, releaseWrite, err := scope.AddTemporaryWrite(outer)
		if err != nil {
			t.Fatalf("temporary write: %v", err)
		}
		_, releaseRead, err := scope.AddTemporaryRead(inner)
		if err != nil {
			t.Fatalf("temporary read: %v", err)
		}

		releaseRead()
		buildLog := filepath.Join(outer, "build.log")
		if block := scope.validate(buildLog); block != nil {
			t.Fatalf("the reader's cleanup revoked the live write grant on %q: %v", buildLog, block)
		}
		if got, want := writeRootsBeyondWorkspace(scope), []string{outer}; !slices.Equal(got, want) {
			t.Errorf("ExtraRoots() = %v, want %v", got, want)
		}

		releaseWrite()
		if block := scope.validate(buildLog); block == nil {
			t.Errorf("the write root %q outlived its only holder", outer)
		}
		if block := scope.validateRead(filepath.Join(inner, "audit-me.go")); block == nil {
			t.Errorf("the read root %q outlived its only holder", inner)
		}
	})
}

func TestANestedWriteHolderKeepsOnlyItsOwnSubtree(t *testing.T) {
	scope, _, outsideBase := scopeOutsideRoots(t)
	outer := filepath.Join(outsideBase, "outer")
	inner := filepath.Join(outer, "inner")
	sibling := filepath.Join(outer, "sibling")
	for _, dir := range []string{outer, inner, sibling} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	_, releaseOuter, err := scope.AddTemporaryWrite(outer)
	if err != nil {
		t.Fatalf("temporary write on the broad root: %v", err)
	}
	_, releaseInner, err := scope.AddTemporaryWrite(inner)
	if err != nil {
		t.Fatalf("temporary write on the nested root: %v", err)
	}

	releaseOuter()

	if block := scope.validate(filepath.Join(inner, "mine.txt")); block != nil {
		t.Errorf("the nested holder lost the subtree it asked for: %v", block.Reason)
	}
	if block := scope.validate(filepath.Join(sibling, "not-mine.txt")); block == nil {
		t.Error("the nested holder can write a SIBLING it never asked for: the broad holder's authority outlived the broad holder")
	}
	if block := scope.validate(filepath.Join(outer, "not-mine.txt")); block == nil {
		t.Error("the nested holder can write the covering root itself after its holder released")
	}

	releaseInner()
	if block := scope.validate(filepath.Join(inner, "mine.txt")); block == nil {
		t.Error("the nested root outlived its only holder")
	}
}

func TestANestedWriteHolderReleasingFirstLeavesTheBroadGrant(t *testing.T) {
	scope, _, outsideBase := scopeOutsideRoots(t)
	outer := filepath.Join(outsideBase, "outer")
	inner := filepath.Join(outer, "inner")
	for _, dir := range []string{outer, inner} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	_, releaseOuter, err := scope.AddTemporaryWrite(outer)
	if err != nil {
		t.Fatal(err)
	}
	_, releaseInner, err := scope.AddTemporaryWrite(inner)
	if err != nil {
		t.Fatal(err)
	}

	releaseInner()
	if block := scope.validate(filepath.Join(inner, "still-ok.txt")); block != nil {
		t.Errorf("the nested holder's release revoked the broad holder's coverage: %v", block.Reason)
	}
	releaseOuter()
	if block := scope.validate(filepath.Join(inner, "gone.txt")); block == nil {
		t.Error("the tree outlived every holder")
	}
}

func TestTwoHoldersOfTheSameWriteRootShareOneEntry(t *testing.T) {
	scope, _, outsideBase := scopeOutsideRoots(t)
	target := filepath.Join(outsideBase, "shared")
	if err := os.MkdirAll(target, 0o700); err != nil {
		t.Fatal(err)
	}
	_, releaseFirst, err := scope.AddTemporaryWrite(target)
	if err != nil {
		t.Fatal(err)
	}
	_, releaseSecond, err := scope.AddTemporaryWrite(target)
	if err != nil {
		t.Fatal(err)
	}

	releaseFirst()
	if block := scope.validate(filepath.Join(target, "still-held.txt")); block != nil {
		t.Errorf("one holder's release revoked the other's grant on the same root: %v", block.Reason)
	}
	releaseSecond()
	if block := scope.validate(filepath.Join(target, "gone.txt")); block == nil {
		t.Error("the shared root outlived both holders")
	}
}

func writeRootsBeyondWorkspace(scope *Scope) []string {
	all := scope.Roots()
	if len(all) == 0 {
		return nil
	}
	return append([]string(nil), all[1:]...)
}

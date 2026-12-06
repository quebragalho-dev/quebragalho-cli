package sandbox

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func scopeOutsideRoots(t *testing.T) (scope *Scope, workspace string, outside string) {
	t.Helper()
	workspace = resolvedFixturePath(t, t.TempDir())
	outside = filepath.Join(resolvedFixturePath(t, t.TempDir()), "outside")
	if err := os.MkdirAll(outside, 0o700); err != nil {
		t.Fatalf("cannot prepare %s: %v", outside, err)
	}
	scope = &Scope{workspaceRoot: workspace}
	if scope.validate(filepath.Join(outside, "probe.txt")) == nil {
		t.Fatalf("%s is writable before any grant exists, so a temporary grant here would prove nothing", outside)
	}
	if scope.validateRead(filepath.Join(outside, "probe.txt")) == nil {
		t.Fatalf("%s is readable before any grant exists, so a temporary read grant here would prove nothing", outside)
	}
	return scope, workspace, outside
}

func hasReadRoot(scope *Scope, root string) bool {
	for _, existing := range scope.ReadRoots() {
		if existing == root {
			return true
		}
	}
	return false
}

func TestATemporaryReadSurvivesASiblingsCleanup(t *testing.T) {
	scope, _, outside := scopeOutsideRoots(t)
	if hasReadRoot(scope, outside) {
		t.Fatal("the outside root is already covered; this test proves nothing")
	}

	_, undoA, err := scope.AddTemporaryRead(outside)
	if err != nil {
		t.Fatal(err)
	}
	_, undoB, err := scope.AddTemporaryRead(outside)
	if err != nil {
		t.Fatal(err)
	}
	if !hasReadRoot(scope, outside) {
		t.Fatal("the grant did not take effect")
	}

	undoA()
	if !hasReadRoot(scope, outside) {
		t.Fatal("A's cleanup revoked the root while B still held a grant")
	}
	undoB()
	if hasReadRoot(scope, outside) {
		t.Fatal("the root outlived its last holder")
	}
}

func TestANarrowerReaderKeepsOnlyItsOwnSubtree(t *testing.T) {
	scope, _, outside := scopeOutsideRoots(t)
	nested := filepath.Join(outside, "nested")
	sibling := filepath.Join(outside, "sibling")
	for _, dir := range []string{nested, sibling} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	_, undoBroad, err := scope.AddTemporaryRead(outside)
	if err != nil {
		t.Fatal(err)
	}
	_, undoNarrow, err := scope.AddTemporaryRead(nested)
	if err != nil {
		t.Fatal(err)
	}

	undoBroad()
	if block := scope.validateRead(filepath.Join(nested, "mine.txt")); block != nil {
		t.Errorf("the broad holder's cleanup revoked the subtree the narrow holder asked for: %v", block.Reason)
	}
	if block := scope.validateRead(filepath.Join(sibling, "not-mine.txt")); block == nil {
		t.Error("the narrow reader can read a SIBLING it never asked for: the broad holder's authority outlived the broad holder")
	}
	if block := scope.validateRead(filepath.Join(outside, "not-mine.txt")); block == nil {
		t.Error("the narrow reader can read the covering root itself after its holder released")
	}

	undoNarrow()
	if block := scope.validateRead(filepath.Join(nested, "mine.txt")); block == nil {
		t.Error("the nested root outlived its only holder")
	}
}

func TestANarrowerReaderReleasingFirstLeavesTheBroadGrant(t *testing.T) {
	scope, _, outside := scopeOutsideRoots(t)
	nested := filepath.Join(outside, "nested")
	if err := os.MkdirAll(nested, 0o700); err != nil {
		t.Fatal(err)
	}
	_, undoBroad, err := scope.AddTemporaryRead(outside)
	if err != nil {
		t.Fatal(err)
	}
	_, undoNarrow, err := scope.AddTemporaryRead(nested)
	if err != nil {
		t.Fatal(err)
	}

	undoNarrow()
	if block := scope.validateRead(filepath.Join(nested, "still-ok.txt")); block != nil {
		t.Errorf("the narrow holder's release revoked the broad holder's coverage: %v", block.Reason)
	}
	undoBroad()
	if block := scope.validateRead(filepath.Join(nested, "gone.txt")); block == nil {
		t.Error("the tree outlived every holder")
	}
}

func TestTwoReadersOfTheSameRootShareOneEntry(t *testing.T) {
	scope, _, outside := scopeOutsideRoots(t)
	_, undoFirst, err := scope.AddTemporaryRead(outside)
	if err != nil {
		t.Fatal(err)
	}
	_, undoSecond, err := scope.AddTemporaryRead(outside)
	if err != nil {
		t.Fatal(err)
	}

	undoFirst()
	if block := scope.validateRead(filepath.Join(outside, "still-held.txt")); block != nil {
		t.Errorf("one reader's release revoked the other's grant on the same root: %v", block.Reason)
	}
	undoSecond()
	if block := scope.validateRead(filepath.Join(outside, "gone.txt")); block == nil {
		t.Error("the shared root outlived both holders")
	}
}

func TestAPermanentReadIsNotShadowedByABroadTemporaryOne(t *testing.T) {
	scope, _, outside := scopeOutsideRoots(t)
	nested := filepath.Join(outside, "nested")
	if err := os.MkdirAll(nested, 0o700); err != nil {
		t.Fatal(err)
	}
	_, undoBroad, err := scope.AddTemporaryRead(outside)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := scope.AddRead(nested); err != nil {
		t.Fatal(err)
	}

	undoBroad()
	if block := scope.validateRead(filepath.Join(nested, "mine.txt")); block != nil {
		t.Errorf("a PERMANENT read grant died with a broad temporary one that merely preceded it: %v", block.Reason)
	}
}

func TestATemporaryGrantNeverRevokesAPermanentRoot(t *testing.T) {
	scope, _, outside := scopeOutsideRoots(t)
	if _, err := scope.AddRead(outside); err != nil {
		t.Fatal(err)
	}
	_, undo, err := scope.AddTemporaryRead(outside)
	if err != nil {
		t.Fatal(err)
	}
	undo()
	if !hasReadRoot(scope, outside) {
		t.Fatal("a temporary holder's cleanup removed a permanent read root")
	}
}

func TestATemporaryWriteSurvivesASiblingsCleanup(t *testing.T) {
	scope, _, outside := scopeOutsideRoots(t)
	covered := func() bool {
		for _, existing := range scope.Roots() {
			if existing == outside {
				return true
			}
		}
		return false
	}
	_, undoA, err := scope.AddTemporaryWrite(outside)
	if err != nil {
		t.Fatal(err)
	}
	_, undoB, err := scope.AddTemporaryWrite(outside)
	if err != nil {
		t.Fatal(err)
	}
	if !covered() {
		t.Fatal("the write grant did not take effect")
	}
	undoA()
	if !covered() {
		t.Fatal("A's cleanup revoked the write root while B still held a grant")
	}
	undoB()
	if covered() {
		t.Fatal("the write root outlived its last holder")
	}
}

func TestConcurrentHoldersOfOneRoot(t *testing.T) {
	scope, _, outside := scopeOutsideRoots(t)

	const holders = 8
	var wg sync.WaitGroup
	start := make(chan struct{})
	release := make(chan struct{})
	failures := make(chan string, 2*holders)
	acquired := make(chan struct{}, holders)
	for i := 0; i < holders; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, undo, err := scope.AddTemporaryRead(outside)
			acquired <- struct{}{}
			if err != nil {
				failures <- err.Error()
				return
			}
			if !hasReadRoot(scope, outside) {
				failures <- "a holder could not see the root it had just been granted"
			}
			<-release
			if !hasReadRoot(scope, outside) {
				failures <- "a holder lost the root while still holding it"
			}
			undo()
		}()
	}
	close(start)
	for i := 0; i < holders; i++ {
		<-acquired
	}
	close(release)
	wg.Wait()
	close(failures)
	for failure := range failures {
		t.Fatal(failure)
	}
	if hasReadRoot(scope, outside) {
		t.Fatal("the root outlived every holder")
	}
	scope.mu.Lock()
	leftover, stillCounted := scope.tempReads[outside]
	scope.mu.Unlock()
	if stillCounted {
		t.Fatalf("the refcount table kept an entry for %q after every holder released: %v", outside, leftover)
	}
}

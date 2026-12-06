package sandbox

import (
	"path/filepath"
	"sync"
	"testing"
)

func TestConcurrentTemporaryReadHoldsUntilLastRelease(t *testing.T) {
	scope := &Scope{workspaceRoot: t.TempDir()}
	root := t.TempDir()
	const holders = 16
	roots := make([]string, holders)
	releases := make([]func(), holders)
	errs := make([]error, holders)
	var acquire sync.WaitGroup
	for i := 0; i < holders; i++ {
		acquire.Add(1)
		go func(i int) {
			defer acquire.Done()
			got, release, err := scope.AddTemporaryRead(root)
			roots[i], releases[i], errs[i] = got, release, err
		}(i)
	}
	acquire.Wait()
	for i := 0; i < holders; i++ {
		if errs[i] != nil {
			t.Fatalf("holder %d: AddTemporaryRead: %v", i, errs[i])
		}
		if releases[i] == nil {
			t.Fatalf("holder %d: nil release", i)
		}
	}
	probe := filepath.Join(roots[0], "f")
	if block := scope.validateRead(probe); block != nil {
		t.Fatalf("root must stay readable while holders live, got %+v", block)
	}
	var releaseAll sync.WaitGroup
	for _, release := range releases {
		releaseAll.Add(1)
		go func(release func()) {
			defer releaseAll.Done()
			release()
		}(release)
	}
	releaseAll.Wait()
	if block := scope.validateRead(probe); block == nil {
		t.Fatal("root still readable after the last release")
	}
	if len(scope.tempReads) != 0 {
		t.Fatalf("tempReads not drained: %v", scope.tempReads)
	}
}

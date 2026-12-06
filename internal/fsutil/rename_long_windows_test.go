//go:build windows

package fsutil

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRenameWithLongRetryOutlastsOpenReader(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "marker.json")
	if err := os.WriteFile(dst, []byte(`v1`), 0o600); err != nil {
		t.Fatalf("write destination: %v", err)
	}
	src := filepath.Join(dir, "new.tmp")
	if err := os.WriteFile(src, []byte(`v2`), 0o600); err != nil {
		t.Fatalf("write source: %v", err)
	}

	held, err := os.Open(dst)
	if err != nil {
		t.Fatalf("hold destination open: %v", err)
	}
	if err := os.Rename(src, dst); err == nil {
		held.Close()
		t.Fatal("rename over an open destination succeeded; want a transient lock failure")
	} else if !os.IsPermission(err) && !isWindowsSharingOrLockViolation(err) {
		held.Close()
		t.Fatalf("rename error = %v; want a transient lock error", err)
	}

	if err := os.WriteFile(src, []byte(`v2`), 0o600); err != nil {
		held.Close()
		t.Fatalf("rewrite source: %v", err)
	}
	start := time.Now()
	done := make(chan error, 1)
	go func() { done <- RenameWithLongRetry(src, dst, nil) }()
	time.Sleep(300 * time.Millisecond)
	if err := held.Close(); err != nil {
		t.Fatalf("release destination: %v", err)
	}
	if err := <-done; err != nil {
		t.Fatalf("RenameWithLongRetry did not finish after the reader closed: %v", err)
	}
	if elapsed := time.Since(start); elapsed > windowsTransientLockRetryBudget {
		t.Fatalf("finished in %v, beyond the %v budget", elapsed, windowsTransientLockRetryBudget)
	}
	data, err := os.ReadFile(dst)
	if err != nil {
		t.Fatalf("read replaced destination: %v", err)
	}
	if string(data) != `v2` {
		t.Fatalf("destination = %q, want the replacement bytes", data)
	}
}

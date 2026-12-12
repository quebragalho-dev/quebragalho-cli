package oauth

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/lockutil"
)

const (
	fileLockTimeout    = 5 * time.Second
	refreshLockTimeout = 2 * time.Minute
)

func acquireFileLock(lockPath string) (func(), error) {
	return acquireFileLockWithin(context.Background(), lockPath, fileLockTimeout)
}

func acquireFileLockWithin(ctx context.Context, lockPath string, timeout time.Duration) (func(), error) {
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o700); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	lock, err := lockutil.AcquireFileLockWithRetry(ctx, 10*time.Millisecond, lockPath)
	if err == nil {
		return func() { _ = lock.Release() }, nil
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return nil, fmt.Errorf("oauth: timed out acquiring token lock %s", filepath.Base(lockPath))
	}
	return nil, fmt.Errorf("oauth: acquire token lock: %w", err)
}

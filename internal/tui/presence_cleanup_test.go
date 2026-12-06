package tui

import (
	"testing"

	"github.com/quebragalho-dev/quebragalho-cli/internal/sessions"
)

func releaseSessionLocksUnder(t *testing.T, root string) {
	t.Helper()
	t.Cleanup(func() {
		sessions.ReleaseSessionLocksUnderForTest(root)
	})
}

package tui

import (
	"os"
	"testing"
)

func TestMain(m *testing.M) {
	syncSnapshotWrites = true
	os.Exit(m.Run())
}

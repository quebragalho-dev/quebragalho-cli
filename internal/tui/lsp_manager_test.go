package tui

import (
	"context"
	"testing"
)

func TestNewModelBuildsSharedLSPManager(t *testing.T) {
	m := newModel(context.Background(), Options{Cwd: t.TempDir()})
	if m.lspManager == nil {
		t.Fatal("expected a session-long lspManager when cwd is set")
	}
	copied := m
	if copied.lspManager != m.lspManager {
		t.Fatal("lspManager pointer must survive a model copy")
	}
}

func TestShutdownLSPManagerNilSafe(t *testing.T) {
	m := model{}
	if m.lspManager != nil {
		t.Fatal("expected no manager on a zero-value model")
	}
	m.shutdownLSPManager() // must not panic
}

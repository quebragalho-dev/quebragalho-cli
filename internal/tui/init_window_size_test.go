package tui

import (
	"context"
	"reflect"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestInitRequestsWindowSize(t *testing.T) {
	m := newModel(context.Background(), Options{ModelName: "gpt-4"})
	cmd := m.Init()
	if cmd == nil {
		t.Fatal("Init() must return a non-nil command")
	}

	want := reflect.ValueOf(tea.RequestWindowSize).Pointer()
	if !batchContainsCmd(t, cmd, want) {
		t.Error("Init() must request the window size (tea.RequestWindowSize), not rely solely on the terminal's unprompted initial WindowSizeMsg")
	}
}

func batchContainsCmd(t *testing.T, cmd tea.Cmd, want uintptr) bool {
	t.Helper()
	if cmd == nil {
		return false
	}
	if reflect.ValueOf(cmd).Pointer() == want {
		return true
	}
	batch, ok := cmd().(tea.BatchMsg)
	if !ok {
		return false
	}
	for _, sub := range batch {
		if sub != nil && reflect.ValueOf(sub).Pointer() == want {
			return true
		}
	}
	return false
}

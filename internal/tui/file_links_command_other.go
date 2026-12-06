//go:build !darwin

package tui

var systemCommandHeld = func() bool { return false }

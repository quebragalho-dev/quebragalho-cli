//go:build !darwin

package sandbox

import "context"

type DenialMonitor struct{}

func StartDenialMonitor(_ context.Context, _ string) *DenialMonitor { return &DenialMonitor{} }

func StartNetworkDenialMonitor(_ context.Context, _ string) *DenialMonitor { return &DenialMonitor{} }

func (monitor *DenialMonitor) Stop() []string { return nil }

func (monitor *DenialMonitor) AwaitTag() bool { return false }

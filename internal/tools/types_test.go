package tools

import "testing"

func TestSideEffectNoneConstant(t *testing.T) {
	if SideEffectNone != "none" {
		t.Fatalf("SideEffectNone = %q, want %q", SideEffectNone, "none")
	}
	for _, other := range []SideEffect{
		SideEffectRead, SideEffectWrite, SideEffectShell, SideEffectNetwork, SideEffectLocalControl, SideEffectLocalBrowser, SideEffectLocalDesktop, SideEffectLocalTerminal, SideEffectOutOfWorkspace,
	} {
		if SideEffectNone == other {
			t.Fatalf("SideEffectNone collides with existing side effect %q", other)
		}
	}
}

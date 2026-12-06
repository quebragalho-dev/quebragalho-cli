//go:build linux

package sandbox

import (
	"errors"
	"os/exec"
	"strings"
	"testing"
)

func probeSkippedForUnavailableSeccomp(t *testing.T, out string, err error) bool {
	t.Helper()
	var exitErr *exec.ExitError
	return errors.As(err, &exitErr) && exitErr.ExitCode() == 3 && strings.Contains(out, "seccomp-unavailable")
}

func TestUnixSocketBlockDeniesAFUnixSocket(t *testing.T) {
	out, err := runProbeChild(t, "unixsock-probe", []string{probeEnvControl + "=1"})
	if err != nil || !strings.Contains(out, "control-socket-ok") {
		t.Fatalf("control socket must succeed without a filter: err=%v out=%s", err, out)
	}
	out, err = runProbeChild(t, "unixsock-apply", nil)
	if probeSkippedForUnavailableSeccomp(t, out, err) {
		t.Skipf("seccomp unavailable: %s", out)
	}
	if err != nil || !strings.Contains(out, "socket-denied") {
		t.Fatalf("AF_UNIX socket must be denied: err=%v out=%s", err, out)
	}
}

func TestIsolatedNetworkGuardDeniesProcessVMReadv(t *testing.T) {
	out, err := runProbeChild(t, "isoguard-probe", []string{probeEnvControl + "=1"})
	if err != nil || !strings.Contains(out, "control-readv-ok") {
		t.Fatalf("control readv must succeed without a filter: err=%v out=%s", err, out)
	}
	out, err = runProbeChild(t, "isoguard-apply", nil)
	if probeSkippedForUnavailableSeccomp(t, out, err) {
		t.Skipf("seccomp unavailable: %s", out)
	}
	if err != nil || !strings.Contains(out, "readv-denied") {
		t.Fatalf("process_vm_readv must be denied: err=%v out=%s", err, out)
	}
}

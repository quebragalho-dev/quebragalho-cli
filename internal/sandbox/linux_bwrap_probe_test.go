package sandbox

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func stubLinuxBwrapProbe(t *testing.T, err error) {
	t.Helper()
	previous := linuxBwrapProbe
	linuxBwrapProbe = func(string) error { return err }
	t.Cleanup(func() { linuxBwrapProbe = previous })
}

func writeFakeBwrap(t *testing.T, broken bool) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "bwrap")
	var body string
	if broken {
		body = "#!/bin/sh\necho 'bwrap: loopback: Failed RTM_NEWADDR: Operation not permitted' >&2\nexit 1\n"
	} else {
		body = "#!/bin/sh\nwhile [ $# -gt 0 ]; do if [ \"$1\" = \"--\" ]; then shift; break; fi; shift; done\nexec \"$@\"\n"
	}
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatalf("write fake bwrap: %v", err)
	}
	return path
}

func linuxProbeLookup(helperPath, bwrapPath string) func(string) (string, error) {
	return func(name string) (string, error) {
		switch name {
		case LinuxSandboxHelperName:
			return helperPath, nil
		case "bwrap":
			return bwrapPath, nil
		}
		return "", errors.New("missing")
	}
}

func TestLinuxBwrapProbeRejectsBrokenBubblewrap(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake bwrap is a shell script; the Linux probe cannot run on Windows")
	}
	helper := filepath.Join(t.TempDir(), LinuxSandboxHelperName)
	if err := os.WriteFile(helper, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatalf("write fake helper: %v", err)
	}
	restoreExe := osExecutable
	osExecutable = func() (string, error) { return filepath.Join(t.TempDir(), "qg"), nil }
	defer func() { osExecutable = restoreExe }()

	backend := SelectBackend(BackendOptions{
		GOOS:             "linux",
		LookupExecutable: linuxProbeLookup(helper, writeFakeBwrap(t, true)),
		DetectWSL:        func() WSLInfo { return WSLInfo{} },
	})
	if backend.Name != BackendUnavailable || backend.Available {
		t.Fatalf("backend = %#v, want unavailable when the bwrap probe fails", backend)
	}
	for _, want := range []string{
		BubblewrapUnusableMessagePrefix,
		"AppArmor",
		"apparmor_restrict_unprivileged_userns",
		"sysctl",
		"loopback",
		"https://github.com/quebragalho-dev/quebragalho-cli/blob/main/docs/INSTALL.md#linux--ubuntu-2404-ambiente-isolado",
	} {
		if !strings.Contains(backend.Message, want) {
			t.Fatalf("backend message = %q, want it to contain %q", backend.Message, want)
		}
	}
}

func TestLinuxBwrapProbeAcceptsWorkingBubblewrap(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake bwrap is a shell script; the Linux probe cannot run on Windows")
	}
	helper := filepath.Join(t.TempDir(), LinuxSandboxHelperName)
	if err := os.WriteFile(helper, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatalf("write fake helper: %v", err)
	}
	restoreExe := osExecutable
	osExecutable = func() (string, error) { return filepath.Join(t.TempDir(), "qg"), nil }
	defer func() { osExecutable = restoreExe }()

	backend := SelectBackend(BackendOptions{
		GOOS:             "linux",
		LookupExecutable: linuxProbeLookup(helper, writeFakeBwrap(t, false)),
		DetectWSL:        func() WSLInfo { return WSLInfo{} },
	})
	if backend.Name != BackendLinuxBwrap || !backend.Available {
		t.Fatalf("backend = %#v, want available native backend when the bwrap probe passes", backend)
	}
}

func TestRunLinuxBwrapProbePropagatesStderr(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake bwrap is a shell script; the Linux probe cannot run on Windows")
	}
	err := runLinuxBwrapProbe(writeFakeBwrap(t, true))
	if err == nil || !strings.Contains(err.Error(), "loopback") {
		t.Fatalf("probe error = %v, want the bwrap loopback diagnostic", err)
	}
	if err := runLinuxBwrapProbe(writeFakeBwrap(t, false)); err != nil {
		t.Fatalf("probe with working bwrap: %v", err)
	}
}

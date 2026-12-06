//go:build linux

package sandbox

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"

	"unsafe"

	"golang.org/x/sys/unix"
)

const (
	probeEnvRole    = "QG_SANDBOX_PROBE_ROLE"
	probeEnvControl = "QG_SANDBOX_PROBE_CONTROL"
	probeEnvTarget  = "QG_SANDBOX_PROBE_TARGET"
	probeEnvAllowed = "QG_SANDBOX_PROBE_ALLOWED"
	probeEnvCover   = "QG_SANDBOX_PROBE_COVERDIR"
)

func TestSandboxPrivilegeProbe(t *testing.T) {
	role := os.Getenv(probeEnvRole)
	if role == "" {
		t.Skip("subprocess probe entrypoint")
	}
	target := os.Getenv(probeEnvTarget)
	control := os.Getenv(probeEnvControl) == "1"
	switch role {
	case "landlock-apply":
		profile := PermissionProfile{
			FileSystem: FileSystemPolicy{
				Kind:       FileSystemRestricted,
				ReadRoots:  []string{"/"},
				WriteRoots: []WritableRoot{{Root: os.Getenv(probeEnvAllowed)}},
			},
		}
		applyAndReexec(t, "landlock-probe", func() error {
			return ApplyLandlockFilesystemProfile(profile, os.Getenv(probeEnvAllowed))
		})
	case "landlock-probe":
		if control {
			probeExpectWriteOK(t, target)
		} else {
			probeExpectWriteDenied(t, target)
		}
	case "unixsock-apply":
		applySeccompAndReexec(t, "unixsock-probe", ApplyUnixSocketBlock)
	case "unixsock-probe":
		if control {
			probeExpectUnixSocketOK(t)
		} else {
			probeExpectUnixSocketDenied(t)
		}
	case "isoguard-apply":
		applySeccompAndReexec(t, "isoguard-probe", ApplyLinuxIsolatedNetworkGuard)
	case "isoguard-probe":
		if control {
			probeExpectReadvOK(t)
		} else {
			probeExpectReadvDenied(t)
		}
	default:
		t.Fatalf("unknown probe role %q", role)
	}
}

func applyAndReexec(t *testing.T, probeRole string, apply func() error) {
	t.Helper()
	if err := apply(); err != nil {
		t.Fatalf("apply: %v", err)
	}
	reexecProbe(t, probeRole)
}

func applySeccompAndReexec(t *testing.T, probeRole string, apply func() error) {
	t.Helper()
	if err := apply(); err != nil {
		var errno syscall.Errno
		if errors.As(err, &errno) && (errno == unix.ENOSYS || errno == unix.EOPNOTSUPP || errno == unix.ENOTSUP) {
			fmt.Println("seccomp-unavailable:", err)
			os.Exit(3)
		}
		t.Fatalf("apply: %v", err)
	}
	reexecProbe(t, probeRole)
}

func reexecProbe(t *testing.T, probeRole string) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("executable: %v", err)
	}
	env := os.Environ()
	env = setProbeEnv(env, probeEnvRole, probeRole)
	env = setProbeEnv(env, probeEnvControl, "")
	env = setProbeEnv(env, "GOCOVERDIR", "")
	argv := []string{exe, "-test.run=^TestSandboxPrivilegeProbe$"}
	if cover := os.Getenv(probeEnvCover); cover != "" && testing.CoverMode() != "" {
		env = append(env, "GOCOVERDIR="+cover)
		argv = append(argv, "-test.gocoverdir="+cover)
	}
	if err := syscall.Exec(exe, argv, env); err != nil {
		t.Fatalf("exec: %v", err)
	}
}

func setProbeEnv(env []string, key, value string) []string {
	prefix := key + "="
	out := env[:0:0]
	for _, kv := range env {
		if !strings.HasPrefix(kv, prefix) {
			out = append(out, kv)
		}
	}
	if value != "" {
		out = append(out, prefix+value)
	}
	return out
}

func runProbeChild(t *testing.T, role string, extraEnv []string) (string, error) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("executable: %v", err)
	}
	args := []string{"-test.run=^TestSandboxPrivilegeProbe$"}
	for _, kv := range extraEnv {
		if testing.CoverMode() != "" && strings.HasPrefix(kv, probeEnvCover+"=") {
			args = append(args, "-test.gocoverdir="+strings.TrimPrefix(kv, probeEnvCover+"="))
		}
	}
	cmd := exec.Command(exe, args...)
	cmd.Env = append(os.Environ(), probeEnvRole+"="+role)
	cmd.Env = append(cmd.Env, extraEnv...)
	cmd.Env = setProbeEnv(cmd.Env, "GOCOVERDIR", "")
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func probeExpectWriteDenied(t *testing.T, target string) {
	t.Helper()
	if err := os.WriteFile(target, []byte("probe"), 0o600); err == nil {
		os.Remove(target)
		t.Fatal("write outside write roots succeeded, want permission error")
	} else {
		fmt.Println("write-denied:", err)
	}
}

func probeExpectWriteOK(t *testing.T, target string) {
	t.Helper()
	if err := os.WriteFile(target, []byte("probe"), 0o600); err != nil {
		t.Fatalf("control write failed: %v", err)
	}
	os.Remove(target)
	fmt.Println("control-write-ok")
}

func probeExpectUnixSocketDenied(t *testing.T) {
	t.Helper()
	fd, err := unix.Socket(unix.AF_UNIX, unix.SOCK_STREAM, 0)
	if err == nil {
		unix.Close(fd)
		t.Fatal("AF_UNIX socket succeeded, want EPERM")
	}
	if !errors.Is(err, unix.EPERM) {
		t.Fatalf("AF_UNIX socket err = %v, want EPERM", err)
	}
	fmt.Println("socket-denied:", err)
}

func probeExpectUnixSocketOK(t *testing.T) {
	t.Helper()
	fd, err := unix.Socket(unix.AF_UNIX, unix.SOCK_STREAM, 0)
	if err != nil {
		t.Fatalf("control socket failed: %v", err)
	}
	unix.Close(fd)
	fmt.Println("control-socket-ok")
}

func probeExpectReadvDenied(t *testing.T) {
	t.Helper()
	buf := make([]byte, 8)
	local := []unix.Iovec{{Base: &buf[0], Len: uint64(len(buf))}}
	remote := []unix.RemoteIovec{{Base: uintptr(unsafe.Pointer(&buf[0])), Len: len(buf)}}
	_, err := unix.ProcessVMReadv(os.Getpid(), local, remote, 0)
	if err == nil {
		t.Fatal("process_vm_readv succeeded, want EPERM")
	}
	if !errors.Is(err, unix.EPERM) {
		t.Fatalf("process_vm_readv err = %v, want EPERM", err)
	}
	fmt.Println("readv-denied:", err)
}

func probeExpectReadvOK(t *testing.T) {
	t.Helper()
	buf := make([]byte, 8)
	local := []unix.Iovec{{Base: &buf[0], Len: uint64(len(buf))}}
	remote := []unix.RemoteIovec{{Base: uintptr(unsafe.Pointer(&buf[0])), Len: len(buf)}}
	n, err := unix.ProcessVMReadv(os.Getpid(), local, remote, 0)
	if err != nil {
		t.Fatalf("control readv failed: %v", err)
	}
	if n != len(buf) {
		t.Fatalf("control readv = %d bytes, want %d", n, len(buf))
	}
	fmt.Println("control-readv-ok")
}

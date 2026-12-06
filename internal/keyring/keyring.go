package keyring

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

const commandTimeout = 10 * time.Second

var ErrUnsupported = errors.New("keyring: no OS keyring backend on this platform")

type runner func(ctx context.Context, name string, stdin []byte, args ...string) ([]byte, error)

type Keyring struct {
	run  runner
	goos string
}

func New() *Keyring {
	return &Keyring{run: execRunner, goos: runtime.GOOS}
}

func (k *Keyring) Available() bool {
	switch k.goos {
	case "darwin", "linux":
		return true
	default:
		return false
	}
}

func (k *Keyring) Set(service, account, secret string) error {
	if err := validate(service, account); err != nil {
		return err
	}
	switch k.goos {
	case "darwin":
		for _, s := range []string{service, account, secret} {
			if strings.ContainsAny(s, "\r\n") {
				return wrap("set", errors.New("service, account, and secret must not contain newlines on macOS (security -i is line-based)"))
			}
		}
		line := securityAddLine(service, account, secret)
		if len(line) > securityMaxLine {
			return wrap("set", fmt.Errorf("secret too large for the macOS security tool's %d-byte command line; use the file backend instead", securityMaxLine))
		}
		_, err := k.exec([]byte(line), "security", "-i")
		return wrap("set", err)
	case "linux":
		_, err := k.exec([]byte(secret), "secret-tool", "store", "--label", "qg", "service", service, "account", account)
		return wrap("set", err)
	default:
		return ErrUnsupported
	}
}

func (k *Keyring) Get(service, account string) (string, bool, error) {
	if err := validate(service, account); err != nil {
		return "", false, err
	}
	switch k.goos {
	case "darwin":
		out, err := k.exec(nil, "security", "find-generic-password", "-s", service, "-a", account, "-w")
		if err != nil {
			if isNotFound(err, securityNotFoundExit) {
				return "", false, nil
			}
			return "", false, wrap("get", err)
		}
		return strings.TrimRight(string(out), "\r\n"), true, nil
	case "linux":
		out, err := k.exec(nil, "secret-tool", "lookup", "service", service, "account", account)
		if err != nil {
			if isNotFound(err, secretToolNotFoundExit) {
				return "", false, nil
			}
			return "", false, wrap("get", err)
		}
		value := strings.TrimRight(string(out), "\r\n")
		if value == "" {
			return "", false, nil
		}
		return value, true, nil
	default:
		return "", false, ErrUnsupported
	}
}

func (k *Keyring) Delete(service, account string) (bool, error) {
	if err := validate(service, account); err != nil {
		return false, err
	}
	switch k.goos {
	case "darwin":
		_, err := k.exec(nil, "security", "delete-generic-password", "-s", service, "-a", account)
		if err != nil {
			if isNotFound(err, securityNotFoundExit) {
				return false, nil
			}
			return false, wrap("delete", err)
		}
		return true, nil
	case "linux":
		// `secret-tool clear` always exits 0, so probe existence first.
		_, existed, err := k.Get(service, account)
		if err != nil {
			return false, err
		}
		if _, err := k.exec(nil, "secret-tool", "clear", "service", service, "account", account); err != nil {
			return false, wrap("delete", err)
		}
		return existed, nil
	default:
		return false, ErrUnsupported
	}
}

func (k *Keyring) MaxSecretLen(service, account string) (int, bool) {
	if k.goos != "darwin" {
		return 0, false
	}
	budget := securityMaxLine - len(securityAddLine(service, account, ""))
	if budget < 0 {
		budget = 0
	}
	return budget, true
}

// securityMaxLine is the most `security -i` can read as one command: its line
// buffer is MAX_LINE_LEN (4096) bytes in Apple's SecurityTool, one of which the
// terminating NUL consumes.
const securityMaxLine = 4095

func securityAddLine(service, account, secret string) string {
	return "add-generic-password -U -s " + securityQuote(service) + " -a " + securityQuote(account) + " -w " + securityQuote(secret) + "\n"
}

// securityQuote wraps s for one argument of a `security -i` command line. The
// tool's parser (split_line in Apple's SecurityTool) treats a backslash inside
// double quotes as escaping the next character and the matching quote as the
// argument terminator, so those two characters are all that needs escaping.
func securityQuote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

func (k *Keyring) exec(stdin []byte, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	return k.run(ctx, name, stdin, args...)
}

func execRunner(ctx context.Context, name string, stdin []byte, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	if len(stdin) > 0 {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var out, errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		return out.Bytes(), &runError{err: err, stderr: strings.TrimSpace(errBuf.String())}
	}
	return out.Bytes(), nil
}

type runError struct {
	err    error
	stderr string
}

func (e *runError) Error() string {
	if e.stderr != "" {
		return e.stderr
	}
	return e.err.Error()
}

func (e *runError) Unwrap() error { return e.err }

// Not-found exit codes for the OS tools: macOS `security` exits 44
// (errSecItemNotFound) when no matching item exists; `secret-tool` exits 1 when a
// lookup finds nothing. Any other non-zero exit is a real failure.
const (
	securityNotFoundExit   = 44
	secretToolNotFoundExit = 1
)

func isNotFound(err error, codes ...int) bool {
	var coder interface{ ExitCode() int }
	if !errors.As(err, &coder) {
		return false
	}
	code := coder.ExitCode()
	for _, c := range codes {
		if code == c {
			return true
		}
	}
	return false
}

func wrap(op string, err error) error {
	if err == nil {
		return nil
	}
	var execErr *exec.Error
	if errors.As(err, &execErr) {
		return fmt.Errorf("keyring: %s: %q not found (install the OS keyring tool): %w", op, execErr.Name, err)
	}
	return fmt.Errorf("keyring: %s: %w", op, err)
}

func validate(service, account string) error {
	if strings.TrimSpace(service) == "" {
		return errors.New("keyring: service is required")
	}
	if strings.TrimSpace(account) == "" {
		return errors.New("keyring: account is required")
	}
	return nil
}

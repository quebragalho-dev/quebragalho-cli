//go:build darwin

package tools

import (
	"context"
	"net"
	"os/exec"
	"testing"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/execution"
	"github.com/quebragalho-dev/quebragalho-cli/internal/sandbox"
)

func TestBashNetworkDenialPromptsRetry(t *testing.T) {
	if _, err := exec.LookPath("sandbox-exec"); err != nil {
		t.Skipf("sandbox-exec unavailable: %v", err)
	}
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skipf("python3 unavailable: %v", err)
	}
	backend := sandbox.SelectBackend(sandbox.BackendOptions{})
	if !backend.Available || backend.Name != sandbox.BackendMacOSSeatbelt {
		t.Skipf("host sandbox backend is not seatbelt: %s", backend.Message)
	}
	root := t.TempDir()
	engine := sandbox.NewEngine(sandbox.EngineOptions{
		WorkspaceRoot: root,
		Policy:        sandbox.DefaultPolicy(),
		Backend:       backend,
	})
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	tool := NewScopedBashTool(root, nil).(interface {
		RunWithSandbox(context.Context, map[string]any, *sandbox.Engine) Result
	})
	result := tool.RunWithSandbox(ctx, map[string]any{
		"command": "python3 -c \"import socket; socket.create_connection(('93.184.216.34', 443), timeout=5)\"",
	}, engine)
	if result.Status != StatusError {
		t.Fatalf("denied network must fail, got %s: %s", result.Status, result.Output)
	}
	outcome := result.ExecutionOutcome
	if outcome == nil || outcome.Denial == nil {
		t.Fatalf("denied network must carry a structured denial, got outcome %#v", outcome)
	}
	if outcome.Denial.Capability.Kind != execution.CapabilityExternalNetwork {
		t.Fatalf("denial capability = %q, want external_network", outcome.Denial.Capability.Kind)
	}
}

func TestBashNetworkDenialPromptsRetryOverHostname(t *testing.T) {
	if _, err := exec.LookPath("sandbox-exec"); err != nil {
		t.Skipf("sandbox-exec unavailable: %v", err)
	}
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skipf("python3 unavailable: %v", err)
	}
	if _, err := net.DialTimeout("tcp", "example.com:80", 5*time.Second); err != nil {
		t.Skipf("no external network for the hostname denial path: %v", err)
	}
	backend := sandbox.SelectBackend(sandbox.BackendOptions{})
	if !backend.Available || backend.Name != sandbox.BackendMacOSSeatbelt {
		t.Skipf("host sandbox backend is not seatbelt: %s", backend.Message)
	}
	root := t.TempDir()
	engine := sandbox.NewEngine(sandbox.EngineOptions{
		WorkspaceRoot: root,
		Policy:        sandbox.DefaultPolicy(),
		Backend:       backend,
	})
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	tool := NewScopedBashTool(root, nil).(interface {
		RunWithSandbox(context.Context, map[string]any, *sandbox.Engine) Result
	})
	result := tool.RunWithSandbox(ctx, map[string]any{
		"command": "python3 -c \"import urllib.request; urllib.request.urlopen('http://example.com', timeout=5)\"",
	}, engine)
	if result.Status != StatusError {
		t.Fatalf("denied network must fail, got %s: %s", result.Status, result.Output)
	}
	outcome := result.ExecutionOutcome
	if outcome == nil || outcome.Denial == nil {
		t.Fatalf("denied network must carry a structured denial, got outcome %#v", outcome)
	}
	if outcome.Denial.Capability.Kind != execution.CapabilityExternalNetwork {
		t.Fatalf("denial capability = %q, want external_network", outcome.Denial.Capability.Kind)
	}
}

func TestBashNetworkDenialNodeFetch(t *testing.T) {
	if _, err := exec.LookPath("sandbox-exec"); err != nil {
		t.Skipf("sandbox-exec unavailable: %v", err)
	}
	if _, err := exec.LookPath("node"); err != nil {
		t.Skipf("node unavailable: %v", err)
	}
	if _, err := net.DialTimeout("tcp", "example.com:80", 5*time.Second); err != nil {
		t.Skipf("no external network for the hostname denial path: %v", err)
	}
	backend := sandbox.SelectBackend(sandbox.BackendOptions{})
	if !backend.Available || backend.Name != sandbox.BackendMacOSSeatbelt {
		t.Skipf("host sandbox backend is not seatbelt: %s", backend.Message)
	}
	root := t.TempDir()
	engine := sandbox.NewEngine(sandbox.EngineOptions{
		WorkspaceRoot: root,
		Policy:        sandbox.DefaultPolicy(),
		Backend:       backend,
	})
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	tool := NewScopedBashTool(root, nil).(interface {
		RunWithSandbox(context.Context, map[string]any, *sandbox.Engine) Result
	})
	result := tool.RunWithSandbox(ctx, map[string]any{
		"command": "node -e \"fetch('http://example.com').then(r=>console.log(r.status))\"",
	}, engine)
	if result.Status != StatusError {
		t.Fatalf("denied network must fail, got %s: %s", result.Status, result.Output)
	}
	outcome := result.ExecutionOutcome
	if outcome == nil || outcome.Denial == nil {
		t.Fatalf("denied network must carry a structured denial, got outcome %#v", outcome)
	}
	if outcome.Denial.Capability.Kind != execution.CapabilityExternalNetwork {
		t.Fatalf("denial capability = %q, want external_network", outcome.Denial.Capability.Kind)
	}
}

func TestBashNetworkDenialSystemPython(t *testing.T) {
	if _, err := exec.LookPath("sandbox-exec"); err != nil {
		t.Skipf("sandbox-exec unavailable: %v", err)
	}
	if _, err := exec.LookPath("/usr/bin/python3"); err != nil {
		t.Skipf("/usr/bin/python3 unavailable: %v", err)
	}
	if _, err := net.DialTimeout("tcp", "example.com:80", 5*time.Second); err != nil {
		t.Skipf("no external network for the hostname denial path: %v", err)
	}
	backend := sandbox.SelectBackend(sandbox.BackendOptions{})
	if !backend.Available || backend.Name != sandbox.BackendMacOSSeatbelt {
		t.Skipf("host sandbox backend is not seatbelt: %s", backend.Message)
	}
	root := t.TempDir()
	engine := sandbox.NewEngine(sandbox.EngineOptions{
		WorkspaceRoot: root,
		Policy:        sandbox.DefaultPolicy(),
		Backend:       backend,
	})
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	tool := NewScopedBashTool(root, nil).(interface {
		RunWithSandbox(context.Context, map[string]any, *sandbox.Engine) Result
	})
	result := tool.RunWithSandbox(ctx, map[string]any{
		"command": "/usr/bin/python3 -c \"import urllib.request; urllib.request.urlopen('http://example.com', timeout=5)\"",
	}, engine)
	if result.Status != StatusError {
		t.Fatalf("denied network must fail, got %s: %s", result.Status, result.Output)
	}
	outcome := result.ExecutionOutcome
	if outcome == nil || outcome.Denial == nil {
		t.Fatalf("denied network must carry a structured denial, got outcome %#v", outcome)
	}
	if outcome.Denial.Capability.Kind != execution.CapabilityExternalNetwork {
		t.Fatalf("denial capability = %q, want external_network", outcome.Denial.Capability.Kind)
	}
}

func TestBashNetworkDenialShellNc(t *testing.T) {
	if _, err := exec.LookPath("sandbox-exec"); err != nil {
		t.Skipf("sandbox-exec unavailable: %v", err)
	}
	if _, err := exec.LookPath("/usr/bin/nc"); err != nil {
		t.Skipf("/usr/bin/nc unavailable: %v", err)
	}
	backend := sandbox.SelectBackend(sandbox.BackendOptions{})
	if !backend.Available || backend.Name != sandbox.BackendMacOSSeatbelt {
		t.Skipf("host sandbox backend is not seatbelt: %s", backend.Message)
	}
	root := t.TempDir()
	engine := sandbox.NewEngine(sandbox.EngineOptions{
		WorkspaceRoot: root,
		Policy:        sandbox.DefaultPolicy(),
		Backend:       backend,
	})
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	tool := NewScopedBashTool(root, nil).(interface {
		RunWithSandbox(context.Context, map[string]any, *sandbox.Engine) Result
	})
	result := tool.RunWithSandbox(ctx, map[string]any{
		"command": "sh -c '/usr/bin/nc -z -w2 93.184.215.14 80; echo nc=$?; sleep 1'",
	}, engine)
	outcome := result.ExecutionOutcome
	if outcome == nil || outcome.Denial == nil {
		t.Fatalf("denied network must carry a structured denial, got outcome %#v", outcome)
	}
	if outcome.Denial.Capability.Kind != execution.CapabilityExternalNetwork {
		t.Fatalf("denial capability = %q, want external_network", outcome.Denial.Capability.Kind)
	}
}

func TestBashNetworkDenialFallbackOutputSignature(t *testing.T) {
	if _, err := exec.LookPath("sandbox-exec"); err != nil {
		t.Skipf("sandbox-exec unavailable: %v", err)
	}
	backend := sandbox.SelectBackend(sandbox.BackendOptions{})
	if !backend.Available || backend.Name != sandbox.BackendMacOSSeatbelt {
		t.Skipf("host sandbox backend is not seatbelt: %s", backend.Message)
	}
	root := t.TempDir()
	engine := sandbox.NewEngine(sandbox.EngineOptions{
		WorkspaceRoot: root,
		Policy:        sandbox.DefaultPolicy(),
		Backend:       backend,
	})
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	tool := NewScopedBashTool(root, nil).(interface {
		RunWithSandbox(context.Context, map[string]any, *sandbox.Engine) Result
	})
	result := tool.RunWithSandbox(ctx, map[string]any{
		"command": "sh -c 'echo Could not resolve host: example.com >&2; exit 1'",
	}, engine)
	if result.Status != StatusError {
		t.Fatalf("failed command must fail, got %s: %s", result.Status, result.Output)
	}
	outcome := result.ExecutionOutcome
	if outcome == nil || outcome.Denial == nil {
		t.Fatalf("output fallback must carry a structured denial, got outcome %#v", outcome)
	}
	if outcome.Denial.Capability.Kind != execution.CapabilityExternalNetwork {
		t.Fatalf("denial capability = %q, want external_network", outcome.Denial.Capability.Kind)
	}
}

func TestBashNetworkDenialFallbackTagSeen(t *testing.T) {
	if _, err := exec.LookPath("sandbox-exec"); err != nil {
		t.Skipf("sandbox-exec unavailable: %v", err)
	}
	backend := sandbox.SelectBackend(sandbox.BackendOptions{})
	if !backend.Available || backend.Name != sandbox.BackendMacOSSeatbelt {
		t.Skipf("host sandbox backend is not seatbelt: %s", backend.Message)
	}
	policy := sandbox.DefaultPolicy()
	policy.MonitorDenials = true
	root := t.TempDir()
	engine := sandbox.NewEngine(sandbox.EngineOptions{
		WorkspaceRoot: root,
		Policy:        policy,
		Backend:       backend,
	})
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	tool := NewScopedBashTool(root, nil).(interface {
		RunWithSandbox(context.Context, map[string]any, *sandbox.Engine) Result
	})
	result := tool.RunWithSandbox(ctx, map[string]any{
		"command": "sh -c 'echo Could not resolve host: example.com >&2; touch /etc/crivo-fallback-tagseen; exit 1'",
	}, engine)
	if result.Status != StatusError {
		t.Fatalf("failed command must fail, got %s: %s", result.Status, result.Output)
	}
	outcome := result.ExecutionOutcome
	if outcome != nil && outcome.Denial != nil &&
		outcome.Denial.Capability.Kind == execution.CapabilityExternalNetwork {
		t.Fatalf("observed tag outcome must never fall back to a network denial, got %#v", outcome.Denial)
	}
}

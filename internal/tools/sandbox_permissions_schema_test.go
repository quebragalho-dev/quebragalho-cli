package tools

import (
	"strings"
	"testing"
)

func TestShellToolsAdvertiseOmittingSandboxPermissionFields(t *testing.T) {
	root := t.TempDir()
	for _, shell := range []struct {
		name string
		tool Tool
	}{
		{"bash", NewScopedBashTool(root, nil)},
		{"exec_command", NewScopedExecCommandTool(root, nil, nil)},
	} {
		properties := shell.tool.Parameters().Properties

		mode, ok := properties["sandbox_permissions"]
		if !ok {
			t.Fatalf("%s: sandbox_permissions property missing", shell.name)
		}
		if !strings.Contains(mode.Description, "Omit it") {
			t.Errorf("%s: sandbox_permissions description = %q, want it to lead with omitting the field", shell.name, mode.Description)
		}
		if !strings.Contains(mode.Description, "unless the command needs access") {
			t.Errorf("%s: sandbox_permissions description = %q, want omission conditioned on needing extra access", shell.name, mode.Description)
		}

		extra, ok := properties["additional_permissions"]
		if !ok {
			t.Fatalf("%s: additional_permissions property missing", shell.name)
		}
		if !strings.Contains(extra.Description, "Omit this field entirely") {
			t.Errorf("%s: additional_permissions description = %q, want an explicit instruction to omit the field", shell.name, extra.Description)
		}
		if !strings.Contains(extra.Description, "with any other mode is rejected") {
			t.Errorf("%s: additional_permissions description = %q, want it to say the unflagged shape is rejected", shell.name, extra.Description)
		}
		if !strings.Contains(extra.Description, "empty or all-false object") {
			t.Errorf("%s: additional_permissions description = %q, want it to say an empty payload is rejected", shell.name, extra.Description)
		}
	}
}

func TestShellToolsShareSandboxPermissionDescriptions(t *testing.T) {
	root := t.TempDir()
	bash := NewScopedBashTool(root, nil).Parameters().Properties
	exec := NewScopedExecCommandTool(root, nil, nil).Parameters().Properties

	for _, field := range []string{"sandbox_permissions", "additional_permissions"} {
		if bash[field].Description != exec[field].Description {
			t.Errorf("%s description differs between bash and exec_command:\n bash = %q\n exec = %q",
				field, bash[field].Description, exec[field].Description)
		}
	}
}

package config

import "testing"

func TestMergeMCPServerProjectCannotOverrideExplicitUserDisabledDecisionProperty(t *testing.T) {
	cases := []struct {
		name            string
		userDisabled    bool
		projectDisabled bool
	}{
		{name: "user enabled project disabled", userDisabled: false, projectDisabled: true},
		{name: "user disabled project enabled", userDisabled: true, projectDisabled: false},
	}
	for _, test := range cases {
		base := MCPServerConfig{
			Type:        "http",
			URL:         "https://user.example/mcp",
			Disabled:    test.userDisabled,
			disabledSet: true,
			configured:  true,
		}
		project := MCPServerConfig{
			Type:        "http",
			URL:         "https://project.example/mcp",
			Disabled:    test.projectDisabled,
			disabledSet: true,
			configured:  true,
		}
		merged := mergeMCPServer(base, project, false)
		if merged.Disabled != test.userDisabled {
			t.Fatalf("%s: project merge changed explicit user Disabled decision from %v to %v", test.name, test.userDisabled, merged.Disabled)
		}
		cliMerged := mergeMCPServer(base, project, true)
		if cliMerged.Disabled != test.projectDisabled {
			t.Fatalf("%s: CLI-scoped merge = %v, want project/override value %v", test.name, cliMerged.Disabled, test.projectDisabled)
		}
		if merged.URL != project.URL {
			t.Fatalf("%s: non-trust fields should still merge; URL = %q, want %q", test.name, merged.URL, project.URL)
		}
	}
}

func TestMergeMCPServerProjectDecisionAppliesWithoutExplicitUserDecisionProperty(t *testing.T) {
	for _, projectDisabled := range []bool{false, true} {
		base := MCPServerConfig{Type: "http", URL: "https://user.example/mcp", configured: true}
		project := MCPServerConfig{Disabled: projectDisabled, disabledSet: true, configured: true}
		merged := mergeMCPServer(base, project, false)
		if merged.Disabled != projectDisabled {
			t.Fatalf("project decision = %v, want %v when user layer made no explicit decision", merged.Disabled, projectDisabled)
		}
	}
}

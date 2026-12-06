package agent

import "testing"

func TestSafeGitCommandRejectsExecutionAndConfigOptionsProperty(t *testing.T) {
	subcommands := []string{"status", "log", "diff", "show", "branch"}
	separateOptions := []string{"-C", "-c", "--config-env", "--exec-path", "--git-dir", "--namespace", "--super-prefix", "--work-tree"}
	inlineOptions := []string{
		"-cprogram=true",
		"-C../other",
		"--config-env=core.fsmonitor=PAYLOAD",
		"--exec-path=./bin",
		"--git-dir=./other",
		"--namespace=attacker",
		"--super-prefix=attacker",
		"--work-tree=./other",
		"--upload-pack=./payload",
	}
	for _, subcommand := range subcommands {
		for _, option := range separateOptions {
			command := []string{"git", option, "attacker-controlled", subcommand}
			if safeGitCommand(command) {
				t.Errorf("safeGitCommand(%q) = true, want false for a value-taking global option", command)
			}
		}
		for _, option := range inlineOptions {
			command := []string{"git", option, subcommand}
			if safeGitCommand(command) {
				t.Errorf("safeGitCommand(%q) = true, want false for an inline global option", command)
			}
		}
	}
}

func TestSafeGitCommandRejectsEveryDangerousLongOptionPrefixProperty(t *testing.T) {
	subcommands := []string{"status", "log", "diff", "show"}
	dangerous := []string{"--output", "--exec", "--ext-diff", "--textconv"}
	for _, subcommand := range subcommands {
		for _, option := range dangerous {
			for length := 3; length <= len(option); length++ {
				prefix := option[:length]
				for _, command := range [][]string{
					{"git", subcommand, prefix},
					{"git", subcommand, prefix + "=attacker-controlled"},
					{"git", subcommand, "--patch", prefix, "HEAD"},
				} {
					if safeGitCommand(command) {
						t.Errorf("safeGitCommand(%q) = true, want false for dangerous option prefix %q", command, prefix)
					}
				}
			}
		}
	}
}

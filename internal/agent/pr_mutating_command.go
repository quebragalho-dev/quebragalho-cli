package agent

import (
	"regexp"
)

const PrIdentityStaleMeta = "qg.pr_identity_stale"

var prMutatingCommandPattern = regexp.MustCompile(`(?i)\b(gh\s+pr\s+(create|close|merge|reopen|ready|edit)|glab\s+mr\s+(create|close|merge|reopen)|git\s+push)\b`)

func prMutatingShellCommand(toolName string, args map[string]any) bool {
	if !isShellCommandTool(toolName) {
		return false
	}
	command, ok := firstStringArg(args, "command", "cmd", "script", "shell")
	if !ok {
		return false
	}
	return prMutatingCommandPattern.MatchString(command)
}

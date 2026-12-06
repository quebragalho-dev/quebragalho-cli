package sandbox

import (
	"fmt"
	"io"
)

func RunWindowsSandboxCommandRunner(args []string, stderr io.Writer) int {
	config, err := ParseWindowsSandboxCommandArgs(args)
	if err != nil {
		fmt.Fprintln(stderr, WindowsSandboxCommandRunnerName+": "+err.Error())
		return 2
	}
	if err := windowsDenyReadRestrictedTokenUnsupported(config); err != nil {
		fmt.Fprintln(stderr, WindowsSandboxCommandRunnerName+": "+err.Error())
		return 1
	}
	if _, err := LoadOrCreateWindowsCapabilitySIDs(config.SandboxHome); err != nil {
		fmt.Fprintln(stderr, WindowsSandboxCommandRunnerName+": "+err.Error())
		return 1
	}
	return runWindowsSandboxCommand(config, stderr)
}

func windowsDenyReadRestrictedTokenUnsupported(config WindowsSandboxCommandConfig) error {
	switch config.SandboxLevel {
	case WindowsSandboxLevelRestrictedToken, WindowsSandboxLevelUnelevated:
	default:
		return nil
	}
	return windowsDenyReadRestrictedTokenUnsupportedProfile(config.PermissionProfile)
}

func windowsDenyReadRestrictedTokenUnsupportedProfile(profile PermissionProfile) error {
	if len(profile.FileSystem.DenyRead) == 0 {
		return nil
	}
	return fmt.Errorf(
		"DenyRead is not supported with the Windows restricted-token sandbox "+
			"(elevated or unelevated): without Users/Authenticated Users in the "+
			"restricting SID set, ordinary system binaries under Program Files and "+
			"Windows cannot load, and adding those groups would admit their existing "+
			"write grants outside WriteRoots. "+
			"Remove DenyRead from this configuration to use the sandbox on Windows. "+
			"Configured DenyRead path count: %d",
		len(profile.FileSystem.DenyRead),
	)
}

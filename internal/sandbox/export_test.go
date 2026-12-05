package sandbox

import (
	"os"
	"path/filepath"
	"strings"
)

func FormatGrantList(grants []Grant) string {
	return FormatGrantListWithCommandPrefixes(grants, nil)
}

func PinProcessCredentialBaseDir(t interface{ Cleanup(func()) }, dir string) {
	previous := processCredentialBaseDir
	processCredentialBaseDir = filepath.Clean(dir)
	t.Cleanup(func() { processCredentialBaseDir = previous })
}

func DefaultPermissionProfile(workspaceRoot string) PermissionProfile {
	return PermissionProfileFromPolicyForGOOS(workspaceRoot, DefaultPolicy(), nil, "linux")
}

func (engine *Engine) writeRoots(workspaceRoot string) []string {
	var roots []string
	if engine.scope != nil {
		roots = engine.scope.Roots()
	} else {
		roots = []string{workspaceRoot}
	}
	policy := engine.effectivePolicy(engine.policy)
	if extra := resolveWriteRootPaths(policy.AllowWrite); len(extra) > 0 {
		roots = dedupeStrings(append(roots, extra...))
	}
	return roots
}

func sandboxEnvironment(policy Policy, backend BackendName, workspaceRoot string) []string {
	return sandboxEnvironmentForCommandWithScrubMode(nil, policy, backend, workspaceRoot, true, nil)
}

func sandboxExecProfile(writeRoots []string, policy Policy, denialTag string) string {
	return seatbeltProfileFromPermissionProfile(seatbeltCompatibilityPermissionProfile(writeRoots, policy), policy, denialTag)
}

func seatbeltCompatibilityPermissionProfile(writeRoots []string, policy Policy) PermissionProfile {
	fs := FileSystemPolicy{
		Kind:                 FileSystemUnrestricted,
		ReadRoots:            []string{string(filepath.Separator)},
		IncludePlatformRoots: true,
		AllowTemp:            true,
	}
	if policy.EnforceWorkspace {
		fs.Kind = FileSystemRestricted
		fs.WriteRoots = make([]WritableRoot, 0, len(writeRoots))
		for _, root := range writeRoots {
			fs.WriteRoots = append(fs.WriteRoots, WritableRoot{Root: root})
		}
	}
	fs.DenyRead = normalizeProfilePaths(policy.DenyRead)
	credentials := finalizeCredentialDenyPaths(credentialDenyReadPaths(policy, "", os.Environ(), nil), fs.DenyRead)
	fs.DenyReadIfExists = credentials.Paths
	fs.DenyReadCarveouts = credentials.Carveouts
	fs.EnsureDenyReadDirs = credentials.EnsureDirs
	fs.ProcessTrustedDenyReadFiles = credentials.ProcessTrustedFinalFiles
	fs.DenyWrite = normalizeProfilePaths(policy.DenyWrite)
	return PermissionProfile{
		FileSystem: fs,
		Network:    NetworkPolicy{Mode: policy.Network},
	}
}

func WindowsSandboxSetupPathForRunner(runnerPath string) string {
	if strings.TrimSpace(runnerPath) == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(runnerPath), WindowsSandboxSetupName)
}

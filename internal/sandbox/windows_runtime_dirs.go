package sandbox

type windowsRuntimeDirGrant struct {
	Path       string
	Capability string
}

func windowsSandboxRuntimeDirGrants(config WindowsSandboxCommandConfig) ([]windowsRuntimeDirGrant, error) {
	runtimeState := config.PermissionProfile.Runtime
	if runtimeState == nil || len(trimNonEmptyStrings([]string{runtimeState.Root})) == 0 {
		return nil, nil
	}
	sid, err := windowsCapabilitySIDForWriteRoot(config, runtimeState.Root)
	if err != nil {
		return nil, err
	}
	dirs := []string{runtimeState.Root, runtimeState.Cache, runtimeState.Data, runtimeState.Temp}
	out := make([]windowsRuntimeDirGrant, 0, len(dirs))
	seen := map[string]struct{}{}
	for _, dir := range dirs {
		if trimmed := trimNonEmptyStrings([]string{dir}); len(trimmed) == 0 {
			continue
		}
		key := windowsCapabilityPathKey(dir)
		if key == "" {
			continue
		}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, windowsRuntimeDirGrant{Path: dir, Capability: sid})
	}
	return out, nil
}

package sandbox

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type WindowsACLAction string

const (
	WindowsACLAllowWrite       WindowsACLAction = "allow-write"
	WindowsACLAllowRead        WindowsACLAction = "allow-read"
	WindowsACLDenyRead         WindowsACLAction = "deny-read"
	WindowsACLDenyWrite        WindowsACLAction = "deny-write"
	WindowsACLRevokeCapability WindowsACLAction = "revoke-capability"
)

type WindowsACLEntry struct {
	Action              WindowsACLAction `json:"action"`
	Path                string           `json:"path"`
	Capability          string           `json:"capability"`
	NoInherit           bool             `json:"noInherit,omitempty"`
	NoPropagateExisting bool             `json:"noPropagateExisting,omitempty"`
	Anchor              string           `json:"anchor,omitempty"`
	Materialize         bool             `json:"materialize,omitempty"`
}

type WindowsACLPlan struct {
	Entries []WindowsACLEntry `json:"entries"`
}

func BuildWindowsACLPlan(config WindowsSandboxCommandConfig) (WindowsACLPlan, error) {
	if config.PermissionProfile.FileSystem.Kind != FileSystemRestricted {
		return WindowsACLPlan{}, errors.New("windows ACL setup requires a restricted filesystem permission profile")
	}
	writeCapabilities, err := windowsWriteRootCapabilities(config)
	if err != nil {
		return WindowsACLPlan{}, err
	}
	var entries []WindowsACLEntry
	for _, capability := range writeCapabilities {
		entries = append(entries, []WindowsACLEntry{
			{
				Action:              WindowsACLAllowWrite,
				Path:                capability.Root,
				Capability:          capability.SID,
				NoPropagateExisting: capability.NoPropagateExisting,
			},
			{
				Action:              WindowsACLAllowRead,
				Path:                capability.Root,
				Capability:          capability.SID,
				NoPropagateExisting: capability.NoPropagateExisting,
			},
		}...)
		for _, path := range capability.MaterializedWriteDenyPaths {
			entries = append(entries, WindowsACLEntry{
				Action:      WindowsACLDenyWrite,
				Path:        path,
				Capability:  capability.SID,
				Anchor:      capability.Root,
				Materialize: true,
			})
		}
		for _, path := range capability.ProtectedWriteDenyPaths {
			anchor := ""
			if pathWithinRoot(capability.Root, path) {
				anchor = capability.Root
			}
			entries = append(entries, WindowsACLEntry{
				Action:     WindowsACLDenyWrite,
				Path:       path,
				Capability: capability.SID,
				Anchor:     anchor,
			})
		}
	}
	writeSIDs := windowsWriteCapabilitySIDs(writeCapabilities)
	for _, path := range config.PermissionProfile.FileSystem.DenyWrite {
		path = strings.TrimSpace(path)
		if path == "" {
			continue
		}
		for _, sid := range writeSIDs {
			entries = append(entries, WindowsACLEntry{
				Action:     WindowsACLDenyWrite,
				Path:       path,
				Capability: sid,
			})
		}
	}
	readDenySIDs, err := windowsReadDenyCapabilitySIDs(config, writeSIDs)
	if err != nil {
		return WindowsACLPlan{}, err
	}
	for _, path := range planWindowsDenyReadPaths(config.PermissionProfile.FileSystem.DenyRead) {
		for _, sid := range readDenySIDs {
			entries = append(entries, WindowsACLEntry{
				Action:      WindowsACLDenyRead,
				Path:        path,
				Capability:  sid,
				Materialize: true,
			})
		}
	}
	// See #612.
	for _, path := range planWindowsCredentialDenyPaths(config.PermissionProfile.FileSystem.DenyReadIfExists) {
		for _, sid := range readDenySIDs {
			entries = append(entries,
				WindowsACLEntry{Action: WindowsACLDenyWrite, Path: path, Capability: sid},
				WindowsACLEntry{Action: WindowsACLDenyRead, Path: path, Capability: sid},
			)
		}
	}
	for _, path := range planWindowsCredentialDenyPaths(config.PermissionProfile.FileSystem.DenyReadCarveouts) {
		for _, sid := range readDenySIDs {
			entries = append(entries, WindowsACLEntry{
				Action:     WindowsACLAllowRead,
				Path:       path,
				Capability: sid,
			})
		}
	}

	return WindowsACLPlan{Entries: dedupeWindowsACLEntries(entries)}, nil
}

func windowsSandboxOwnedMetadataName(name string) bool {
	for _, owned := range sandboxFullyProtectedMetadataNames {
		if strings.EqualFold(strings.TrimSpace(name), owned) {
			return true
		}
	}
	return false
}

type windowsWriteRootCapability struct {
	Root                       string
	SID                        string
	NoPropagateExisting        bool
	ProtectedWriteDenyPaths    []string
	MaterializedWriteDenyPaths []string
}

func windowsWriteRootCapabilities(config WindowsSandboxCommandConfig) ([]windowsWriteRootCapability, error) {
	tempKeys := windowsDefaultTempRootKeys()
	out := make([]windowsWriteRootCapability, 0, len(config.PermissionProfile.FileSystem.WriteRoots))
	for _, root := range config.PermissionProfile.FileSystem.WriteRoots {
		rootPath := strings.TrimSpace(root.Root)
		if rootPath == "" {
			continue
		}
		sid, err := windowsCapabilitySIDForWriteRoot(config, rootPath)
		if err != nil {
			return nil, err
		}
		protected := make([]string, 0, len(root.ReadOnlySubpaths))
		for _, subpath := range root.ReadOnlySubpaths {
			if trimmed := strings.TrimSpace(subpath); trimmed != "" {
				protected = append(protected, trimmed)
			}
		}
		materialized := make([]string, 0, len(root.ProtectedMetadataNames))
		for _, name := range root.ProtectedMetadataNames {
			if trimmed := strings.TrimSpace(name); trimmed != "" {
				if windowsSandboxOwnedMetadataName(trimmed) {
					materialized = append(materialized, filepath.Join(rootPath, trimmed))
				} else {
					protected = append(protected, filepath.Join(rootPath, trimmed))
				}
			}
		}
		noPropagate := root.NoPropagateExisting ||
			(!windowsRootMatchesWorkspace(rootPath, config.WorkspaceRoots) && isWindowsDefaultTempRoot(rootPath, tempKeys))
		out = append(out, windowsWriteRootCapability{
			Root:                       rootPath,
			SID:                        sid,
			NoPropagateExisting:        noPropagate,
			ProtectedWriteDenyPaths:    protected,
			MaterializedWriteDenyPaths: materialized,
		})
	}
	return out, nil
}

func windowsDefaultTempRootKeys() map[string]struct{} {
	candidates := defaultTempWriteRootCandidatesForGOOS("windows", os.Getenv)
	if len(candidates) == 0 {
		return nil
	}
	keys := make(map[string]struct{}, len(candidates)*2)
	for _, candidate := range candidates {
		if key := windowsCapabilityPathKey(candidate); key != "" {
			keys[key] = struct{}{}
		}
		if resolved := normalizeProfilePath(candidate); resolved != "" {
			if key := windowsCapabilityPathKey(resolved); key != "" {
				keys[key] = struct{}{}
			}
		}
	}
	return keys
}

func isWindowsDefaultTempRoot(path string, tempKeys map[string]struct{}) bool {
	if len(tempKeys) == 0 || strings.TrimSpace(path) == "" {
		return false
	}
	if _, ok := tempKeys[windowsCapabilityPathKey(path)]; ok {
		return true
	}
	if resolved := normalizeProfilePath(path); resolved != "" {
		if _, ok := tempKeys[windowsCapabilityPathKey(resolved)]; ok {
			return true
		}
	}
	return false
}

func windowsCapabilitySIDForWriteRoot(config WindowsSandboxCommandConfig, root string) (string, error) {
	if windowsRootMatchesWorkspace(root, config.WorkspaceRoots) {
		return WindowsWorkspaceCapabilitySID(config.SandboxHome, root)
	}
	return WindowsWritableRootCapabilitySID(config.SandboxHome, root)
}

func windowsWriteCapabilitySIDs(capabilities []windowsWriteRootCapability) []string {
	out := make([]string, 0, len(capabilities))
	seen := map[string]struct{}{}
	for _, capability := range capabilities {
		if capability.SID == "" {
			continue
		}
		if _, ok := seen[capability.SID]; ok {
			continue
		}
		seen[capability.SID] = struct{}{}
		out = append(out, capability.SID)
	}
	return out
}

func windowsReadDenyCapabilitySIDs(config WindowsSandboxCommandConfig, writeSIDs []string) ([]string, error) {
	if len(writeSIDs) > 0 {
		return writeSIDs, nil
	}
	if len(config.PermissionProfile.FileSystem.DenyRead) == 0 {
		return nil, nil
	}
	caps, err := LoadOrCreateWindowsCapabilitySIDs(config.SandboxHome)
	if err != nil {
		return nil, err
	}
	return []string{caps.ReadOnly}, nil
}

func planWindowsCredentialDenyPaths(paths []string) []string {
	out := make([]string, 0, len(paths))
	seen := map[string]struct{}{}
	for _, path := range paths {
		path = strings.TrimSpace(path)
		if path == "" {
			continue
		}
		resolved, err := filepath.EvalSymlinks(path)
		if err != nil {
			continue
		}
		resolved = filepath.Clean(resolved)
		key := windowsCapabilityPathKey(resolved)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, resolved)
	}
	return out
}

func planWindowsDenyReadPaths(paths []string) []string {
	out := make([]string, 0, len(paths)*2)
	seen := map[string]struct{}{}
	push := func(path string) {
		path = strings.TrimSpace(path)
		if path == "" {
			return
		}
		key := windowsCapabilityPathKey(path)
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		out = append(out, path)
	}
	for _, path := range paths {
		push(path)
		if resolved, err := filepath.EvalSymlinks(path); err == nil {
			push(resolved)
		}
	}
	return out
}

func dedupeWindowsACLEntries(entries []WindowsACLEntry) []WindowsACLEntry {
	out := make([]WindowsACLEntry, 0, len(entries))
	seen := map[string]int{}
	for _, entry := range entries {
		if entry.Action == "" || strings.TrimSpace(entry.Path) == "" || strings.TrimSpace(entry.Capability) == "" {
			continue
		}
		key := string(entry.Action) + "\x00" + windowsCapabilityPathKey(entry.Path) + "\x00" + strings.ToLower(entry.Capability) + "\x00" + fmt.Sprintf("%t", entry.NoInherit)
		if index, ok := seen[key]; ok {
			out[index].Materialize = out[index].Materialize || entry.Materialize
			out[index].NoPropagateExisting = out[index].NoPropagateExisting && entry.NoPropagateExisting
			continue
		}
		seen[key] = len(out)
		out = append(out, entry)
	}
	return out
}

package tools

import "path/filepath"

func MutationTargets(workspaceRoot string, name string, args map[string]any) []string {
	switch name {
	case "write_file", "edit_file":
		path, err := aliasedStringArg(args, []string{"path", "file", "file_path", "filename"}, "", true, false)
		if err != nil {
			return nil
		}
		_, relative, err := resolveWorkspaceTargetPath(workspaceRoot, path, false)
		if err != nil {
			return nil
		}
		return []string{relative}
	case "apply_patch":
		patch, err := aliasedStringArg(args, []string{"patch", "diff"}, "", true, false)
		if err != nil {
			return nil
		}
		cwd, err := stringArg(args, "cwd", ".", false)
		if err != nil {
			return nil
		}
		applyRoot, relativeRoot, err := resolveWorkspacePath(workspaceRoot, cwd, false)
		if err != nil {
			return nil
		}
		if isStructuredPatch(patch) {
			operations, err := parseStructuredPatch(patch)
			if err != nil {
				return nil
			}
			paths := structuredPatchOperationPaths(operations)
			for _, path := range paths {
				if _, _, err := resolveWorkspaceTargetPath(applyRoot, path, false); err != nil {
					return nil
				}
			}
			return prefixPatchPaths(relativeRoot, paths)
		}
		if err := validatePatchPaths(applyRoot, patch); err != nil {
			return nil
		}
		paths := changedFilesFromPatch(relativeRoot, patch)
		if len(paths) == 0 {
			return nil
		}
		return paths
	default:
		return nil
	}
}

func prefixPatchPaths(relativeRoot string, paths []string) []string {
	if len(paths) == 0 {
		return nil
	}
	seen := make(map[string]bool)
	var out []string
	for _, path := range paths {
		workspacePath := path
		if relativeRoot != "" && relativeRoot != "." {
			workspacePath = filepath.ToSlash(filepath.Join(relativeRoot, path))
		}
		if !seen[workspacePath] {
			seen[workspacePath] = true
			out = append(out, workspacePath)
		}
	}
	return out
}

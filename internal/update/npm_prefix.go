package update

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func npmInstallPrefix(executablePath string) (string, bool) {
	root, ok := findNpmPackageRoot(executablePath)
	if !ok {
		return "", false
	}
	return npmPrefixFromPackageRoot(root)
}

func findNpmPackageRoot(executablePath string) (string, bool) {
	dir := filepath.Dir(executablePath)
	for i := 0; i < 12; i++ {
		if isNpmWrapperRoot(dir) {
			return dir, true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", false
		}
		dir = parent
	}
	return "", false
}

func isNpmPackageDir(dir string) bool {
	if _, err := os.Stat(filepath.Join(dir, ".qg-binary-version")); err == nil {
		return true
	}
	data, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil {
		return false
	}
	var pkg struct {
		Name string          `json:"name"`
		OS   []string        `json:"os"`
		CPU  []string        `json:"cpu"`
		Bin  json.RawMessage `json:"bin"`
	}
	if err := json.Unmarshal(data, &pkg); err != nil {
		return false
	}
	return isNpmPackageName(pkg.Name) && len(pkg.OS) == 1 && len(pkg.CPU) == 1 && len(pkg.Bin) == 0
}

func npmPrefixFromPackageRoot(packageRoot string) (string, bool) {
	trimmed := strings.TrimRight(packageRoot, `/\`)
	if trimmed == "" {
		return "", false
	}
	normalized := strings.ReplaceAll(trimmed, `\`, `/`)
	for _, name := range npmPackageNames {
		scopeSuffix := "/node_modules/" + name
		libSuffix := "/lib" + scopeSuffix
		var prefixEnd int
		switch {
		case strings.HasSuffix(normalized, libSuffix):
			prefixEnd = len(normalized) - len(libSuffix)
		case strings.HasSuffix(normalized, scopeSuffix) && looksWindowsPath(trimmed):
			prefixEnd = len(normalized) - len(scopeSuffix)
		default:
			continue
		}
		if prefixEnd <= 0 {
			return "", false
		}
		return trimmed[:prefixEnd], true
	}
	return "", false
}

func looksWindowsPath(path string) bool {
	if strings.Contains(path, `\`) {
		return true
	}
	return len(path) >= 2 && path[1] == ':' && (path[0] >= 'A' && path[0] <= 'Z' || path[0] >= 'a' && path[0] <= 'z')
}

func isNpmWrapperRoot(dir string) bool {
	_, ok := npmWrapperRootName(dir)
	return ok
}

func npmWrapperRootName(dir string) (string, bool) {
	if filepath.Base(filepath.Dir(filepath.Dir(dir))) != "node_modules" {
		return "", false
	}
	location := filepath.Base(filepath.Dir(dir)) + "/" + filepath.Base(dir)
	if !isNpmPackageName(location) {
		return "", false
	}
	data, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil {
		return "", false
	}
	var pkg struct {
		Name string `json:"name"`
	}
	if json.Unmarshal(data, &pkg) != nil || pkg.Name != location {
		return "", false
	}
	return pkg.Name, true
}

func isLegacyNpmInstall(executablePath string) bool {
	root, ok := findNpmPackageRoot(executablePath)
	if !ok {
		return false
	}
	name, _ := npmWrapperRootName(root)
	return name == npmLegacyPackageName
}

func readNpmPackageVersion(packageRoot string) (string, error) {
	data, err := os.ReadFile(filepath.Join(packageRoot, "package.json"))
	if err != nil {
		return "", err
	}
	var pkg struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(data, &pkg); err != nil {
		return "", err
	}
	version := strings.TrimSpace(pkg.Version)
	if version == "" {
		return "", fmt.Errorf("package.json em %s não tem versão", packageRoot)
	}
	return version, nil
}

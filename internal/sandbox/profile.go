package sandbox

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/quebragalho-dev/quebragalho-cli/internal/envstr"
)

type FileSystemPolicyKind string

const (
	FileSystemRestricted   FileSystemPolicyKind = "restricted"
	FileSystemUnrestricted FileSystemPolicyKind = "unrestricted"
	FileSystemExternal     FileSystemPolicyKind = "external"
)

type PermissionProfile struct {
	FileSystem FileSystemPolicy `json:"fileSystem"`
	Network    NetworkPolicy    `json:"network"`
	Runtime    *SandboxRuntime  `json:"runtime,omitempty"`
}

type FileSystemPolicy struct {
	Kind                        FileSystemPolicyKind `json:"kind"`
	ReadRoots                   []string             `json:"readRoots,omitempty"`
	WriteRoots                  []WritableRoot       `json:"writeRoots,omitempty"`
	DenyRead                    []string             `json:"denyRead,omitempty"`
	DenyReadIfExists            []string             `json:"denyReadIfExists,omitempty"`
	DenyReadCarveouts           []string             `json:"denyReadCarveouts,omitempty"`
	EnsureDenyReadDirs          []string             `json:"ensureDenyReadDirs,omitempty"`
	ProcessTrustedDenyReadFiles []string             `json:"processTrustedDenyReadFiles,omitempty"`
	CommandDenyReadFinalFiles   []string             `json:"commandDenyReadFinalFiles,omitempty"`
	CommandDenyReadDirs         []string             `json:"commandDenyReadDirs,omitempty"`
	DenyWrite                   []string             `json:"denyWrite,omitempty"`
	IncludePlatformRoots        bool                 `json:"includePlatformRoots,omitempty"`
	AllowTemp                   bool                 `json:"allowTemp,omitempty"`
}

type WritableRoot struct {
	Root                   string   `json:"root"`
	ReadOnlySubpaths       []string `json:"readOnlySubpaths,omitempty"`
	ProtectedMetadataNames []string `json:"protectedMetadataNames,omitempty"`
	NoPropagateExisting    bool     `json:"noPropagateExisting,omitempty"`
}

type NetworkPolicy struct {
	Mode NetworkMode `json:"mode"`
}

var protectedMetadataNames = []string{".git", ".qg", ".agents"}

var sandboxFullyProtectedMetadataNames = []string{".qg", ".agents"}

func gitMetadataWriteCarveouts(root string) []string {
	return gitMetadataWriteCarveoutsWithLstat(root, os.Lstat)
}

func gitMetadataWriteCarveoutsWithLstat(root string, lstat func(string) (os.FileInfo, error)) []string {
	gitPath := filepath.Join(root, ".git")
	children := []string{
		filepath.Join(gitPath, "hooks"),
		filepath.Join(gitPath, "config"),
	}
	info, err := lstat(gitPath)
	if err != nil || !info.Mode().IsRegular() {
		return children
	}
	return []string{gitPath}
}

func PermissionProfileFromPolicy(workspaceRoot string, policy Policy, scope *Scope) PermissionProfile {
	return permissionProfileFromPolicy(workspaceRoot, policy, scope, "", nil, runtime.GOOS)
}

func PermissionProfileFromPolicyForGOOS(workspaceRoot string, policy Policy, scope *Scope, targetGOOS string) PermissionProfile {
	return permissionProfileFromPolicy(workspaceRoot, policy, scope, "", nil, targetGOOS)
}

func permissionProfileFromPolicy(workspaceRoot string, policy Policy, scope *Scope, credentialCommandDir string, credentialEnv []string, targetGOOS string) PermissionProfile {
	if policy.Mode == "" {
		policy = DefaultPolicy()
	}
	if policy.Mode == ModeDisabled {
		return PermissionProfile{
			FileSystem: FileSystemPolicy{Kind: FileSystemUnrestricted, IncludePlatformRoots: true, AllowTemp: true},
			Network:    NetworkPolicy{Mode: NetworkAllow},
		}
	}

	roots := permissionProfileRoots(workspaceRoot, scope)
	if extra := normalizeProfileDirs(policy.AllowWrite); len(extra) > 0 {
		roots = dedupeStrings(append(roots, extra...))
	}
	if targetGOOS == "" {
		targetGOOS = runtime.GOOS
	}
	readRoots := permissionProfileReadRoots(workspaceRoot, policy, scope, roots, targetGOOS)
	var windowsTempKeys map[string]struct{}
	var windowsWorkspaceKey string
	if targetGOOS == "windows" {
		windowsTempKeys = windowsDefaultTempRootKeys()
		wsRoot := workspaceRoot
		if scope != nil && scope.WorkspaceRoot() != "" {
			wsRoot = scope.WorkspaceRoot()
		}
		windowsWorkspaceKey = windowsCapabilityPathKey(normalizeProfilePath(wsRoot))
	}
	writeRoots := make([]WritableRoot, 0, len(roots))
	for _, root := range roots {
		noPropagate := false
		if targetGOOS == "windows" && len(windowsTempKeys) > 0 {
			rootKey := windowsCapabilityPathKey(normalizeProfilePath(root))
			if rootKey != "" && rootKey != windowsWorkspaceKey && isWindowsDefaultTempRoot(root, windowsTempKeys) {
				noPropagate = true
			}
		}
		writeRoots = append(writeRoots, WritableRoot{
			Root:                   root,
			ReadOnlySubpaths:       gitMetadataWriteCarveouts(root),
			ProtectedMetadataNames: append([]string{}, sandboxFullyProtectedMetadataNames...),
			NoPropagateExisting:    noPropagate,
		})
	}
	userDenyRead := normalizeProfilePaths(policy.DenyRead)
	commandAllowedRoots := append([]string{}, roots...)
	for _, root := range readRoots {
		if root != profileRootPath() && !isFilesystemRootPath(root) {
			commandAllowedRoots = append(commandAllowedRoots, root)
		}
	}
	var credentials credentialDenyPaths
	if targetGOOS == "windows" || runtime.GOOS != "windows" {
		credentials = credentialDenyReadPaths(policy, credentialCommandDir, credentialEnv, dedupeStrings(commandAllowedRoots))
	}
	credentials = finalizeCredentialDenyPaths(credentials, userDenyRead)
	return PermissionProfile{
		FileSystem: FileSystemPolicy{
			Kind:                        FileSystemRestricted,
			ReadRoots:                   readRoots,
			WriteRoots:                  writeRoots,
			DenyRead:                    userDenyRead,
			DenyReadIfExists:            credentials.Paths,
			DenyReadCarveouts:           credentials.Carveouts,
			EnsureDenyReadDirs:          credentials.EnsureDirs,
			ProcessTrustedDenyReadFiles: credentials.ProcessTrustedFinalFiles,
			CommandDenyReadFinalFiles:   credentials.CommandFinalFiles,
			CommandDenyReadDirs:         credentials.CommandDirs,
			DenyWrite:                   normalizeProfilePaths(policy.DenyWrite),
			IncludePlatformRoots:        true,
			AllowTemp:                   true,
		},
		Network: NetworkPolicy{Mode: NormalizeNetworkMode(policy.Network)},
	}
}

func (profile PermissionProfile) RequiresPlatformSandbox() bool {
	if profile.FileSystem.Kind == FileSystemRestricted {
		return true
	}
	return NormalizeNetworkMode(profile.Network.Mode) == NetworkDeny
}

func permissionProfileRoots(workspaceRoot string, scope *Scope) []string {
	if scope != nil {
		return scope.Roots()
	}
	var roots []string
	if root := normalizeProfilePath(workspaceRoot); root != "" {
		roots = append(roots, root)
	}
	roots = append(roots, defaultTempWriteRoots()...)
	return dedupeStrings(roots)
}

func permissionProfileReadRoots(workspaceRoot string, policy Policy, scope *Scope, writeRoots []string, targetGOOS string) []string {
	readRoots := policyFilesystemReadRootsForGOOS(targetGOOS)
	readRoots = append(readRoots, writeRoots...)
	if scope != nil {
		readRoots = dedupeStrings(append(readRoots, scope.ReadRoots()...))
	} else if root := normalizeProfilePath(workspaceRoot); root != "" {
		readRoots = dedupeStrings(append(readRoots, root))
	}
	if extra := normalizeProfileDirs(policy.AllowRead); len(extra) > 0 {
		readRoots = dedupeStrings(append(readRoots, extra...))
	}
	return dedupeStrings(readRoots)
}

type credentialDenyPaths struct {
	Paths                    []string
	Carveouts                []string
	EnsureDirs               []string
	Dirs                     []string
	ProcessTrustedFinalFiles []string
	CommandFinalFiles        []string
	CommandDirs              []string
}

// See #612.
func credentialDenyReadPaths(policy Policy, commandDir string, commandEnv []string, commandAllowedRoots []string) credentialDenyPaths {
	processBaseDirs := credentialProcessBaseDirs()
	processOptions := credentialPathOptionsFromEnvironment(processBaseDirs, os.Environ())
	trusted := credentialDenyReadPathsIn(
		processOptions,
		policy.AllowRead,
	)
	processFinalFiles := credentialFinalTokenFiles(processOptions)
	allowRoots := normalizeProfilePaths(policy.AllowRead)
	for _, file := range processFinalFiles {
		for _, final := range []string{file, file + ".secret"} {
			candidate := normalizeCredentialFinalPath(final)
			if candidate == "" || credentialPathReincluded(allowRoots, candidate) {
				continue
			}
			trusted.Paths = append(trusted.Paths, candidate)
			trusted.ProcessTrustedFinalFiles = append(trusted.ProcessTrustedFinalFiles, candidate)
		}
	}
	trusted.Paths = dedupeStrings(trusted.Paths)
	trusted.ProcessTrustedFinalFiles = dedupeStrings(trusted.ProcessTrustedFinalFiles)
	processDirs := append([]string{}, trusted.Dirs...)
	appendUntrusted := func(options credentialPathOptions) {
		paths := credentialDenyReadPathsIn(options, policy.AllowRead)
		paths.Paths = pathsOutsideOverlappingRoots(paths.Paths, commandAllowedRoots)
		paths.Dirs = pathsOutsideOverlappingRoots(paths.Dirs, commandAllowedRoots)
		trusted.Paths = append(trusted.Paths, paths.Paths...)
		trusted.Dirs = append(trusted.Dirs, paths.Dirs...)
		trusted.CommandDirs = append(trusted.CommandDirs, paths.Dirs...)
		for _, file := range credentialFinalTokenFiles(options) {
			for _, final := range []string{file, file + ".secret"} {
				candidate := normalizeCredentialFinalPath(final)
				if candidate == "" || credentialPathReincluded(allowRoots, candidate) || len(pathsOutsideOverlappingRoots([]string{candidate}, commandAllowedRoots)) == 0 {
					continue
				}
				trusted.Paths = append(trusted.Paths, candidate)
				trusted.CommandFinalFiles = append(trusted.CommandFinalFiles, candidate)
			}
		}
	}
	commandBaseDirs := credentialCommandBaseDirs(commandDir)
	if len(commandBaseDirs) > 0 {
		appendUntrusted(credentialPathOptionsFromEnvironment(commandBaseDirs, os.Environ()))
	}
	if commandEnv != nil {
		baseDirs := dedupeStrings(append(append([]string{}, processBaseDirs...), commandBaseDirs...))
		appendUntrusted(credentialPathOptionsFromEnvironment(baseDirs, commandEnv))
	}
	trusted.Paths = dedupeStrings(trusted.Paths)
	trusted.Dirs = dedupeStrings(trusted.Dirs)
	trusted.CommandDirs = pathsExcluding(dedupeStrings(trusted.CommandDirs), processDirs)
	return trusted
}

var zeroConfigReadCarveoutNames = []string{"plugins", "specialists", "commands"}

var processCredentialBaseDir = func() string {
	cwd, err := os.Getwd()
	if err != nil {
		return ""
	}
	return filepath.Clean(cwd)
}()

func credentialProcessBaseDirs() []string {
	if strings.TrimSpace(processCredentialBaseDir) == "" {
		return nil
	}
	return []string{processCredentialBaseDir}
}

func credentialCommandBaseDirs(commandDir string) []string {
	if dir := strings.TrimSpace(commandDir); dir != "" {
		return []string{filepath.Clean(dir)}
	}
	return nil
}

func credentialPathOptionsFromEnvironment(baseDirs []string, env []string) credentialPathOptions {
	homes := resolveCredentialOverridePaths(credentialEnvValue(env, "HOME"), baseDirs)
	if len(homes) == 0 {
		homes = resolveCredentialOverridePaths(credentialEnvValue(env, "USERPROFILE"), baseDirs)
	}
	if len(homes) == 0 {
		home, err := os.UserHomeDir()
		if err == nil {
			homes = resolveCredentialOverridePaths(home, baseDirs)
		}
	}
	configDirs := resolveCredentialOverridePaths(credentialEnvValue(env, "XDG_CONFIG_HOME"), baseDirs)
	if len(configDirs) == 0 {
		for _, home := range homes {
			configDirs = append(configDirs, filepath.Join(home, ".config"))
		}
	}
	cloudSDKConfigDirs := resolveCredentialOverridePaths(credentialEnvValue(env, "CLOUDSDK_CONFIG"), baseDirs)
	if len(cloudSDKConfigDirs) == 0 {
		for _, configDir := range configDirs {
			cloudSDKConfigDirs = append(cloudSDKConfigDirs, filepath.Join(configDir, "gcloud"))
		}
		for _, home := range homes {
			cloudSDKConfigDirs = append(cloudSDKConfigDirs, filepath.Join(home, ".config", "gcloud"))
		}
	}
	npmUserConfigs := resolveCredentialOverridePaths(envstr.FirstNonEmpty(
		credentialEnvValue(env, "NPM_CONFIG_USERCONFIG"),
		credentialEnvValue(env, "npm_config_userconfig"),
	), baseDirs)
	if len(npmUserConfigs) == 0 {
		for _, home := range homes {
			npmUserConfigs = append(npmUserConfigs, filepath.Join(home, ".npmrc"))
		}
	}
	ghConfigDirs := resolveCredentialOverridePaths(credentialEnvValue(env, "GH_CONFIG_DIR"), baseDirs)
	if len(ghConfigDirs) == 0 {
		for _, configDir := range configDirs {
			ghConfigDirs = append(ghConfigDirs, filepath.Join(configDir, "gh"))
		}
	}
	netrcs := resolveCredentialOverridePaths(credentialEnvValue(env, "NETRC"), baseDirs)
	if len(netrcs) == 0 {
		for _, home := range homes {
			netrcs = append(netrcs, filepath.Join(home, ".netrc"))
		}
	}
	dockerConfigDirs := resolveCredentialOverridePaths(credentialEnvValue(env, "DOCKER_CONFIG"), baseDirs)
	if len(dockerConfigDirs) == 0 {
		for _, home := range homes {
			dockerConfigDirs = append(dockerConfigDirs, filepath.Join(home, ".docker"))
		}
	}
	kubeConfigs := []string{}
	if kubeConfig := strings.TrimSpace(credentialEnvValue(env, "KUBECONFIG")); kubeConfig != "" {
		for _, entry := range filepath.SplitList(kubeConfig) {
			kubeConfigs = append(kubeConfigs, resolveCredentialOverridePaths(entry, baseDirs)...)
		}
	} else {
		for _, home := range homes {
			kubeConfigs = append(kubeConfigs, filepath.Join(home, ".kube", "config"))
		}
	}
	gnupgHomes := resolveCredentialOverridePaths(credentialEnvValue(env, "GNUPGHOME"), baseDirs)
	if len(gnupgHomes) == 0 {
		for _, home := range homes {
			gnupgHomes = append(gnupgHomes, filepath.Join(home, ".gnupg"))
		}
	}
	return credentialPathOptions{
		Homes:              homes,
		ConfigDirs:         dedupeStrings(configDirs),
		CloudSDKConfigDirs: dedupeStrings(cloudSDKConfigDirs),
		GoogleCredentials:  resolveCredentialOverridePaths(credentialEnvValue(env, "GOOGLE_APPLICATION_CREDENTIALS"), baseDirs),
		NPMUserConfigs:     dedupeStrings(npmUserConfigs),
		GHConfigDirs:       dedupeStrings(ghConfigDirs),
		Netrcs:             dedupeStrings(netrcs),
		DockerConfigDirs:   dedupeStrings(dockerConfigDirs),
		KubeConfigs:        dedupeStrings(kubeConfigs),
		GnuPGHomes:         dedupeStrings(gnupgHomes),
		OAuthTokens:        resolveCredentialOverridePaths(credentialEnvValue(env, "QG_OAUTH_TOKENS_PATH"), baseDirs),
		OAuthStorage:       strings.TrimSpace(credentialEnvValue(env, "QG_OAUTH_STORAGE")),
		MCPOAuthTokens:     resolveCredentialOverridePaths(credentialEnvValue(env, "QG_MCP_OAUTH_TOKENS_PATH"), baseDirs),
	}
}

func credentialEnvValue(env []string, key string) string {
	value := ""
	for _, entry := range env {
		name, candidate, ok := strings.Cut(entry, "=")
		if ok && name == key {
			value = candidate
		}
	}
	return value
}

type credentialPathOptions struct {
	Homes              []string
	ConfigDirs         []string
	CloudSDKConfigDirs []string
	GoogleCredentials  []string
	NPMUserConfigs     []string
	GHConfigDirs       []string
	Netrcs             []string
	DockerConfigDirs   []string
	KubeConfigs        []string
	GnuPGHomes         []string
	OAuthTokens        []string
	OAuthStorage       string
	MCPOAuthTokens     []string
}

func credentialFinalTokenFiles(options credentialPathOptions) []string {
	if options.OAuthStorage == "keyring" {
		return nil
	}
	return append([]string{}, options.OAuthTokens...)
}

func credentialDenyReadPathsIn(options credentialPathOptions, allowRead []string) credentialDenyPaths {
	var candidates []string
	var carveouts []string
	var ensureDirs []string
	var dirs []string
	for _, home := range options.Homes {
		if strings.TrimSpace(home) == "" {
			continue
		}
		homeDirs := []string{
			filepath.Join(home, ".ssh"),
			filepath.Join(home, ".aws"),
			filepath.Join(home, ".azure"),
			filepath.Join(home, ".kube"),
		}
		candidates = append(candidates, homeDirs...)
		dirs = append(dirs, homeDirs...)
		candidates = append(candidates,
			filepath.Join(home, ".git-credentials"),
			filepath.Join(home, ".pypirc"),
		)
	}
	candidates = append(candidates, options.GoogleCredentials...)
	candidates = append(candidates, options.NPMUserConfigs...)
	candidates = append(candidates, options.Netrcs...)
	candidates = append(candidates, options.KubeConfigs...)
	for _, gnupgHome := range options.GnuPGHomes {
		if strings.TrimSpace(gnupgHome) == "" {
			continue
		}
		candidates = append(candidates, gnupgHome)
		dirs = append(dirs, gnupgHome)
	}
	for _, dockerConfigDir := range options.DockerConfigDirs {
		if strings.TrimSpace(dockerConfigDir) != "" {
			candidates = append(candidates, filepath.Join(dockerConfigDir, "config.json"))
		}
	}
	for _, ghConfigDir := range options.GHConfigDirs {
		if strings.TrimSpace(ghConfigDir) == "" {
			continue
		}
		candidates = append(candidates, ghConfigDir)
		dirs = append(dirs, ghConfigDir)
	}
	for _, cloudSDKConfigDir := range options.CloudSDKConfigDirs {
		if strings.TrimSpace(cloudSDKConfigDir) == "" {
			continue
		}
		candidates = append(candidates, cloudSDKConfigDir)
		dirs = append(dirs, cloudSDKConfigDir)
	}
	for _, configDir := range options.ConfigDirs {
		if strings.TrimSpace(configDir) == "" {
			continue
		}
		candidates = append(candidates, filepath.Join(configDir, "git", "credentials"))
		zeroDir := normalizeProfilePath(filepath.Join(configDir, "qg"))
		if zeroDir == "" {
			continue
		}
		candidates = append(candidates, zeroDir)
		dirs = append(dirs, zeroDir)
		ensureDirs = append(ensureDirs, zeroDir)
		for _, name := range zeroConfigReadCarveoutNames {
			carveouts = append(carveouts, filepath.Join(zeroDir, name))
		}
	}
	for _, tokenPath := range options.OAuthTokens {
		if options.OAuthStorage == "keyring" {
			candidates = append(candidates, tokenPath)
		} else {
			candidates = append(candidates, credentialTokenStorePaths(tokenPath)...)
			publicationDirs := credentialPublicationDirs(tokenPath)
			dirs = append(dirs, publicationDirs...)
			ensureDirs = append(ensureDirs, publicationDirs...)
		}
	}
	for _, tokenPath := range options.MCPOAuthTokens {
		candidates = append(candidates, tokenPath, tokenPath+".migrated")
	}
	allowRoots := normalizeProfilePaths(allowRead)
	out := make([]string, 0, len(candidates))
	for _, path := range normalizeProfilePaths(candidates) {
		if credentialPathReincluded(allowRoots, path) {
			continue
		}
		out = append(out, path)
	}
	return credentialDenyPaths{
		Paths:      out,
		Carveouts:  credentialCarveoutPaths(out, carveouts),
		EnsureDirs: credentialRetainedDirs(out, normalizeProfilePaths(ensureDirs)),
		Dirs:       credentialRetainedDirs(out, normalizeProfilePaths(dirs)),
	}
}

func credentialTokenStorePaths(tokenPath string) []string {
	if strings.TrimSpace(tokenPath) == "" {
		return nil
	}
	paths := []string{
		tokenPath,
		tokenPath + ".lockfile",
		tokenPath + ".secret",
		tokenPath + ".secret.lock",
		tokenPath + ".tmp",
		tokenPath + ".secret.tmp",
	}
	return append(paths, credentialPublicationDirs(tokenPath)...)
}

func credentialPublicationDirs(tokenPath string) []string {
	if strings.TrimSpace(tokenPath) == "" {
		return nil
	}
	return []string{
		tokenPath + credentialPublicationDirSuffix,
		tokenPath + ".secret" + credentialPublicationDirSuffix,
	}
}

const credentialPublicationDirSuffix = ".publish"

func pathsOutsideRoots(paths []string, roots []string) []string {
	if len(paths) == 0 || len(roots) == 0 {
		return paths
	}
	out := make([]string, 0, len(paths))
	for _, path := range paths {
		if credentialPathReincluded(roots, path) {
			continue
		}
		out = append(out, path)
	}
	return out
}

func pathsOutsideOverlappingRoots(paths []string, roots []string) []string {
	if len(paths) == 0 || len(roots) == 0 {
		return paths
	}
	out := make([]string, 0, len(paths))
	for _, path := range paths {
		overlaps := false
		for _, root := range roots {
			if pathWithinRoot(root, path) || pathWithinRoot(path, root) {
				overlaps = true
				break
			}
		}
		if !overlaps {
			out = append(out, path)
		}
	}
	return out
}

func credentialPathReincluded(allowRoots []string, path string) bool {
	for _, allow := range allowRoots {
		if pathWithinRoot(allow, path) {
			return true
		}
	}
	return false
}

func credentialCarveoutPaths(denied []string, carveouts []string) []string {
	if len(carveouts) == 0 {
		return nil
	}
	denied = normalizeProfilePaths(denied)
	out := make([]string, 0, len(carveouts))
	for _, entry := range carveouts {
		carveout := normalizeCredentialCarveoutPath(entry)
		if carveout == "" {
			continue
		}
		for _, deny := range denied {
			if carveout != deny && pathWithinRoot(deny, carveout) {
				out = append(out, carveout)
				break
			}
		}
	}
	return dedupeStrings(out)
}

func normalizeCredentialCarveoutPath(entry string) string {
	carveout := normalizeProfilePathLexically(entry)
	if carveout == "" {
		return ""
	}
	if info, err := os.Lstat(carveout); err == nil {
		if !info.IsDir() {
			return ""
		}
	} else if !os.IsNotExist(err) {
		return ""
	}
	parent := normalizeProfilePath(filepath.Dir(carveout))
	if parent == "" {
		return ""
	}
	return filepath.Join(parent, filepath.Base(carveout))
}

func credentialRetainedDirs(denied []string, dirs []string) []string {
	if len(dirs) == 0 {
		return nil
	}
	out := make([]string, 0, len(dirs))
	for _, dir := range dirs {
		for _, deny := range denied {
			if dir == deny {
				out = append(out, dir)
				break
			}
		}
	}
	return dedupeStrings(out)
}

func finalizeCredentialDenyPaths(credentials credentialDenyPaths, userDenyRead []string) credentialDenyPaths {
	credentials.Paths = pathsOutsideRoots(credentials.Paths, userDenyRead)
	credentials.Carveouts = pathsOutsideOverlappingRoots(credentials.Carveouts, userDenyRead)
	credentials.Dirs = credentialRetainedDirs(credentials.Paths, credentials.Dirs)
	credentials.Carveouts = credentialCarveoutPaths(credentials.Paths, credentials.Carveouts)

	var paths []string
	for _, path := range credentials.Paths {
		covered := false
		for _, dir := range credentials.Dirs {
			if path != dir && pathWithinRoot(dir, path) && !credentialPathReincluded(credentials.Carveouts, path) {
				covered = true
				break
			}
		}
		if !covered {
			paths = append(paths, path)
		}
	}
	credentials.Paths = dedupeStrings(paths)
	credentials.Dirs = credentialRetainedDirs(credentials.Paths, credentials.Dirs)
	credentials.CommandDirs = credentialRetainedDirs(credentials.Paths, credentials.CommandDirs)
	credentials.Carveouts = credentialCarveoutPaths(credentials.Paths, credentials.Carveouts)
	credentials.EnsureDirs = credentialRetainedDirs(credentials.Paths, credentials.EnsureDirs)
	credentials.ProcessTrustedFinalFiles = credentialRetainedFiles(
		credentials.ProcessTrustedFinalFiles,
		userDenyRead,
		credentials.EnsureDirs,
		credentials.Carveouts,
	)
	credentials.CommandFinalFiles = credentialRetainedFiles(
		credentials.CommandFinalFiles,
		userDenyRead,
		credentials.EnsureDirs,
		credentials.Carveouts,
	)
	credentials.CommandFinalFiles = pathsExcluding(credentials.CommandFinalFiles, credentials.ProcessTrustedFinalFiles)
	return credentials
}

func pathsExcluding(paths, excluded []string) []string {
	if len(paths) == 0 || len(excluded) == 0 {
		return paths
	}
	skip := make(map[string]struct{}, len(excluded))
	for _, path := range excluded {
		skip[path] = struct{}{}
	}
	out := make([]string, 0, len(paths))
	for _, path := range paths {
		if _, dup := skip[path]; dup {
			continue
		}
		out = append(out, path)
	}
	return out
}

func credentialRetainedFiles(files, userDenied, trustedDeniedDirs, carveouts []string) []string {
	var out []string
	for _, file := range files {
		covered := false
		for _, dir := range userDenied {
			if file != dir && pathWithinRoot(dir, file) {
				covered = true
				break
			}
		}
		if !covered {
			for _, dir := range trustedDeniedDirs {
				if file != dir && pathWithinRoot(dir, file) && !credentialFileReincludedByCarveout(dir, file, carveouts) {
					covered = true
					break
				}
			}
		}
		if !covered {
			out = append(out, file)
		}
	}
	return dedupeStrings(out)
}

func credentialFileReincludedByCarveout(deniedDir, file string, carveouts []string) bool {
	for _, carveout := range carveouts {
		if pathWithinRoot(deniedDir, carveout) && pathWithinRoot(carveout, file) {
			return true
		}
	}
	return false
}

func resolveCredentialOverridePaths(override string, baseDirs []string) []string {
	override = strings.TrimSpace(override)
	if override == "" {
		return nil
	}
	if filepath.IsAbs(override) {
		return []string{filepath.Clean(override)}
	}
	out := make([]string, 0, len(baseDirs))
	for _, baseDir := range baseDirs {
		if strings.TrimSpace(baseDir) == "" {
			continue
		}
		out = append(out, filepath.Clean(filepath.Join(baseDir, override)))
	}
	return dedupeStrings(out)
}

func userGitConfigReadPaths() []string {
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return nil
	}
	return []string{
		filepath.Join(home, ".gitconfig"),
		filepath.Join(home, ".config", "git", "config"),
	}
}

func profileRootPath() string {
	return filepath.Clean(string(filepath.Separator))
}

func normalizeProfileDirs(entries []string) []string {
	paths := normalizeProfilePaths(entries)
	if len(paths) == 0 {
		return nil
	}
	out := make([]string, 0, len(paths))
	for _, path := range paths {
		if info, err := os.Stat(path); err == nil && info.IsDir() && filepath.Dir(path) != path {
			out = append(out, path)
		}
	}
	return out
}

func normalizeProfilePaths(entries []string) []string {
	if len(entries) == 0 {
		return nil
	}
	seen := map[string]struct{}{}
	out := make([]string, 0, len(entries))
	for _, entry := range entries {
		path := normalizeProfilePath(entry)
		if path == "" {
			continue
		}
		if _, ok := seen[path]; ok {
			continue
		}
		seen[path] = struct{}{}
		out = append(out, path)
	}
	return out
}

func normalizeProfilePath(entry string) string {
	absolute := normalizeProfilePathLexically(entry)
	if absolute == "" {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(absolute); err == nil {
		return resolved
	}

	current := absolute
	var tail []string
	for {
		parent := filepath.Dir(current)
		if parent == current {
			return filepath.Clean(absolute)
		}
		tail = append([]string{filepath.Base(current)}, tail...)
		current = parent
		if resolved, err := filepath.EvalSymlinks(current); err == nil {
			return filepath.Join(append([]string{resolved}, tail...)...)
		}
	}
}

func normalizeCredentialFinalPath(path string) string {
	if strings.TrimSpace(path) == "" || !filepath.IsAbs(path) {
		return ""
	}
	parent := normalizeProfilePath(filepath.Dir(filepath.Clean(path)))
	if parent == "" {
		return ""
	}
	return filepath.Join(parent, filepath.Base(filepath.Clean(path)))
}

func normalizeProfilePathLexically(entry string) string {
	trimmed := strings.TrimSpace(entry)
	if trimmed == "" {
		return ""
	}
	if trimmed == "~" || strings.HasPrefix(trimmed, "~/") || strings.HasPrefix(trimmed, "~"+string(filepath.Separator)) {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		trimmed = filepath.Join(home, strings.TrimPrefix(strings.TrimPrefix(trimmed[1:], "/"), string(filepath.Separator)))
	}
	absolute, err := filepath.Abs(trimmed)
	if err != nil {
		return ""
	}
	return filepath.Clean(absolute)
}

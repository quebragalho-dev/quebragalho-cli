package sandbox

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"

	"github.com/quebragalho-dev/quebragalho-cli/internal/execution"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providercatalog"
	"github.com/quebragalho-dev/quebragalho-cli/internal/redaction"
)

var errNativeSandboxUnavailable = errors.New("native sandbox backend is unavailable")

func nativeSandboxUnavailableError(backend Backend) error {
	message := strings.TrimSpace(backend.Message)
	if message == "" {
		return errNativeSandboxUnavailable
	}
	return fmt.Errorf("%w: %s", errNativeSandboxUnavailable, message)
}

type CommandSpec struct {
	Name             string
	Args             []string
	Dir              string
	Env              []string
	sensitiveEnvKeys []string
	// skipHeuristicEnvScrub keeps caller-approved credential env (e.g. MCP servers) out of heuristic redaction.
	skipHeuristicEnvScrub bool
}

type CommandPlan struct {
	Backend                 Backend           `json:"backend"`
	TargetBackend           BackendName       `json:"targetBackend"`
	WorkspaceRoot           string            `json:"workspaceRoot"`
	Policy                  Policy            `json:"policy"`
	PermissionProfile       PermissionProfile `json:"permissionProfile"`
	Wrapped                 bool              `json:"wrapped"`
	SandboxEnvMarkers       []string          `json:"sandboxEnvMarkers,omitempty"`
	EnforcementLevel        EnforcementLevel  `json:"enforcementLevel"`
	DowngradeReason         string            `json:"downgradeReason,omitempty"`
	RequiresPlatformSandbox bool              `json:"requiresPlatformSandbox"`
	Name                    string            `json:"name"`
	Args                    []string          `json:"args"`
	Dir                     string            `json:"dir,omitempty"`
	Env                     []string          `json:"env,omitempty"`
	SandboxDir              string            `json:"sandboxDir,omitempty"`
	MonitorTag              string            `json:"monitorTag,omitempty"`
	monitorNarrow           bool
	Notes                   []string `json:"notes,omitempty"`
	cleanup                 func()
	executionReportPath     string
}

func (plan CommandPlan) Cleanup() {
	if plan.cleanup != nil {
		plan.cleanup()
	}
}

func (plan CommandPlan) StartMonitor(ctx context.Context) *DenialMonitor {
	if strings.TrimSpace(plan.MonitorTag) == "" {
		return StartDenialMonitor(ctx, "")
	}
	if plan.monitorNarrow {
		return StartNetworkDenialMonitor(ctx, plan.MonitorTag)
	}
	return StartDenialMonitor(ctx, plan.MonitorTag)
}

func (plan CommandPlan) ExecutionReport() (execution.AdapterReport, error) {
	if strings.TrimSpace(plan.executionReportPath) == "" {
		return execution.AdapterReport{}, nil
	}
	data, err := os.ReadFile(plan.executionReportPath)
	if os.IsNotExist(err) {
		return execution.AdapterReport{}, nil
	}
	if err != nil {
		return execution.AdapterReport{}, fmt.Errorf("read sandbox execution report: %w", err)
	}
	var report execution.AdapterReport
	if err := json.Unmarshal(data, &report); err != nil {
		return execution.AdapterReport{}, fmt.Errorf("decode sandbox execution report: %w", err)
	}
	return report, nil
}

func (engine *Engine) CommandContext(ctx context.Context, spec CommandSpec) (*exec.Cmd, CommandPlan, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	plan, err := engine.BuildCommandPlan(spec)
	if err != nil {
		return nil, CommandPlan{}, err
	}
	command := exec.CommandContext(ctx, plan.Name, plan.Args...)
	command.Dir = plan.Dir
	command.Env = plan.Env
	return command, plan, nil
}

func (engine *Engine) PrepareExecution(ctx context.Context, request execution.Request) (execution.PreparedCommand, error) {
	if err := request.Validate(); err != nil {
		return execution.PreparedCommand{}, err
	}
	command, plan, err := engine.CommandContext(ctx, CommandSpec{
		Name:                  request.Command.Name,
		Args:                  append([]string(nil), request.Command.Args...),
		Dir:                   request.WorkingDirectory,
		Env:                   append([]string(nil), request.Command.Env...),
		skipHeuristicEnvScrub: request.Origin == execution.OriginMCPServer,
	})
	if err != nil {
		return execution.PreparedCommand{}, err
	}
	return execution.PreparedCommand{
		Command: command,
		Enforcement: execution.Enforcement{
			Backend:         string(plan.TargetBackend),
			Level:           string(plan.EnforcementLevel),
			Degraded:        plan.EnforcementLevel == EnforcementDegraded,
			DowngradeReason: plan.DowngradeReason,
		},
		Report:  plan.ExecutionReport,
		Cleanup: plan.Cleanup,
	}, nil
}

func (engine *Engine) BuildCommandPlan(spec CommandSpec) (CommandPlan, error) {
	if engine == nil {
		return directCommandPlan(spec, Backend{Name: BackendUnavailable, Message: "sandbox disabled"}, Policy{}, ""), nil
	}
	policy := engine.effectivePolicy(engine.policy)
	if policy.Mode == "" {
		policy = DefaultPolicy()
	}
	workspaceRoot, commandDir, err := engine.resolveCommandDir(spec.Dir, policy)
	if err != nil {
		return CommandPlan{}, err
	}
	spec.Name = strings.TrimSpace(spec.Name)
	if spec.Name == "" {
		return CommandPlan{}, errors.New("sandbox command name is required")
	}
	spec.Dir = commandDir
	spec.sensitiveEnvKeys = engine.sensitiveEnvKeys

	backend := engine.backend
	if backend.Name == "" {
		backend = Backend{Name: BackendUnavailable, Message: "native sandbox backend was not selected"}
	}
	backend = inferBackendCapabilities(backend)
	preference := SandboxPreferenceAuto
	if IsAlreadySandboxed() {
		preference = SandboxPreferenceForbid
	}
	if policy.Mode == ModeDisabled {
		preference = SandboxPreferenceForbid
	}
	profile := permissionProfileFromPolicy(workspaceRoot, policy, engine.scope, spec.Dir, spec.Env, resolveProfileTargetGOOS(backend.Platform, backend.Name))
	if preference != SandboxPreferenceForbid && backend.Name == BackendLinuxBwrap && backend.Available && backend.CommandWrapping && backend.NativeIsolation {
		if err := validateLinuxBwrapPermissionProfile(profile); err != nil {
			return CommandPlan{}, err
		}
	}
	var runtimeCleanup func()
	if preference != SandboxPreferenceForbid && policy.Mode != ModeDisabled {
		runtimeState, cleanup, runtimeErr := prepareSandboxRuntime(workspaceRoot)
		if runtimeErr != nil {
			return CommandPlan{}, runtimeErr
		}
		runtimeCleanup = cleanup
		profile = permissionProfileWithRuntime(profile, runtimeState)
	}
	manager := NewSandboxManager(SandboxManagerOptions{
		GOOS:    backend.Platform,
		Backend: backend,
	})
	plan, err := manager.BuildCommandPlan(SandboxManagerRequest{
		WorkspaceRoot:     workspaceRoot,
		Command:           spec,
		Policy:            policy,
		Scope:             engine.scope,
		Profile:           profile,
		Preference:        preference,
		ValidateExecution: true,
	})
	if err != nil {
		if runtimeCleanup != nil {
			runtimeCleanup()
		}
		return CommandPlan{}, err
	}
	plan.cleanup = combineSandboxCleanups(plan.cleanup, runtimeCleanup)
	return plan, nil
}

func buildPlatformCommandPlan(execRequest SandboxExecutionRequest, policy Policy) (CommandPlan, error) {
	if policy.Mode == "" {
		policy = DefaultPolicy()
	}
	spec := execRequest.Command
	backend := execRequest.Backend
	workspaceRoot := execRequest.WorkspaceRoot
	if execRequest.EnforcementLevel == EnforcementDisabled || execRequest.EnforcementLevel == EnforcementDegraded || execRequest.TargetBackend == BackendNone || !execRequest.RequiresPlatformSandbox {
		return withSandboxExecutionMetadata(directCommandPlan(spec, backend, policy, workspaceRoot), execRequest), nil
	}
	switch backend.Name {
	case BackendLinuxBwrap:
		if backend.Available && backend.Executable != "" {
			return linuxSandboxHelperCommandPlan(execRequest, policy)
		}
	case BackendMacOSSeatbelt:
		if backend.Available && backend.Executable != "" {
			return withSandboxExecutionMetadata(seatbeltCommandPlan(execRequest, policy, backend), execRequest), nil
		}
	case BackendWindowsRestrictedToken:
		if backend.Available && backend.Executable != "" {
			return windowsRestrictedTokenCommandPlan(execRequest, policy)
		}
	case BackendWSL:
		return CommandPlan{}, nativeSandboxUnavailableError(backend)
	}
	return CommandPlan{}, nativeSandboxUnavailableError(backend)
}

func linuxSandboxHelperCommandPlan(execRequest SandboxExecutionRequest, policy Policy) (CommandPlan, error) {
	spec := execRequest.Command
	helper := LinuxSandboxHelperCommand{}
	if execRequest.Backend.Name == BackendLinuxBwrap && execRequest.Backend.Executable != "" {
		helper.Name = execRequest.Backend.Executable
	} else {
		resolved, err := linuxSandboxHelperCommand()
		if err != nil {
			return CommandPlan{}, err
		}
		helper = resolved
	}
	command := append([]string{spec.Name}, spec.Args...)
	reportPath, err := newSandboxExecutionReportPath()
	if err != nil {
		return CommandPlan{}, err
	}
	args, err := BuildLinuxSandboxCommandArgs(LinuxSandboxCommandArgsOptions{
		SandboxPolicyCWD:  execRequest.WorkspaceRoot,
		CommandCWD:        spec.Dir,
		PermissionProfile: execRequest.PermissionProfile,
		BlockUnixSockets:  policy.BlockUnixSockets,
		PolicyReportPath:  reportPath,
		Command:           command,
	})
	if err != nil {
		return CommandPlan{}, err
	}
	env := sandboxEnvironmentForCommandWithScrubMode(spec.Env, policy, BackendLinuxBwrap, "", !spec.skipHeuristicEnvScrub, spec.sensitiveEnvKeys)
	env = sandboxRuntimeEnvironment(env, execRequest.PermissionProfile.Runtime)
	planDir := spec.Dir
	if helper.Dir != "" {
		planDir = helper.Dir
	}
	plan := CommandPlan{
		Backend:             execRequest.Backend,
		TargetBackend:       execRequest.TargetBackend,
		WorkspaceRoot:       execRequest.WorkspaceRoot,
		Policy:              policy,
		Wrapped:             true,
		SandboxEnvMarkers:   execRequest.SandboxEnvMarkers,
		EnforcementLevel:    execRequest.EnforcementLevel,
		Name:                helper.Name,
		Args:                append(append([]string{}, helper.ArgsPrefix...), args...),
		Dir:                 planDir,
		Env:                 env,
		SandboxDir:          spec.Dir,
		executionReportPath: reportPath,
		cleanup: func() {
			_ = os.Remove(reportPath)
		},
	}
	return withSandboxExecutionMetadata(plan, execRequest), nil
}

func newSandboxExecutionReportPath() (string, error) {
	var token [16]byte
	if _, err := rand.Read(token[:]); err != nil {
		return "", fmt.Errorf("generate sandbox execution report path: %w", err)
	}
	return filepath.Join("/tmp", "qg-sandbox-report-"+hex.EncodeToString(token[:])+".json"), nil
}

func withSandboxExecutionMetadata(plan CommandPlan, request SandboxExecutionRequest) CommandPlan {
	plan.Backend = request.Backend
	plan.TargetBackend = request.TargetBackend
	plan.PermissionProfile = request.PermissionProfile
	plan.SandboxEnvMarkers = request.SandboxEnvMarkers
	plan.EnforcementLevel = request.EnforcementLevel
	plan.DowngradeReason = request.DowngradeReason
	plan.RequiresPlatformSandbox = request.RequiresPlatformSandbox
	return plan
}

func directCommandPlan(spec CommandSpec, backend Backend, policy Policy, workspaceRoot string) CommandPlan {
	return CommandPlan{
		Backend:           backend,
		TargetBackend:     backend.TargetBackend(),
		WorkspaceRoot:     workspaceRoot,
		Policy:            policy,
		Wrapped:           false,
		SandboxEnvMarkers: backend.SandboxEnvMarkers(policy),
		EnforcementLevel:  backend.EnforcementLevel(policy),
		DowngradeReason:   backend.DowngradeReason(policy),
		Name:              spec.Name,
		Args:              cloneStrings(spec.Args),
		Dir:               spec.Dir,
		Env:               directCommandEnv(spec),
	}
}

func directCommandEnv(spec CommandSpec) []string {
	env := cloneStrings(spec.Env)
	if spec.Env == nil {
		env = os.Environ()
	}
	return scrubSensitiveEnvWithHeuristic(env, !spec.skipHeuristicEnvScrub, spec.sensitiveEnvKeys...)
}

func (engine *Engine) resolveCommandDir(dir string, policy Policy) (string, string, error) {
	workspaceRoot := strings.TrimSpace(engine.workspaceRoot)
	if workspaceRoot == "" {
		return "", "", errors.New("sandbox workspace root is required")
	}
	workspaceRoot = filepath.Clean(workspaceRoot)
	if !filepath.IsAbs(workspaceRoot) {
		absolute, err := filepath.Abs(workspaceRoot)
		if err != nil {
			return "", "", fmt.Errorf("resolve sandbox workspace: %w", err)
		}
		workspaceRoot = absolute
	}
	if resolved, err := filepath.EvalSymlinks(workspaceRoot); err == nil {
		workspaceRoot = resolved
	}

	commandDir := strings.TrimSpace(dir)
	if commandDir == "" {
		commandDir = workspaceRoot
	} else if !filepath.IsAbs(commandDir) {
		commandDir = filepath.Join(workspaceRoot, commandDir)
	}
	commandDir = filepath.Clean(commandDir)
	if resolved, err := filepath.EvalSymlinks(commandDir); err == nil {
		commandDir = resolved
	}
	if policy.EnforceWorkspace {
		if block := engine.scopeFor(engine.workspaceRoot).validate(commandDir); block != nil {
			return "", "", Block{
				Code:     block.Code,
				ToolName: "sandbox_command",
				Action:   ActionDeny,
				Risk: Risk{
					Level:      RiskCritical,
					Categories: []string{"path_escape"},
					Reason:     "critical risk: path_escape",
				},
				Path:   block.Path,
				Reason: block.Reason,
			}
		}
	}
	return workspaceRoot, commandDir, nil
}

func seatbeltCommandPlan(execRequest SandboxExecutionRequest, policy Policy, backend Backend) CommandPlan {
	return seatbeltCommandPlanWithProfile(execRequest.Command, execRequest.WorkspaceRoot, execRequest.PermissionProfile, policy, backend)
}

func seatbeltCommandPlanWithProfile(spec CommandSpec, workspaceRoot string, profile PermissionProfile, policy Policy, backend Backend) CommandPlan {
	denialTag := ""
	if policy.MonitorDenials || NormalizeNetworkMode(profile.Network.Mode) == NetworkDeny {
		denialTag = nextSandboxDenialTag()
	}
	args := []string{"-p", seatbeltProfileFromPermissionProfile(profile, policy, denialTag), spec.Name}
	args = append(args, spec.Args...)
	envBackend := backend.Name
	if envBackend == "" {
		envBackend = BackendMacOSSeatbelt
	}
	env := sandboxEnvironmentForCommandWithScrubMode(spec.Env, policy, envBackend, "", !spec.skipHeuristicEnvScrub, spec.sensitiveEnvKeys)
	env = sandboxRuntimeEnvironment(env, profile.Runtime)
	plan := CommandPlan{
		Backend:           backend,
		TargetBackend:     backend.TargetBackend(),
		WorkspaceRoot:     workspaceRoot,
		Policy:            policy,
		Wrapped:           true,
		SandboxEnvMarkers: backend.SandboxEnvMarkers(policy),
		EnforcementLevel:  backend.EnforcementLevel(policy),
		Name:              backend.Executable,
		Args:              args,
		Dir:               spec.Dir,
		Env:               env,
		SandboxDir:        spec.Dir,
	}
	plan.MonitorTag = denialTag
	plan.monitorNarrow = denialTag != "" && !policy.MonitorDenials
	if denialTag != "" {
		if reportPath, err := newSandboxExecutionReportPath(); err == nil {
			plan.executionReportPath = reportPath
			plan.cleanup = combineSandboxCleanups(plan.cleanup, func() {
				_ = os.Remove(reportPath)
			})
		}
	}
	return plan
}

func (plan CommandPlan) WriteNetworkDenialReport(blocks []string) error {
	if strings.TrimSpace(plan.executionReportPath) == "" {
		return nil
	}
	denial := NetworkDenialFromBlocks(blocks)
	if denial == nil {
		return nil
	}
	data, err := json.Marshal(execution.AdapterReport{Denial: denial})
	if err != nil {
		return fmt.Errorf("encode network denial report: %w", err)
	}
	if err := os.WriteFile(plan.executionReportPath, append(data, '\n'), 0o600); err != nil {
		return fmt.Errorf("write network denial report: %w", err)
	}
	return nil
}

func sandboxEnvironmentForCommandWithScrubMode(specEnv []string, policy Policy, backend BackendName, workspaceRoot string, useRedactionHeuristic bool, sensitiveEnvKeys []string) []string {
	env := cloneStrings(specEnv)
	if specEnv == nil {
		env = os.Environ()
	}
	env = scrubSensitiveEnvWithHeuristic(env, useRedactionHeuristic, sensitiveEnvKeys...)
	pathValue := envListValue(env, "PATH", defaultPath())
	if runtime.GOOS == "darwin" {
		pathValue = ensureMacToolPaths(pathValue)
	}
	overrides := []string{
		"PATH=" + pathValue,
		"TERM=" + envListValue(env, "TERM", "dumb"),
		EnvSandboxBackend + "=" + string(backend),
		"QG_SANDBOX_NETWORK=" + string(policy.Network),
		EnvSandboxed + "=1",
	}
	if workspaceRoot != "" {
		overrides = append(overrides, "HOME="+workspaceRoot)
	}
	if backend == BackendWindowsRestrictedToken || backend == BackendWindowsElevated {
		overrides = append(overrides,
			"COMSPEC="+envListValue(env, "COMSPEC", "cmd.exe"),
			"SystemRoot="+envListValue(env, "SystemRoot", `C:\Windows`),
			"WINDIR="+envListValue(env, "WINDIR", `C:\Windows`),
		)
	}
	return upsertEnvList(env, overrides...)
}

func cloneStrings(values []string) []string {
	if values == nil {
		return nil
	}
	return append([]string{}, values...)
}

func envListValue(env []string, key string, fallback string) string {
	for _, entry := range env {
		existingKey, value, ok := strings.Cut(entry, "=")
		if ok && strings.EqualFold(existingKey, key) && strings.TrimSpace(value) != "" {
			return value
		}
	}
	return fallback
}

func defaultPath() string {
	if runtime.GOOS == "windows" {
		return os.Getenv("PATH")
	}
	return "/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin"
}

var macToolPaths = []string{
	"/opt/homebrew/bin",
	"/opt/homebrew/sbin",
	"/usr/local/bin",
	"/usr/local/sbin",
}

func ensureMacToolPaths(path string) string {
	present := make(map[string]bool)
	for _, entry := range strings.Split(path, ":") {
		if entry != "" {
			present[entry] = true
		}
	}
	missing := make([]string, 0, len(macToolPaths))
	for _, dir := range macToolPaths {
		if !present[dir] {
			missing = append(missing, dir)
		}
	}
	if len(missing) == 0 {
		return path
	}
	if path == "" {
		return strings.Join(missing, ":")
	}
	return strings.Join(missing, ":") + ":" + path
}

var sandboxWritableDevices = []string{
	"/dev/null",
	"/dev/zero",
	"/dev/random",
	"/dev/urandom",
	"/dev/stdin",
	"/dev/stdout",
	"/dev/stderr",
	"/dev/tty",
	"/dev/dtracehelper",
}

var sandboxWritableSubpaths = []string{
	"/tmp",
	"/private/tmp",
	"/var/tmp",
	"/private/var/tmp",
	"/var/folders",
	"/private/var/folders",
	"/dev/fd",
}

var sandboxMachServices = []string{
	"com.apple.system.opendirectoryd.libinfo",
	"com.apple.system.opendirectoryd.membership",
	"com.apple.system.opendirectoryd.api",
	"com.apple.system.logger",
	"com.apple.logd",
	"com.apple.cfprefsd.daemon",
	"com.apple.cfprefsd.agent",
	"com.apple.securityd",
	"com.apple.securityd.xpc",
	"com.apple.SecurityServer",
	"com.apple.trustd",
	"com.apple.trustd.agent",
	"com.apple.SystemConfiguration.configd",
	"com.apple.SystemConfiguration.DNSConfiguration",
	"com.apple.lsd.mapdb",
	"com.apple.coreservices.launchservicesd",
	"com.apple.pasteboard.1",
}

const sandboxDenialLogTag = "qg-sandbox-denied-v1"

var sandboxDenialTagSeq atomic.Uint64

func nextSandboxDenialTag() string {
	return fmt.Sprintf("%s-%d-%d", sandboxDenialLogTag, os.Getpid(), sandboxDenialTagSeq.Add(1))
}

func sandboxMachLookupRule() string {
	filters := make([]string, 0, len(sandboxMachServices))
	for _, service := range sandboxMachServices {
		filters = append(filters, `(global-name "`+sandboxProfileString(service)+`")`)
	}
	return "(allow mach-lookup\n  " + strings.Join(filters, "\n  ") + ")"
}

func sandboxNetworkDenialTag(denialTag string) string {
	return denialTag + "-net"
}

func seatbeltProfileFromPermissionProfile(profile PermissionProfile, policy Policy, denialTag string) string {
	networkRule := networkRuleForProfile(profile.Network)
	readRule := seatbeltReadRule(profile.FileSystem)
	writeRule := seatbeltWriteRule(profile.FileSystem)
	denyDefault := "(deny default)"
	if policy.MonitorDenials && denialTag != "" {
		denyDefault = `(deny default (with message "` + sandboxProfileString(denialTag) + `"))`
	}
	if denialTag != "" && NormalizeNetworkMode(profile.Network.Mode) == NetworkDeny {
		networkRule = `(deny network* (with message "` + sandboxProfileString(sandboxNetworkDenialTag(denialTag)) + `"))`
	}
	rules := []string{
		"(version 1)",
		denyDefault,
		"(allow process*)",
		"(allow process-info*)",
		"(allow sysctl-read)",
		"(allow sysctl-write (sysctl-name \"kern.grade_cputype\"))",
		"(allow iokit-open (iokit-registry-entry-class \"RootDomainUserClient\"))",
		"(allow ipc-posix-sem)",
		`(allow ipc-posix-shm-read-data ipc-posix-shm-write-create ipc-posix-shm-write-unlink (ipc-posix-name-regex #"^/__KMP_REGISTERED_LIB_[0-9]+$"))`,
		"(allow pseudo-tty)",
		`(allow file-read* file-write* file-ioctl (literal "/dev/ptmx"))`,
		`(allow file-read* file-write* (require-all (regex #"^/dev/ttys[0-9]+") (extension "com.apple.sandbox.pty")))`,
		`(allow file-ioctl (regex #"^/dev/ttys[0-9]+"))`,
		"(allow ipc-posix-shm-read* (ipc-posix-name-prefix \"apple.cfprefs.\"))",
		"(allow user-preference-read)",
		"(allow signal)",
		sandboxMachLookupRule(),
		seatbeltPlatformRuntimeRules(),
		readRule,
		writeRule,
	}
	rules = append(rules, denyReadRules(profile.FileSystem)...)
	rules = append(rules, denyReadCarveoutRules(profile.FileSystem)...)
	rules = append(rules, denyReadRulesInsideCarveouts(profile.FileSystem)...)
	rules = append(rules, writeRootCarveoutDenyRules(profile.FileSystem)...)
	rules = append(rules, denyWriteRulesFromPaths(profile.FileSystem.DenyWrite)...)
	rules = append(rules, networkRule)
	return strings.Join(nonEmptyStrings(rules), "\n")
}

func seatbeltReadRule(fs FileSystemPolicy) string {
	if fs.Kind == FileSystemUnrestricted {
		return "(allow file-read*)"
	}
	gitConfig := normalizeProfilePaths(userGitConfigReadPaths())
	filters := make([]string, 0, len(fs.ReadRoots)+len(macosPlatformReadRoots())+len(gitConfig))
	for _, root := range fs.ReadRoots {
		filters = appendSeatbeltSubpathFilter(filters, root)
	}
	if fs.IncludePlatformRoots {
		for _, root := range macosPlatformReadRoots() {
			filters = appendSeatbeltSubpathFilter(filters, root)
		}
	}
	for _, path := range gitConfig {
		filters = appendSeatbeltSubpathFilter(filters, path)
	}
	if len(filters) == 0 {
		return ""
	}
	rule := "(allow file-read* file-test-existence\n  " + strings.Join(filters, "\n  ") + ")"
	ancestorRoots := append([]string{}, fs.ReadRoots...)
	if fs.IncludePlatformRoots {
		ancestorRoots = append(ancestorRoots, macosPlatformReadRoots()...)
	}
	ancestorRoots = append(ancestorRoots, gitConfig...)
	if ancestors := seatbeltAncestorMetadataRule(ancestorRoots); ancestors != "" {
		rule += "\n" + ancestors
	}
	return rule
}

func seatbeltAncestorMetadataRule(roots []string) string {
	filters := make([]string, 0, len(roots))
	for _, root := range roots {
		root = strings.TrimSpace(root)
		if root == "" {
			continue
		}
		if clean := filepath.Clean(root); filepath.Dir(clean) == clean {
			continue
		}
		filters = append(filters, `(path-ancestors "`+sandboxProfileString(root)+`")`)
	}
	if len(filters) == 0 {
		return ""
	}
	return "(allow file-read-metadata file-test-existence\n  " + strings.Join(filters, "\n  ") + ")"
}

func seatbeltWriteRule(fs FileSystemPolicy) string {
	if fs.Kind == FileSystemUnrestricted {
		return "(allow file-write*)"
	}
	filters := make([]string, 0, len(fs.WriteRoots)+len(sandboxWritableSubpaths)+len(sandboxWritableDevices))
	for _, root := range fs.WriteRoots {
		if filter := seatbeltWritableRootFilter(root); filter != "" {
			filters = append(filters, filter)
		}
	}
	if fs.AllowTemp {
		for _, subpath := range sandboxWritableSubpaths {
			filters = append(filters, `(subpath "`+sandboxProfileString(subpath)+`")`)
		}
	}
	for _, device := range sandboxWritableDevices {
		filters = append(filters, `(literal "`+sandboxProfileString(device)+`")`)
	}
	if len(filters) == 0 {
		return ""
	}
	return "(allow file-write*\n  " + strings.Join(filters, "\n  ") + ")"
}

func seatbeltWritableRootFilter(root WritableRoot) string {
	rootPath := strings.TrimSpace(root.Root)
	if rootPath == "" {
		return ""
	}
	return `(subpath "` + sandboxProfileString(rootPath) + `")`
}

func seatbeltProtectedMetadataRegex(root string, name string) string {
	root = strings.TrimSpace(filepath.ToSlash(filepath.Clean(root)))
	name = strings.Trim(strings.TrimSpace(name), `/\`)
	if root == "" || name == "" || name == "." {
		return ""
	}
	root = strings.TrimRight(root, "/")
	if root == "" {
		root = "/"
	}
	escapedRoot := regexpQuoteMeta(root)
	escapedName := regexpQuoteMeta(name)
	if root == "/" {
		return "^/" + escapedName + "(/.*)?$"
	}
	return "^" + escapedRoot + "/" + escapedName + "(/.*)?$"
}

func denyReadRules(fs FileSystemPolicy) []string {
	denied := dedupeStrings(append(append([]string{}, fs.DenyRead...), fs.DenyReadIfExists...))
	rules := denySeatbeltPathRules("file-read*", denied)
	finals := dedupeStrings(append(append([]string{}, fs.ProcessTrustedDenyReadFiles...), fs.CommandDenyReadFinalFiles...))
	return dedupeStrings(append(rules, denySeatbeltNormalizedPathRules("file-read*", finals)...))
}

func denyReadCarveoutRules(fs FileSystemPolicy) []string {
	denied := dedupeStrings(append(append([]string{}, fs.DenyRead...), fs.DenyReadIfExists...))
	resolved := credentialCarveoutPaths(denied, fs.DenyReadCarveouts)
	if len(resolved) == 0 {
		return nil
	}
	out := make([]string, 0, len(resolved)+1)
	for _, path := range resolved {
		escaped := sandboxProfileString(path)
		out = append(out,
			`(allow file-read* file-test-existence (subpath "`+escaped+`"))`,
			`(allow file-read* file-test-existence (literal "`+escaped+`"))`,
		)
	}
	if ancestors := seatbeltAncestorMetadataRule(resolved); ancestors != "" {
		out = append(out, ancestors)
	}
	return out
}

func denyReadRulesInsideCarveouts(fs FileSystemPolicy) []string {
	denied := dedupeStrings(append(append([]string{}, fs.DenyRead...), fs.DenyReadIfExists...))
	carveouts := credentialCarveoutPaths(denied, fs.DenyReadCarveouts)
	if len(carveouts) == 0 {
		return nil
	}
	inside := func(paths []string) []string {
		var out []string
		for _, path := range paths {
			if credentialPathReincluded(carveouts, path) {
				out = append(out, path)
			}
		}
		return out
	}
	rules := denySeatbeltNormalizedPathRules("file-read*", inside(normalizeProfilePaths(denied)))
	finals := dedupeStrings(append(append([]string{}, fs.ProcessTrustedDenyReadFiles...), fs.CommandDenyReadFinalFiles...))
	return dedupeStrings(append(rules, denySeatbeltNormalizedPathRules("file-read*", inside(finals))...))
}

func writeRootCarveoutDenyRules(fs FileSystemPolicy) []string {
	if fs.Kind != FileSystemRestricted {
		return nil
	}
	var out []string
	for _, root := range fs.WriteRoots {
		for _, subpath := range root.ReadOnlySubpaths {
			subpath = strings.TrimSpace(subpath)
			if subpath == "" {
				continue
			}
			escaped := sandboxProfileString(subpath)
			out = append(out,
				`(deny file-write* (literal "`+escaped+`"))`,
				`(deny file-write* (subpath "`+escaped+`"))`,
			)
		}
		for _, name := range root.ProtectedMetadataNames {
			regex := seatbeltProtectedMetadataRegex(root.Root, name)
			if regex == "" {
				continue
			}
			out = append(out, `(deny file-write* (regex #"`+sandboxProfileRegex(regex)+`"))`)
		}
	}
	return out
}

func denyWriteRulesFromPaths(paths []string) []string {
	return denySeatbeltPathRules("file-write*", paths)
}

func denySeatbeltPathRules(action string, paths []string) []string {
	return denySeatbeltNormalizedPathRules(action, normalizeProfilePaths(paths))
}

func denySeatbeltNormalizedPathRules(action string, paths []string) []string {
	paths = dedupeStrings(paths)
	if len(paths) == 0 {
		return nil
	}
	out := make([]string, 0, len(paths)*2)
	for _, path := range paths {
		filters := []string{`(subpath "` + sandboxProfileString(path) + `")`}
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			filters = []string{`(literal "` + sandboxProfileString(path) + `")`}
		} else {
			filters = append(filters, `(literal "`+sandboxProfileString(path)+`")`)
		}
		for _, filter := range filters {
			out = append(out, "(deny "+action+" "+filter+")")
			if action == "file-read*" {
				out = append(out, "(deny file-write-unlink "+filter+")")
			}
		}
	}
	return out
}

func networkRuleForProfile(network NetworkPolicy) string {
	switch network.Mode {
	case NetworkAllow:
		return "(allow network*)"
	default:
		return "(deny network*)"
	}
}

func sandboxProfileString(value string) string {
	replacer := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\r", `\r`)
	return replacer.Replace(value)
}

func sandboxProfileRegex(value string) string {
	replacer := strings.NewReplacer(`"`, `\"`, "\n", `\n`, "\r", `\r`)
	return replacer.Replace(value)
}

func appendSeatbeltSubpathFilter(filters []string, root string) []string {
	root = strings.TrimSpace(root)
	if root == "" {
		return filters
	}
	return append(filters, `(subpath "`+sandboxProfileString(root)+`")`)
}

func macosPlatformReadRoots() []string {
	return []string{
		"/bin",
		"/sbin",
		"/Applications",
		"/Library/Apple/System/Library/Frameworks",
		"/Library/Apple/System/Library/PrivateFrameworks",
		"/Library/Apple/usr/lib",
		"/usr/bin",
		"/usr/sbin",
		"/usr/lib",
		"/usr/libexec",
		"/usr/share",
		"/usr/local",
		"/opt/homebrew",
		"/Library/Developer",
		"/etc",
		"/private/etc",
		"/var/db",
		"/private/var/db",
		"/System/Library",
		"/System/iOSSupport/System/Library/Frameworks",
		"/System/iOSSupport/System/Library/PrivateFrameworks",
		"/System/iOSSupport/System/Library/SubFrameworks",
		"/Library/Apple",
		"/Library/Preferences",
		"/dev",
	}
}

func seatbeltPlatformRuntimeRules() string {
	return strings.Join([]string{
		`(allow file-map-executable`,
		`  (subpath "/Library/Apple/System/Library/Frameworks")`,
		`  (subpath "/Library/Apple/System/Library/PrivateFrameworks")`,
		`  (subpath "/Library/Apple/usr/lib")`,
		`  (subpath "/System/Library/Extensions")`,
		`  (subpath "/System/Library/Frameworks")`,
		`  (subpath "/System/Library/PrivateFrameworks")`,
		`  (subpath "/System/Library/SubFrameworks")`,
		`  (subpath "/System/iOSSupport/System/Library/Frameworks")`,
		`  (subpath "/System/iOSSupport/System/Library/PrivateFrameworks")`,
		`  (subpath "/System/iOSSupport/System/Library/SubFrameworks")`,
		`  (subpath "/usr/lib")`,
		`  (subpath "/usr/local")`,
		`  (subpath "/opt/homebrew"))`,
		`(allow system-mac-syscall (mac-policy-name "vnguard"))`,
		`(allow system-mac-syscall (require-all (mac-policy-name "Sandbox") (mac-syscall-number 67)))`,
		`(allow file-read-metadata file-test-existence`,
		`  (literal "/etc")`,
		`  (literal "/tmp")`,
		`  (literal "/var")`,
		`  (literal "/private/etc/localtime"))`,
		`(allow file-read-metadata file-test-existence (path-ancestors "/System/Volumes/Data/private"))`,
		`(allow file-read-metadata file-test-existence (path-ancestors "/opt/homebrew") (path-ancestors "/usr/local"))`,
		`(allow file-read* file-test-existence (literal "/"))`,
		`(allow system-fsctl (fsctl-command FSIOC_CAS_BSDFLAGS))`,
		`(allow file-read* file-test-existence`,
		`  (literal "/dev/autofs_nowait")`,
		`  (literal "/dev/random")`,
		`  (literal "/dev/urandom")`,
		`  (literal "/private/etc/master.passwd")`,
		`  (literal "/private/etc/passwd")`,
		`  (literal "/private/etc/protocols")`,
		`  (literal "/private/etc/services"))`,
		`(allow file-read* file-test-existence file-write-data`,
		`  (literal "/dev/null")`,
		`  (literal "/dev/zero"))`,
		`(allow file-read-data file-test-existence file-write-data (subpath "/dev/fd"))`,
		`(allow file-read* file-test-existence file-write-data file-ioctl (literal "/dev/dtracehelper"))`,
		`(allow file-read* file-test-existence file-write* (subpath "/tmp"))`,
		`(allow file-read* file-write* (subpath "/private/tmp"))`,
		`(allow file-read* file-write* (subpath "/var/tmp"))`,
		`(allow file-read* file-write* (subpath "/private/var/tmp"))`,
		`(allow file-read* file-test-existence`,
		`  (literal "/System/Library/CoreServices")`,
		`  (literal "/System/Library/CoreServices/.SystemVersionPlatform.plist")`,
		`  (literal "/System/Library/CoreServices/SystemVersion.plist"))`,
		`(allow file-read-metadata (subpath "/var"))`,
		`(allow file-read-metadata (subpath "/private/var"))`,
		`(allow network-outbound (literal "/private/var/run/syslog"))`,
		`(allow ipc-posix-shm-read* (ipc-posix-name "apple.shm.notification_center"))`,
		`(allow file-read* (literal "/private/var/db/eligibilityd/eligibility.plist"))`,
		`(allow file-read* (extension "com.apple.app-sandbox.read"))`,
		`(allow file-read* file-write* (extension "com.apple.app-sandbox.read-write"))`,
	}, "\n")
}

func nonEmptyStrings(values []string) []string {
	out := values[:0]
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			out = append(out, value)
		}
	}
	return out
}

func regexpQuoteMeta(value string) string {
	replacer := strings.NewReplacer(
		`\`, `\\`,
		`.`, `\.`,
		`+`, `\+`,
		`*`, `\*`,
		`?`, `\?`,
		`(`, `\(`,
		`)`, `\)`,
		`|`, `\|`,
		`[`, `\[`,
		`]`, `\]`,
		`{`, `\{`,
		`}`, `\}`,
		`^`, `\^`,
		`$`, `\$`,
	)
	return replacer.Replace(value)
}

func scrubSensitiveEnvWithHeuristic(env []string, useRedactionHeuristic bool, additionalKeys ...string) []string {
	sensitiveKeys := []string{
		"COHERE_API_KEY",
		"PERPLEXITY_API_KEY",
		"ANYSCALE_API_KEY",
		"AZURE_OPENAI_API_KEY",
		"AWS_SECRET_ACCESS_KEY",
		"AWS_SESSION_TOKEN",
		"GITHUB_TOKEN",
		"GITLAB_TOKEN",
		"GH_TOKEN",
		"NPM_TOKEN",
		"NODE_AUTH_TOKEN",
		"OPENAI_API_KEY",
		"ANTHROPIC_API_KEY",
		"GEMINI_API_KEY",
		"GOOGLE_API_KEY",
		"DEEPSEEK_API_KEY",
		"XAI_API_KEY",
		"HUGGINGFACE_API_KEY",
		"AWS_ACCESS_KEY_ID",
		"GOOGLE_APPLICATION_CREDENTIALS",
		"QG_WEBSEARCH_API_KEY",
		"QG_DAEMON_REMOTE_TOKEN",
		"QG_NOTIFY_WEBHOOK_URL",
		"QG_DAEMON_REMOTE_TOKEN_FILE",
	}
	for _, descriptor := range providercatalog.All() {
		for _, key := range descriptor.AuthEnvVars {
			if key == "AWS_PROFILE" {
				continue
			}
			sensitiveKeys = append(sensitiveKeys, key)
		}
	}
	sensitiveKeys = append(sensitiveKeys, providercatalog.QGCredentialEnvVars()...)
	sensitiveKeys = append(sensitiveKeys, normalizeSensitiveEnvKeys(additionalKeys)...)

	out := make([]string, 0, len(env))
	for _, kv := range env {
		key, _, ok := strings.Cut(kv, "=")
		if !ok {
			out = append(out, kv)
			continue
		}
		drop := isDynamicSensitiveEnvKey(key) || (useRedactionHeuristic && redaction.IsSensitiveKey(key, redaction.Options{}))
		if !drop {
			for _, sensitive := range sensitiveKeys {
				if strings.EqualFold(key, sensitive) {
					drop = true
					break
				}
			}
		}
		if !drop {
			out = append(out, kv)
		}
	}
	return out
}

func normalizeSensitiveEnvKeys(keys []string) []string {
	out := make([]string, 0, len(keys))
	seen := make(map[string]struct{}, len(keys))
	for _, key := range keys {
		key = strings.TrimSpace(key)
		if name, _, found := strings.Cut(key, "="); found {
			key = strings.TrimSpace(name)
		}
		folded := strings.ToUpper(key)
		if key == "" {
			continue
		}
		if _, ok := seen[folded]; ok {
			continue
		}
		seen[folded] = struct{}{}
		out = append(out, key)
	}
	return out
}

func isDynamicSensitiveEnvKey(key string) bool {
	const (
		prefix = "QG_OAUTH_"
		suffix = "_CLIENT_SECRET"
	)
	key = strings.ToUpper(strings.TrimSpace(key))
	return strings.HasPrefix(key, prefix) &&
		strings.HasSuffix(key, suffix) &&
		len(key) > len(prefix)+len(suffix)
}

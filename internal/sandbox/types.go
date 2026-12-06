package sandbox

import (
	"fmt"
	"os"
	"strings"
)

const EnvSandboxed = "QG_SANDBOXED"

const EnvSandboxBackend = "QG_SANDBOX_BACKEND"

func IsAlreadySandboxed() bool {
	return os.Getenv(EnvSandboxed) == "1" && strings.TrimSpace(os.Getenv(EnvSandboxBackend)) != ""
}

type SideEffect string
type Permission string
type PermissionMode string
type PolicyMode string
type NetworkMode string
type Action string
type RiskLevel string
type BlockCode string
type GrantDecision string
type BackendName string
type BackendSupportLevel string
type CapabilityStatus string
type EnforcementLevel string

const (
	SideEffectRead           SideEffect = "read"
	SideEffectWrite          SideEffect = "write"
	SideEffectShell          SideEffect = "shell"
	SideEffectNetwork        SideEffect = "network"
	SideEffectLocalControl   SideEffect = "local_control"
	SideEffectLocalBrowser   SideEffect = "local_browser"
	SideEffectLocalDesktop   SideEffect = "local_desktop"
	SideEffectLocalTerminal  SideEffect = "local_terminal"
	SideEffectOutOfWorkspace SideEffect = "out_of_workspace"
	SideEffectNone           SideEffect = "none"
)

const (
	PermissionAllow  Permission = "allow"
	PermissionPrompt Permission = "prompt"
	PermissionDeny   Permission = "deny"
)

const (
	PermissionModeAuto PermissionMode = "auto"
	PermissionModeAsk  PermissionMode = "ask"
	PermissionUnsafe   PermissionMode = "unsafe"
)

const (
	ModeDisabled PolicyMode = "disabled"
	ModeEnforce  PolicyMode = "enforce"
)

const (
	NetworkDeny  NetworkMode = "deny"
	NetworkAllow NetworkMode = "allow"
)

const (
	ActionAllow  Action = "allow"
	ActionPrompt Action = "prompt"
	ActionDeny   Action = "deny"
)

const (
	RiskLow      RiskLevel = "low"
	RiskMedium   RiskLevel = "medium"
	RiskHigh     RiskLevel = "high"
	RiskCritical RiskLevel = "critical"
)

const (
	BlockContextCanceled    BlockCode = "context_canceled"
	BlockDeniedPermission   BlockCode = "denied_permission"
	BlockOutsideWorkspace   BlockCode = "outside_workspace"
	BlockSymlinkTraversal   BlockCode = "symlink_traversal"
	BlockNetwork            BlockCode = "network"
	BlockDestructiveCommand BlockCode = "destructive_command"
	BlockPersistentDeny     BlockCode = "persistent_deny"
	BlockDenied             BlockCode = "denied"
)

const ReasonNetworkBlocked = "network access requires approval"
const ReasonEscalatedSandboxRequired = "unsandboxed shell command requires approval"

const (
	GrantAllow GrantDecision = "allow"
	GrantDeny  GrantDecision = "deny"
)

const (
	BackendNone                   BackendName = "none"
	BackendMacOSSeatbelt          BackendName = "macos-seatbelt"
	BackendLinuxBwrap             BackendName = "linux-bwrap"
	BackendLinuxLandlock          BackendName = "linux-landlock"
	BackendWindowsRestrictedToken BackendName = "windows-restricted-token"
	BackendWindowsElevated        BackendName = "windows-elevated"
	BackendUnavailable            BackendName = "unavailable"
	BackendWSL                    BackendName = "wsl"
)

const (
	BackendSupportNative      BackendSupportLevel = "native"
	BackendSupportUnavailable BackendSupportLevel = "unavailable"
)

const (
	CapabilityNative      CapabilityStatus = "native"
	CapabilityPreflight   CapabilityStatus = "preflight"
	CapabilityUnavailable CapabilityStatus = "unavailable"
	CapabilityDisabled    CapabilityStatus = "disabled"
)

const (
	EnforcementNative     EnforcementLevel = "native"
	EnforcementUnelevated EnforcementLevel = "unelevated"
	EnforcementDegraded   EnforcementLevel = "degraded"
	EnforcementDisabled   EnforcementLevel = "disabled"
)

type Policy struct {
	Mode             PolicyMode  `json:"mode"`
	Network          NetworkMode `json:"network"`
	EnforceWorkspace bool        `json:"enforceWorkspace"`
	BlockUnixSockets bool        `json:"blockUnixSockets,omitempty"`
	MonitorDenials   bool        `json:"monitorDenials,omitempty"`
	AllowRead        []string    `json:"allowRead,omitempty"`
	DenyRead         []string    `json:"denyRead,omitempty"`
	AllowWrite       []string    `json:"allowWrite,omitempty"`
	DenyWrite        []string    `json:"denyWrite,omitempty"`
}

type Request struct {
	WorkspaceRoot     string         `json:"workspaceRoot,omitempty"`
	ToolName          string         `json:"toolName"`
	SideEffect        SideEffect     `json:"sideEffect"`
	Permission        Permission     `json:"permission"`
	PermissionGranted bool           `json:"permissionGranted,omitempty"`
	PermissionMode    PermissionMode `json:"permissionMode"`
	Args              map[string]any `json:"args,omitempty"`
	Reason            string         `json:"reason,omitempty"`
}

type Decision struct {
	Action       Action `json:"action"`
	Reason       string `json:"reason,omitempty"`
	Risk         Risk   `json:"risk"`
	GrantMatched bool   `json:"grantMatched,omitempty"`
	Grant        *Grant `json:"grant,omitempty"`
	Block        *Block `json:"block,omitempty"`
	AutoAllowed  bool   `json:"autoAllowed,omitempty"`
}

type Risk struct {
	Level      RiskLevel `json:"level"`
	Categories []string  `json:"categories,omitempty"`
	Reason     string    `json:"reason,omitempty"`
}

type Block struct {
	Code        BlockCode `json:"code"`
	ToolName    string    `json:"toolName,omitempty"`
	Action      Action    `json:"action"`
	Risk        Risk      `json:"risk"`
	Path        string    `json:"path,omitempty"`
	Reason      string    `json:"reason"`
	Recoverable bool      `json:"recoverable"`
}

func (block Block) Error() string {
	if block.Path != "" {
		return fmt.Sprintf("Sandbox block [%s] for %s at %s: %s", block.Code, block.ToolName, block.Path, block.Reason)
	}
	return fmt.Sprintf("Sandbox block [%s] for %s: %s", block.Code, block.ToolName, block.Reason)
}

func (decision Decision) ErrorString() string {
	if decision.Block != nil {
		return decision.Block.Error()
	}
	if decision.Reason != "" {
		return "Sandbox decision: " + decision.Reason
	}
	return "Sandbox decision denied."
}

func DefaultPolicy() Policy {
	return Policy{
		Mode:             ModeEnforce,
		Network:          NetworkDeny,
		EnforceWorkspace: true,
	}
}

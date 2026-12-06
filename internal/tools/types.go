package tools

import (
	"context"

	"github.com/quebragalho-dev/quebragalho-cli/internal/execution"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
	"github.com/quebragalho-dev/quebragalho-cli/internal/sandbox"
)

type SideEffect string
type Permission string
type Status string
type SandboxPermissionOverride string

const (
	SideEffectNone           SideEffect = "none"
	SideEffectRead           SideEffect = "read"
	SideEffectWrite          SideEffect = "write"
	SideEffectShell          SideEffect = "shell"
	SideEffectNetwork        SideEffect = "network"
	SideEffectLocalControl   SideEffect = "local_control"
	SideEffectLocalBrowser   SideEffect = "local_browser"
	SideEffectLocalDesktop   SideEffect = "local_desktop"
	SideEffectLocalTerminal  SideEffect = "local_terminal"
	SideEffectOutOfWorkspace SideEffect = "out_of_workspace"
)

const (
	PermissionAllow  Permission = "allow"
	PermissionPrompt Permission = "prompt"
	PermissionDeny   Permission = "deny"
)

const (
	StatusOK    Status = "ok"
	StatusError Status = "error"
)

const (
	SandboxPermissionsUseDefault                SandboxPermissionOverride = "use_default"
	SandboxPermissionsRequireEscalated          SandboxPermissionOverride = "require_escalated"
	SandboxPermissionsWithAdditionalPermissions SandboxPermissionOverride = "with_additional_permissions"
)

const (
	SandboxLikelyDeniedMeta  = "sandbox_likely_denied"
	SandboxDenialKindMeta    = "sandbox_denial_kind"
	SandboxDenialReasonMeta  = "sandbox_denial_reason"
	SandboxDenialKeywordMeta = "sandbox_denial_keyword"
)

const (
	SandboxDenialKindSandbox = "sandbox"
	SandboxDenialKindNetwork = "network"
)

const GenerateImageToolName = "generate_image"

const GenerateVideoToolName = "generate_video"

const (
	MediaPathMetaKey    = "media_path"
	MediaModelMetaKey   = "media_model"
	MediaCostBRLMetaKey = "media_cost_brl"
)

type Safety struct {
	SideEffect      SideEffect
	Permission      Permission
	Reason          string
	AdvertiseInAuto bool
}

type Schema struct {
	Type                 string                    `json:"type"`
	Properties           map[string]PropertySchema `json:"properties,omitempty"`
	Required             []string                  `json:"required,omitempty"`
	AdditionalProperties bool                      `json:"additionalProperties"`
}

type PropertySchema struct {
	Type        string                    `json:"type"`
	Description string                    `json:"description,omitempty"`
	Enum        []string                  `json:"enum,omitempty"`
	Default     any                       `json:"default,omitempty"`
	Items       *PropertySchema           `json:"items,omitempty"`
	Minimum     *int                      `json:"minimum,omitempty"`
	Maximum     *int                      `json:"maximum,omitempty"`
	MinLength   *int                      `json:"minLength,omitempty"`
	MaxLength   *int                      `json:"maxLength,omitempty"`
	MinItems    *int                      `json:"minItems,omitempty"`
	Properties  map[string]PropertySchema `json:"properties,omitempty"`
	Required    []string                  `json:"required,omitempty"`
}

type Result struct {
	Status           Status
	Output           string
	Truncated        bool
	Meta             map[string]string
	SandboxDecision  *sandbox.Decision  `json:"-"`
	ExecutionRequest *execution.Request `json:"-"`
	ExecutionOutcome *execution.Outcome `json:"-"`
	// Images are pictures the tool is handing the model — a screenshot it just
	// captured, a file it was asked to look at. Text-only tools leave it nil.
	//
	// They are NOT delivered on this result's own tool-result message. Every
	// provider drops images there: Anthropic maps a tool result to a tool_result
	// block whose content is a string, Gemini to a functionResponse, and OpenAI
	// guards its image content-parts to the user role. The agent loop therefore
	// emits them as a following user message, which is also the only shape that
	// keeps one tool result per tool call.
	Images []qgruntime.ImageBlock `json:"-"`
	// tool-execution boundary.
	Redacted               bool
	ChangedFiles           []string
	FileDiffs              []FileDiff
	ChangeSummaries        []execution.Change
	Display                Display
	Outcome                ToolOutcome
	pendingFileObservation *pendingFileObservation
}

type ToolOutcome struct {
	ModelView   string
	HumanView   Display
	Artifact    *ToolArtifact
	Diagnostics OutcomeDiagnostics
	finalized   bool
}

func (outcome ToolOutcome) Finalized() bool {
	return outcome.finalized
}

type ToolArtifact struct {
	Path               string
	CompleteAtBoundary bool
}

type OutcomeDiagnostics struct {
	Category                string
	OriginalBytes           int
	ModelBytes              int
	EstimatedOriginalTokens int
	EstimatedModelTokens    int
	Truncated               bool
	Redacted                bool
	Reason                  string
}

func (result Result) ModelOutput() string {
	if result.Outcome.finalized {
		return result.Outcome.ModelView
	}
	return result.Output
}

func (result Result) HumanDisplay() Display {
	if result.Outcome.finalized {
		return result.Outcome.HumanView
	}
	return result.Display
}

type Display struct {
	Summary string
	Kind    string // e.g. file, diff, search, shell
	Preview string
}

type Tool interface {
	Name() string
	Description() string
	Parameters() Schema
	Safety() Safety
	Run(ctx context.Context, args map[string]any) Result
}

// IsBuiltInApplyPatch reports whether tool is QG's scoped patch tool. The
// marker method is package-private so external and MCP tools cannot claim this
// identity merely by sharing the public name "apply_patch".
func IsBuiltInApplyPatch(tool Tool) bool {
	_, ok := tool.(interface{ isBuiltInApplyPatch() })
	return ok
}

type ArgsPermissioner interface {
	PermissionForArgs(args map[string]any) Permission
}

type PrePermissionRejecter interface {
	RejectBeforePermission(args map[string]any) (Result, bool)
}

type baseTool struct {
	name         string
	description  string
	parameters   Schema
	safety       Safety
	capabilities ToolCapabilities // zero value = EffectUnknown, not thread-safe
	deferred     bool
}

func (tool baseTool) Name() string {
	return tool.name
}

func (tool baseTool) Description() string {
	return tool.description
}

func (tool baseTool) Parameters() Schema {
	return tool.parameters
}

func (tool baseTool) Safety() Safety {
	return tool.safety
}

func (tool baseTool) Deferred() bool {
	return tool.deferred
}

func okResult(output string) Result {
	return Result{Status: StatusOK, Output: output}
}

func errorResult(output string) Result {
	return Result{Status: StatusError, Output: output}
}

func readOnlySafety(reason string) Safety {
	return Safety{
		SideEffect: SideEffectRead,
		Permission: PermissionAllow,
		Reason:     reason,
	}
}

func promptSafety(sideEffect SideEffect, reason string) Safety {
	return Safety{
		SideEffect: sideEffect,
		Permission: PermissionPrompt,
		Reason:     reason,
	}
}

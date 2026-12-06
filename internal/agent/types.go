package agent

import (
	"context"
	"strings"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/execution"
	"github.com/quebragalho-dev/quebragalho-cli/internal/hooks"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
	"github.com/quebragalho-dev/quebragalho-cli/internal/sandbox"
	"github.com/quebragalho-dev/quebragalho-cli/internal/streamjson"
	"github.com/quebragalho-dev/quebragalho-cli/internal/tools"
	"github.com/quebragalho-dev/quebragalho-cli/internal/trace"
	"github.com/quebragalho-dev/quebragalho-cli/internal/yieldnow"
)

type Message = qgruntime.Message
type Provider = qgruntime.Provider
type ToolCall = qgruntime.ToolCall
type Usage = qgruntime.Usage

type PermissionMode string
type PermissionAction string
type PermissionDecisionAction string

const (
	PermissionModeAuto       PermissionMode = "auto"
	PermissionModeAsk        PermissionMode = "ask"
	PermissionModeUnsafe     PermissionMode = "unsafe"
	PermissionModeSpecDraft  PermissionMode = "spec-draft"
	PermissionModePlan       PermissionMode = "plan"
	PermissionModeMemberAuto PermissionMode = "member-auto"
)

type StopReason string

const (
	StopReasonSpecReviewRequired StopReason = "spec_review_required"
)

const (
	PermissionActionAllow  PermissionAction = "allow"
	PermissionActionPrompt PermissionAction = "prompt"
	PermissionActionDeny   PermissionAction = "deny"
	PermissionActionCancel PermissionAction = "cancel"
)

const (
	PermissionDecisionAllow             PermissionDecisionAction = "allow"
	PermissionDecisionAllowStrict       PermissionDecisionAction = "allow_with_strict_auto_review"
	PermissionDecisionAllowForSession   PermissionDecisionAction = "allow_for_session"
	PermissionDecisionAllowPrefix       PermissionDecisionAction = "allow_prefix_for_session"
	PermissionDecisionAlwaysAllowPrefix PermissionDecisionAction = "always_allow_prefix"
	PermissionDecisionDeny              PermissionDecisionAction = "deny"
	PermissionDecisionAlwaysAllow       PermissionDecisionAction = "always_allow"
	PermissionDecisionCancel            PermissionDecisionAction = "cancel"
)

const ReasonShellNeedsUnsandboxed = "This command needs to run outside the sandbox."

func DisplayPermissionReason(reason string) string {
	reason = strings.TrimSpace(reason)
	if path, ok := strings.CutPrefix(reason, "Reading "); ok {
		if path, ok := strings.CutSuffix(path, " requires access outside the workspace."); ok {
			return "Ler " + path + " exige acesso fora da pasta de trabalho."
		}
	}
	if path, ok := strings.CutPrefix(reason, "Writing to "); ok {
		if path, ok := strings.CutSuffix(path, " requires access outside the workspace. Use /add-dir or --add-dir to allow writes there."); ok {
			return "Escrever em " + path + " exige acesso fora da pasta de trabalho. Use /add-dir ou --add-dir para permitir escrita lá."
		}
	}
	switch reason {
	case "network access requires approval":
		return "O acesso à rede precisa de aprovação."
	case sandbox.ReasonEscalatedSandboxRequired, ReasonShellNeedsUnsandboxed:
		return "Este comando precisa rodar fora do ambiente isolado."
	case "sandbox output is limited to the sandbox PID namespace; host/global state requires approval":
		return "O ambiente isolado esconde o estado global do sistema, então este comando precisa rodar fora dele."
	case "workspace write is allowed":
		return "A escrita na pasta de trabalho é permitida."
	case "destructive shell command requires approval":
		return "Comando destrutivo precisa de aprovação."
	case "The agent is requesting additional permissions.":
		return "O agente está pedindo permissões adicionais."
	case "tool requires approval before execution":
		return "Ferramenta precisa de aprovação prévia."
	case "cancelled in TUI":
		return "cancelado na TUI"
	case "run superseded":
		return "execução substituída"
	case "permission prompt unavailable":
		return "pedido indisponível"
	case "run cancelled":
		return "execução cancelada"
	case "blocked by a beforeTool hook":
		return "bloqueado pelo hook beforeTool"
	default:
		return reason
	}
}

type ToolResult struct {
	ToolCallID      string
	Name            string
	Status          tools.Status
	Output          string
	Truncated       bool
	Meta            map[string]string
	Images          []qgruntime.ImageBlock
	Redacted        bool
	ChangedFiles    []string
	FileDiffs       []tools.FileDiff
	ChangeSummaries []execution.Change
	Display         tools.Display
	Outcome         tools.ToolOutcome
	DenialReason    DenialCategory
	Risk            sandbox.Risk
	LoadedTools     []string
	RequestedModel  string
	HumanAnswer     string
}

const (
	MediaKindImage = "image"
	MediaKindVideo = "video"
)

type MediaModel struct {
	ID                string
	DisplayNames      []string
	Kind              string
	Price1KBRL        string
	PricePerSecondBRL string
}

func (result ToolResult) ModelOutput() string {
	if result.Outcome.Finalized() {
		return result.Outcome.ModelView
	}
	return result.Output
}

func (result ToolResult) HumanDisplay() tools.Display {
	if result.Outcome.Finalized() {
		return result.Outcome.HumanView
	}
	return result.Display
}

type DenialCategory string

const (
	DenialNone             DenialCategory = ""
	DenialFiltered         DenialCategory = "filtered"          // tool not enabled for this run
	DenialPermissionDenied DenialCategory = "permission_denied" // approval declined
	DenialApprovalCanceled DenialCategory = "approval_canceled" // approval canceled and run aborted
	DenialSandboxBlock     DenialCategory = "sandbox_block"     // blocked by the sandbox
	DenialHookBlocked      DenialCategory = "hook_blocked"      // vetoed by a beforeTool hook
)

type PermissionRequest struct {
	ToolCallID              string                     `json:"toolCallId"`
	ToolName                string                     `json:"name"`
	Action                  PermissionAction           `json:"action"`
	Permission              string                     `json:"permission"`
	PermissionMode          PermissionMode             `json:"permissionMode"`
	Autonomy                string                     `json:"autonomy,omitempty"`
	SideEffect              string                     `json:"sideEffect"`
	Reason                  string                     `json:"reason,omitempty"`
	Scope                   string                     `json:"scope,omitempty"`
	Risk                    sandbox.Risk               `json:"risk"`
	Args                    map[string]any             `json:"args,omitempty"`
	Block                   *sandbox.Block             `json:"block,omitempty"`
	GrantMatched            bool                       `json:"grantMatched,omitempty"`
	Grant                   *sandbox.Grant             `json:"grant,omitempty"`
	CommandPrefix           []string                   `json:"commandPrefix,omitempty"`
	AvailableDecisions      []PermissionDecisionAction `json:"availableDecisions,omitempty"`
	PrefixApprovalEscalates bool                       `json:"prefixApprovalEscalates,omitempty"`
}

type PermissionDecision struct {
	Action PermissionDecisionAction `json:"action"`
	Reason string                   `json:"reason,omitempty"`
}

type PermissionEvent struct {
	ToolCallID        string                   `json:"toolCallId"`
	ToolName          string                   `json:"name"`
	Action            PermissionAction         `json:"action"`
	DecisionAction    PermissionDecisionAction `json:"decisionAction,omitempty"`
	Permission        string                   `json:"permission"`
	PermissionGranted bool                     `json:"permissionGranted,omitempty"`
	PermissionMode    PermissionMode           `json:"permissionMode"`
	Autonomy          string                   `json:"autonomy,omitempty"`
	SideEffect        string                   `json:"sideEffect"`
	Reason            string                   `json:"reason,omitempty"`
	Scope             string                   `json:"scope,omitempty"`
	DecisionReason    string                   `json:"decisionReason,omitempty"`
	Risk              sandbox.Risk             `json:"risk"`
	Block             *sandbox.Block           `json:"block,omitempty"`
	GrantMatched      bool                     `json:"grantMatched,omitempty"`
	Grant             *sandbox.Grant           `json:"grant,omitempty"`
	CommandPrefix     []string                 `json:"commandPrefix,omitempty"`
}

type AskUserQuestion struct {
	Question           string   `json:"question"`
	Header             string   `json:"header,omitempty"`
	Options            []string `json:"options,omitempty"`
	OptionDescriptions []string `json:"optionDescriptions,omitempty"`
	Recommended        string   `json:"recommended,omitempty"`
	MultiSelect        bool     `json:"multiSelect,omitempty"`
}

type AskUserRequest struct {
	ToolCallID string            `json:"toolCallId"`
	Header     string            `json:"header,omitempty"`
	Questions  []AskUserQuestion `json:"questions"`
}

type AskUserResponse struct {
	Answers []string `json:"answers"`
	Human   bool     `json:"human,omitempty"`
}

type SpecialistInfo struct {
	Name      string
	WhenToUse string
}

type SkillInfo struct {
	Name         string
	Description  string
	Environments []string
}

type Options struct {
	MaxTurns               int
	DeferThreshold         int
	Specialists            []SpecialistInfo
	Skills                 []SkillInfo
	SessionID              string
	CallingSessionID       string
	CallingToolUseID       string
	Tag                    string
	Depth                  int
	SessionTitle           string
	ProviderName           string
	Model                  string
	ReasoningEffort        string
	Cwd                    string
	SystemPrompt           string
	TransientSystemPrompt  string
	ResponseStyle          string
	Images                 []qgruntime.ImageBlock
	Continuation           []Message
	LoadedDeferredTools    []string
	ExtraUserMessages      []Message
	HumanPrompt            string
	MediaModels            []MediaModel
	InterleaveMessages     func() []Message
	SystemInterleave       func() []Message
	BetweenTurns           func(ctx context.Context)
	YieldNow               *yieldnow.Signal
	ContextWindow          int
	AutoCompactLimit       int
	CompactionPreserveLast int
	Summarizer             func(ctx context.Context, mainModelID string) (Provider, error)
	ContextWindowFor       func(modelID string) int
	Registry               *tools.Registry
	PermissionMode         PermissionMode
	Autonomy               string
	Sandbox                *sandbox.Engine
	FileTracker            *tools.FileTracker
	Hooks                  *hooks.Dispatcher
	EnabledTools           []string
	DisabledTools          []string
	OnText                 func(string)
	OnReasoning            func(string)
	OnToolCall             func(ToolCall)
	OnToolCallStart        func(id, name string)
	OnToolCallDelta        func(id, fragment string)
	OnPermissionRequest    func(context.Context, PermissionRequest) (PermissionDecision, error)
	OnPermission           func(PermissionEvent)
	OnAskUser              func(context.Context, AskUserRequest) (AskUserResponse, error)
	OnToolResult           func(ToolResult)
	OnUsage                func(Usage)
	OnUsageProgress        func(Usage)
	OnStepMessages         func(messages []qgruntime.Message, loaded []string)
	OnToolProgress         func(toolCallID string, event streamjson.Event)
	OnContext              func(ContextBreakdown)
	OnCompaction           func()
	InitialCachePrefix     CachePrefixSnapshot
	ModelSwitcher          func(ctx context.Context, modelID string) (Provider, error)
	TurnSessionProvider    qgruntime.TurnSessionProvider
	ModelSessionSwitcher   func(ctx context.Context, modelID string) (qgruntime.TurnSessionProvider, error)
	Trace                  *trace.Recorder
	SelfCorrect            *SelfCorrector
	FileDiagnostics        func(ctx context.Context, absPath string) string

	RequireCompletionSignal bool

	RetrySleep  func(ctx context.Context, d time.Duration) error
	OnRetryWait func(RetryWaitInfo)

	runPermissions *permissionRunState
}

type Result struct {
	FinalAnswer         string
	Turns               int
	Messages            []Message
	LoadedDeferredTools []string
	StopReason          StopReason
	FinishReason        string
	Incomplete          bool
	IncompleteReason    string
}

func (result Result) TruncationNotice() string {
	switch result.FinishReason {
	case qgruntime.FinishReasonLength:
		return "Response was cut off at the output token limit and may be incomplete. " +
			"Raise the model's max output tokens or ask qg to continue."
	case qgruntime.FinishReasonContentFilter:
		return "Response was withheld or cut off by the provider's content filter and may be incomplete."
	case "":
		return ""
	default:
		return "Response ended early (" + result.FinishReason + ") and may be incomplete."
	}
}

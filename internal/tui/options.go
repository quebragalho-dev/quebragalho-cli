package tui

import (
	"context"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/quebragalho-dev/quebragalho-cli/internal/agent"
	"github.com/quebragalho-dev/quebragalho-cli/internal/config"
	"github.com/quebragalho-dev/quebragalho-cli/internal/mcp"
	"github.com/quebragalho-dev/quebragalho-cli/internal/mediajobs"
	"github.com/quebragalho-dev/quebragalho-cli/internal/modelregistry"
	"github.com/quebragalho-dev/quebragalho-cli/internal/peermsg"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providerhealth"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providermodeldiscovery"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
	"github.com/quebragalho-dev/quebragalho-cli/internal/sandbox"
	"github.com/quebragalho-dev/quebragalho-cli/internal/sessions"
	"github.com/quebragalho-dev/quebragalho-cli/internal/skills"
	"github.com/quebragalho-dev/quebragalho-cli/internal/tools"
	"github.com/quebragalho-dev/quebragalho-cli/internal/updatenotice"
	"github.com/quebragalho-dev/quebragalho-cli/internal/usage"
)

// LogoutSummary is the user-facing result of a /logout.
type LogoutSummary struct{ Message string }

// Options configures the reusable QG terminal UI shell.
type Options struct {
	// Logout clears saved QG credentials for /logout; nil disables the command.
	Logout func() (LogoutSummary, error)

	// ResumeSessionID resumes this session on startup (qg --continue/--resume
	// with an id). Empty starts fresh. Validated by the CLI before launch.
	ResumeSessionID string
	// ShowResumePicker opens the /resume session picker on startup
	// (qg --resume without an id).
	ShowResumePicker bool
	// ResumeSessionLock is a presence lease the CLI already acquired for
	// ResumeSessionID (same process, so the TUI must adopt it instead of
	// acquiring again — a second open of the same lock file conflicts).
	ResumeSessionLock *sessions.SessionLock

	Cwd                  string
	Version              string // CLI build version, shown on the home screen; empty hides it
	UserConfigPath       string
	DoctorUserConfigPath string
	ProjectConfigPath    string
	ProviderName         string
	ModelName            string
	ResumeKeepsFlagModel bool
	ProviderProfile      config.ProviderProfile
	SavedProviders       []config.ProviderProfile // all configured providers, for the /model multi-provider list
	FavoriteModels       []string
	RecentModels         []config.RecentModelEntry
	RecapsEnabled        bool
	LocalControl         config.LocalControlConfig
	// CompactionModel is the resolved preferences.compactionModel value; see
	// providers.CompactionModelID for how it combines with the env override
	// (no curated default: empty means the main model).
	CompactionModel string
	// AutoCompactLimit is the resolved preferences.autoCompactLimit value; 0
	// means automatic, > 0 a limit in tokens, < 0 proactive compaction off.
	AutoCompactLimit int
	// StatusLine carries resolved.Preferences-independent TUI customization:
	// user layout plus command, optionally with project layout underneath.
	// Zero renders the built-in line byte for byte.
	StatusLine config.StatusLineConfig
	// StatusLineWarning surfaces a non-fatal statusline config notice (e.g. a
	// project command that was ignored) once at startup. "" shows nothing.
	StatusLineWarning string
	// SandboxWarning surfaces the one-time session warning shown when the
	// sandbox is enabled but the native backend is unavailable (commands run
	// without native isolation). "" shows nothing. Rendered once at startup
	// as a system message, above the fold with the welcome row.
	SandboxWarning              string
	Provider                    qgruntime.Provider
	NewProvider                 func(config.ProviderProfile) (qgruntime.Provider, error)
	NewTurnSessionProvider      func(config.ProviderProfile, qgruntime.Provider) qgruntime.TurnSessionProvider
	ProbeProviderHealth         func(context.Context, providerhealth.Options) providerhealth.Result
	DiscoverProviderModels      func(context.Context, config.ProviderProfile) ([]providermodeldiscovery.Model, error)
	RuntimeMessageSink          func(tea.Msg)
	PrepareRunCompletionWarning func()
	RunCompletionWarning        func() string
	Registry                    *tools.Registry
	// MediaCatalog is the asynchronously-filled image-model catalog for the
	// explicit-model gate. The CLI publishes into it after startup when the
	// gateway answers; until then the gate fails closed. Read per run, never
	// snapshotted, so a fetch that lands mid-session applies at once.
	MediaCatalog *agent.MediaCatalog
	// VideoJobs tracks asynchronous video generations (mediajobs.Tracker).
	// The TUI forwards its events to program.Send, shows progress in the
	// footer, and persists milestones to the session. Nil when video is
	// unavailable (no tracker wired); every video surface checks for nil.
	VideoJobs *mediajobs.Tracker
	// AwaitToolReadiness gives prompt-critical integration startup a bounded
	// chance to publish its tools before this turn snapshots the registry. The
	// wait runs inside the asynchronous agent command, so the TUI stays usable.
	AwaitToolReadiness func(context.Context)
	SessionStore       *sessions.Store
	SandboxStore       *sandbox.GrantStore
	MCPConfig          config.MCPConfig
	MCPPermissionStore *mcp.PermissionStore
	MCPTokenStore      *mcp.TokenStore
	// MCPSkipped maps server name to the startup failure reason, so the MCP
	// manager shows why a configured server has no tools.
	MCPSkipped map[string]string
	// MCPStatus, when set, reports the live MCP server states for /mcp,
	// including servers the startup snapshot missed (e.g. optional defaults
	// that settled later). It is consulted every time the MCP view refreshes.
	MCPStatus func() []mcp.ServerStatus
	// MCPReconnect reconnects one MCP server on the live session runtime,
	// backing the /mcp manager's reconnect action. Nil keeps the check
	// command as the reconnect path.
	MCPReconnect        func(ctx context.Context, server string) error
	MCPCommand          func(context.Context, []string) MCPCommandResult
	SandboxSetupCommand func(context.Context) SandboxSetupCommandResult
	UsageTracker        *usage.Tracker
	SessionCompactor    SessionCompactor
	PrService           *PrService
	PeerService         *peermsg.Service

	AgentOptions agent.Options
	// LoadSkills returns the installed skills (default skills dir merged with any
	// plugin skill roots), bodies included, for /skills and direct /<skill-name>
	// invocation. Called lazily per use so newly installed skills are picked up
	// without a restart. Nil means the session has no skills wiring (skills stay
	// model-pulled via the skill tool only).
	LoadSkills func() []skills.Skill
	// AllowEscalation opts this session into mid-run model escalation, set from
	// --allow-escalation. It wires the model switchers onto every turn's options;
	// the escalate_model tool itself is registered by the caller on the same flag.
	// Both halves are required: the tool without the switchers is inert, and the
	// switchers without the tool are unreachable.
	AllowEscalation bool
	PermissionMode  agent.PermissionMode
	ReasoningEffort modelregistry.ReasoningEffort
	ResponseStyle   string
	// Theme is the operator's palette preference: "auto" (default), a built-in
	// ("dark"/"light"), or a registered color theme. Set from the --theme flag;
	// falls back to QG_THEME, then the persisted SavedTheme, then auto.
	Theme string
	// SavedTheme is the theme persisted in user config (Preferences.Theme). Applied
	// at startup below --theme and QG_THEME, so a /theme choice survives restart.
	SavedTheme string
	// SavedResponseStyle is the reply style persisted in user config
	// (Preferences.ResponseStyle). Applied at startup below an explicit
	// ResponseStyle, so a /style choice survives restart. Empty or unknown
	// values fall back to concise.
	SavedResponseStyle string
	// UpdateNotice configures the quiet footer notice about a new release:
	// current version, detected install method, env, and npm endpoint. Nil
	// disables the check and the notice.
	UpdateNotice *updatenotice.Config
	// UpdateNoticeStateFile is the stored-state path the footer check reads
	// and merges into. Only used when UpdateNotice is set.
	UpdateNoticeStateFile string
	UserAgent             string

	// Notify configures completion / awaiting-input notifications.
	Notify config.NotifyConfig

	// KeyBindings configures remappable TUI keybindings. An empty/qg
	// KeyBindingsConfig means "use built-in defaults" for each action.
	KeyBindings config.KeyBindingsConfig

	// STT configures speech-to-text dictation (§ docs/dictation.md).
	STT config.STTConfig
	// BuildDictationTranscriber constructs the transcriber for the current STT
	// config. It lives in the CLI layer because it resolves provider API keys
	// (credstore + env) and base URLs; the TUI only calls it when a recording
	// starts. preferStreaming asks for the streaming backend; the returned
	// `streaming` bool reports whether streaming is actually available (false
	// falls the caller back to the batch pipeline). Nil disables dictation (the
	// keybinding shows a "not configured" hint). cfg is passed each call (not
	// captured) so a mid-session config change — e.g. the auto-download writing
	// localModelPath — takes effect on the next recording.
	BuildDictationTranscriber func(cfg config.STTConfig, preferStreaming bool) (t Transcriber, streaming bool, err error)

	// STTDownloadRoot is where the auto-download stores the sherpa-onnx engine
	// and model (e.g. ~/.config/qg/stt). Empty disables auto-download (the F9
	// setup message then only points at manual setup / cloud providers).
	STTDownloadRoot string

	// STTKeyStatus reports whether an API key is already resolvable for a cloud
	// STT provider ("groq"/"openai"/"deepgram"). Nil disables the inline key
	// prompt (dictation then just shows the "run qg auth" setup error).
	STTKeyStatus func(provider string) bool
	// SaveSTTKey stores an API key for a cloud STT provider in the credential
	// store, so the inline prompt can capture and persist it.
	SaveSTTKey func(provider, key string) error

	// AltScreen tells the model it is running inside Bubble Tea's alternate
	// screen. Run sets this for the interactive app; tests can leave it false
	// to exercise the native scrollback renderer.
	AltScreen bool

	// Setup configures the first-run/setup takeover. It is shown before the
	// normal chat surface when Visible is true.
	Setup SetupOptions
}

type MCPCommandResult struct {
	Config   config.MCPConfig
	Output   string
	Error    string
	ExitCode int
}

type SandboxSetupCommandResult struct {
	Output   string
	Error    string
	ExitCode int
}

// SetupOptions configures the guided first-run provider setup takeover.
type SetupOptions struct {
	Visible    bool
	Required   bool
	ConfigPath string
	Providers  []SetupProviderOption
	// ValidateAPIKey checks the pasted key against GET /v1/models before the
	// wizard leaves the credential screen. nil skips validation (fixtures wired
	// without a gateway).
	ValidateAPIKey func(context.Context, string) error
	Save           func(SetupSelection) (SetupResult, error)
	// DeviceStart requests a device-flow code for browser login; the opaque
	// value is handed back to DeviceWait unchanged. nil keeps the credential
	// screen paste-key only.
	DeviceStart func(context.Context) (DeviceAuth, any, error)
	// DeviceWait polls until the browser approval yields the account API key.
	DeviceWait func(context.Context, any) (string, error)
	// OpenBrowser opens the approval URL; failure only shows a hint.
	OpenBrowser func(context.Context, string) error
}

// DeviceAuth is what the credential screen shows while a browser login waits.
type DeviceAuth struct {
	UserCode, VerificationURI, VerificationURIComplete string
	ExpiresAt                                          time.Time
}

// SetupProviderOption is one provider choice offered by the setup takeover.
type SetupProviderOption struct {
	ID           string
	Name         string
	DefaultModel string
	EnvVar       string
	RequiresAuth bool
	Local        bool
	Recommended  bool
}

// SetupSelection is the user's setup choice.
type SetupSelection struct {
	CatalogID string
	Name      string
	BaseURL   string
	Model     string
	APIKey    string
}

// SetupResult describes a completed setup write.
type SetupResult struct {
	ConfigPath string
	Provider   config.ProviderProfile
	// KeyStoreFallback reports that the credential store was unavailable, so
	// SecureProviderProfile kept the API key inline and config.json will hold it
	// in plaintext. CLI surfaces print a warning when this is set.
	KeyStoreFallback bool
}

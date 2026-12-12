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
	"github.com/quebragalho-dev/quebragalho-cli/internal/providerconnect"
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

type LogoutSummary struct{ Message string }

type Options struct {
	Logout func() (LogoutSummary, error)

	ResumeSessionID   string
	ShowResumePicker  bool
	ResumeSessionLock *sessions.SessionLock

	Cwd                         string
	Version                     string
	UserConfigPath              string
	DoctorUserConfigPath        string
	ProjectConfigPath           string
	ProviderName                string
	ModelName                   string
	ResumeKeepsFlagModel        bool
	ProviderProfile             config.ProviderProfile
	SavedProviders              []config.ProviderProfile
	FavoriteModels              []string
	RecentModels                []config.RecentModelEntry
	RecapsEnabled               bool
	LocalControl                config.LocalControlConfig
	CompactionModel             string
	AutoCompactLimit            int
	StatusLine                  config.StatusLineConfig
	StatusLineWarning           string
	SandboxWarning              string
	Provider                    qgruntime.Provider
	NewProvider                 func(config.ProviderProfile) (qgruntime.Provider, error)
	NewTurnSessionProvider      func(config.ProviderProfile, qgruntime.Provider) qgruntime.TurnSessionProvider
	ProbeProviderHealth         func(context.Context, providerhealth.Options) providerhealth.Result
	DiscoverProviderModels      func(context.Context, config.ProviderProfile) ([]providermodeldiscovery.Model, error)
	Connector                   providerconnect.Connector
	OpenBrowser                 func(ctx context.Context, url string) error
	RuntimeMessageSink          func(tea.Msg)
	PrepareRunCompletionWarning func()
	RunCompletionWarning        func() string
	Registry                    *tools.Registry
	MediaCatalog                *agent.MediaCatalog
	VideoJobs                   *mediajobs.Tracker
	AwaitToolReadiness          func(context.Context)
	SessionStore                *sessions.Store
	SandboxStore                *sandbox.GrantStore
	MCPConfig                   config.MCPConfig
	MCPPermissionStore          *mcp.PermissionStore
	MCPTokenStore               *mcp.TokenStore
	MCPSkipped                  map[string]string
	MCPStatus                   func() []mcp.ServerStatus
	MCPReconnect                func(ctx context.Context, server string) error
	MCPCommand                  func(context.Context, []string) MCPCommandResult
	SandboxSetupCommand         func(context.Context) SandboxSetupCommandResult
	UsageTracker                *usage.Tracker
	SessionCompactor            SessionCompactor
	PrService                   *PrService
	PeerService                 *peermsg.Service

	AgentOptions          agent.Options
	PermissionJudgeModel  string
	NewPermissionJudge    func(string) agent.PermissionJudge
	LoadSkills            func() []skills.Skill
	AllowEscalation       bool
	PermissionMode        agent.PermissionMode
	ReasoningEffort       modelregistry.ReasoningEffort
	ResponseStyle         string
	Theme                 string
	SavedTheme            string
	SavedResponseStyle    string
	UpdateNotice          *updatenotice.Config
	UpdateNoticeStateFile string
	UserAgent             string

	Notify config.NotifyConfig

	KeyBindings config.KeyBindingsConfig

	STT                       config.STTConfig
	BuildDictationTranscriber func(cfg config.STTConfig, preferStreaming bool) (t Transcriber, streaming bool, err error)

	STTDownloadRoot string

	STTKeyStatus func(provider string) bool
	SaveSTTKey   func(provider, key string) error

	AltScreen bool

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

type SetupOptions struct {
	Visible        bool
	Required       bool
	ConfigPath     string
	Providers      []SetupProviderOption
	ValidateAPIKey func(context.Context, string) error
	Save           func(SetupSelection) (SetupResult, error)
	DeviceStart    func(context.Context) (DeviceAuth, any, error)
	DeviceWait     func(context.Context, any) (string, error)
	OpenBrowser    func(context.Context, string) error
}

type DeviceAuth struct {
	UserCode, VerificationURI, VerificationURIComplete string
	ExpiresAt                                          time.Time
}

type SetupProviderOption struct {
	ID           string
	Name         string
	DefaultModel string
	EnvVar       string
	RequiresAuth bool
	Local        bool
	Recommended  bool
}

type SetupSelection struct {
	CatalogID string
	Name      string
	BaseURL   string
	Model     string
	APIKey    string
}

type SetupResult struct {
	ConfigPath       string
	Provider         config.ProviderProfile
	KeyStoreFallback bool
}

package config

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"

	"github.com/quebragalho-dev/quebragalho-cli/internal/envstr"
)

const OpenAIBaseURL = "https://api.openai.com/v1"

const QGBaseURL = "https://api.quebragalho.dev/v1"
const AnthropicBaseURL = "https://api.anthropic.com"
const GoogleBaseURL = "https://generativelanguage.googleapis.com"

type ProviderKind string

const (
	ProviderKindOpenAI           ProviderKind = "openai"
	ProviderKindAnthropic        ProviderKind = "anthropic"
	ProviderKindAnthropicCompat  ProviderKind = "anthropic-compatible"
	ProviderKindGoogle           ProviderKind = "google"
	ProviderKindOpenAICompatible ProviderKind = "openai-compatible"
	ProviderKindOpenAICodex      ProviderKind = "openai-codex"
	ProviderKindGoogleCodeAssist ProviderKind = "google-code-assist"
)

const (
	AuthMethodAPIKey = "api-key"
	AuthMethodOAuth  = "oauth"
)

type ProviderProfile struct {
	Name            string            `json:"name"`
	Provider        string            `json:"provider,omitempty"`
	ProviderKind    ProviderKind      `json:"provider_kind,omitempty"`
	CatalogID       string            `json:"catalogID,omitempty"`
	BaseURL         string            `json:"baseURL,omitempty"`
	APIKey          string            `json:"apiKey,omitempty"`
	APIKeyEnv       string            `json:"apiKeyEnv,omitempty"`
	APIKeyStored    bool              `json:"apiKeyStored,omitempty"`
	APIFormat       string            `json:"apiFormat,omitempty"`
	AuthHeader      string            `json:"authHeader,omitempty"`
	AuthScheme      string            `json:"authScheme,omitempty"`
	AuthHeaderValue string            `json:"authHeaderValue,omitempty"`
	CustomHeaders   map[string]string `json:"customHeaders,omitempty"`
	Model           string            `json:"model,omitempty"`
	ParseThinkTags  *bool             `json:"parseThinkTags,omitempty"`
	Description     string            `json:"description,omitempty"`
	AuthMethod      string            `json:"authMethod,omitempty"`
}

func HasProviderProfile(profile ProviderProfile) bool {
	return strings.TrimSpace(profile.Name) != "" ||
		strings.TrimSpace(profile.Provider) != "" ||
		strings.TrimSpace(string(profile.ProviderKind)) != "" ||
		strings.TrimSpace(profile.CatalogID) != "" ||
		strings.TrimSpace(profile.BaseURL) != "" ||
		strings.TrimSpace(profile.APIKey) != "" ||
		strings.TrimSpace(profile.APIKeyEnv) != "" ||
		strings.TrimSpace(profile.APIFormat) != "" ||
		strings.TrimSpace(profile.AuthHeader) != "" ||
		strings.TrimSpace(profile.AuthScheme) != "" ||
		strings.TrimSpace(profile.AuthHeaderValue) != "" ||
		profile.CustomHeaders != nil ||
		strings.TrimSpace(profile.Model) != "" ||
		profile.ParseThinkTags != nil ||
		strings.TrimSpace(profile.Description) != "" ||
		strings.TrimSpace(profile.AuthMethod) != ""
}

func (profile ProviderProfile) UsesOAuth() bool {
	return profile.authMethod() == AuthMethodOAuth
}

func (profile ProviderProfile) authMethod() string {
	return strings.ToLower(strings.TrimSpace(profile.AuthMethod))
}

type SandboxConfig struct {
	Enabled              *bool    `json:"enabled,omitempty"`
	Network              string   `json:"network,omitempty"`
	DecisionModel        string   `json:"decisionModel,omitempty"`
	AdditionalWriteRoots []string `json:"additionalWriteRoots,omitempty"`
	BlockUnixSockets     bool     `json:"blockUnixSockets,omitempty"`
	MonitorDenials       bool     `json:"monitorDenials,omitempty"`
}

type NotifyConfig struct {
	Mode      string `json:"mode,omitempty"`
	FocusMode string `json:"focusMode,omitempty"`
}

type ToolsConfig struct {
	DeferThreshold    int `json:"deferThreshold,omitempty"`
	deferThresholdSet bool
}

type PreferencesConfig struct {
	ReasoningEfforts map[string]string  `json:"reasoningEfforts,omitempty"`
	FavoriteModels   []string           `json:"favoriteModels,omitempty"`
	RecentModels     []RecentModelEntry `json:"recentModels,omitempty"`
	Theme            string             `json:"theme,omitempty"`
	ResponseStyle    string             `json:"responseStyle,omitempty"`
	Recaps           *bool              `json:"recaps,omitempty"`
	CompactionModel  string             `json:"compactionModel,omitempty"`
	AutoCompactLimit int                `json:"autoCompactLimit,omitempty"`
}

type RecentModelEntry struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
}

const MaxRecentModels = 5

func (p PreferencesConfig) RecapsEnabled() bool {
	return p.Recaps == nil || *p.Recaps
}

type KeyBindingDef string

type KeyBindingsConfig struct {
	ToggleDetailed KeyBindingDef `json:"toggleDetailed,omitempty"`
	ToggleMouse    KeyBindingDef `json:"toggleMouse,omitempty"`
	CycleReasoning KeyBindingDef `json:"cycleReasoning,omitempty"`
	TogglePlan     KeyBindingDef `json:"togglePlan,omitempty"`
	ToggleSidebar  KeyBindingDef `json:"toggleSidebar,omitempty"`
}

type STTProviderKind string

const (
	STTProviderLocal    STTProviderKind = "local"
	STTProviderGroq     STTProviderKind = "groq"
	STTProviderOpenAI   STTProviderKind = "openai"
	STTProviderDeepgram STTProviderKind = "deepgram"
)

type STTConfig struct {
	Provider           STTProviderKind `json:"provider,omitempty"`
	StreamProvider     STTProviderKind `json:"streamProvider,omitempty"`
	Streaming          *bool           `json:"streaming,omitempty"`
	Model              string          `json:"model,omitempty"`
	StreamModel        string          `json:"streamModel,omitempty"`
	LocalModelPath     string          `json:"localModelPath,omitempty"`
	LocalBinary        string          `json:"localBinary,omitempty"`
	LocalOnlineBinary  string          `json:"localOnlineBinary,omitempty"`
	LocalServerBinary  string          `json:"localServerBinary,omitempty"`
	LocalServerPort    int             `json:"localServerPort,omitempty"`
	EngineVersion      string          `json:"engineVersion,omitempty"`
	NumThreads         int             `json:"numThreads,omitempty"`
	Language           string          `json:"language,omitempty"`
	MaxDurationSeconds int             `json:"maxDurationSeconds,omitempty"`
	SilenceAutoStop    *bool           `json:"silenceAutoStop,omitempty"`
	AutoSubmit         *bool           `json:"autoSubmit,omitempty"`
	VoiceMode          bool            `json:"voiceMode,omitempty"`
	WindowsAudioDevice string          `json:"windowsAudioDevice,omitempty"`
}

func (c STTConfig) STTProvider() STTProviderKind {
	if c.Provider == "" {
		return STTProviderLocal
	}
	return c.Provider
}

func (c STTConfig) STTStreamProvider() STTProviderKind {
	if c.StreamProvider == "" {
		return STTProviderLocal
	}
	return c.StreamProvider
}

func (c STTConfig) StreamingEnabled() bool {
	return c.Streaming == nil || *c.Streaming
}

func (c STTConfig) SilenceAutoStopEnabled() bool {
	return c.SilenceAutoStop == nil || *c.SilenceAutoStop
}

func (c STTConfig) AutoSubmitEnabled() bool {
	return c.AutoSubmit != nil && *c.AutoSubmit
}

func (c STTConfig) Empty() bool {
	return c.Provider == "" && c.StreamProvider == "" && c.Streaming == nil &&
		c.Model == "" && c.StreamModel == "" && c.LocalModelPath == "" &&
		c.LocalBinary == "" && c.LocalOnlineBinary == "" && c.LocalServerBinary == "" && c.LocalServerPort == 0 &&
		c.EngineVersion == "" && c.NumThreads == 0 && c.Language == "" &&
		c.MaxDurationSeconds == 0 && c.SilenceAutoStop == nil && c.AutoSubmit == nil &&
		!c.VoiceMode && c.WindowsAudioDevice == ""
}

type LocalControlConfig struct {
	Enabled      bool                     `json:"enabled,omitempty"`
	Browser      LocalControlDriverConfig `json:"browser,omitempty"`
	Desktop      LocalControlDriverConfig `json:"desktop,omitempty"`
	Terminal     LocalControlDriverConfig `json:"terminal,omitempty"`
	ArtifactsDir string                   `json:"artifactsDir,omitempty"`
	enabledSet   bool
}

type LocalControlDriverConfig struct {
	Enabled    bool   `json:"enabled,omitempty"`
	HelperPath string `json:"helperPath,omitempty"`
	Driver     string `json:"driver,omitempty"`
	enabledSet bool
}

func (cfg LocalControlConfig) BrowserEnabled() bool {
	return !cfg.Disabled() && (!cfg.Browser.enabledSet || cfg.Browser.Enabled)
}

func (cfg LocalControlConfig) DesktopEnabled() bool {
	return !cfg.Disabled() && (!cfg.Desktop.enabledSet || cfg.Desktop.Enabled)
}

func (cfg LocalControlConfig) TerminalEnabled() bool {
	return !cfg.Disabled() && (!cfg.Terminal.enabledSet || cfg.Terminal.Enabled)
}

func (cfg LocalControlConfig) Disabled() bool {
	return cfg.enabledSet && !cfg.Enabled
}

func (cfg LocalControlConfig) Empty() bool {
	return !cfg.Enabled &&
		!cfg.enabledSet &&
		cfg.ArtifactsDir == "" &&
		cfg.Browser.Empty() &&
		cfg.Desktop.Empty() &&
		cfg.Terminal.Empty()
}

func (cfg LocalControlDriverConfig) Empty() bool {
	return !cfg.Enabled &&
		!cfg.enabledSet &&
		cfg.HelperPath == "" &&
		cfg.Driver == ""
}

type SwarmConfig struct {
	MaxTeamSize int `json:"maxTeamSize,omitempty"`
}

func (cfg *ToolsConfig) UnmarshalJSON(data []byte) error {
	type rawTools struct {
		DeferThreshold *int `json:"deferThreshold"`
	}
	var raw rawTools
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	cfg.DeferThreshold = 0
	cfg.deferThresholdSet = false
	if raw.DeferThreshold != nil {
		cfg.DeferThreshold = *raw.DeferThreshold
		cfg.deferThresholdSet = true
	}
	return nil
}

type FileConfig struct {
	ActiveProvider      string             `json:"activeProvider,omitempty"`
	Providers           []ProviderProfile  `json:"providers,omitempty"`
	MaxTurns            int                `json:"maxTurns,omitempty"`
	MCP                 MCPConfig          `json:"mcp,omitempty"`
	Sandbox             SandboxConfig      `json:"sandbox,omitempty"`
	Notify              NotifyConfig       `json:"notify,omitempty"`
	Tools               ToolsConfig        `json:"tools,omitempty"`
	Swarm               SwarmConfig        `json:"swarm,omitempty"`
	Preferences         PreferencesConfig  `json:"preferences,omitempty"`
	KeyBindings         KeyBindingsConfig  `json:"keybindings,omitempty"`
	LocalControl        LocalControlConfig `json:"localControl,omitempty"`
	STT                 STTConfig          `json:"stt,omitempty"`
	CrossSessionInbound string             `json:"crossSessionInbound,omitempty"`
	StatusLine          StatusLineConfig   `json:"statusline,omitempty"`
	maxTurnsSet         bool
	Extra               map[string]json.RawMessage `json:"-"`
}

func (cfg FileConfig) MarshalJSON() ([]byte, error) {
	type rawConfig struct {
		ActiveProvider      string              `json:"activeProvider,omitempty"`
		Providers           []ProviderProfile   `json:"providers,omitempty"`
		MaxTurns            int                 `json:"maxTurns,omitempty"`
		MCP                 MCPConfig           `json:"mcp,omitempty"`
		Sandbox             SandboxConfig       `json:"sandbox,omitempty"`
		Notify              NotifyConfig        `json:"notify,omitempty"`
		Tools               ToolsConfig         `json:"tools,omitempty"`
		Swarm               SwarmConfig         `json:"swarm,omitempty"`
		Preferences         PreferencesConfig   `json:"preferences,omitempty"`
		KeyBindings         KeyBindingsConfig   `json:"keybindings,omitempty"`
		LocalControl        *LocalControlConfig `json:"localControl,omitempty"`
		STT                 *STTConfig          `json:"stt,omitempty"`
		StatusLine          *StatusLineConfig   `json:"statusline,omitempty"`
		CrossSessionInbound string              `json:"crossSessionInbound,omitempty"`
	}
	raw := rawConfig{
		ActiveProvider:      cfg.ActiveProvider,
		Providers:           cfg.Providers,
		MaxTurns:            cfg.MaxTurns,
		MCP:                 cfg.MCP,
		Sandbox:             cfg.Sandbox,
		Notify:              cfg.Notify,
		Tools:               cfg.Tools,
		Swarm:               cfg.Swarm,
		Preferences:         cfg.Preferences,
		KeyBindings:         cfg.KeyBindings,
		CrossSessionInbound: cfg.CrossSessionInbound,
	}
	if !cfg.LocalControl.Empty() {
		raw.LocalControl = &cfg.LocalControl
	}
	if !cfg.STT.Empty() {
		raw.STT = &cfg.STT
	}
	if cfg.StatusLine.IsCustom() {
		raw.StatusLine = &cfg.StatusLine
	}
	known, err := json.Marshal(raw)
	if err != nil || len(cfg.Extra) == 0 {
		return known, err
	}
	var merged map[string]json.RawMessage
	if err := json.Unmarshal(known, &merged); err != nil {
		return nil, err
	}
	for key, value := range cfg.Extra {
		if !fileConfigKnownJSONKey(key) {
			merged[key] = value
		}
	}
	return json.Marshal(merged)
}

func fileConfigKnownJSONKey(key string) bool {
	if strings.EqualFold(key, "mcpServers") || strings.EqualFold(key, "mcp_servers") {
		return true
	}
	for _, field := range knownJSONFields(reflect.TypeOf(FileConfig{})) {
		if strings.EqualFold(key, field.canonical) {
			return true
		}
	}
	return false
}

type ResolveOptions struct {
	UserConfigPath    string
	ProjectConfigPath string
	ProviderCommand   string
	Env               map[string]string
	Overrides         Overrides
	ExcludeProject    bool
}

type Overrides struct {
	ActiveProvider      string
	ActiveProviderModel string
	Providers           []ProviderProfile
	Provider            ProviderProfile
	MaxTurns            int
	MCP                 MCPConfig
	Sandbox             SandboxConfig
	Notify              NotifyConfig
	Tools               ToolsConfig
	KeyBindings         KeyBindingsConfig
	LocalControl        LocalControlConfig
	STT                 STTConfig
	CrossSessionInbound string
}

type ResolvedConfig struct {
	ActiveProvider                       string
	Providers                            []ProviderProfile
	Provider                             ProviderProfile
	ProviderSynthesizedFromModelOverride bool
	MaxTurns                             int
	MaxTurnsSet                          bool
	MCP                                  MCPConfig
	Sandbox                              SandboxConfig
	Notify                               NotifyConfig
	Tools                                ToolsConfig
	Swarm                                SwarmConfig
	Preferences                          PreferencesConfig
	KeyBindings                          KeyBindingsConfig
	LocalControl                         LocalControlConfig
	STT                                  STTConfig
	CrossSessionInbound                  string
	StatusLine                           StatusLineConfig
	StatusLineWarnings                   []string
	ProjectStatusLineCommandIgnored      bool
}

type MCPConfig struct {
	Servers map[string]MCPServerConfig `json:"servers,omitempty"`
}

type MCPServerConfig struct {
	Type              string            `json:"type,omitempty"`
	Command           string            `json:"command,omitempty"`
	Args              []string          `json:"args,omitempty"`
	Env               map[string]string `json:"env,omitempty"`
	URL               string            `json:"url,omitempty"`
	Headers           map[string]string `json:"headers,omitempty"`
	Auth              string            `json:"auth,omitempty"`
	Timeout           int               `json:"timeout,omitempty"`
	EnabledTools      []string          `json:"enabledTools,omitempty"`
	DisabledTools     []string          `json:"disabledTools,omitempty"`
	OAuth             *MCPOAuthConfig   `json:"oauth,omitempty"`
	Disabled          bool              `json:"disabled,omitempty"`
	ProjectConfigured bool              `json:"-"`
	// RunScoped marks a server passed to one qg exec run (--mcp-config,
	// QG_MCP_SERVERS). It never comes from or goes to a config file.
	RunScoped   bool `json:"-"`
	disabledSet bool
	configured  bool
}

type MCPOAuthConfig struct {
	ClientID              string   `json:"clientID,omitempty"`
	ClientSecret          string   `json:"clientSecret,omitempty"`
	Scopes                []string `json:"scopes,omitempty"`
	AuthorizationEndpoint string   `json:"authorizationEndpoint,omitempty"`
	TokenEndpoint         string   `json:"tokenEndpoint,omitempty"`
	RegistrationEndpoint  string   `json:"registrationEndpoint,omitempty"`
	IssuerURL             string   `json:"issuerURL,omitempty"`
}

func (cfg *FileConfig) UnmarshalJSON(data []byte) error {
	type rawConfig struct {
		ActiveProvider      string                     `json:"activeProvider"`
		Providers           []ProviderProfile          `json:"providers"`
		MaxTurns            int                        `json:"maxTurns"`
		MCP                 MCPConfig                  `json:"mcp"`
		Sandbox             SandboxConfig              `json:"sandbox"`
		Notify              NotifyConfig               `json:"notify"`
		Tools               ToolsConfig                `json:"tools"`
		Swarm               SwarmConfig                `json:"swarm"`
		Preferences         PreferencesConfig          `json:"preferences"`
		KeyBindings         KeyBindingsConfig          `json:"keybindings"`
		LocalControl        LocalControlConfig         `json:"localControl"`
		STT                 STTConfig                  `json:"stt"`
		CrossSessionInbound string                     `json:"crossSessionInbound"`
		StatusLine          StatusLineConfig           `json:"statusline"`
		MCPServers          map[string]MCPServerConfig `json:"mcpServers"`
		MCPServersSnake     map[string]MCPServerConfig `json:"mcp_servers"`
	}

	var raw rawConfig
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	var extra map[string]json.RawMessage
	if err := json.Unmarshal(data, &extra); err != nil {
		return err
	}
	for key := range extra {
		if fileConfigKnownJSONKey(key) {
			delete(extra, key)
		}
	}
	if len(extra) == 0 {
		extra = nil
	}
	cfg.ActiveProvider = raw.ActiveProvider
	cfg.Providers = raw.Providers
	if raw.MaxTurns < 0 {
		return fmt.Errorf("invalid maxTurns %d: must be >= 0", raw.MaxTurns)
	}
	cfg.MaxTurns = raw.MaxTurns
	cfg.MCP = raw.MCP
	cfg.Sandbox = raw.Sandbox
	cfg.Notify = raw.Notify
	cfg.Tools = raw.Tools
	cfg.Swarm = raw.Swarm
	cfg.Preferences = raw.Preferences
	cfg.KeyBindings = raw.KeyBindings
	cfg.LocalControl = raw.LocalControl
	cfg.STT = raw.STT
	cfg.CrossSessionInbound = raw.CrossSessionInbound
	cfg.StatusLine = raw.StatusLine
	cfg.Extra = extra
	if cfg.MCP.Servers == nil && (len(raw.MCPServers) > 0 || len(raw.MCPServersSnake) > 0) {
		cfg.MCP.Servers = map[string]MCPServerConfig{}
	}
	for name, server := range raw.MCPServers {
		cfg.MCP.Servers[name] = server
	}
	for name, server := range raw.MCPServersSnake {
		if _, exists := cfg.MCP.Servers[name]; exists {
			return fmt.Errorf("MCP server %q is defined in both mcpServers and mcp_servers; mcp_servers would override mcpServers", name)
		}
		cfg.MCP.Servers[name] = server
	}
	return nil
}

func (cfg *LocalControlConfig) UnmarshalJSON(data []byte) error {
	type rawLocalControl struct {
		Enabled      *bool                    `json:"enabled"`
		Browser      LocalControlDriverConfig `json:"browser"`
		Desktop      LocalControlDriverConfig `json:"desktop"`
		Terminal     LocalControlDriverConfig `json:"terminal"`
		ArtifactsDir string                   `json:"artifactsDir"`
	}
	var raw rawLocalControl
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*cfg = LocalControlConfig{
		Browser:      raw.Browser,
		Desktop:      raw.Desktop,
		Terminal:     raw.Terminal,
		ArtifactsDir: raw.ArtifactsDir,
	}
	if raw.Enabled != nil {
		cfg.Enabled = *raw.Enabled
		cfg.enabledSet = true
	}
	return nil
}

func (cfg LocalControlConfig) MarshalJSON() ([]byte, error) {
	type rawLocalControl struct {
		Enabled      *bool                     `json:"enabled,omitempty"`
		Browser      *LocalControlDriverConfig `json:"browser,omitempty"`
		Desktop      *LocalControlDriverConfig `json:"desktop,omitempty"`
		Terminal     *LocalControlDriverConfig `json:"terminal,omitempty"`
		ArtifactsDir string                    `json:"artifactsDir,omitempty"`
	}
	raw := rawLocalControl{
		ArtifactsDir: cfg.ArtifactsDir,
	}
	if cfg.enabledSet || cfg.Enabled {
		raw.Enabled = &cfg.Enabled
	}
	if !cfg.Browser.Empty() {
		raw.Browser = &cfg.Browser
	}
	if !cfg.Desktop.Empty() {
		raw.Desktop = &cfg.Desktop
	}
	if !cfg.Terminal.Empty() {
		raw.Terminal = &cfg.Terminal
	}
	return json.Marshal(raw)
}

func (cfg *LocalControlDriverConfig) UnmarshalJSON(data []byte) error {
	type rawDriver struct {
		Enabled    *bool  `json:"enabled"`
		HelperPath string `json:"helperPath"`
		Driver     string `json:"driver"`
	}
	var raw rawDriver
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*cfg = LocalControlDriverConfig{
		HelperPath: raw.HelperPath,
		Driver:     raw.Driver,
	}
	if raw.Enabled != nil {
		cfg.Enabled = *raw.Enabled
		cfg.enabledSet = true
	}
	return nil
}

func (cfg LocalControlDriverConfig) MarshalJSON() ([]byte, error) {
	type rawDriver struct {
		Enabled    *bool  `json:"enabled,omitempty"`
		HelperPath string `json:"helperPath,omitempty"`
		Driver     string `json:"driver,omitempty"`
	}
	raw := rawDriver{
		HelperPath: cfg.HelperPath,
		Driver:     cfg.Driver,
	}
	if cfg.enabledSet || cfg.Enabled {
		raw.Enabled = &cfg.Enabled
	}
	return json.Marshal(raw)
}

func (server *MCPServerConfig) UnmarshalJSON(data []byte) error {
	type rawServer struct {
		Type          string            `json:"type"`
		Command       string            `json:"command"`
		Args          []string          `json:"args"`
		Env           map[string]string `json:"env"`
		URL           string            `json:"url"`
		Headers       map[string]string `json:"headers"`
		Auth          string            `json:"auth"`
		Timeout       int               `json:"timeout"`
		EnabledTools  []string          `json:"enabledTools"`
		EnabledSnake  []string          `json:"enabled_tools"`
		DisabledTools []string          `json:"disabledTools"`
		DisabledSnake []string          `json:"disabled_tools"`
		OAuth         *MCPOAuthConfig   `json:"oauth"`
		Disabled      *bool             `json:"disabled"`
	}

	var raw rawServer
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	server.Type = raw.Type
	server.Command = raw.Command
	server.Args = raw.Args
	server.Env = raw.Env
	server.URL = raw.URL
	server.Headers = raw.Headers
	server.Auth = raw.Auth
	server.Timeout = raw.Timeout
	server.EnabledTools = raw.EnabledTools
	if server.EnabledTools == nil {
		server.EnabledTools = raw.EnabledSnake
	}
	server.DisabledTools = raw.DisabledTools
	if server.DisabledTools == nil {
		server.DisabledTools = raw.DisabledSnake
	}
	server.OAuth = raw.OAuth
	server.Disabled = false
	server.disabledSet = false
	if raw.Disabled != nil {
		server.Disabled = *raw.Disabled
		server.disabledSet = true
	}
	server.configured = true
	return nil
}

func (profile *ProviderProfile) UnmarshalJSON(data []byte) error {
	type rawProfile struct {
		Name                 string            `json:"name"`
		Provider             string            `json:"provider"`
		ProviderKind         string            `json:"provider_kind"`
		ProviderKindCamel    string            `json:"providerKind"`
		CatalogID            string            `json:"catalogID"`
		CatalogIDSnake       string            `json:"catalog_id"`
		BaseURL              string            `json:"baseURL"`
		BaseURLSnake         string            `json:"base_url"`
		APIKey               string            `json:"apiKey"`
		APIKeySnake          string            `json:"api_key"`
		APIKeyEnv            string            `json:"apiKeyEnv"`
		APIKeyEnvSnake       string            `json:"api_key_env"`
		APIKeyStored         bool              `json:"apiKeyStored"`
		APIKeyStoredSnake    bool              `json:"api_key_stored"`
		APIFormat            string            `json:"apiFormat"`
		APIFormatSnake       string            `json:"api_format"`
		AuthHeader           string            `json:"authHeader"`
		AuthHeaderSnake      string            `json:"auth_header"`
		AuthScheme           string            `json:"authScheme"`
		AuthSchemeSnake      string            `json:"auth_scheme"`
		AuthHeaderValue      string            `json:"authHeaderValue"`
		AuthHeaderValueSnake string            `json:"auth_header_value"`
		CustomHeaders        map[string]string `json:"customHeaders"`
		CustomHeadersSnake   map[string]string `json:"custom_headers"`
		Model                string            `json:"model"`
		ModelID              string            `json:"model_id"`
		ParseThinkTags       *bool             `json:"parseThinkTags"`
		ParseThinkTagsSnake  *bool             `json:"parse_think_tags"`
		Description          string            `json:"description"`
		AuthMethod           string            `json:"authMethod"`
	}

	var raw rawProfile
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}

	profile.Name = strings.TrimSpace(raw.Name)
	profile.Provider = strings.TrimSpace(raw.Provider)
	profile.ProviderKind = ProviderKind(envstr.FirstNonEmpty(raw.ProviderKind, raw.ProviderKindCamel, raw.Provider))
	profile.CatalogID = strings.TrimSpace(envstr.FirstNonEmpty(raw.CatalogID, raw.CatalogIDSnake))
	profile.BaseURL = strings.TrimSpace(envstr.FirstNonEmpty(raw.BaseURL, raw.BaseURLSnake))
	profile.APIKey = envstr.FirstNonEmpty(raw.APIKey, raw.APIKeySnake)
	profile.APIKeyEnv = strings.TrimSpace(envstr.FirstNonEmpty(raw.APIKeyEnv, raw.APIKeyEnvSnake))
	profile.APIKeyStored = raw.APIKeyStored || raw.APIKeyStoredSnake
	profile.APIFormat = strings.TrimSpace(envstr.FirstNonEmpty(raw.APIFormat, raw.APIFormatSnake))
	profile.AuthHeader = strings.TrimSpace(envstr.FirstNonEmpty(raw.AuthHeader, raw.AuthHeaderSnake))
	profile.AuthScheme = strings.TrimSpace(envstr.FirstNonEmpty(raw.AuthScheme, raw.AuthSchemeSnake))
	profile.AuthHeaderValue = envstr.FirstNonEmpty(raw.AuthHeaderValue, raw.AuthHeaderValueSnake)
	profile.CustomHeaders = firstNonNilMap(raw.CustomHeaders, raw.CustomHeadersSnake)
	profile.Model = strings.TrimSpace(envstr.FirstNonEmpty(raw.Model, raw.ModelID))
	profile.ParseThinkTags = firstNonNilBool(raw.ParseThinkTags, raw.ParseThinkTagsSnake)
	profile.Description = strings.TrimSpace(raw.Description)
	profile.AuthMethod = strings.TrimSpace(raw.AuthMethod)
	return nil
}

func firstNonNilMap(values ...map[string]string) map[string]string {
	for _, value := range values {
		if value != nil {
			return copyStringMap(value)
		}
	}
	return nil
}

func firstNonNilBool(values ...*bool) *bool {
	for _, value := range values {
		if value != nil {
			return value
		}
	}
	return nil
}

func copyStringMap(values map[string]string) map[string]string {
	if values == nil {
		return nil
	}
	copied := make(map[string]string, len(values))
	for key, value := range values {
		copied[key] = value
	}
	return copied
}

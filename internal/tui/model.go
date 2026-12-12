package tui

import (
	"context"
	"fmt"
	"log"
	"os"
	"runtime"
	"strings"
	"time"
	"unicode"

	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/quebragalho-dev/quebragalho-cli/internal/agent"
	"github.com/quebragalho-dev/quebragalho-cli/internal/config"
	"github.com/quebragalho-dev/quebragalho-cli/internal/doctor"
	"github.com/quebragalho-dev/quebragalho-cli/internal/envbool"
	"github.com/quebragalho-dev/quebragalho-cli/internal/lsp"
	internalmcp "github.com/quebragalho-dev/quebragalho-cli/internal/mcp"
	"github.com/quebragalho-dev/quebragalho-cli/internal/mediajobs"
	"github.com/quebragalho-dev/quebragalho-cli/internal/modelregistry"
	"github.com/quebragalho-dev/quebragalho-cli/internal/notify"
	"github.com/quebragalho-dev/quebragalho-cli/internal/peermsg"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providercatalog"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providerconnect"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providerhealth"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providermodeldiscovery"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providers/providerio"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
	"github.com/quebragalho-dev/quebragalho-cli/internal/sandbox"
	"github.com/quebragalho-dev/quebragalho-cli/internal/sessions"
	"github.com/quebragalho-dev/quebragalho-cli/internal/skills"
	"github.com/quebragalho-dev/quebragalho-cli/internal/streamjson"
	"github.com/quebragalho-dev/quebragalho-cli/internal/termimage"
	"github.com/quebragalho-dev/quebragalho-cli/internal/tools"
	"github.com/quebragalho-dev/quebragalho-cli/internal/updatenotice"
	"github.com/quebragalho-dev/quebragalho-cli/internal/usage"
	"github.com/quebragalho-dev/quebragalho-cli/internal/usercommands"
	"github.com/quebragalho-dev/quebragalho-cli/internal/yieldnow"
)

const tuiToolOutputLimit = 240
const defaultResponseStyle = "concise"
const chatWheelScrollLines = 5

const activeAnimationFrameInterval = time.Second / 30
const ctrlCExitConfirmDuration = 3 * time.Second
const ctrlCExitConfirmText = "Pressione Ctrl+C de novo para sair"

const escCancelConfirmDuration = 3 * time.Second
const escCancelConfirmText = "Pressione Esc de novo para cancelar"

const dragEdgeScrollInterval = 70 * time.Millisecond
const dragEdgeScrollStep = 1

type model struct {
	ctx                             context.Context
	cwd                             string
	appVersion                      string
	userCommands                    []usercommands.Command
	loadSkills                      func() []skills.Skill
	userConfigPath                  string
	doctorUserConfigPath            string
	projectConfigPath               string
	gitBranch                       string
	providerName                    string
	modelName                       string
	modelCatalog                    modelregistry.Registry
	providerProfile                 config.ProviderProfile
	savedProviders                  []config.ProviderProfile
	provider                        qgruntime.Provider
	allowEscalation                 bool
	newProvider                     func(config.ProviderProfile) (qgruntime.Provider, error)
	newTurnSessionProvider          func(config.ProviderProfile, qgruntime.Provider) qgruntime.TurnSessionProvider
	probeProviderHealth             func(context.Context, providerhealth.Options) providerhealth.Result
	discoverProviderModels          func(context.Context, config.ProviderProfile) ([]providermodeldiscovery.Model, error)
	connector                       providerconnect.Connector
	openBrowser                     func(context.Context, string) error
	providerPanel                   *providerPanelState
	providerPanelSeq                int
	activeProviderDisconnected      bool
	registry                        *tools.Registry
	mediaCatalog                    *agent.MediaCatalog
	videoJobs                       *mediajobs.Tracker
	videoNotes                      *videoNoteBox
	videoExitArmed                  bool
	videoQuitNotice                 string
	awaitToolReadiness              func(context.Context)
	lspManager                      *lsp.Manager
	sessionStore                    *sessions.Store
	sessionLock                     *sessions.SessionLock
	resumeKeepsFlagModel            bool
	peerService                     *peermsg.Service
	peerInbox                       []peermsg.InboundMessage
	peerApprovalQueue               []peermsg.InboundMessage
	peerPendingApproval             *peermsg.InboundMessage
	sandboxStore                    *sandbox.GrantStore
	mcpConfig                       config.MCPConfig
	mcpSkipped                      map[string]string
	mcpStatus                       func() []internalmcp.ServerStatus
	mcpReconnect                    func(context.Context, string) error
	mcpPermissionStore              *internalmcp.PermissionStore
	mcpTokenStore                   *internalmcp.TokenStore
	mcpCommand                      func(context.Context, []string) MCPCommandResult
	sandboxSetupCommand             func(context.Context) SandboxSetupCommandResult
	mcpViewStateCache               MCPViewState
	mcpViewStateReady               bool
	mcpCommandSeq                   int
	mcpCommandCancel                context.CancelFunc
	sandboxSetupSeq                 int
	sandboxSetupInFlight            bool
	doctorCommandSeq                int
	doctorInFlight                  bool
	doctorFrame                     int
	activeSession                   sessions.Metadata
	pendingSessionTitle             string
	sessionEvents                   []sessions.Event
	btw                             btwState
	btwRunIDSeq                     int
	titledSessions                  map[string]bool
	titleAttempts                   map[string]int
	renamePrompt                    *sessionRenamePrompt
	usageTracker                    *usage.Tracker
	cacheDrops                      []cacheDrop
	cacheCalls                      []cacheCall
	lastCacheTools                  string
	lastCacheSystem                 string
	lastCacheAt                     time.Time
	lastCacheModel                  string
	cacheCompactedPending           bool
	cacheClearBoundary              bool
	sessionCompactor                SessionCompactor
	prService                       *PrService
	prState                         PrState
	prWatcherStop                   func()
	runtimeMessageSink              func(tea.Msg)
	prepareRunCompletionWarning     func()
	runCompletionWarning            func() string
	agentOptions                    agent.Options
	notifier                        *notify.Notifier
	permissionMode                  agent.PermissionMode
	permissionModeBeforePlan        agent.PermissionMode
	selfCorrectTests                bool
	megaBrain                       bool
	reasoningEffort                 modelregistry.ReasoningEffort
	responseStyle                   string
	attachmentRenderers             []*termimage.ImageRenderer
	mediaRenderers                  []*termimage.ImageRenderer
	keyBindings                     keyBindings
	themeMode                       themeMode
	hasDarkBg                       bool
	updateNotice                    *updatenotice.Config
	updateNoticeState               string
	updateAvailable                 string
	userAgent                       string
	compactRequests                 int
	compactInFlight                 bool
	compactFrame                    int
	lastCompactResult               *CompactResult
	lastCompactError                string
	unpricedRequests                int
	unpricedTokens                  int
	streamUsage                     qgruntime.Usage
	streamEstimateChars             int
	streamEstimateStart             time.Time
	streamLive                      bool
	lastCompletedRate               string
	lastUsage                       usage.Normalized
	lastUsageSeen                   bool
	lastUsageReceipt                transcriptRow
	postCompactTokens               int
	hasPostCompactTokens            bool
	summarizerRecordedLast          bool
	meterLive                       bool
	turnLatencySum                  time.Duration
	turnLatencyCount                int
	turnTTFTSum                     time.Duration
	turnTTFTCount                   int
	transcript                      []transcriptRow
	transcriptDetailed              bool
	helpOverlay                     bool
	leaderHelpOverlay               bool
	leaderPending                   bool
	leaderSeq                       int
	transcriptBodyHeights           *transcriptBodyHeightCache
	input                           textinput.Model
	composer                        composerState
	composerActive                  bool
	composerCursorVisible           bool
	composerBlinkSeq                int
	composerBlinkIdleTicks          int
	composerBlinkTicking            bool
	composerPastePreviews           []composerPastePreview
	composerSelection               composerSelectionState
	dictation                       dictationController
	sttKeyPrompt                    *sttKeyPromptState
	autoCompactPrompt               *autoCompactPromptState
	terminalAttach                  *terminalAttachState
	terminalAutoAttach              *terminalAutoAttachState
	terminalAttachSeen              map[int]bool
	plan                            planPanelState
	specialists                     specialistTracker
	subagents                       subagentsPanel
	stepWork                        map[string][]planStepWork
	stepNarration                   map[string][]string
	planDetailOpen                  bool
	planDetailStep                  int
	planDetailGen                   int
	stepExplanation                 map[string]string
	subchat                         subchatState
	altScreen                       bool
	setup                           setupState
	setupSave                       func(SetupSelection) (SetupResult, error)
	logout                          func() (LogoutSummary, error)
	farewell                        string
	spinner                         spinner.Model
	spinnerPhase                    int
	workingWordSeed                 int
	spinnerTicking                  bool
	pending                         bool
	turnStartedAt                   time.Time
	turnTimer                       *activeTurnTimer
	retryWait                       *retryWaitState
	lastCharTime                    time.Time
	lastKeyTime                     time.Time
	burstCount                      int
	typedPathBurst                  int
	typedPathLastAt                 time.Time
	typedPathSeq                    int
	terminalFocused                 bool
	queuedMessages                  []string
	pendingSendNow                  []string
	pendingSendNowSeq               int
	parkedSendNowContinuationStored bool
	interleave                      *interleaveBuffer
	yieldNow                        sendNowSignal
	keyboardDisambiguation          bool
	loops                           []*loopState
	activeLoopID                    string
	loopSeq                         int
	loopCounter                     int
	loopTicking                     bool
	loopLeavePrompt                 commandKind
	goalContinuationsSuspended      bool
	exiting                         bool
	runCancel                       context.CancelFunc
	runID                           int
	activeRunID                     int
	flushRunIDs                     map[int]string
	liveUsageCounts                 map[int]int
	continuation                    turnContinuation
	snapshotWriter                  *continuationWriter
	resumedExact                    bool
	reconstructedResume             bool
	reconstructNotice               string
	swarmSessionMap                 map[string]string
	pendingPermission               *pendingPermissionPrompt
	pendingAskUser                  *pendingAskUserPrompt
	pendingSpecReview               *pendingSpecReviewPrompt
	width                           int
	height                          int
	runDetailsOpen                  bool
	selectedFile                    string
	fileView                        fileViewState
	gitFileBaseline                 map[string]bool
	gitTouched                      []gitSweepFile
	gitSweepInFlight                bool
	gitSweepUnavailable             bool
	swarmDoneAt                     map[string]time.Time
	now                             func() time.Time
	chatScrollOffset                int
	chatBodyLines                   int

	flushed                                  int
	flushedAny                               bool
	flushedPreviousKind                      rowKind
	flushedHavePreviousKind                  bool
	flushQueue                               []string
	printInFlight                            bool
	headerPrinted                            bool
	altScreenSettledItems                    []transcriptBodyItem
	altScreenSettledWidth                    int
	altScreenSettledFrontier                 int
	altScreenSettledRebuildBase              int
	altScreenSettledPreviousKind             rowKind
	altScreenSettledHavePreviousKind         bool
	altScreenSettledSpecialistSummaryEmitted bool
	altScreenSettledSpecialistRevision       int
	altScreenSettledThemeRevision            int
	altScreenSettledDetailed                 *transcriptDetailedSnapshot

	lastPrompt        string
	lastPrompts       []string
	lastPromptLiteral bool
	lastHumanPrompt   string
	lastImages        []qgruntime.ImageBlock
	lastImageLabels   []string
	lastImageOrigins  []string
	lastDocuments     []pendingDocument
	lastVideos        []pendingVideoInfo
	inputHistory      []string
	historyIdx        int
	historyDraft      string

	streamingText              []byte
	streamingReasoning         []byte
	streamingReasoningExpanded bool
	lineAges                   []time.Time
	lastStreamActivity         time.Time
	fadeActive                 bool
	fadeDisabled               bool
	streamClearDisabled        bool
	lastStreamClear            time.Time
	pendingStreamClear         bool
	reducedMotion              bool
	noColor                    bool
	streamCallID               string
	streamCallName             string
	streamCallDecoder          *streamingDecoder

	suggestions               []commandSuggestion
	suggestionIdx             int
	suggestionScroll          listScroll
	commandPaletteOpen        bool
	filePaletteOpen           bool
	suggestionsAreFiles       bool
	suggestionsAreSpecialists bool
	lastMouseSelection        mouseSelectionTarget
	mouseCapture              bool
	mouseReleased             bool
	transcriptSelection       transcriptSelectionState
	transcriptInteraction     *transcriptRenderInteraction
	hover                     hoverTarget
	copyStatus                string
	copyStatusSeq             int
	transientNotice           transientNotice
	transientNoticeSeq        int
	transientNoticeTimerSeq   int
	exitConfirmActive         bool
	exitConfirmSeq            int
	cancelConfirmActive       bool
	cancelConfirmSeq          int
	edgeScrollDelta           int
	edgeScrollSeq             int
	edgeScrollMouseX          int

	picker                       *commandPicker
	mcpManager                   *mcpManagerState
	mcpAddWizard                 *mcpAddWizardState
	favoriteModels               map[string]bool
	recentModels                 []config.RecentModelEntry
	recapsEnabled                bool
	permissionJudgeModel         string
	newPermissionJudge           func(string) agent.PermissionJudge
	localControl                 config.LocalControlConfig
	desktopControlEnabled        bool
	browserControlEnabled        bool
	statuslineCfg                config.StatusLineConfig
	statuslineCmdOutput          string
	statuslineCmdErr             string
	statuslineCmdInFlight        bool
	statuslineCmdCancel          context.CancelFunc
	statuslineCmdDone            chan struct{}
	statuslineCmdStartedAt       time.Time
	statuslineCmdSeq             int
	statuslineRefreshDue         bool
	statuslineSetup              *statuslineSetupState
	statuslinePending            *statuslinePendingApply
	statuslineTickGen            int
	recapSeq                     int
	recapRunning                 bool
	recapCancel                  context.CancelFunc
	recapTimerCancel             context.CancelFunc
	recapIdleArmed               bool
	recapIdleRunID               int
	idleRecap                    string
	compactionModel              string
	autoCompactLimit             int
	modelPickerLoading           bool
	modelPickerLoadingProviderID string
	modelPickerLoadError         string
	modelPickerLiveByProvider    map[string][]providermodeldiscovery.Model
	pendingImages                []qgruntime.ImageBlock
	pendingImageLabels           []string
	pendingImageTemps            []string
	pendingImageOrigins          []string
	pendingVideoInfos            []pendingVideoInfo
	pendingVideoExtractions      map[uint64]pendingVideoExtraction
	videoExtractSeq              uint64
	attachmentThumbs             map[attachmentThumbKey]attachmentThumb

	pendingDocuments []pendingDocument

	captureRunOptions func(agent.Options)
	captureRunImages  func([]qgruntime.ImageBlock)
}

type agentTextMsg struct {
	runID int
	delta string
}

const streamClearThrottle = 100 * time.Millisecond

type streamClearFlushMsg struct{}

func scheduleStreamClearFlush(d time.Duration) tea.Cmd {
	return tea.Tick(d, func(time.Time) tea.Msg { return streamClearFlushMsg{} })
}

type exitConfirmExpiredMsg struct {
	seq int
}

type cancelConfirmExpiredMsg struct {
	seq int
}

type dragEdgeScrollTickMsg struct {
	seq int
}

type toolCallStreamStartMsg struct {
	runID int
	id    string
	name  string
}

type toolCallStreamDeltaMsg struct {
	runID    int
	id       string
	fragment string
}

type agentReasoningMsg struct {
	runID int
	delta string
}

type agentUsageProgressMsg struct {
	runID int
	usage qgruntime.Usage
}

type agentUsageMsg struct {
	receipt transcriptRow
	runID   int
	modelID string
	usage   qgruntime.Usage
}

type agentCompactionContextMsg struct {
	runID  int
	tokens int
}

type agentResponseMsg struct {
	runID                int
	rows                 []transcriptRow
	usageEvents          []qgruntime.Usage
	postCompactTokens    int
	hasPostCompactTokens bool
	continuation         *turnContinuation
	persistErr           error
	flushedEvents        []sessions.Event
	usageModelID         string
	usageModelIDs        []string
	sessionEvents        []pendingSessionEvent
	specReview           *pendingSpecReviewPrompt
	err                  error
	goalAware            bool
	turnTools            int
	turnElapsed          time.Duration
	ttft                 time.Duration
}

func (msg agentResponseMsg) usageModelIDAt(index int) string {
	if index < len(msg.usageModelIDs) && msg.usageModelIDs[index] != "" {
		return msg.usageModelIDs[index]
	}
	return msg.usageModelID
}

type snapshotWriteFailedMsg struct {
	sessionID string
}

type peerMessageMsg struct {
	message peermsg.InboundMessage
	admit   chan<- bool
}

type peerStatusMsg struct{ event peermsg.StatusEvent }

type peerHeldReleasedMsg struct{ message peermsg.InboundMessage }

type peerAskReplyMsg struct{ message peermsg.InboundMessage }

type peerDecisionMsg struct {
	message peermsg.InboundMessage
	allow   bool
}

type peerRuntimeErrorMsg struct{ err error }

type peerReceiptErrorMsg struct{ err error }

type peerApprovalExpiredMsg struct{ messageID string }

type agentRowMsg struct {
	runID int
	row   transcriptRow
}

type planUpdateMsg struct {
	runID int
	items []tools.PlanItem
}

type planStepExplanationMsg struct {
	stepIndex int
	key       string
	gen       int
	text      string
	err       error
}

type specialistStartMsg struct {
	runID          int
	name           string
	description    string
	childSessionID string
	background     bool
}

type specialistCompleteMsg struct {
	runID          int
	toolCallID     string
	childSessionID string
	status         specialistStatus
	errorMsg       string
}

type swarmSessionsMsg struct {
	runID    int
	sessions map[string]string
}

type specialistProgressMsg struct {
	runID      int
	toolCallID string
	toolName   string
	detail     string
}

type specialistUsageMsg struct {
	runID            int
	toolCallID       string
	promptTokens     int64
	completionTokens int64
	modelID          string
}

type taskUsageTotals struct {
	prompt     int64
	completion int64
	modelID    string
}

func (totals *taskUsageTotals) add(event streamjson.Event) {
	switch event.Type {
	case streamjson.EventRunStart:
		if modelID := firstNonEmptyString(event.Model, event.APIModel); modelID != "" {
			totals.modelID = modelID
		}
	case streamjson.EventUsage:
		if event.PromptTokens != nil {
			totals.prompt += int64(*event.PromptTokens)
		}
		if event.CompletionTokens != nil {
			totals.completion += int64(*event.CompletionTokens)
		}
	}
}

type taskUsageTracker struct {
	runID  int
	totals map[string]*taskUsageTotals
	send   func(tea.Msg)
}

func newTaskUsageTracker(runID int, send func(tea.Msg)) *taskUsageTracker {
	return &taskUsageTracker{runID: runID, totals: map[string]*taskUsageTotals{}, send: send}
}

func (tracker *taskUsageTracker) progress(toolCallID string, event streamjson.Event) {
	if tracker == nil {
		return
	}
	if event.Type == streamjson.EventToolCall && tracker.send != nil {
		tracker.send(specialistProgressMsg{
			runID:      tracker.runID,
			toolCallID: toolCallID,
			toolName:   event.Name,
			detail:     toolCallSummary(event),
		})
	}
	if event.Type != streamjson.EventRunStart && event.Type != streamjson.EventUsage {
		return
	}
	totals, ok := tracker.totals[toolCallID]
	if !ok {
		totals = &taskUsageTotals{}
		tracker.totals[toolCallID] = totals
	}
	totals.add(event)
	if event.Type == streamjson.EventUsage && tracker.send != nil && totals.prompt+totals.completion > 0 {
		tracker.send(specialistUsageMsg{
			runID:            tracker.runID,
			toolCallID:       toolCallID,
			promptTokens:     totals.prompt,
			completionTokens: totals.completion,
			modelID:          totals.modelID,
		})
	}
}

type mcpCommandOrigin int

const (
	mcpCommandOriginTranscript mcpCommandOrigin = iota
	mcpCommandOriginManager
	mcpCommandOriginWizard
)

type mcpCommandRequest struct {
	id              int
	origin          mcpCommandOrigin
	args            []string
	raw             string
	managerSelected int
	managerQuery    string
	wizardDisabled  bool
}

type mcpCommandResultMsg struct {
	request mcpCommandRequest
	result  MCPCommandResult
}

type mcpReconnectResultMsg struct {
	server string
	err    error
}

type doctorCommandResultMsg struct {
	id   int
	text string
}

type sandboxSetupCommandResultMsg struct {
	id     int
	result SandboxSetupCommandResult
}

type prStateMsg struct {
	state  PrState
	branch string
}

type prWatcherStartedMsg struct {
	stop func()
}

type permissionDecision = agent.PermissionDecisionAction

const (
	permissionDecisionAllow             permissionDecision = agent.PermissionDecisionAllow
	permissionDecisionAllowStrict       permissionDecision = agent.PermissionDecisionAllowStrict
	permissionDecisionAllowForSession   permissionDecision = agent.PermissionDecisionAllowForSession
	permissionDecisionAllowPrefix       permissionDecision = agent.PermissionDecisionAllowPrefix
	permissionDecisionAlwaysAllowPrefix permissionDecision = agent.PermissionDecisionAlwaysAllowPrefix
	permissionDecisionDeny              permissionDecision = agent.PermissionDecisionDeny
	permissionDecisionAlwaysAllow       permissionDecision = agent.PermissionDecisionAlwaysAllow
	permissionDecisionCancel            permissionDecision = agent.PermissionDecisionCancel
)

type permissionRequestMsg struct {
	runID   int
	request agent.PermissionRequest
	decide  func(agent.PermissionDecision)
}

type pendingPermissionPrompt struct {
	request    agent.PermissionRequest
	decide     func(agent.PermissionDecision)
	cursor     int
	typing     bool
	savedDraft string
}

type askUserRequestMsg struct {
	runID   int
	request agent.AskUserRequest
	answer  func(answers []string, human bool)
}

type pendingAskUserPrompt struct {
	request agent.AskUserRequest
	answer  func(answers []string, human bool)
	active  int
	states  []askUserAnswerState
}

type pendingSpecReviewPrompt struct {
	SpecID         string
	SpecTitle      string
	SpecFilePath   string
	RelativePath   string
	DraftSessionID string
}

type tuiAgentRunOptions struct {
	registry              *tools.Registry
	permissionMode        agent.PermissionMode
	systemPrompt          string
	transientSystemPrompt string
	specDraft             bool
	continuation          []qgruntime.Message
	loadedTools           []string
	goalContinuation      bool
	extraUserMessages     []qgruntime.Message
	humanPrompt           string
}

type turnContinuation struct {
	sessionID   string
	modelID     string
	goalKey     string
	messages    []qgruntime.Message
	loadedTools []string
	runID       int64
}

func goalKeyForSession(session sessions.Metadata) string {
	if session.Goal == nil {
		return ""
	}
	return session.Goal.Objective + "\x00" + string(session.Goal.Status)
}

func (m model) rebuiltContinuation() (model, turnContinuation, bool) {
	if m.sessionStore == nil || m.activeSession.SessionID == "" {
		return m, turnContinuation{}, false
	}
	events, err := m.resumeEvents(m.activeSession.SessionID)
	if err != nil || len(events) == 0 {
		return m, turnContinuation{}, false
	}
	msgs := sessions.RepairOrphanToolCalls(sessions.ReconstructContinuationMessages(events))
	if len(msgs) == 0 {
		return m, turnContinuation{}, false
	}
	m.continuation = turnContinuation{
		sessionID: m.activeSession.SessionID,
		modelID:   m.modelName,
		goalKey:   goalKeyForSession(m.activeSession),
		messages:  msgs,
	}
	m.reconstructedResume = true
	m.reconstructNotice = "Turno interrompido: contexto reconstruído do histórico salvo; raciocínio e imagens não voltam."
	c, ok := m.validContinuation()
	return m, c, ok
}

func (m model) validContinuation() (turnContinuation, bool) {
	c := m.continuation
	if len(c.messages) == 0 {
		return turnContinuation{}, false
	}
	if c.sessionID == "" || c.sessionID != m.activeSession.SessionID {
		return turnContinuation{}, false
	}
	if c.goalKey != goalKeyForSession(m.activeSession) {
		return turnContinuation{}, false
	}
	return c, true
}

func noStreamClearEnabled() bool {
	return envbool.Loose(os.Getenv("QG_NO_STREAM_CLEAR"))
}

func newModel(ctx context.Context, options Options) model {
	if ctx == nil {
		ctx = context.Background()
	}

	cwd := options.Cwd
	if cwd == "" {
		if current, err := os.Getwd(); err == nil {
			cwd = current
		}
	}

	userConfigDir, _ := config.UserConfigDir()
	loadedUserCommands := usercommands.Load(usercommands.DefaultPaths(cwd, userConfigDir))

	registry := options.Registry
	if registry == nil {
		registry = options.AgentOptions.Registry
	}
	if registry == nil {
		registry = tools.NewRegistry()
	}
	sessionStore := options.SessionStore
	if sessionStore == nil {
		sessionStore = sessions.NewStore(sessions.StoreOptions{})
	}
	sandboxStore := options.SandboxStore
	modelCatalog, err := modelregistry.DefaultRegistry()
	if err != nil {
		panic(err)
	}
	usageTracker := options.UsageTracker
	if usageTracker == nil {
		usageTracker = usage.NewTracker(usage.TrackerOptions{Registry: &modelCatalog})
	}
	prService := options.PrService
	if prService == nil {
		prService = NewPrService(cwd)
	}
	doctorUserConfigPath := options.DoctorUserConfigPath
	if doctorUserConfigPath == "" {
		doctorUserConfigPath = options.UserConfigPath
	}

	permissionMode := options.PermissionMode
	if permissionMode == "" {
		permissionMode = options.AgentOptions.PermissionMode
	}
	if permissionMode == "" {
		permissionMode = agent.PermissionModeAuto
	}

	input := textinput.New()
	input.Prompt = "❯ "
	input.Placeholder = composerPlaceholder
	input.KeyMap.Paste.SetEnabled(false)
	input.Focus()
	inputStyles := input.Styles()
	inputStyles.Cursor.Blink = false
	input.SetStyles(inputStyles)

	runSpinner := spinner.New(spinner.WithSpinner(spinner.MiniDot))
	runSpinner.Spinner.FPS = activeAnimationFrameInterval

	notifier := notify.New(os.Stderr, notify.Config{
		Mode:      notify.Mode(strings.TrimSpace(options.Notify.Mode)),
		FocusMode: notify.FocusMode(strings.TrimSpace(options.Notify.FocusMode)),
	})
	notify.MaybeAddWebhookSink(notifier, os.Getenv, nil)
	notifier.SetFocused(true)

	resolvedKeyBindings, keyBindingWarnings := sanitizeKeyBindings(resolveKeyBindings(options.KeyBindings))

	var continuationBackend sessions.ContinuationBackend
	if sessionStore != nil {
		continuationBackend = sessionStore.Continuations()
	}
	snapshotWriter := newContinuationWriter(continuationBackend)
	if sink := options.RuntimeMessageSink; sink != nil {
		snapshotWriter.onRepeatedFailure = func(sessionID string) {
			log.Printf("qg: could not save the session snapshot for %s; exact resume is degraded", sessionID)
			sink(snapshotWriteFailedMsg{sessionID: sessionID})
		}
	}
	m := model{
		interleave:                  &interleaveBuffer{},
		ctx:                         ctx,
		cwd:                         cwd,
		appVersion:                  strings.TrimSpace(options.Version),
		swarmDoneAt:                 map[string]time.Time{},
		userCommands:                loadedUserCommands,
		loadSkills:                  options.LoadSkills,
		composerCursorVisible:       true,
		composerBlinkSeq:            1,
		composerBlinkTicking:        true,
		terminalFocused:             true,
		userConfigPath:              options.UserConfigPath,
		doctorUserConfigPath:        doctorUserConfigPath,
		projectConfigPath:           options.ProjectConfigPath,
		savedProviders:              options.SavedProviders,
		gitBranch:                   gitBranch(cwd),
		providerName:                options.ProviderName,
		modelName:                   options.ModelName,
		resumeKeepsFlagModel:        options.ResumeKeepsFlagModel,
		modelCatalog:                modelCatalog,
		providerProfile:             options.ProviderProfile,
		favoriteModels:              favoriteModelSet(options.FavoriteModels),
		recentModels:                normalizeRecentModelEntries(options.RecentModels),
		compactionModel:             options.CompactionModel,
		autoCompactLimit:            options.AutoCompactLimit,
		statuslineCfg:               options.StatusLine,
		recapsEnabled:               options.RecapsEnabled,
		permissionJudgeModel:        strings.TrimSpace(options.PermissionJudgeModel),
		newPermissionJudge:          options.NewPermissionJudge,
		localControl:                options.LocalControl,
		desktopControlEnabled:       options.LocalControl.DesktopEnabled(),
		browserControlEnabled:       options.LocalControl.BrowserEnabled(),
		provider:                    options.Provider,
		newProvider:                 options.NewProvider,
		newTurnSessionProvider:      options.NewTurnSessionProvider,
		probeProviderHealth:         options.ProbeProviderHealth,
		discoverProviderModels:      options.DiscoverProviderModels,
		connector:                   options.Connector,
		openBrowser:                 options.OpenBrowser,
		registry:                    registry,
		mediaCatalog:                options.MediaCatalog,
		videoJobs:                   options.VideoJobs,
		videoNotes:                  newVideoNoteBox(),
		awaitToolReadiness:          options.AwaitToolReadiness,
		sessionStore:                sessionStore,
		peerService:                 options.PeerService,
		sandboxStore:                sandboxStore,
		mcpConfig:                   options.MCPConfig,
		mcpSkipped:                  options.MCPSkipped,
		mcpStatus:                   options.MCPStatus,
		mcpReconnect:                options.MCPReconnect,
		mcpPermissionStore:          options.MCPPermissionStore,
		mcpTokenStore:               options.MCPTokenStore,
		mcpCommand:                  options.MCPCommand,
		sandboxSetupCommand:         options.SandboxSetupCommand,
		agentOptions:                options.AgentOptions,
		allowEscalation:             options.AllowEscalation,
		sessionCompactor:            options.SessionCompactor,
		runtimeMessageSink:          options.RuntimeMessageSink,
		permissionMode:              permissionMode,
		reasoningEffort:             options.ReasoningEffort,
		responseStyle:               defaultedResponseStyle(firstNonEmptyString(options.ResponseStyle, options.SavedResponseStyle)),
		keyBindings:                 resolvedKeyBindings,
		themeMode:                   resolveThemeMode(options.Theme, os.Getenv("QG_THEME"), options.SavedTheme),
		hasDarkBg:                   true,
		updateNotice:                options.UpdateNotice,
		updateNoticeState:           options.UpdateNoticeStateFile,
		userAgent:                   options.UserAgent,
		usageTracker:                usageTracker,
		transcript:                  initialTranscript(),
		transcriptBodyHeights:       newTranscriptBodyHeightCache(defaultTranscriptBodyHeightCacheMaxEntries),
		transcriptInteraction:       &transcriptRenderInteraction{},
		prService:                   prService,
		prState:                     prService.GetState(),
		input:                       input,
		spinner:                     runSpinner,
		prepareRunCompletionWarning: options.PrepareRunCompletionWarning,
		runCompletionWarning:        options.RunCompletionWarning,
		now:                         time.Now,
		notifier:                    notifier,
		altScreen:                   options.AltScreen,
		liveUsageCounts:             map[int]int{},
		swarmSessionMap:             map[string]string{},
		setup:                       newSetupState(options.Setup),
		setupSave:                   options.Setup.Save,
		logout:                      options.Logout,
		dictation:                   newDictationController(options),
		snapshotWriter:              snapshotWriter,
	}
	if m.reasoningEffort == "" {
		m = m.loadPanelEffort()
	}
	if warning := strings.TrimSpace(options.StatusLineWarning); warning != "" {
		m.transcript = reduceTranscript(m.transcript, transcriptAction{kind: actionAppendSystem, text: warning})
	}
	if warning := strings.TrimSpace(options.SandboxWarning); warning != "" {
		m.transcript = reduceTranscript(m.transcript, transcriptAction{kind: actionAppendSystem, text: warning})
	}
	if m.permissionMode == agent.PermissionModeUnsafe {
		m.transcript = reduceTranscript(m.transcript, transcriptAction{
			kind: actionAppendSystem,
			text: "Aviso: modo sem confirmação ativo — os comandos rodam sem isolamento e com acesso total ao computador.",
		})
	}
	if unknown := unknownStatusLineFields(m.statuslineCfg); len(unknown) > 0 {
		quoted := make([]string, 0, len(unknown))
		for _, id := range unknown {
			quoted = append(quoted, fmt.Sprintf("%q", id))
		}
		noun := "campo desconhecido"
		if len(unknown) > 1 {
			noun = "campos desconhecidos"
		}
		m.transcript = reduceTranscript(m.transcript, transcriptAction{
			kind: actionAppendSystem,
			text: fmt.Sprintf("statusline: %s %s ignorado", noun, strings.Join(quoted, ", ")),
		})
	}
	if m.themeMode != themeSystem {
		applyTheme(m.themeMode, true)
	}
	m.reducedMotion = defaultReducedMotion()
	m.noColor = noColorRequested(os.Getenv)
	m.fadeDisabled = true
	if noStreamClearEnabled() {
		m.streamClearDisabled = true
	}
	if cwd != "" {
		m.lspManager = lsp.NewManager(cwd)
	}
	if m.videoJobs != nil {
		sink := m.runtimeMessageSink
		m.videoJobs.SetNotify(func(event mediajobs.Event) {
			if sink != nil {
				sink(videoJobEventMsg{event: event})
			}
		})
	}
	m.refreshMCPViewState()
	for _, warning := range keyBindingWarnings {
		m = m.appendSystemNotice(warning)
	}
	return m
}

func (m model) doctorOptions(connectivity bool) doctor.Options {
	var health *providerhealth.Result
	if connectivity && m.probeProviderHealth != nil && config.HasProviderProfile(m.providerProfile) {
		ctx := m.ctx
		if ctx == nil {
			ctx = context.Background()
		}
		result := m.probeProviderHealth(ctx, providerhealth.Options{
			Profile:      m.providerProfile,
			Connectivity: true,
			UserAgent:    m.userAgent,
		})
		health = &result
	}

	return doctor.Options{
		Now:            m.now,
		Runtime:        "go",
		UserConfig:     m.doctorUserConfigPath,
		ProjectConfig:  m.projectConfigPath,
		Provider:       m.providerProfile,
		WorkspaceRoot:  m.cwd,
		Connectivity:   connectivity,
		ProviderHealth: health,
	}
}

const (
	composerPlaceholder     = "descreva uma tarefa para o qg…"
	composerMaxVisibleLines = 4
)

const composerCursorBlinkInterval = 530 * time.Millisecond

const composerBlinkIdleTicksBeforeSettle = 4

const composerTypingIdleThreshold = 500 * time.Millisecond

type composerBlinkMsg struct{ seq int }

func composerBlinkCmd(seq int) tea.Cmd {
	return tea.Tick(composerCursorBlinkInterval, func(time.Time) tea.Msg {
		return composerBlinkMsg{seq: seq}
	})
}

func (m model) armComposerBlink() (model, tea.Cmd) {
	m.composerCursorVisible = true
	m.composerBlinkIdleTicks = 0
	if m.composerBlinkTicking {
		return m, nil
	}
	m.composerBlinkTicking = true
	m.composerBlinkSeq++
	return m, composerBlinkCmd(m.composerBlinkSeq)
}

func (m model) Init() tea.Cmd {
	cmds := []tea.Cmd{textinput.Blink, composerBlinkCmd(m.composerBlinkSeq)}
	cmds = append(cmds, tea.RequestWindowSize)
	if cmd := m.updateCheckInitCmd(); cmd != nil {
		cmds = append(cmds, cmd)
	}
	if m.statuslineCommandActive() {
		cmds = append(cmds, statuslineInitCmd(m.statuslineTickGen))
	}
	cmds = append(cmds, tea.RequestBackgroundColor)
	if strings.TrimSpace(m.cwd) != "" {
		cmds = append(cmds, gitSweepCmd(m.ctx, m.cwd, true))
	}
	if _, ok := m.activeProviderDescriptor(); ok {
		if cmd := m.modelPickerProfileDiscoveryCmd(m.providerProfile, m.activeProfileKey()); cmd != nil {
			cmds = append(cmds, cmd)
		}
	}
	if m.prService != nil && m.runtimeMessageSink != nil {
		service := m.prService
		sink := m.runtimeMessageSink
		ctx := m.ctx
		if ctx == nil {
			ctx = context.Background()
		}
		cmds = append(cmds, func() tea.Msg {
			stop := WatchPRStateContext(ctx, service, func(state PrState) {
				sink(prStateMsg{state: state, branch: service.Branch()})
			})
			return prWatcherStartedMsg{stop: stop}
		})
	}
	return tea.Batch(cmds...)
}

func (m *model) stopPRWatcher() {
	if m.prWatcherStop == nil {
		return
	}
	m.prWatcherStop()
	m.prWatcherStop = nil
}

func (m model) prRefreshCmd() tea.Cmd {
	service := m.prService
	if service == nil {
		return nil
	}
	return func() tea.Msg {
		service.RefreshIfNeeded()
		return nil
	}
}

func (m model) noBlockingModal() bool {
	return m.promptPhase() == PromptNone &&
		m.mcpAddWizard == nil && m.mcpManager == nil && m.picker == nil && m.providerPanel == nil &&
		m.sttKeyPrompt == nil && m.autoCompactPrompt == nil && m.renamePrompt == nil && m.terminalAttach == nil
}

func (m model) quit() (tea.Model, tea.Cmd) {
	m.stopPRWatcher()
	m.stopAllBackgroundTerminalSessions()
	m.shutdownLSPManager()
	m.killStatuslineSync()
	m.discardPendingImageTemps()
	if m.videoJobs != nil {
		cancelCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		report := m.videoJobs.CancelAll(cancelCtx)
		m.videoQuitNotice = videoQuitWarning(report)
		m.videoJobs.Close()
	}
	return m, tea.Quit
}

func (m model) shutdownLSPManager() {
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if m.lspManager != nil {
		_ = m.lspManager.Shutdown(shutdownCtx)
	}
}

func (m model) handleCtrlC() (tea.Model, tea.Cmd) {
	if m.dictation.active() {
		return m.cancelDictation()
	}
	if m.btw.active {
		if !m.pending && m.composerValue() != "" && m.noBlockingModal() && !m.transcriptDetailed && !m.subchat.active {
			m.clearComposer()
			m.clearSuggestions()
			return m, nil
		}
		return m.leaveBTW()
	}
	if !m.pending && m.composerValue() != "" && m.noBlockingModal() && !m.transcriptDetailed && !m.subchat.active {
		m.clearComposer()
		m.clearSuggestions()
		m = m.disarmExitConfirmation()
		return m, nil
	}
	if m.exitConfirmActive {
		m = m.disarmExitConfirmation()
		m.cancelRun()
		m.exiting = true
		if len(m.flushRunIDs) > 0 {
			return m, nil
		}
		return m.quit()
	}
	m.cancelRun()
	m.exitConfirmActive = true
	m.exitConfirmSeq++
	seq := m.exitConfirmSeq
	return m, tea.Tick(ctrlCExitConfirmDuration, func(time.Time) tea.Msg {
		return exitConfirmExpiredMsg{seq: seq}
	})
}

func (m model) disarmExitConfirmation() model {
	if m.exitConfirmActive {
		m.exitConfirmActive = false
		m.exitConfirmSeq++
	}
	return m
}

func (m model) disarmCancelConfirmation() model {
	if m.cancelConfirmActive {
		m.cancelConfirmActive = false
		m.cancelConfirmSeq++
	}
	return m
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if _, ok := msg.(flushedMsg); ok {
		m.printInFlight = false
		return m.drainFlushQueue()
	}
	previews := m.attachmentPreviewSignature()
	var recapActivityCmd tea.Cmd
	switch msg.(type) {
	case tea.KeyPressMsg, tea.PasteMsg, tea.MouseMsg:
		m, recapActivityCmd = m.resetIdleRecapAfterActivity()
	}
	next, cmd := m.updateModel(msg)
	nm, ok := next.(model)
	if !ok {
		return next, cmd
	}
	nm = nm.syncChatScroll()
	nm, mouseCmd := nm.syncMouseCapture()
	nm, flushCmd := nm.settleTranscript()
	var composerCmd tea.Cmd
	switch msg.(type) {
	case tea.KeyPressMsg, tea.PasteMsg, tea.FocusMsg:
		if nm.terminalFocused {
			nm, composerCmd = nm.armComposerBlink()
		}
	}
	nm, noticeCmd := nm.ensureTransientNoticeTimer()
	nm, statuslineCmd := nm.pollStatuslineCommand(msg)
	nm, statuslineSetupCmd := nm.maybeFinalizeStatuslineSetup(msg)
	return nm, batchCommands(cmd, mouseCmd, flushCmd, recapActivityCmd, composerCmd, noticeCmd, statuslineCmd, statuslineSetupCmd, nm.attachmentImageFlushCmd(previews))
}

func batchCommands(cmds ...tea.Cmd) tea.Cmd {
	filtered := make([]tea.Cmd, 0, len(cmds))
	for _, cmd := range cmds {
		if cmd != nil {
			filtered = append(filtered, cmd)
		}
	}
	switch len(filtered) {
	case 0:
		return nil
	case 1:
		return filtered[0]
	default:
		return tea.Batch(filtered...)
	}
}

func (m model) updateModel(msg tea.Msg) (tea.Model, tea.Cmd) {
	if size, ok := msg.(tea.WindowSizeMsg); ok {
		m = m.resizeBTWParent(size)
	}
	if next, cmd, routed := m.routeBTWParentMessage(msg); routed {
		return next, cmd
	}
	switch msg := msg.(type) {
	case peerMessageMsg:
		return m.handlePeerMessageMsg(msg)
	case peerStatusMsg:
		return m.handlePeerStatus(msg.event), nil
	case peerHeldReleasedMsg:
		return m.handleReleasedPeerMessage(msg.message)
	case peerAskReplyMsg:
		return m.handlePeerAskReply(msg.message), nil
	case peerDecisionMsg:
		return m.handlePeerDecision(msg.message, msg.allow)
	case peerApprovalExpiredMsg:
		return m.handlePeerApprovalExpired(msg.messageID)
	case peerReceiptErrorMsg:
		return m.handlePeerReceiptError(msg)
	case peerRuntimeErrorMsg:
		return m.handlePeerRuntimeError(msg)
	case composerBlinkMsg:
		return m.handleComposerBlink(msg)
	case tea.BackgroundColorMsg:
		return m.handleBackgroundColor(msg)
	case updateCheckMsg:
		return m.handleUpdateCheck(msg)
	case updateCheckTickMsg:
		return m.handleUpdateCheckTick(msg)
	case tea.MouseMsg:
		if mouseRelease(msg) {
			if m.transcriptSelection.dragging {
				m = m.stopEdgeScroll()
				m.transcriptSelection.dragging = false
			}
			m.composerSelection.dragging = false
		}
		if m.terminalAttach != nil {
			return m, nil
		}
		if m.setup.visible {
			return m.handleSetupMouse(msg)
		}
		return m.handleMouse(msg)
	case transcriptCopiedMsg:
		return m.handleTranscriptCopied(msg)
	case transcriptCopyStatusExpiredMsg:
		return m.handleTranscriptCopyStatusExpired(msg)
	case transientNoticeExpiredMsg:
		return m.handleTransientNoticeExpired(msg)
	case exitConfirmExpiredMsg:
		return m.handleExitConfirmExpired(msg)
	case cancelConfirmExpiredMsg:
		return m.handleCancelConfirmExpired(msg)
	case sendNowDrainTimeoutMsg:
		return m.handleSendNowDrainTimeout(msg)
	case leaderExpiredMsg:
		return m.handleLeaderExpired(msg)
	case dragEdgeScrollTickMsg:
		return m.handleDragEdgeScrollTick(msg)
	case typedPathCheckMsg:
		return m.typedPathCheck(msg)
	case clipboardReadMsg:
		if msg.err != nil {
			m.copyStatusSeq++
			m.copyStatus = "Falha ao colar"
			seq := m.copyStatusSeq
			return m, tea.Tick(2*time.Second, func(time.Time) tea.Msg {
				return transcriptCopyStatusExpiredMsg{seq: seq}
			})
		}
		if next, ok := m.captureSTTKeyPromptPaste(msg.content); ok {
			return next, nil
		}
		if next, ok := m.captureProviderPanelPaste(msg.content); ok {
			return next, nil
		}
		if msg.content == "" {
			return m, readClipboardImageCmd()
		}
		return m.routePaste(msg.content)
	case clipboardImageMsg:
		if msg.err != nil {
			m = m.appendImageNotice(clipboardNoticeText(msg.err))
		}
		var cmds []tea.Cmd
		if msg.data != nil {
			var thumbCmd tea.Cmd
			m, thumbCmd = m.attachClipboardImage(msg.data, msg.mediaType)
			cmds = append(cmds, thumbCmd)
		}
		if len(msg.files) > 0 {
			var attachCmd tea.Cmd
			m, attachCmd = m.attachClipboardFiles(msg.files)
			cmds = append(cmds, attachCmd)
		}
		return m, tea.Batch(cmds...)
	case attachmentOpenFailedMsg:
		return m.handleAttachmentOpenFailed(msg)
	case fileLinkOpenFailedMsg:
		return m.handleFileLinkOpenFailed(msg)
	case attachmentThumbnailMsg:
		return m.handleAttachmentThumbnail(msg)
	case videoFramesMsg:
		return m.handleVideoFrames(msg)
	case tea.PasteMsg:
		if m.terminalAttach != nil {
			return m.handleTerminalAttachPaste(msg.Content)
		}
		if next, ok := m.captureSTTKeyPromptPaste(msg.Content); ok {
			return next, nil
		}
		if next, ok := m.captureProviderPanelPaste(msg.Content); ok {
			return next, nil
		}
		return m.routePaste(msg.Content)
	case dictationStartedMsg:
		return m.handleDictationStarted(msg)
	case dictationTranscribedMsg:
		return m.handleDictationTranscribed(msg)
	case sttPartialMsg:
		return m.handleDictationPartial(msg), nil
	case sttDownloadProgressMsg:
		return m.handleDictationDownloadProgress(msg), nil
	case sttDownloadProgressBytesMsg:
		return m.handleDictationDownloadProgressBytes(msg), nil
	case dictationDownloadedMsg:
		return m.handleDictationDownloaded(msg)
	case sttMicCheckedMsg:
		return m.handleSTTMicChecked(msg), nil
	case sttModelsFetchedMsg:
		return m.handleSTTModelsFetched(msg), nil
	case recTickMsg:
		return m.handleRecTick()
	case voiceHoldTickMsg:
		return m.handleVoiceHoldTick(msg)
	case sttLevelMsg:
		return m.handleDictationLevel(msg), nil
	case tea.KeyboardEnhancementsMsg:
		return m.handleKeyboardEnhancements(msg), nil
	case tea.KeyReleaseMsg:
		if keyIs(msg, tea.KeySpace) {
			m.dictation.hold.keyUp()
		}
		if m.dictation.voiceModeEnabled && voiceCaptureReleaseKey(msg) {
			return m.handleVoiceCaptureRelease()
		}
		return m, nil
	case terminalAttachTickMsg:
		return m.refreshTerminalAttach()
	case interactiveExecStartMsg:
		return m.handleInteractiveExecStart(msg)
	case terminalAutoAttachTickMsg:
		return m.pollTerminalAutoAttach(msg)
	case usageAccountResult:
		return m.handleUsageAccountResult(msg)
	case tea.KeyPressMsg:
		now := m.now()
		if !m.lastKeyTime.IsZero() && now.Sub(m.lastKeyTime) < 100*time.Millisecond {
			m.burstCount++
		} else {
			m.burstCount = 0
		}
		m.lastKeyTime = now
		if !keyIs(msg, tea.KeyEnter) {
			m.lastCharTime = now
		}
		m.composerCursorVisible = true
		if !voiceHoldPreservesLatchKey(msg, m.dictation.hold.spent) {
			m.dictation.hold.keyUp()
		}
		if m.setup.visible {
			return m.handleSetupKey(msg)
		}
		if m.sttKeyPrompt != nil {
			return m.handleSTTKeyPromptKey(msg)
		}
		if m.providerPanel != nil {
			return m.handleProviderPanelKey(msg)
		}
		if m.autoCompactPrompt != nil {
			return m.handleAutoCompactPromptKey(msg)
		}
		if m.terminalAttach != nil {
			return m.handleTerminalAttachKey(msg)
		}
		if m.renamePrompt != nil {
			return m.handleSessionRenameKey(msg)
		}
		if m.statuslinePending != nil {
			return m.handleStatuslinePendingKey(msg)
		}
		m.transcriptSelection = transcriptSelectionState{}
		m.composerSelection = composerSelectionState{}
		m.clearMouseSelection()
		if !keyCtrl(msg, 'c') {
			m = m.disarmExitConfirmation()
		}
		if !keyIs(msg, tea.KeyEsc) {
			m = m.disarmCancelConfirmation()
		}
		if m.helpOverlay {
			if keyText(msg) == "?" || keyText(msg) == "q" || keyIs(msg, tea.KeyEsc) || keyIs(msg, tea.KeyEnter) || keyCtrl(msg, 'c') {
				m.helpOverlay = false
			}
			m.burstCount = 0
			return m, nil
		}
		if m.leaderHelpOverlay {
			if keyText(msg) == "?" || keyText(msg) == "q" || keyIs(msg, tea.KeyEsc) || keyIs(msg, tea.KeyEnter) || keyCtrl(msg, 'c') {
				m.leaderHelpOverlay = false
			}
			m.burstCount = 0
			return m, nil
		}
		if next, cmd, handled := m.handlePanelKey(msg); handled {
			return next, cmd
		}
		if keyCtrl(msg, 'c') && !m.dictation.active() && m.voiceSetupPickerOpen() {
			m.picker = nil
			m.dictation.voiceAfterSetup = false
			return m, nil
		}
		if keyCtrl(msg, 'c') {
			if m.leaderPending {
				m = m.clearLeader()
			}
			return m.handleCtrlC()
		}
		if m.leaderPending {
			return m.handleLeaderKey(msg)
		}
		if keyCtrl(msg, 'x') && m.canArmLeader() {
			return m.armLeader()
		}
		if !m.transcriptDetailed && (keyCtrl(msg, 'p') || keyCtrl(msg, 'n')) {
			delta := 1
			if keyCtrl(msg, 'p') {
				delta = -1
			}
			if next, cmd, ok := m.moveModalSelection(delta); ok {
				return next, cmd
			}
			if keyCtrl(msg, 'n') {
				return m, nil
			}
		}
		if m.dictation.voiceModeEnabled && !m.transcriptDetailed && !m.runDetailsOpen && voiceHoldKey(msg) && m.noBlockingModal() && !m.subchatReadOnly() {
			next, cmd, handled := m.handleVoiceHoldSpace(msg, now)
			if handled {
				return next, cmd
			}
			m = next
		}
		switch {
		case m.runDetailsOpen:
			if keyIs(msg, tea.KeyEsc) || m.keyMatch(m.keyBindings.toggleSidebar, msg, func(tea.KeyMsg) bool { return keyCtrl(msg, 'b') }) {
				m.runDetailsOpen = false
			}
			return m, nil
		case m.keyMatch(m.keyBindings.toggleDetailed, msg, func(tea.KeyMsg) bool { return keyCtrl(msg, 'o') }):
			return m.toggleDetailedTranscript(), nil
		case m.fileView.active && m.noBlockingModal() && m.composerValue() == "" && (keyText(msg) == "d" || keyText(msg) == "f"):
			if keyText(msg) == "f" {
				return m.setFileViewMode(fileViewFull), nil
			}
			return m.setFileViewMode(fileViewDiff), nil
		case m.keyMatch(m.keyBindings.toggleMouse, msg, func(tea.KeyMsg) bool { return keyCtrl(msg, 'e') }) && canFireComposerGatedToggle(m.keyBindings.toggleMouse, defaultToggleMouseChord, m.composerValue() == ""):
			m.mouseReleased = !m.mouseReleased
			if m.mouseReleased {
				mouseKey := labelOr(m.keyBindings.toggleMouse, "Ctrl+E")
				return m.appendSystemNotice(fmt.Sprintf("Mouse liberado — arraste para selecionar e copiar. Pressione %s de novo para reativar a interação do mouse (cliques, colar com botão direito).", mouseKey)), nil
			}
			return m.showTransientNoticeInline("Interação do mouse reativada.", transientNoticeSuccess), nil
		case m.dictation.voiceModeEnabled && !m.transcriptDetailed && voiceCaptureKey(msg) && m.noBlockingModal():
			return m.handleVoiceCapturePress(msg)
		case keyIs(msg, tea.KeyEsc):
			wasConfirmingCancel := m.pending && m.cancelConfirmActive
			m = m.disarmCancelConfirmation()
			if m.dictation.active() && !wasConfirmingCancel {
				return m.cancelDictation()
			}
			if m.subchat.active {
				m.chatScrollOffset = m.subchat.exit()
				m = m.clearHover()
				return m, nil
			}
			if m.fileView.active && m.noBlockingModal() {
				return m.exitFileView(), nil
			}
			if m.mcpCommandCancel != nil {
				m.cancelMCPCommand()
				if m.mcpAddWizard != nil {
					m.mcpAddWizard.result = mcpAddWizardResult{Title: "Configuração de MCP cancelada", State: "cancelado", Message: "Ação de MCP cancelada.", ActionHint: "Editar configuração"}
					m.mcpAddWizard.step = mcpAddWizardStepResult
					return m, nil
				}
				m.transcript = appendTranscriptRow(m.transcript, transcriptRow{kind: rowSystem, tool: "mcp", text: "Ação de MCP cancelada"})
				return m, nil
			}
			if m.transcriptDetailed {
				m.transcriptDetailed = false
				return m, nil
			}
			if m.subagents.confirmStop {
				m.subagents.confirmStop = false
				return m, nil
			}
			if m.subagents.expanded && m.subagentsPanelVisible() {
				m.subagents.expanded = false
				return m, nil
			}
			if m.pendingAskUser != nil {
				return m.escapeAskUser()
			}
			if m.pendingPermission != nil && m.pendingPermission.typing {
				return m.cancelPermissionTyping()
			}
			if m.pendingSpecReview != nil {
				m.burstCount = 0
				return m.cancelSpecReview()
			}
			if m.pendingPermission != nil && m.pendingPermission.request.ToolName == tools.RequestPermissionsToolName {
				return m.resolvePermission(permissionDecisionDeny)
			}
			if m.pendingPermission != nil && m.pendingPermission.request.ToolName == peerPermissionToolName {
				return m.resolvePermission(permissionDecisionDeny)
			}
			if m.mcpAddWizard != nil {
				m.mcpAddWizard = nil
				return m, nil
			}
			if m.mcpManager != nil {
				m.mcpManager = nil
				return m, nil
			}
			if m.subagents.confirmStop {
				m.subagents.confirmStop = false
				return m, nil
			}
			if m.subagents.expanded && m.subagentsPanelVisible() {
				m.subagents.expanded = false
				return m, nil
			}
			if m.picker != nil {
				if m.picker.kind == pickerModel {
					m.clearModelPickerLoadState()
				}
				if m.picker.kind == pickerSTTDownload {
					m.dictation.voiceAfterSetup = false
				}
				m.picker = nil
				return m, nil
			}
			if m.suggestionsActive() {
				return m.dismissSuggestions(), nil
			}
			if m.selectedFile != "" {
				m.setSelectedFile("")
				return m, nil
			}
			m.clearSuggestions()
			if m.pending {
				if wasConfirmingCancel {
					m.cancelRun()
					return m, nil
				}
				m.cancelConfirmActive = true
				m.cancelConfirmSeq++
				seq := m.cancelConfirmSeq
				return m, tea.Tick(escCancelConfirmDuration, func(time.Time) tea.Msg {
					return cancelConfirmExpiredMsg{seq: seq}
				})
			}
			m.clearComposer()
			return m, nil
		case keyIs(msg, tea.KeyEnter) && (keySuper(msg, tea.KeyEnter) || keyCtrl(msg, tea.KeyEnter)):
			return m.handleInterleaveEnter(msg)
		case keyIs(msg, tea.KeyEnter):
			if m.subagentsEnterOpens() {
				return m.openSelectedSubagent()
			}
			return m.handleEnterKey(msg)
		case keyIs(msg, tea.KeyTab) && keyShift(msg):
			if m.transcriptDetailed {
				return m, nil
			}
			if m.pendingPermission != nil {
				return m.movePermissionCursor(-1), nil
			}
			if m.pendingAskUser != nil {
				return m.moveAskUserTab(-1), nil
			}
			if m.noBlockingModal() {
				m.permissionMode = nextPermissionMode(m.permissionMode)
				m = m.syncPeerIdentity()
				return m, nil
			}
		case m.keyMatch(m.keyBindings.cycleReasoning, msg, func(tea.KeyMsg) bool { return keyCtrl(msg, 't') }):
			if m.transcriptDetailed {
				return m, nil
			}
			if m.noBlockingModal() {
				return m.cycleReasoningEffort()
			}
		case m.keyMatch(m.keyBindings.toggleSidebar, msg, func(tea.KeyMsg) bool { return keyCtrl(msg, 'b') }) && canFireComposerGatedToggle(m.keyBindings.toggleSidebar, defaultToggleSidebarChord, m.composerValue() == ""):
			if !m.transcriptDetailed && m.noBlockingModal() && m.runDetailsAllowed() {
				m.runDetailsOpen = !m.runDetailsOpen
				return m, nil
			}
		case keyCtrl(msg, 'g'):
			if m.noBlockingModal() && !m.transcriptDetailed {
				if m.subchat.active {
					m.chatScrollOffset = m.subchat.exit()
					m = m.clearHover()
					m.subagents.expanded = true
					return m, nil
				}
				if m.subagentsPanelVisible() {
					m.subagents.expanded = !m.subagents.expanded
					m.subagents.confirmStop = false
					return m, nil
				}
			}
		case keyCtrl(msg, 'v'), keySuper(msg, 'v'), keyAlt(msg) && keyIs(msg, 'v'):
			if m.noBlockingModal() {
				return m, readClipboardImageCmd()
			}
		case keyCtrl(msg, 'f'):
			if m.picker != nil && m.picker.kind == pickerModel {
				if m.modelPickerIsLoading() {
					return m, nil
				}
				return m.toggleModelFavorite(), nil
			}
		case keyText(msg) == "?" && !keyAlt(msg) && !keyHasMod(msg, tea.ModCtrl):
			if m.composerValue() == "" && m.noBlockingModal() && !m.transcriptDetailed && !m.subchat.active && !m.suggestionsActive() {
				m.helpOverlay = true
				return m, nil
			}
		case keyText(msg) == "x" && !keyAlt(msg) && !keyHasMod(msg, tea.ModCtrl):
			if m.subagents.expanded && m.subagentsPanelVisible() && m.composerValue() == "" && m.noBlockingModal() && !m.transcriptDetailed && !m.subchat.active && !m.suggestionsActive() {
				rows := m.subagents.visibleRows(m.now())
				if m.subagents.selected >= 0 && m.subagents.selected < len(rows) {
					m.subagents.confirmStop = true
					m.subagents.confirmKey = rows[m.subagents.selected].key
					return m, nil
				}
			}
			if m.subchat.active && len(m.subchatPanelOrder()) > 0 && m.composerValue() == "" && m.noBlockingModal() && !m.transcriptDetailed && !m.suggestionsActive() {
				m.subagents.confirmStop = true
				m.subagents.confirmKey = m.subchatOpenRowKey()
				return m, nil
			}
		case keyBackspace(msg):
			if m.pendingPermission != nil && m.pendingPermission.typing {
				var cmd tea.Cmd
				m.input, cmd = m.input.Update(msg)
				return m, cmd
			}
			if m.picker != nil {
				if m.modelPickerIsLoading() {
					return m, nil
				}
				m.picker.deleteQueryRune()
				return m, nil
			}
			if m.composerValue() == "" {
				if next, cmd, removed := m.removeLastAttachment(); removed {
					return next, cmd
				}
			}
		case keyIs(msg, tea.KeyTab):
			if m.transcriptDetailed {
				return m, nil
			}
			if m.pendingPermission != nil {
				return m.movePermissionCursor(1), nil
			}
			if m.pendingAskUser != nil {
				return m.moveAskUserTab(1), nil
			}
			if m.mcpAddWizard != nil {
				m.burstCount = 0
				return m.handleMCPAddWizardKey(msg)
			}
			if m.mcpManager != nil {
				m.burstCount = 0
				return m.handleMCPManagerKey(msg)
			}
			if m.picker == nil && m.suggestionsActive() {
				m.moveSuggestion(1)
				return m, nil
			}
		case keyIs(msg, tea.KeyPgUp):
			m = m.clearHover()
			return m.scrollChat(m.chatPageScrollLines()), nil
		case keyIs(msg, tea.KeyPgDown):
			m = m.clearHover()
			return m.scrollChat(-m.chatPageScrollLines()), nil
		case keyShift(msg) && keyIs(msg, tea.KeyUp):
			if m.transcriptDetailed {
				return m, nil
			}
			if m.suggestionsActive() {
				break
			}
			if next, cmd, ok := m.moveModalSelection(-1); ok {
				return next, cmd
			}
			if m.composerValue() != "" {
				break
			}
			m = m.clearHover()
			return m.scrollChat(1), nil
		case keyShift(msg) && keyIs(msg, tea.KeyDown):
			if m.transcriptDetailed {
				return m, nil
			}
			if m.suggestionsActive() {
				break
			}
			if next, cmd, ok := m.moveModalSelection(1); ok {
				return next, cmd
			}
			if m.composerValue() != "" {
				break
			}
			m = m.clearHover()
			return m.scrollChat(-1), nil
		case keyIs(msg, tea.KeyDown):
			if m.transcriptDetailed {
				m = m.clearHover()
				return m.scrollChat(-1), nil
			}
			if next, cmd, ok := m.moveModalSelection(1); ok {
				return next, cmd
			}
			if !m.subchat.active && !m.historyRecallActive() && m.subagentsPanelVisible() && m.composerCursorOnLastVisualLine() {
				if m.subagents.expanded {
					m.subagents.selectNext()
				} else {
					m.subagents.expanded = true
				}
				return m, nil
			}
			if next, ok := m.moveComposerVisualCursor(1); ok {
				return next, nil
			}
			if m.historyRecallActive() {
				return m.recallHistory(1), nil
			}
		case keyIs(msg, tea.KeyUp):
			if m.subchat.active {
				m.chatScrollOffset = m.subchat.exit()
				m = m.clearHover()
				return m, nil
			}
			if m.transcriptDetailed {
				m = m.clearHover()
				return m.scrollChat(1), nil
			}
			if next, cmd, ok := m.moveModalSelection(-1); ok {
				return next, cmd
			}
			if next, ok := m.moveComposerVisualCursor(-1); ok {
				return next, nil
			}
			if m.pendingSpecReview == nil {
				if m.hasQueuedMessage() {
					return m.popQueuedMessageForEdit(), nil
				}
				if next, ok := m.popInterleaveForEdit(); ok {
					return next, nil
				}
			}
			if m.subagents.expanded && m.subagentsPanelVisible() {
				m.subagents.selectPrev()
				return m, nil
			}
			if m.historyRecallActive() {
				return m.recallHistory(-1), nil
			}
		case keyIs(msg, tea.KeyLeft), keyIs(msg, tea.KeyRight):
			if m.subchat.active && len(m.subchatPanelOrder()) > 1 && m.composerValue() == "" {
				delta := 1
				if keyIs(msg, tea.KeyLeft) {
					delta = -1
				}
				next, cmd := m.stepSubchatPanel(delta)
				return next, cmd
			}
		case keyCtrl(msg, 'u'):
			if m.transcriptDetailed {
				return m, nil
			}
			if m.pendingPermission != nil {
				return m.movePermissionCursor(-1), nil
			}
			if m.pendingAskUser != nil {
				return m.moveAskUserCursor(-1), nil
			}
			if m.mcpAddWizard != nil || m.mcpManager != nil || m.picker != nil || m.pendingSpecReview != nil {
				break
			}
			if m.composerValue() != "" {
				break
			}
			m = m.clearHover()
			return m.scrollChat(m.chatPageScrollLines()), nil
		case keyCtrl(msg, 'd'):
			if m.transcriptDetailed {
				return m, nil
			}
			if m.pendingPermission != nil {
				return m.movePermissionCursor(1), nil
			}
			if m.pendingAskUser != nil {
				return m.moveAskUserCursor(1), nil
			}
			if m.mcpAddWizard != nil || m.mcpManager != nil || m.picker != nil || m.pendingSpecReview != nil {
				break
			}
			if m.composerValue() != "" {
				break
			}
			m = m.clearHover()
			return m.scrollChat(-m.chatPageScrollLines()), nil
		}
		if m.transcriptDetailed {
			return m, nil
		}
		if m.pendingAskUser != nil {
			_, state, ok := m.pendingAskUser.activeQuestion()
			if !ok {
				return m, nil
			}
			if !state.typing && keyPrintable(msg) {
				state.typing = true
				m.input.SetValue("")
			}
			if state.typing {
				var cmd tea.Cmd
				m.input, cmd = m.input.Update(msg)
				return m, cmd
			}
			return m, nil
		}
		if m.pendingSpecReview != nil {
			m.burstCount = 0
			return m.handleSpecReviewKey(msg)
		}
		if m.pendingPermission != nil {
			if m.pendingPermission.typing {
				var cmd tea.Cmd
				m.input, cmd = m.input.Update(msg)
				return m, cmd
			}
			m.burstCount = 0
			return m.handlePermissionKey(msg)
		}
		if m.mcpAddWizard != nil {
			m.burstCount = 0
			return m.handleMCPAddWizardKey(msg)
		}
		if m.mcpManager != nil {
			m.burstCount = 0
			return m.handleMCPManagerKey(msg)
		}
		if m.picker != nil {
			if m.modelPickerIsLoading() {
				return m, nil
			}
			if keyPrintable(msg) {
				m.picker.appendQuery(keyRunes(msg))
			}
			return m, nil
		}
		if next, cmd, ok := m.subagentsConfirmKey(msg); ok {
			return next, cmd
		}
		if m.subchatReadOnly() {
			return m, nil
		}
		if next, ok := m.applyComposerKey(msg); ok {
			next, checkCmd, scheduled := next.afterComposerKey(msg)
			if scheduled {
				return next, checkCmd
			}
			return next, nil
		}
		if m.composerActive && strings.Contains(m.composer.text, "\n") {
			return m, nil
		}
		var cmd tea.Cmd
		m.input, cmd = m.input.Update(msg)
		m.resetComposerFromInput()
		m.recomputeSuggestions()
		next, checkCmd, scheduled := m.afterComposerKey(msg)
		if scheduled {
			return next, tea.Batch(cmd, checkCmd)
		}
		return next, cmd
	case tea.FocusMsg:
		m.terminalFocused = true
		m.composerCursorVisible = true
		if m.notifier != nil {
			m.notifier.SetFocused(true)
		}
		return m, nil
	case tea.BlurMsg:
		m.terminalFocused = false
		m.composerCursorVisible = false
		m.composerBlinkTicking = false
		m.composerBlinkSeq++
		if m.notifier != nil {
			m.notifier.SetFocused(false)
		}
		return m, nil
	case toolCallStreamStartMsg:
		return m.handleToolCallStreamStart(msg)
	case toolCallStreamDeltaMsg:
		return m.handleToolCallStreamDelta(msg)
	case agentTextMsg:
		return m.handleAgentText(msg)
	case agentReasoningMsg:
		return m.handleAgentReasoning(msg)
	case agentRetryWaitMsg:
		return m.handleAgentRetryWait(msg)
	case agentRetryClearMsg:
		return m.handleAgentRetryClear(msg)
	case spinner.TickMsg:
		return m.handleSpinnerTick(msg)
	case streamingFadeTickMsg:
		return m.handleStreamingFadeTick(msg)
	case streamClearFlushMsg:
		return m.handleStreamClearFlush(msg)
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		if msg.Width < runDetailsMinWidth {
			m.runDetailsOpen = false
		}
		m = m.clearHover()
		m.lineAges = nil
		m.lastStreamActivity = m.now()
		m.input.SetWidth(maxInt(20, chatWidth(msg.Width)-14))
		m = m.resizeAttachedTerminalPTY()
		if !m.altScreen && !m.headerPrinted && msg.Width > 0 {
			m.headerPrinted = true
			m.flushQueue = append(m.flushQueue, m.titleBar(chatWidth(msg.Width)))
		}
		return m, m.ensureSpinnerTick()
	case permissionRequestMsg:
		return m.handlePermissionRequest(msg)
	case askUserRequestMsg:
		return m.handleAskUserRequest(msg)
	case loopTickMsg:
		return m.handleLoopTick(msg)
	case agentResponseMsg:
		return m.handleAgentResponse(msg)
	case snapshotWriteFailedMsg:
		return m.handleSnapshotWriteFailed(msg)
	case sessionTitleGeneratedMsg:
		return m.handleSessionTitleGenerated(msg)
	case recapIdleMsg:
		return m.handleRecapIdle(msg)
	case recapGeneratedMsg:
		return m.handleRecapGenerated(msg)
	case compactResultMsg:
		return m.handleCompactResult(msg)
	case planUpdateMsg:
		return m.handlePlanUpdate(msg)
	case planStepExplanationMsg:
		return m.handlePlanStepExplanation(msg)
	case agentUsageProgressMsg:
		return m.handleAgentUsageProgress(msg)
	case agentCompactionContextMsg:
		return m.handleAgentCompactionContext(msg)
	case agentUsageMsg:
		return m.handleAgentUsage(msg)
	case specialistStartMsg:
		return m.handleSpecialistStart(msg)
	case specialistCompleteMsg:
		return m.handleSpecialistComplete(msg)
	case subagentStopDoneMsg:
		return m.handleSubagentStopDone(msg)
	case specialistProgressMsg:
		return m.handleSpecialistProgress(msg)
	case specialistUsageMsg:
		return m.handleSpecialistUsage(msg)
	case agentRowMsg:
		return m.handleAgentRow(msg)
	case videoJobEventMsg:
		return m.handleVideoJobEvent(msg.event)
	case swarmSessionsMsg:
		return m.handleSwarmSessions(msg)
	case doctorCommandResultMsg:
		return m.handleDoctorCommandResult(msg)
	case sandboxSetupCommandResultMsg:
		return m.handleSandboxSetupCommandResult(msg)
	case prStateMsg:
		return m.handlePRState(msg)
	case gitSweepMsg:
		return m.handleGitSweepMsg(msg), nil
	case prWatcherStartedMsg:
		return m.handlePRWatcherStarted(msg)
	case bashResultMsg:
		return m.handleBashResult(msg)
	case statuslineCmdMsg:
		return m.applyStatuslineCmdMsg(msg)
	case statuslineSetupValidatedMsg:
		return m.applyStatuslineSetupValidated(msg), nil
	case statuslineTickMsg:
		return m.handleStatuslineTick(msg)
	case setupKeyCheckMsg:
		return m.applySetupKeyCheck(msg), nil
	case setupDeviceStartedMsg:
		return m.applySetupDeviceStarted(msg)
	case setupDeviceDoneMsg:
		return m.applySetupDeviceDone(msg)
	case setupBrowserOpenedMsg:
		return m.applySetupBrowserOpened(msg), nil
	case modelPickerModelsDiscoveredMsg:
		return m.applyModelPickerModelsDiscovered(msg), nil
	case providerSnapshotMsg:
		return m.applyProviderSnapshotMsg(msg)
	case providerOAuthURLMsg:
		return m.applyProviderOAuthURL(msg)
	case providerConnectDoneMsg:
		return m.applyProviderConnectDone(msg)
	case providerDisconnectDoneMsg:
		return m.applyProviderDisconnectDone(msg)
	case mcpCommandResultMsg:
		return m.applyMCPCommandResultMessage(msg), nil
	case mcpReconnectResultMsg:
		return m.applyMCPReconnectResult(msg), nil
	}

	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	return m, cmd
}

func (m model) View() tea.View {
	var content string
	if m.setup.visible {
		content = m.setupView(chatWidth(m.width))
	} else if m.helpOverlay || m.leaderHelpOverlay || !m.transcriptDetailed {
		content = m.transcriptView()
	} else {
		content = m.detailedTranscriptView()
	}
	for index, renderer := range m.attachmentRenderers {
		renderer.Set(m.attachmentImageDraw(index))
	}

	view := tea.NewView(content)
	view.AltScreen = m.altScreen
	view.ReportFocus = true
	view.KeyboardEnhancements.ReportEventTypes = m.dictation.voiceModeEnabled
	if m.wantsMouseCapture() {
		view.MouseMode = mouseModeFor(runtime.GOOS, os.Getenv, isRunningUnderPRoot())
	}
	return view
}

func (m model) transcriptEmpty() bool {
	for _, row := range m.transcript {
		if row.kind != rowWelcome {
			return false
		}
	}
	return true
}

func (m model) transcriptView() string {
	width := chatWidth(m.width)

	if m.subchat.active {
		navBar := renderSubchatNavBar(m.subchat.childSessionTitle, width)
		if panelNav, ok := m.renderSubchatPanelNavBar(width); ok {
			navBar = panelNav
		}
		childBodyItems := m.transcriptBodyItemsFromRows(m.subchat.childRows, width)
		footer := m.footerView(width)
		if m.altScreen && m.height > 0 {
			return m.scrollableTranscriptItemsView(navBar, childBodyItems, footer, width, "")
		}
		bodyLayout := layoutTranscriptBodyItems(childBodyItems)
		body := navBar + "\n\n" + bodyLayout.String()
		return body + footer
	}

	helpOverlayContent := ""
	if m.helpOverlay {
		helpOverlayContent = m.renderKeybindingHelpOverlay(width)
	}
	leaderHelpOverlayContent := ""
	if m.leaderHelpOverlay {
		leaderHelpOverlayContent = m.renderLeaderHelpOverlay(width)
	}

	suggestionOverlay := m.suggestionOverlay(width)
	runDetailsOverlay := m.runDetailsOverlay(width)
	mcpAddOverlay := m.mcpAddWizardOverlay(width)
	mcpOverlay := m.mcpManagerOverlay(width)
	pickerOverlay := m.pickerOverlay(width)
	sttKeyOverlay := m.sttKeyPromptOverlay(width)
	providerOverlay := m.providerPanelOverlay(width)
	autoCompactOverlay := m.autoCompactPromptOverlay(width)
	terminalAttachOverlay := m.terminalAttachOverlay(width)
	viewportOverlay := ""
	switch {
	case terminalAttachOverlay != "":
		viewportOverlay = terminalAttachOverlay
	case sttKeyOverlay != "":
		viewportOverlay = sttKeyOverlay
	case providerOverlay != "":
		viewportOverlay = providerOverlay
	case autoCompactOverlay != "":
		viewportOverlay = autoCompactOverlay
	case helpOverlayContent != "":
		viewportOverlay = helpOverlayContent
	case leaderHelpOverlayContent != "":
		viewportOverlay = leaderHelpOverlayContent
	case runDetailsOverlay != "":
		viewportOverlay = runDetailsOverlay
	case mcpAddOverlay != "":
		viewportOverlay = mcpAddOverlay
	case mcpOverlay != "":
		viewportOverlay = mcpOverlay
	case pickerOverlay != "":
		viewportOverlay = pickerOverlay
	case suggestionOverlay != "":
		viewportOverlay = suggestionOverlay
	}
	inlineOverlay := viewportOverlay
	if helpOverlayContent != "" || leaderHelpOverlayContent != "" {
		inlineOverlay = ""
	}
	emptyOverlay := ""
	if m.transcriptEmpty() && !m.pending && inlineOverlay != "" {
		emptyOverlay = inlineOverlay
	}
	bodyItems := m.transcriptBodyItems(width, emptyOverlay, false)

	footer := m.footerView(width)

	overlayForViewport := viewportOverlay
	if m.transcriptEmpty() && !m.pending && inlineOverlay != "" {
		overlayForViewport = ""
	}

	if m.altScreen && m.height > 0 {
		header := m.pinnedTitleBar(width)
		return m.scrollableTranscriptItemsView(header, bodyItems, footer, width, overlayForViewport)
	}

	bodyLayout := layoutTranscriptBodyItems(bodyItems)
	body := bodyLayout.String()
	if overlayForViewport != "" {
		body += "\n" + overlayForViewport + "\n"
	}
	return body + footer
}

func (m model) titleBarInTranscriptBody() bool {
	return !m.altScreen && !m.headerPrinted
}

func (m model) pinnedTitleBar(width int) string {
	if !m.altScreen || m.height <= 0 {
		return ""
	}
	if m.fileView.active {
		return m.fileViewNavBar(width)
	}
	return m.titleBar(width)
}

func (m model) footerView(width int) string {
	var footer strings.Builder
	if m.terminalAttach != nil {
		return m.statusLine(width)
	}
	if m.renamePrompt != nil {
		footer.WriteString(m.sessionRenamePromptView(width))
		footer.WriteString("\n")
		footer.WriteString(m.statusLine(width))
		return footer.String()
	}
	if m.pendingAskUser != nil {
		footer.WriteString(renderAskUserQuestionnaire(*m.pendingAskUser, m.input.Value(), width))
		footer.WriteString("\n")
		footer.WriteString(m.statusLine(width))
		return footer.String()
	}
	if m.pendingPermission != nil {
		footer.WriteString(m.statusLine(width))
		return footer.String()
	}
	if m.subchat.active && len(m.subchatPanelOrder()) > 0 {
		if notice := strings.TrimSpace(m.transientNoticeLine(width)); notice != "" {
			footer.WriteString(notice)
			footer.WriteString("\n")
		}
		footer.WriteString(subchatReadonlyBox(width))
		footer.WriteString("\n")
		if subFooter, ok := m.renderSubchatPanelFooter(width); ok {
			footer.WriteString(subFooter)
			return footer.String()
		}
	}
	if copyStatus := strings.TrimSpace(m.copyStatus); copyStatus != "" {
		footer.WriteString(rightAlignedLine(qgTheme.ink.Render(copyStatus), width))
	} else if notice := m.transientNoticeLine(width); notice != "" {
		footer.WriteString(notice)
	} else if recap := strings.TrimSpace(m.idleRecap); recap != "" {
		footer.WriteString(fitStyledLine("  "+qgTheme.faint.Render("※ "+recap), width))
	} else if left, right := m.composerIdleHint(), m.jumpToBottomHint(); left != "" || right != "" {
		footer.WriteString(fitStyledLine(joinHeaderLine("  "+left, right, width), width))
	}
	footer.WriteString("\n")
	footer.WriteString(m.composerBox(width))
	footer.WriteString("\n")
	if expanded := m.renderSubagentsExpandedBox(width); expanded != "" {
		footer.WriteString(expanded)
		footer.WriteString("\n")
	} else if compact := m.subagentsCompactLine(width); compact != "" {
		footer.WriteString(compact)
		footer.WriteString("\n")
	}
	if video := m.videoJobsLine(width); video != "" {
		footer.WriteString(video)
		footer.WriteString("\n")
	}
	footer.WriteString(m.statusLine(width))
	return footer.String()
}

func (m model) composerIdleHint() string {
	if m.leaderPending {
		return qgTheme.faint.Render("Ctrl+X — await shortcut (m model · p provider · ? list · Esc cancel)")
	}
	if !m.altScreen || m.pending || m.composerValue() != "" || !m.noBlockingModal() ||
		m.subchat.active || m.suggestionsActive() || m.transcriptDetailed {
		return ""
	}
	sidebarKey := labelOr(m.keyBindings.toggleSidebar, "Ctrl+B")
	detailKey := labelOr(m.keyBindings.toggleDetailed, "Ctrl+O")
	mouseKey := labelOr(m.keyBindings.toggleMouse, "Ctrl+E")

	var hint string
	switch widthTier(m.width) {
	case tierTiny:
		return ""
	case tierNarrow:
		hint = "? shortcuts"
	case tierMedium:
		parts := []string{"? shortcuts", "Ctrl+X cmds"}
		if m.runDetailsAvailable() {
			parts = append(parts, sidebarKey+" details")
		}
		hint = strings.Join(parts, " · ")
	default:
		parts := []string{"? shortcuts", "Ctrl+X cmds"}
		if m.runDetailsAvailable() {
			parts = append(parts, sidebarKey+" details")
		}
		parts = append(parts, detailKey+" detail", mouseKey+" copy", "Shift+Tab mode")
		hint = strings.Join(parts, " · ")
	}
	return qgTheme.faint.Render(hint)
}

func (m model) jumpToBottomHint() string {
	if m.chatScrollOffset <= 0 {
		return ""
	}
	return qgTheme.faint.Render(fmt.Sprintf("↓ %d more · PgDn", m.chatScrollOffset))
}

type tuiRect struct {
	x      int
	y      int
	width  int
	height int
}

func (r tuiRect) contains(x int, y int) bool {
	return x >= r.x && y >= r.y && x < r.x+r.width && y < r.y+r.height
}

func (r tuiRect) local(x int, y int) (int, int, bool) {
	if !r.contains(x, y) {
		return 0, 0, false
	}
	return x - r.x, y - r.y, true
}

type transcriptFrameLayout struct {
	width           int
	height          int
	headerRect      tuiRect
	bodyRect        tuiRect
	footerRect      tuiRect
	composerRect    tuiRect
	statusRect      tuiRect
	headerLines     []string
	bodyHeight      int
	footerLines     []string
	fullFooterLines []string
	footerClip      int
}

func (m model) scrollableTranscriptFrame(header string, footer string) transcriptFrameLayout {
	headerLines := viewLines(header)
	fullFooterLines := viewLines(footer)
	footerLines := append([]string(nil), fullFooterLines...)

	maxFooterLines := maxInt(0, m.height-1)
	if len(footerLines) > maxFooterLines {
		footerLines = footerLines[len(footerLines)-maxFooterLines:]
	}
	if len(headerLines)+len(footerLines) >= m.height {
		maxHeaderLines := maxInt(0, m.height-len(footerLines)-1)
		if len(headerLines) > maxHeaderLines {
			headerLines = headerLines[:maxHeaderLines]
		}
	}
	if len(headerLines)+len(footerLines) >= m.height {
		maxFooterLines = maxInt(0, m.height-len(headerLines)-1)
		if len(footerLines) > maxFooterLines {
			footerLines = footerLines[len(footerLines)-maxFooterLines:]
		}
	}

	bodyHeight := m.height - len(headerLines) - len(footerLines)
	if bodyHeight < 1 {
		bodyHeight = 1
	}
	width := m.chatColumnWidth()
	footerTop := len(headerLines) + bodyHeight
	frame := transcriptFrameLayout{
		width:           width,
		height:          m.height,
		headerRect:      tuiRect{width: width, height: len(headerLines)},
		bodyRect:        tuiRect{y: len(headerLines), width: width, height: bodyHeight},
		footerRect:      tuiRect{y: footerTop, width: width, height: len(footerLines)},
		headerLines:     headerLines,
		bodyHeight:      bodyHeight,
		footerLines:     footerLines,
		fullFooterLines: fullFooterLines,
		footerClip:      maxInt(0, len(fullFooterLines)-len(footerLines)),
	}
	frame.composerRect = frame.footerSubrect(viewLines(m.composerBox(width)))
	if len(fullFooterLines) > 0 {
		frame.statusRect = frame.footerLineRect(len(fullFooterLines) - 1)
	}
	return frame
}

func (f transcriptFrameLayout) footerSubrect(sequence []string) tuiRect {
	if len(sequence) == 0 || len(f.footerLines) == 0 {
		return tuiRect{}
	}
	top := lineSequenceIndex(f.fullFooterLines, sequence)
	if top < 0 {
		return tuiRect{}
	}
	visibleTop := maxInt(top, f.footerClip)
	visibleBottom := minInt(top+len(sequence), f.footerClip+len(f.footerLines))
	if visibleTop >= visibleBottom {
		return tuiRect{}
	}
	return tuiRect{
		y:      f.footerRect.y + visibleTop - f.footerClip,
		width:  f.width,
		height: visibleBottom - visibleTop,
	}
}

func (f transcriptFrameLayout) footerLineRect(line int) tuiRect {
	if line < f.footerClip || line >= f.footerClip+len(f.footerLines) {
		return tuiRect{}
	}
	return tuiRect{
		y:      f.footerRect.y + line - f.footerClip,
		width:  f.width,
		height: 1,
	}
}

func (m model) scrollableTranscriptItemsView(header string, items []transcriptBodyItem, footer string, width int, overlay string) string {
	frame := m.scrollableTranscriptFrame(header, footer)
	metrics := measureTranscriptBodyItems(items, m.transcriptBodyHeights)
	window := transcriptViewportForLayout(metrics, frame, m.chatScrollOffset).window()
	body := layoutVisibleTranscriptBodyItems(items, metrics, window)
	m.placeMediaDraws(width, frame, items, metrics, window, overlay)

	return m.renderScrollableTranscriptWindow(frame, body.lines, window, width, overlay)
}

func (m model) renderScrollableTranscriptWindow(frame transcriptFrameLayout, bodyWindow []string, window transcriptViewportWindow, width int, overlay string) string {
	for len(bodyWindow) < window.height {
		bodyWindow = append(bodyWindow, "")
	}
	bodyWindow = overlayViewportLines(bodyWindow, overlay, width)

	lines := make([]string, 0, len(frame.headerLines)+len(bodyWindow)+len(frame.footerLines))
	lines = append(lines, frame.headerLines...)
	lines = append(lines, bodyWindow...)
	lines = append(lines, frame.footerLines...)
	for index, line := range lines {
		lines[index] = fitStyledLine(line, width)
	}
	return strings.Join(lines, "\n")
}

func overlayViewportLines(lines []string, overlay string, width int) []string {
	if strings.TrimSpace(overlay) == "" || len(lines) == 0 {
		return lines
	}
	overlayLines := viewLines(overlay)
	if len(overlayLines) == 0 {
		return lines
	}
	left, overlayLines, overlayWidth := normalizeOverlayBlock(overlayLines, width)
	if overlayWidth <= 0 {
		return lines
	}
	for index := range lines {
		lines[index] = scrimViewportLine(lines[index], width)
	}
	start := maxInt(0, (len(lines)-len(overlayLines))/2)
	for offset, line := range overlayLines {
		target := start + offset
		if target >= len(lines) {
			break
		}
		lines[target] = overlayViewportLine(lines[target], line, left, overlayWidth, width)
	}
	return lines
}

func scrimViewportLine(line string, width int) string {
	if strings.TrimSpace(ansi.Strip(line)) == "" {
		return line
	}
	if !hasExternalANSIStyle(line) {
		return qgTheme.faint.Render(line)
	}

	const faintSGR = "\x1b[2m"
	const resetSGR = "\x1b[0m"
	var out strings.Builder
	out.Grow(len(line) + 16)
	out.WriteString(faintSGR)
	for index := 0; index < len(line); {
		if line[index] == '\x1b' {
			if end := ansiSequenceEnd(line, index); end > index {
				sequence := line[index:end]
				out.WriteString(sequence)
				if sgrClearsFaint(sequence) {
					out.WriteString(faintSGR)
				}
				index = end
				continue
			}
		}
		out.WriteByte(line[index])
		index++
	}
	out.WriteString(resetSGR)
	return out.String()
}

func sgrClearsFaint(sequence string) bool {
	if !strings.HasPrefix(sequence, "\x1b[") || !strings.HasSuffix(sequence, "m") {
		return false
	}
	params := strings.TrimSuffix(strings.TrimPrefix(sequence, "\x1b["), "m")
	if params == "" {
		return true
	}
	for _, param := range strings.Split(params, ";") {
		if param == "0" || param == "22" {
			return true
		}
	}
	return false
}

func normalizeOverlayBlock(lines []string, width int) (int, []string, int) {
	left := -1
	for _, line := range lines {
		if strings.TrimSpace(ansi.Strip(line)) == "" {
			continue
		}
		spaces := leadingPlainSpaces(line)
		if left < 0 || spaces < left {
			left = spaces
		}
	}
	if left < 0 {
		left = 0
	}
	left = minInt(left, maxInt(0, width-1))

	trimmed := make([]string, 0, len(lines))
	blockWidth := 0
	for _, line := range lines {
		if left > 0 && len(line) >= left {
			line = line[left:]
		}
		trimmed = append(trimmed, line)
		blockWidth = maxInt(blockWidth, lipgloss.Width(line))
	}
	blockWidth = minInt(blockWidth, maxInt(0, width-left))
	return left, trimmed, blockWidth
}

func leadingPlainSpaces(line string) int {
	spaces := 0
	for spaces < len(line) && line[spaces] == ' ' {
		spaces++
	}
	return spaces
}

func overlayViewportLine(base string, overlay string, left int, overlayWidth int, width int) string {
	if width <= 0 {
		return ""
	}
	left = clampInt(left, 0, width)
	overlayWidth = minInt(overlayWidth, width-left)
	rightStart := minInt(width, left+overlayWidth)

	base = fitStyledLine(base, width)
	prefix := padStyledLine(ansi.Cut(base, 0, left), left)
	panel := padStyledLine(overlay, overlayWidth)
	suffix := padStyledLine(ansi.Cut(base, rightStart, width), width-rightStart)
	return prefix + panel + suffix
}

func padStyledLine(line string, width int) string {
	if width <= 0 {
		return ""
	}
	line = fitStyledLine(line, width)
	if pad := width - lipgloss.Width(line); pad > 0 {
		line += strings.Repeat(" ", pad)
	}
	return line
}

func viewLines(value string) []string {
	if value == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(value, "\n"), "\n")
}

func (m model) scrollChat(delta int) model {
	if !m.altScreen || delta == 0 {
		return m
	}
	viewport, ok := m.chatTranscriptViewport()
	if !ok {
		return m
	}
	m.chatScrollOffset = viewport.scroll(delta).offset
	if m.chatScrollOffset == 0 {
		m.chatBodyLines = 0
	}
	return m
}

func (m model) chatScrollMetrics() (int, int) {
	viewport, ok := m.chatTranscriptViewport()
	if !ok {
		return 0, 0
	}
	return viewport.totalLines, viewport.maxOffset()
}

func (m model) chatTranscriptViewport() (transcriptViewport, bool) {
	if !m.altScreen || m.height <= 0 {
		return transcriptViewport{}, false
	}
	width := m.chatColumnWidth()
	if m.subchat.active {
		navBar := renderSubchatNavBar(m.subchat.childSessionTitle, width)
		if panelNav, ok := m.renderSubchatPanelNavBar(width); ok {
			navBar = panelNav
		}
		items := m.transcriptBodyItemsFromRows(m.subchat.childRows, width)
		body := measureTranscriptBodyItems(items, m.transcriptBodyHeights)
		frame := m.scrollableTranscriptFrame(navBar, m.footerView(width))
		return transcriptViewportForLayout(body, frame, m.chatScrollOffset), true
	}
	if m.transcriptDetailed {
		items := m.transcriptBodyItems(width, "", true)
		body := measureTranscriptBodyItems(items, m.transcriptBodyHeights)
		header := detailedTranscriptHeader(width) + "\n" + qgTheme.line.Render(strings.Repeat("-", width))
		footer := m.detailedTranscriptFooter(width)
		frame := m.scrollableTranscriptFrame(header, footer)
		return transcriptViewportForLayout(body, frame, m.chatScrollOffset), true
	}
	items := m.transcriptBodyItems(width, "", false)
	body := measureTranscriptBodyItems(items, m.transcriptBodyHeights)
	frame := m.scrollableTranscriptFrame(m.pinnedTitleBar(width), m.footerView(width))
	return transcriptViewportForLayout(body, frame, m.chatScrollOffset), true
}

func (m model) syncChatScroll() model {
	if !m.altScreen || m.chatScrollOffset <= 0 {
		m.chatBodyLines = 0
		return m
	}
	current, maxOffset := m.chatScrollMetrics()
	m.chatScrollOffset = clampInt(m.chatScrollOffset, 0, maxOffset)
	if m.chatScrollOffset <= 0 {
		m.chatBodyLines = 0
		return m
	}
	if m.chatBodyLines == 0 {
		m.chatBodyLines = current
		return m
	}
	m.chatScrollOffset = clampInt(m.chatScrollOffset+current-m.chatBodyLines, 0, maxOffset)
	m.chatBodyLines = current
	return m
}

func (m model) chatPageScrollLines() int {
	if m.height <= 0 {
		return 10
	}
	return maxInt(3, m.height-8)
}

func (m model) liveReasoningBodyCap() int {
	if m.height <= 0 {
		return 0
	}
	return maxInt(6, m.height/2)
}

type streamingInterimUnitKind int

const (
	streamingInterimUnitStatic streamingInterimUnitKind = iota
	streamingInterimUnitAssistant
)

type streamingInterimUnit struct {
	kind   streamingInterimUnitKind
	start  int
	height int
	lines  []string
}

type streamingInterimLayout struct {
	units         []streamingInterimUnit
	height        int
	markdownStart int
	markdownCount int
	cursorExtra   bool
}

func (layout streamingInterimLayout) unitAt(y int) (streamingInterimUnit, int, bool) {
	for _, unit := range layout.units {
		if y >= unit.start && y < unit.start+unit.height {
			return unit, y - unit.start, true
		}
	}
	return streamingInterimUnit{}, 0, false
}

func (m model) streamingInterimLayout(width int) streamingInterimLayout {
	text := strings.TrimRight(m.streamingTextString(), "\n")
	reasoning := strings.TrimRight(m.streamingReasoningString(), "\n")
	layout := streamingInterimLayout{}
	addStatic := func(lines []string) {
		if len(lines) == 0 {
			return
		}
		layout.units = append(layout.units, streamingInterimUnit{
			kind:   streamingInterimUnitStatic,
			start:  layout.height,
			height: len(lines),
			lines:  lines,
		})
		layout.height += len(lines)
	}
	if strings.TrimSpace(reasoning) != "" {
		addStatic(viewLines(renderReasoningBlock(reasoning, m.streamingReasoningExpanded, width, true, 0, m.liveReasoningBodyCap())))
	}
	if strings.TrimSpace(text) == "" {
		if writing := m.streamingToolCallView(width); writing != "" {
			addStatic(viewLines(writing))
		}
		addStatic(viewLines(m.workingStatusLine()))
		if reasoning != "" && !m.streamingReasoningExpanded {
			for _, line := range reasoningPreviewLines(reasoning, width) {
				addStatic([]string{line})
			}
		}
		return layout
	}

	measure := assistantMeasure(width)
	layout.markdownCount = streamingAssistantMarkdownLineCount(text, measure, width)
	last := renderStreamingAssistantMarkdownRange(text, measure, width, layout.markdownCount-1, layout.markdownCount)
	layout.cursorExtra = layout.markdownCount == 0
	if width > 0 && len(last) > 0 {
		styledLast := m.styleStreamingLine(last[0], layout.markdownCount-1, layout.markdownCount)
		layout.cursorExtra = lipgloss.Width(styledLast)+1 > width
	}
	assistantHeight := layout.markdownCount
	if layout.cursorExtra {
		assistantHeight++
	}
	layout.markdownStart = layout.height
	layout.units = append(layout.units, streamingInterimUnit{
		kind:   streamingInterimUnitAssistant,
		start:  layout.height,
		height: assistantHeight,
	})
	layout.height += assistantHeight
	if writing := m.streamingToolCallView(width); writing != "" {
		addStatic(viewLines(writing))
	}
	addStatic(viewLines(m.workingStatusLine()))
	return layout
}

func (m model) renderStreamingInterimRange(width int, gutter int, startBodyY int, start int, end int) transcriptBodyRenderedItem {
	layout := m.streamingInterimLayout(width)
	start = clampInt(start, 0, layout.height)
	end = clampInt(end, start, layout.height)
	if start == end {
		return transcriptBodyRenderedItem{}
	}
	text := strings.TrimRight(m.streamingTextString(), "\n")
	measure := assistantMeasure(width)
	markdownStart := clampInt(start-layout.markdownStart, 0, layout.markdownCount)
	markdownEnd := clampInt(end-layout.markdownStart, markdownStart, layout.markdownCount)
	markdownLines := []string{}
	if markdownStart < markdownEnd {
		markdownLines = renderStreamingAssistantMarkdownRange(text, measure, width, markdownStart, markdownEnd)
	}
	lines := make([]string, 0, end-start)
	for y := start; y < end; y++ {
		unit, offset, ok := layout.unitAt(y)
		if !ok {
			lines = append(lines, "")
			continue
		}
		if unit.kind == streamingInterimUnitStatic {
			if offset < len(unit.lines) {
				lines = append(lines, unit.lines[offset])
			} else {
				lines = append(lines, "")
			}
			continue
		}
		if offset >= layout.markdownCount {
			lines = append(lines, m.streamingCursor())
			continue
		}
		lineIndex := offset - markdownStart
		line := ""
		if lineIndex >= 0 && lineIndex < len(markdownLines) {
			line = markdownLines[lineIndex]
		}
		line = m.styleStreamingLine(line, offset, layout.markdownCount)
		if offset == layout.markdownCount-1 && !layout.cursorExtra {
			line += m.streamingCursor()
		}
		lines = append(lines, line)
	}
	selectable := []transcriptSelectableLine{}
	for _, line := range m.renderSelectableStreamingReasoning(width, startBodyY) {
		if line.bodyY >= startBodyY+start && line.bodyY < startBodyY+end {
			selectable = append(selectable, line)
		}
	}
	return m.finalizeTranscriptBodyLines(lines, selectable, gutter, startBodyY+start)
}

func (m model) interimBlock(width int) string {
	text := strings.TrimRight(m.streamingTextString(), "\n")
	reasoning := strings.TrimRight(m.streamingReasoningString(), "\n")
	blocks := []string{}
	if strings.TrimSpace(reasoning) != "" {
		blocks = append(blocks, renderReasoningBlock(reasoning, m.streamingReasoningExpanded, width, true, 0, m.liveReasoningBodyCap()))
	}
	if strings.TrimSpace(text) == "" {
		if writing := m.streamingToolCallView(width); writing != "" {
			blocks = append(blocks, writing)
		}
		blocks = append(blocks, m.workingStatusLine())
		if reasoning != "" && !m.streamingReasoningExpanded {
			blocks = append(blocks, reasoningPreviewLines(reasoning, width)...)
		}
		return strings.Join(blocks, "\n")
	}
	lines := renderStreamingAssistantMarkdownText(text, assistantMeasure(width), width)
	for index, line := range lines {
		lines[index] = m.styleStreamingLine(line, index, len(lines))
	}
	lines = m.appendStreamingCursor(lines, width)
	blocks = append(blocks, strings.Join(lines, "\n"))
	if writing := m.streamingToolCallView(width); writing != "" {
		blocks = append(blocks, writing)
	}
	blocks = append(blocks, m.workingStatusLine())
	return strings.Join(blocks, "\n")
}

func (m model) spinnerGlyph() string {
	if m.reducedMotion {
		return "•"
	}
	return m.spinner.View()
}

func (m model) workingActivity() string {
	if m.pendingPermission != nil {
		return "aguardando aprovação"
	}
	if m.pendingAskUser != nil {
		return "aguardando sua resposta"
	}
	if m.streamCallName != "" {
		return strings.ToLower(toolCardActionLabel(m.streamCallName, "", true))
	}
	if row, ok := m.activeToolCall(); ok {
		return strings.ToLower(toolCardActionLabel(toolRowName(row), row.detail, true))
	}
	if strings.TrimSpace(m.streamingTextString()) != "" {
		return "escrevendo"
	}
	return "pensando"
}

const activeToolCallScanLimit = 200

func (m model) activeToolCall() (transcriptRow, bool) {
	if !m.pending || m.activeRunID == 0 {
		return transcriptRow{}, false
	}
	var resolved map[string]struct{}
	for i, scanned := len(m.transcript)-1, 0; i >= 0 && scanned < activeToolCallScanLimit; i, scanned = i-1, scanned+1 {
		row := m.transcript[i]
		if row.runID != m.activeRunID || row.id == "" {
			continue
		}
		key := rcKey(row.runID, row.id)
		switch row.kind {
		case rowToolResult:
			if resolved == nil {
				resolved = make(map[string]struct{})
			}
			resolved[key] = struct{}{}
		case rowToolCall:
			if _, complete := resolved[key]; !complete {
				return row, true
			}
		}
	}
	return transcriptRow{}, false
}

func toolResultCardSuppressedInTranscript(name string, status tools.Status) bool {
	return isHiddenPlumbingTool(name) && status != tools.StatusError
}

func (m model) workingStatusLine() string {
	line := m.workingStatusLabel()
	if indicator := m.workingStatusIndicator(); indicator != "" {
		line = indicator + line
	}
	line += qgTheme.faint.Render("  ·  " + m.workingActivity())
	if !m.turnStartedAt.IsZero() {
		line += qgTheme.faint.Render("  ·  " + formatWorkingElapsed(m.activeTurnElapsed(m.turnStartedAt)))
	}
	if hint := m.quietGenerationHint(); hint != "" && m.retryWait == nil {
		line += qgTheme.amber.Render("  ·  " + hint)
	}
	if segment := m.retryWaitSegment(); segment != "" {
		line += qgTheme.amber.Render("  ·  " + segment)
	}
	return line
}

const quietWorkingHint = 8 * time.Second

func (m model) quietGenerationHint() string {
	if m.activeRunID == 0 || m.pendingPermission != nil {
		return ""
	}
	last := m.lastStreamActivity
	if last.IsZero() {
		last = m.turnStartedAt
	}
	if last.IsZero() {
		return ""
	}
	quiet := m.now().Sub(last)
	if quiet < quietWorkingHint {
		return ""
	}
	if row, ok := m.activeToolCall(); ok {
		action := toolCardActionLabel(toolRowName(row), row.detail, true)
		return fmt.Sprintf("%s… %s — aguardando a ferramenta", action, formatWorkingElapsed(quiet))
	}
	if idleTimeout := providerio.ResolveStreamIdleTimeout(0); idleTimeout > 0 && quiet >= idleTimeout/2 {
		ceiling := providerio.ContentStallTimeout(idleTimeout)
		return fmt.Sprintf("ainda gerando… %s — quieto demais, o QG se recupera sozinho até ~%s se não voltar", formatWorkingElapsed(quiet), formatWorkingElapsed(ceiling))
	}
	return "ainda gerando… " + formatWorkingElapsed(quiet)
}

func formatWorkingElapsed(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	return fmt.Sprintf("%dm%02ds", int(d/time.Minute), int(d.Seconds())%60)
}

func reasoningPreviewLines(reasoning string, width int) []string {
	var lines []string
	for _, raw := range strings.Split(strings.TrimSpace(reasoning), "\n") {
		if t := strings.TrimSpace(raw); t != "" {
			lines = append(lines, t)
		}
	}
	if len(lines) == 0 {
		return nil
	}
	if len(lines) > 2 {
		lines = lines[len(lines)-2:]
	}
	avail := width - 2
	if avail < 8 {
		avail = 8
	}
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		out = append(out, "  "+qgTheme.faint.Render(previewTail(line, avail)))
	}
	return out
}

func previewTail(s string, width int) string {
	runes := []rune(s)
	if width <= 0 || len(runes) <= width {
		return s
	}
	if width == 1 {
		return string(runes[len(runes)-1:])
	}
	return "…" + string(runes[len(runes)-(width-1):])
}

func (m model) streamingCursor() string {
	cursor := qgTheme.accent.Render("▌")
	if !m.reducedMotion && (m.spinnerPhase/6)%2 == 1 {
		cursor = qgTheme.faint.Render("▌")
	}
	return cursor
}

func (m model) appendStreamingCursor(lines []string, width int) []string {
	cursor := m.streamingCursor()
	if len(lines) == 0 {
		return []string{cursor}
	}
	last := len(lines) - 1
	if width > 0 && lipgloss.Width(lines[last])+1 > width {
		return append(lines, cursor)
	}
	lines[last] += cursor
	return lines
}

func (m model) composerLine(width int) string {
	input := m.input
	if m.hasQueuedMessage() || (m.interleave != nil && m.interleave.pendingCount() > 0) || m.hasParkedSendNow() {
		input.Placeholder = queuedEditHint
	}
	hideInputForSuggestions := m.suggestionsActive() && (!m.suggestionsAreFiles || fileSuggestionOnlyInput(m.input.Value()))
	if hideInputForSuggestions {
		input.SetValue("")
		input.Placeholder = ""
		input.CursorEnd()
	}
	state := composerState{text: input.Value(), cursor: input.Position()}
	if m.composerActive {
		state = m.composer
	}
	if hideInputForSuggestions {
		state = composerState{}
	}
	argumentHint := commandArgumentHintForInput(input.Value())
	if argumentHint != "" && input.Position() != len([]rune(input.Value())) {
		argumentHint = ""
	}
	if argumentHint != "" {
		input.SetWidth(0)
		return fitStyledLine(commandArgumentHintComposerLine(input, argumentHint, m.composerCursorVisible), width)
	}
	previews := validComposerPastePreviews(state, m.composerPastePreviews)
	displayState := composerDisplayStateForPastePreviews(state, previews)
	displaySelection := composerSelectionState{}
	if start, end, ok := m.composerSelection.rangeFor(state); ok {
		displaySelection = composerSelectionState{
			active: true,
			anchor: composerDisplayCursorForPastePreviews(start, previews),
			cursor: composerDisplayCursorForPastePreviews(end, previews),
		}
	}
	spans := scanSkillTokens(displayState.text, m.installedSkills())
	dim := composerDimRange{}
	if m.dictation.regionActive && !hideInputForSuggestions {
		dim = composerDimRange{
			active: true,
			start:  composerDisplayCursorForPastePreviews(m.dictation.regionStart, previews),
			end:    composerDisplayCursorForPastePreviews(m.dictation.regionEnd, previews),
		}
	}
	return renderComposerInput(input, displayState, width, m.composerCursorVisible, displaySelection, spans, dim)
}

type composerVisualLine struct {
	first bool
	start int
	end   int
}

type composerDimRange struct {
	active bool
	start  int
	end    int
}

func (r composerDimRange) contains(index int) bool {
	return r.active && index >= r.start && index < r.end
}

func renderComposerInput(input textinput.Model, state composerState, width int, cursorVisible bool, selection composerSelectionState, skillSpans []skillTokenSpan, dim composerDimRange) string {
	state = normalizeComposerState(state)
	if width <= 0 {
		return ""
	}
	if state.text == "" {
		cursor := " "
		if cursorVisible {
			cursor = composerCursor(" ")
		}
		return fitStyledLine(composerVisualLinePrefix(input, true)+cursor+qgTheme.faint.Render(input.Placeholder), width)
	}

	segments, cursorLine := composerVisibleVisualLines(input, state, width)
	lines := make([]string, 0, len(segments))
	for index, segment := range segments {
		lines = append(lines, fitStyledLine(renderComposerVisualLine(input, state, segment, index == cursorLine, cursorVisible, selection, skillSpans, dim), width))
	}
	return strings.Join(lines, "\n")
}

func composerVisibleVisualLines(input textinput.Model, state composerState, width int) ([]composerVisualLine, int) {
	segments := composerWrappedVisualLines(input, state, width)
	cursorLine := composerCursorVisualLine(segments, state.cursor)
	if len(segments) <= composerMaxVisibleLines {
		return segments, cursorLine
	}
	start := clamp(cursorLine-composerMaxVisibleLines+1, 0, len(segments)-composerMaxVisibleLines)
	end := start + composerMaxVisibleLines
	cursorLine -= start
	segments = segments[start:end]
	if len(segments) > 0 {
		segments[0].first = true
	}
	return segments, cursorLine
}

func composerWrappedVisualLines(input textinput.Model, state composerState, width int) []composerVisualLine {
	runes := []rune(state.text)
	segments := []composerVisualLine{}
	first := true
	start := 0
	for index, r := range runes {
		if r != '\n' {
			continue
		}
		segments = appendComposerWrappedVisualLines(segments, input, runes, start, index, width, &first)
		start = index + 1
	}
	segments = appendComposerWrappedVisualLines(segments, input, runes, start, len(runes), width, &first)
	return segments
}

func appendComposerWrappedVisualLines(segments []composerVisualLine, input textinput.Model, runes []rune, start int, end int, width int, first *bool) []composerVisualLine {
	if start >= end {
		segments = append(segments, composerVisualLine{first: *first, start: start, end: end})
		*first = false
		return segments
	}
	for start < end {
		lineFirst := *first
		measure := maxInt(1, width-lipgloss.Width(composerVisualLinePrefix(input, lineFirst)))
		split := start
		used := 0
		for split < end {
			nextWidth := lipgloss.Width(string(runes[split]))
			if used+nextWidth > measure {
				break
			}
			used += nextWidth
			split++
		}
		if split == start {
			split++
		}
		segments = append(segments, composerVisualLine{first: lineFirst, start: start, end: split})
		*first = false
		start = split
	}
	return segments
}

func composerCursorVisualLine(segments []composerVisualLine, cursor int) int {
	if len(segments) == 0 {
		return 0
	}
	for index, segment := range segments {
		if cursor < segment.start || cursor > segment.end {
			continue
		}
		if cursor == segment.end && index+1 < len(segments) && segments[index+1].start == cursor {
			continue
		}
		return index
	}
	return len(segments) - 1
}

func renderComposerVisualLine(input textinput.Model, state composerState, segment composerVisualLine, hasCursor bool, cursorVisible bool, selection composerSelectionState, skillSpans []skillTokenSpan, dim composerDimRange) string {
	runes := []rune(state.text)
	prefix := composerVisualLinePrefix(input, segment.first)
	textStyle := qgTheme.ink.Inline(true)
	dimStyle := qgTheme.faint.Inline(true)
	skillStyle := qgTheme.accent.Inline(true)
	skillCell := map[int]bool{}
	for _, span := range skillSpans {
		for index := span.start; index < span.end; index++ {
			skillCell[index] = true
		}
	}
	selectionStart, selectionEnd, hasSelection := selection.rangeFor(state)
	cursorIndex := -1
	if hasCursor && !hasSelection {
		cursorIndex = clamp(state.cursor, segment.start, segment.end)
	}

	var line strings.Builder
	line.WriteString(prefix)
	classOf := func(index int) int {
		switch {
		case index == cursorIndex && cursorVisible:
			return 0
		case hasSelection && index >= selectionStart && index < selectionEnd:
			return 1
		case dim.contains(index):
			return 4
		case skillCell[index]:
			return 2
		default:
			return 3
		}
	}
	flush := func(class int, cells *strings.Builder) {
		switch class {
		case 0:
			cell := cells.String()
			for _, char := range cell {
				line.WriteString(composerCursor(string(char)))
			}
		case 1:
			line.WriteString(qgTheme.selection.Render(cells.String()))
		case 2:
			line.WriteString(skillStyle.Render(cells.String()))
		case 4:
			line.WriteString(dimStyle.Render(cells.String()))
		default:
			line.WriteString(textStyle.Render(cells.String()))
		}
		cells.Reset()
	}
	current := -1
	var run strings.Builder
	for index := segment.start; index < segment.end; index++ {
		class := classOf(index)
		if class != current {
			if run.Len() > 0 {
				flush(current, &run)
			}
			current = class
		}
		run.WriteString(string(runes[index]))
	}
	if run.Len() > 0 {
		flush(current, &run)
	}
	if cursorIndex == segment.end && cursorVisible {
		line.WriteString(composerCursor(" "))
	}
	return line.String()
}

func composerVisualLinePrefix(input textinput.Model, first bool) string {
	if first {
		return qgTheme.userPrompt.Render(input.Prompt)
	}
	return "  "
}

func composerDisplayStateForPastePreviews(state composerState, previews []composerPastePreview) composerState {
	state = normalizeComposerState(state)
	valid := validComposerPastePreviews(state, previews)
	if len(valid) == 0 {
		return state
	}
	runes := []rune(state.text)
	display := make([]rune, 0, len(runes))
	last := 0
	for _, preview := range valid {
		display = append(display, runes[last:preview.start]...)
		display = append(display, []rune(preview.label)...)
		last = preview.end
	}
	display = append(display, runes[last:]...)
	return composerState{
		text:   string(display),
		cursor: composerDisplayCursorForPastePreviews(state.cursor, valid),
	}
}

func composerDisplayCursorForPastePreviews(cursor int, previews []composerPastePreview) int {
	delta := 0
	for _, preview := range previews {
		labelLen := len([]rune(preview.label))
		hiddenLen := preview.end - preview.start
		displayStart := preview.start + delta
		switch {
		case cursor <= preview.start:
			return cursor + delta
		case cursor <= preview.end:
			return displayStart + labelLen
		default:
			delta += labelLen - hiddenLen
		}
	}
	return cursor + delta
}

func (m model) moveComposerVisualCursor(direction int) (model, bool) {
	if direction == 0 {
		return m, false
	}
	width := chatWidth(m.width)
	if width < 8 {
		return m, false
	}
	input := m.input
	state := m.currentComposerState()
	state = normalizeComposerState(state)
	if state.text == "" {
		return m, false
	}
	previews := validComposerPastePreviews(state, m.composerPastePreviews)
	displayState := composerDisplayStateForPastePreviews(state, previews)
	segments := composerWrappedVisualLines(input, displayState, maxInt(1, width-4))
	if len(segments) <= 1 {
		return m, false
	}
	cursorLine := composerCursorVisualLine(segments, displayState.cursor)
	targetLine := clamp(cursorLine+direction, 0, len(segments)-1)
	if targetLine == cursorLine {
		return m, true
	}
	column := composerVisualCursorColumn(displayState, segments[cursorLine])
	displayState.cursor = composerCursorForVisualColumn(displayState, segments[targetLine], column)
	state.cursor = composerOriginalCursorForPastePreviews(displayState.cursor, previews)
	m.setComposerState(state)
	return m, true
}

func composerOriginalCursorForPastePreviews(displayCursor int, previews []composerPastePreview) int {
	if len(previews) == 0 {
		return displayCursor
	}
	delta := 0
	for _, preview := range previews {
		labelLen := len([]rune(preview.label))
		hiddenLen := preview.end - preview.start
		displayStart := preview.start + delta
		displayEnd := displayStart + labelLen
		switch {
		case displayCursor <= displayStart:
			return displayCursor - delta
		case displayCursor <= displayEnd:
			return preview.end
		default:
			delta += labelLen - hiddenLen
		}
	}
	return displayCursor - delta
}

func composerVisualCursorColumn(state composerState, segment composerVisualLine) int {
	state = normalizeComposerState(state)
	runes := []rune(state.text)
	cursor := clamp(state.cursor, segment.start, segment.end)
	column := 0
	for index := segment.start; index < cursor && index < len(runes); index++ {
		column += lipgloss.Width(string(runes[index]))
	}
	return column
}

func composerCursorForVisualColumn(state composerState, segment composerVisualLine, column int) int {
	state = normalizeComposerState(state)
	runes := []rune(state.text)
	used := 0
	for index := segment.start; index < segment.end && index < len(runes); index++ {
		width := lipgloss.Width(string(runes[index]))
		if used+width > column {
			return index
		}
		used += width
	}
	return segment.end
}

func commandArgumentHintComposerLine(input textinput.Model, argumentHint string, cursorVisible bool) string {
	hintRunes := []rune(argumentHint)
	if len(hintRunes) == 0 {
		return input.View()
	}
	displayValue := strings.TrimRightFunc(input.Value(), unicode.IsSpace)
	cursor := qgTheme.faint.Render(string(hintRunes[0]))
	if cursorVisible {
		cursor = composerCursor(cursor)
	}
	return qgTheme.userPrompt.Render(input.Prompt) +
		qgTheme.ink.Inline(true).Render(displayValue) +
		qgTheme.faint.Render(" ") +
		cursor +
		qgTheme.faint.Render(string(hintRunes[1:]))
}

func composerCursor(char string) string {
	return qgTheme.selection.Render(char)
}

func commandArgumentHintForInput(value string) string {
	command := parseCommand(value)
	if command.name == "" || strings.TrimSpace(command.text) != "" {
		return ""
	}
	return commandRequiredInputHint(command.name)
}

func (m model) composerBox(width int) string {
	if width < 8 {
		return fitStyledLine(m.composerLine(width), width)
	}
	boxWidth := width
	innerWidth := maxInt(1, boxWidth-4)
	content := m.composerLine(innerWidth)
	lines := strings.Split(content, "\n")

	rendered := make([]string, 0, len(lines)+3)
	rendered = append(rendered, m.composerTopBorder(boxWidth))
	if m.attachmentThumbnailVisible(width) {
		for _, line := range m.attachmentThumbnailLines(innerWidth) {
			fitted := fitStyledLine(line, innerWidth)
			pad := strings.Repeat(" ", maxInt(0, innerWidth-lipgloss.Width(fitted)))
			rendered = append(rendered, qgTheme.lineStrong.Render("│ ")+fitted+pad+qgTheme.lineStrong.Render(" │"))
		}
		if chips := m.attachmentThumbnailSupplementalChips(); chips != "" {
			fitted := fitStyledLine(qgTheme.muted.Render(chips), innerWidth)
			pad := strings.Repeat(" ", maxInt(0, innerWidth-lipgloss.Width(fitted)))
			rendered = append(rendered, qgTheme.lineStrong.Render("│ ")+fitted+pad+qgTheme.lineStrong.Render(" │"))
		}
	} else if chips := renderAttachmentChips(m.pendingImageLabels, m.pendingDocuments, m.pendingVideoInfos); chips != "" {
		fitted := fitStyledLine(qgTheme.muted.Render(chips), innerWidth)
		pad := strings.Repeat(" ", maxInt(0, innerWidth-lipgloss.Width(fitted)))
		rendered = append(rendered, qgTheme.lineStrong.Render("│ ")+fitted+pad+qgTheme.lineStrong.Render(" │"))
	}
	for _, line := range lines {
		fitted := fitStyledLine(line, innerWidth)
		pad := strings.Repeat(" ", maxInt(0, innerWidth-lipgloss.Width(fitted)))
		rendered = append(rendered, qgTheme.lineStrong.Render("│ ")+fitted+pad+qgTheme.lineStrong.Render(" │"))
	}
	rendered = append(rendered, m.composerDividerLine(width))
	return strings.Join(rendered, "\n")
}

func startsTurn(kind rowKind) bool {
	switch kind {
	case rowUser, rowAssistant, rowSystem, rowError:
		return true
	default:
		return false
	}
}

func isToolCardKind(kind rowKind) bool {
	return kind == rowToolCall || kind == rowToolResult
}

func needsSeparatorBeforeToolCard(previous rowKind, current rowKind) bool {
	if !isToolCardKind(current) {
		return false
	}
	return isToolCardKind(previous) || previous == rowAssistant || previous == rowUser
}

func shouldRuleBeforeTurn(previous rowKind, current rowKind) bool {
	return current == rowAssistant && isToolCardKind(previous)
}

func (m model) handlePermissionKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.pendingPermission == nil {
		return m, nil
	}
	key := strings.ToLower(msg.String())
	for _, option := range permissionOptions(m.pendingPermission.request) {
		if option.hotkey == key {
			return m.choosePermissionOption(option.choice)
		}
	}
	return m, nil
}

func (m model) resolvePermission(decision permissionDecision) (tea.Model, tea.Cmd) {
	return m.resolvePermissionWithReason(decision, permissionDecisionReason(decision))
}

func (m model) resolvePermissionWithReason(decision permissionDecision, reason string) (tea.Model, tea.Cmd) {
	pending := m.pendingPermission
	if pending == nil {
		return m, nil
	}
	isPeer := pending.request.ToolName == peerPermissionToolName
	_ = m.promptTransition(PromptEvResolvePermission, promptArgs{decision: decision, reason: reason})
	m.lastStreamActivity = m.now()
	if isPeer {
		return m, nil
	}
	return m.openNextPeerApproval()
}

func permissionDecisionReason(decision permissionDecision) string {
	switch decision {
	case permissionDecisionAllow:
		return "approved in TUI"
	case permissionDecisionAllowStrict:
		return "approved with model review request in TUI"
	case permissionDecisionAllowForSession:
		return "approved for this session in TUI"
	case permissionDecisionAllowPrefix:
		return "approved command prefix for this session in TUI"
	case permissionDecisionAlwaysAllowPrefix:
		return "persistently approved command prefix in TUI"
	case permissionDecisionAlwaysAllow:
		return "persistently approved in TUI"
	case permissionDecisionCancel:
		return "cancelled in TUI"
	case permissionDecisionDeny:
		return "denied in TUI"
	default:
		return "denied in TUI"
	}
}

func (m model) choosePicker() (tea.Model, tea.Cmd) {
	if m.picker != nil && (m.picker.kind == pickerEffort || (m.picker.kind == pickerModel && m.picker.panel)) {
		return m.applyPanelChoice(true)
	}
	if m.modelPickerIsLoading() {
		return m, nil
	}
	picker := m.picker
	if picker != nil && picker.kind == pickerModel {
		m.clearModelPickerLoadState()
	}
	m.picker = nil
	if picker == nil {
		return m, nil
	}
	item, ok := picker.current()
	if !ok {
		return m, nil
	}
	var cmd tea.Cmd
	switch picker.kind {
	case pickerModel:
		previousProvider, previousModel := m.providerName, m.modelName
		text := ""
		var switchPersistErr error
		m, text, _, switchPersistErr = m.switchPickerModel(item.OwnerProvider, item.Value, true)
		if m.providerName != previousProvider {
			cmd = m.activeProviderDiscoveryCmd()
		}
		if m.providerName != previousProvider || m.modelName != previousModel {
			notice, tone := m.modelAppliedNoticeFor(switchPersistErr)
			return m.showTransientNoticeInline(notice, tone), cmd
		}
		m.transcript = reduceTranscript(m.transcript, transcriptAction{kind: actionAppendSystem, text: text})
	case pickerEffort:
		previous := m.reasoningEffort
		text := ""
		m, text = m.handleEffortCommand(item.Value)
		if m.reasoningEffort != previous {
			return m.showTransientNoticeInline(m.effortAppliedNotice(), transientNoticeSuccess), cmd
		}
		m.transcript = reduceTranscript(m.transcript, transcriptAction{kind: actionAppendSystem, text: text})
	case pickerSession:
		text := ""
		m.resumeKeepsFlagModel = picker.keepsFlagModel
		m, text = m.handleResumeCommand(item.Value)
		if text != "" {
			m.transcript = reduceTranscript(m.transcript, transcriptAction{kind: actionAppendSystem, text: text})
		}
	case pickerSkill:
		m, cmd = m.chooseSkillFromPicker(item)
	case pickerSTTModel:
		if next, fetchCmd, opened := m.maybeOpenSTTDownloadPicker(item.Value); opened {
			return next, fetchCmd
		}
		text := ""
		m, text = m.handleSTTModelSelection(item.Value)
		if text != "" {
			m.transcript = reduceTranscript(m.transcript, transcriptAction{kind: actionAppendSystem, text: text})
		}
	case pickerStyle:
		previous := m.responseStyle
		text := ""
		var saveErr error
		m, text, saveErr = m.handleStyleCommand(item.Value)
		if m.responseStyle != previous {
			notice, tone := m.styleResultNotice(saveErr)
			return m.showTransientNoticeInline(notice, tone), cmd
		}
		m.transcript = reduceTranscript(m.transcript, transcriptAction{kind: actionAppendSystem, text: text})
	case pickerSTTDownload:
		return m.handleSTTDownloadSelection(item.Value)
	case pickerConfig:
		m.picker = picker
		return m.chooseConfigRow(item)
	case pickerTheme:
		text := ""
		m, text = m.handleThemeCommand(item.Value)
		if validThemeMode(item.Value) && !strings.Contains(text, "could not save theme preference") {
			return m.showTransientNotice(m.themeAppliedNotice(), transientNoticeSuccess)
		}
		m.transcript = reduceTranscript(m.transcript, transcriptAction{kind: actionAppendSystem, text: text})
	}
	return m, cmd
}

func (m model) chooseSuggestion() (tea.Model, tea.Cmd) {
	if !m.suggestionsActive() || len(m.suggestions) == 0 {
		return m, nil
	}
	wasFiles := m.suggestionsAreFiles
	wasDirectory := m.selectedSuggestionIsDirectory()
	requiresInput := m.selectedCommandSuggestionRequiresInput()
	selectedIsSkill := m.selectedSuggestionIsSkill()
	next := m.completeSuggestion()
	if !wasFiles {
		next.resetComposerFromInput()
	}
	if wasFiles && wasDirectory {
		next.recomputeSuggestions()
		return next, nil
	}
	if !wasFiles {
		if requiresInput || selectedIsSkill {
			return next, nil
		}
		return next.handleSubmit()
	}
	return next, nil
}

func (m model) promptGuard() (model, bool) {
	if m.exiting {
		return m, false
	}
	if blocked, stopped := m.blockWhileExtracting(); stopped {
		return blocked, false
	}
	if m.compactInFlight {
		return m.appendSystemNotice("Compact\nstatus: warning\nCompactação em andamento. Sua próxima mensagem vai usar o contexto compactado quando ela terminar."), false
	}
	return m, true
}

func (m model) handleSubmit() (tea.Model, tea.Cmd) {
	input := m.composerValue()
	if path, ok := droppedAttachmentPath(input, m.cwd); ok {
		var attachCmd tea.Cmd
		m, attachCmd = m.handleImageCommand(path)
		m.clearComposer()
		m.clearSuggestions()
		return m, attachCmd
	}
	command := parseCommand(input)
	if m.loopLeavePrompt != commandEmpty && command.kind != m.loopLeavePrompt {
		m.loopLeavePrompt = commandEmpty
	}
	if m.videoExitArmed && command.kind != commandExit {
		m.videoExitArmed = false
	}
	if command.kind == commandPrompt && m.exiting {
		return m, nil
	}
	if command.kind == commandPrompt && m.pending {
		if !m.hasParkedSendNow() && len(m.pendingImages) == 0 && len(m.pendingDocuments) == 0 {
			if isCommonPrompt(command.text, m.agentOptions.Specialists, m.installedSkills()) {
				if m.interleave == nil {
					m.interleave = &interleaveBuffer{}
				}
				m.rememberInput(command.text)
				m.interleave.push(command.text)
				m.clearComposer()
				m.clearSuggestions()
				return m, nil
			}
		}
		return m.queueMessage(command.text), nil
	}
	if command.kind == commandPrompt {
		if blocked, ok := m.promptGuard(); !ok {
			return blocked, nil
		}
	}
	m.rememberInput(input)
	m.clearComposer()
	m.clearSuggestions()
	if command.kind != commandEmpty {
		m.chatScrollOffset = 0
	}

	return m.dispatchCommand(command)
}

func (m model) handleEnterKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.transcriptDetailed {
		if command := parseCommand(m.input.Value()); command.kind == commandTranscript {
			m.input.SetValue("")
			return m.toggleDetailedTranscript(), nil
		}
		return m, nil
	}
	if m.pendingPermission != nil {
		m.burstCount = 0
		return m.confirmPermissionCursor()
	}
	if m.pendingAskUser != nil {
		m.burstCount = 0
		return m.confirmAskUser()
	}
	if m.pendingSpecReview != nil {
		m.burstCount = 0
		return m, nil
	}
	if m.mcpAddWizard != nil {
		m.burstCount = 0
		return m.handleMCPAddWizardKey(msg)
	}
	if m.mcpManager != nil {
		m.burstCount = 0
		return m.handleMCPManagerKey(msg)
	}
	if m.picker != nil {
		m.burstCount = 0
		return m.choosePicker()
	}
	if keyAlt(msg) || keyShift(msg) {
		if next, ok := m.applyComposerKey(msg); ok {
			return next, nil
		}
	}
	if m.suggestionsActive() {
		return m.chooseSuggestion()
	}
	if os.Getenv("TERMUX_VERSION") != "" && m.burstCount > 2 {
		state := m.currentComposerState()
		m = m.insertComposerTextWithPastePreview(state, "\n", "")
		m.clearSuggestions()
		return m, nil
	}

	if m.composerActive && m.burstCount > 2 && strings.Contains(m.composer.text, "\n") {
		state := m.currentComposerState()
		m = m.insertComposerTextWithPastePreview(state, "\n", "")
		m.clearSuggestions()
		return m, nil
	}
	m.burstCount = 0
	return m.handleSubmit()
}

func isCommonPrompt(text string, specialists []agent.SpecialistInfo, installed []skills.Skill) bool {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return false
	}
	if parseCommand(trimmed).kind != commandPrompt {
		return false
	}
	if containsSkillToken(trimmed, installed) {
		return false
	}
	_, specialistMention := expandSpecialistMention(trimmed, specialists)
	return !specialistMention
}

func (m model) sendNow(draft string) (model, tea.Cmd, bool) {
	draft = strings.TrimSpace(draft)
	if !m.pending {
		if blocked, stopped := m.blockWhileExtracting(); stopped {
			return blocked, nil, true
		}
	}
	if m.hasParkedSendNow() {
		if draft == "" {
			return m, nil, false
		}
		m.rememberInput(draft)
		m.clearComposer()
		m.clearSuggestions()
		m.pendingSendNow = append(m.pendingSendNow, draft)
		return m, nil, true
	}
	var batch []string
	remaining := make([]string, 0, len(m.queuedMessages))
	for _, text := range m.queuedMessages {
		if _, _, pinned := parsePinnedLiteral(text); pinned {
			remaining = append(remaining, text)
			continue
		}
		if isCommonPrompt(text, m.agentOptions.Specialists, m.installedSkills()) {
			batch = append(batch, text)
			continue
		}
		remaining = append(remaining, text)
	}
	if draft != "" {
		batch = append(batch, draft)
	}
	if draft != "" {
		m.rememberInput(draft)
		m.clearComposer()
		m.clearSuggestions()
	}
	if m.yieldNow != nil {
		if m.interleave == nil && len(batch) > 0 {
			m.interleave = &interleaveBuffer{}
		}
		if m.interleave != nil && m.interleave.pushAllIfRequested(batch, m.yieldNow) {
			m.queuedMessages = remaining
			return m, nil, true
		}
	}
	var all []string
	if m.interleave != nil {
		for _, message := range m.interleave.drain() {
			if text := strings.TrimSpace(message.Content); text != "" {
				all = append(all, text)
			}
		}
	}
	all = append(all, batch...)
	if len(all) == 0 {
		return m, nil, false
	}
	m.queuedMessages = remaining
	deferUntilDrain := m.pending && m.activeRunID != 0
	m.cancelRun(true)
	if !deferUntilDrain {
		next, cmd := m.launchPrompts(all)
		return next, cmd, true
	}
	m.pendingSendNow = append(m.pendingSendNow, all...)
	m.pendingSendNowSeq++
	m.pending = true
	return m, tea.Tick(sendNowDrainTimeout, func(time.Time) tea.Msg {
		return sendNowDrainTimeoutMsg{seq: m.pendingSendNowSeq}
	}), true
}

func (m model) handleInterleaveEnter(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	m.burstCount = 0
	if m.pending && m.noBlockingModal() && !m.transcriptDetailed {
		text := strings.TrimSpace(m.composerValue())
		if text != "" && (len(m.pendingImages) > 0 || len(m.pendingDocuments) > 0) {
			return m.appendSystemNotice(fmt.Sprintf("Anexos não vão com %s — use Enter para enfileirar", m.sendNowShortcut())), nil
		}
		if text != "" {
			if parseCommand(text).kind != commandPrompt {
				return m.handleEnterKey(msg)
			}
			if _, specialistMention := expandSpecialistMention(text, m.agentOptions.Specialists); specialistMention {
				return m.handleEnterKey(msg)
			}
		}
		next, cmd, ok := m.sendNow(text)
		if !ok {
			return m.handleEnterKey(msg)
		}
		return next, cmd
	}
	return m.handleEnterKey(msg)
}

func (m model) handleAgoraCommand(text string) (tea.Model, tea.Cmd) {
	text = strings.TrimSpace(text)
	if !m.pending {
		if text == "" {
			return m.appendSystemNotice("Nenhum turno em andamento — /agora só intercala durante um turno."), nil
		}
		command := parseCommand(text)
		if command.kind != commandPrompt {
			return m.appendSystemNotice("Só prompts comuns vão com /agora — rode o comando direto."), nil
		}
		if blocked, ok := m.promptGuard(); !ok {
			return blocked, nil
		}
		return m.dispatchCommand(command)
	}
	if !m.noBlockingModal() || m.transcriptDetailed {
		return m, nil
	}
	if text != "" && (len(m.pendingImages) > 0 || len(m.pendingDocuments) > 0) {
		return m.appendSystemNotice("Anexos não vão com /agora — use Enter para enfileirar"), nil
	}
	if text != "" {
		if parseCommand(text).kind != commandPrompt {
			return m.appendSystemNotice("Só prompts comuns vão com /agora — rode o comando direto."), nil
		}
		if _, specialistMention := expandSpecialistMention(text, m.agentOptions.Specialists); specialistMention {
			m.rememberInput(text)
			m.queuedMessages = append(m.queuedMessages, text)
			return m, nil
		}
	}
	next, cmd, ok := m.sendNow(text)
	if !ok {
		return m.appendSystemNotice("Nada na fila para intercalar."), nil
	}
	return next, cmd
}

func (m model) dispatchCommand(command parsedCommand) (tea.Model, tea.Cmd) {
	if m.btw.active && command.kind == commandExit && m.btw.parent != nil &&
		(m.btw.parent.pending || m.btw.parent.compactInFlight || len(m.btw.parent.flushRunIDs) > 0) {
		m.transcript = reduceTranscript(m.transcript, transcriptAction{
			kind: actionAppendSystem,
			text: "The main session is still running. Return to it first with /btw or Ctrl+C before exiting.",
		})
		return m, nil
	}
	if m.btw.active && btwCommandUnavailable(command) {
		m.transcript = reduceTranscript(m.transcript, transcriptAction{
			kind: actionAppendSystem,
			text: command.name + " is unavailable in a BTW conversation. Return to the main session first with /btw or Ctrl+C.",
		})
		return m, nil
	}
	if m.permissionMode == agent.PermissionModePlan && planModeCommandUnavailable(command) {
		m.transcript = reduceTranscript(m.transcript, transcriptAction{
			kind: actionAppendSystem,
			text: command.name + " is unavailable in plan mode — it mutates the workspace or spawns a process outside the read-only gate. Exit with /plan off first.",
		})
		return m, nil
	}
	switch command.kind {
	case commandEmpty:
		return m, nil
	case commandUsage:
		return m.dispatchUsageCommand(command)
	case commandHelp:
		return m.dispatchHelpCommand(command)
	case commandClear, commandNew:
		return m.dispatchClearCommand(command)
	case commandBTW:
		return m.dispatchBTWCommand(command)
	case commandAgora:
		return m.dispatchAgoraCommand(command)
	case commandLoop:
		return m.dispatchLoopCommand(command)
	case commandGoal:
		return m.dispatchGoalCommand(command)
	case commandExit:
		return m.dispatchExitCommand(command)
	case commandTools:
		return m.dispatchToolsCommand(command)
	case commandSkills:
		return m.dispatchSkillsCommand(command)
	case commandMCP:
		return m.dispatchMCPCommand(command)
	case commandPermissions:
		return m.dispatchPermissionsCommand(command)
	case commandPS:
		return m.dispatchPSCommand(command)
	case commandStop:
		return m.dispatchStopCommand(command)
	case commandAttach:
		return m.dispatchAttachCommand(command)
	case commandSandboxSetup:
		return m.dispatchSandboxSetupCommand(command)
	case commandProvider:
		return m.dispatchProviderCommand(command)
	case commandConnect:
		return m.dispatchConnectCommand(command)
	case commandModel:
		return m.dispatchModelCommand(command)
	case commandSTTModel:
		return m.dispatchSTTModelCommand(command)
	case commandVoice:
		return m.dispatchVoiceCommand(command)
	case commandContext:
		return m.dispatchContextCommand(command)
	case commandConfig:
		return m.dispatchConfigCommand(command)
	case commandDebug:
		return m.dispatchDebugCommand(command)
	case commandPlan:
		return m.dispatchPlanCommand(command)
	case commandDoctor:
		return m.dispatchDoctorCommand(command)
	case commandLogout:
		return m.dispatchLogoutCommand(command)
	case commandSearch:
		return m.dispatchSearchCommand(command)
	case commandResume:
		return m.dispatchResumeCommand(command)
	case commandRename:
		return m.dispatchRenameCommand(command)
	case commandSpec:
		return m.dispatchSpecCommand(command)
	case commandInit:
		return m.dispatchInitCommand(command)
	case commandCompact:
		return m.dispatchCompactCommand(command)
	case commandTranscript:
		return m.dispatchTranscriptCommand(command)
	case commandRewind:
		return m.dispatchRewindCommand(command)
	case commandEffort:
		return m.dispatchEffortCommand(command)
	case commandStyle:
		return m.dispatchStyleCommand(command)
	case commandSelfCorrect:
		return m.dispatchSelfCorrectCommand(command)
	case commandMegaBrain:
		return m.dispatchMegaBrainCommand(command)
	case commandAutoCompact:
		return m.dispatchAutoCompactCommand(command)
	case commandTheme:
		return m.dispatchThemeCommand(command)
	case commandStatusline:
		return m.dispatchStatuslineCommand(command)
	case commandImage:
		return m.dispatchImageCommand(command)
	case commandImagem:
		return m.dispatchImagemCommand(command)
	case commandVideo:
		return m.dispatchVideoCommand(command)
	case commandAddDir:
		return m.dispatchAddDirCommand(command)
	case commandUnknown:
		return m.dispatchUnknownCommand(command)
	case commandBash:
		return m.dispatchBashCommand(command)
	case commandRetry:
		return m.dispatchRetryCommand(command)
	case commandEdit:
		return m.dispatchEditCommand(command)
	case commandCopy:
		return m.dispatchCopyCommand(command)
	case commandExport:
		return m.dispatchExportCommand(command)
	case commandPrompt:
		return m.dispatchPromptCommand(command)
	default:
		return m, nil
	}
}

func (m model) executeSlash(input string) (tea.Model, tea.Cmd) {
	command := parseCommand(input)
	if command.kind == commandEmpty || command.kind == commandPrompt {
		return m, nil
	}
	if m.loopLeavePrompt != commandEmpty && command.kind != m.loopLeavePrompt {
		m.loopLeavePrompt = commandEmpty
	}
	if m.videoExitArmed && command.kind != commandExit {
		m.videoExitArmed = false
	}
	m.rememberInput(input)
	m.clearSuggestions()
	m.chatScrollOffset = 0
	return m.dispatchCommand(command)
}

func (m model) launchPrompt(prompt string) (model, tea.Cmd) {
	return m.launchPrompts([]string{prompt})
}

func (m model) launchSystemPrompt(prompt string) (model, tea.Cmd) {
	return m.launchPromptsInternal([]string{prompt}, nil, nil, false, "")
}

func (m model) launchPrompts(prompts []string) (model, tea.Cmd) {
	return m.launchPromptsInternal(prompts, nil, nil, false, strings.Join(prompts, "\n"))
}

func (m model) launchPromptsTagged(prompts []string, rowIDs []string) (model, tea.Cmd) {
	return m.launchPromptsInternal(prompts, nil, rowIDs, false, strings.Join(prompts, "\n"))
}

func (m model) launchPromptInternal(prompt string, peer *peermsg.InboundMessage) (model, tea.Cmd) {
	return m.launchPromptsInternal([]string{prompt}, peer, nil, false, "")
}

func (m model) launchPromptSilent(prompt, rawHuman string) (model, tea.Cmd) {
	return m.launchPromptsInternal([]string{prompt}, nil, nil, true, rawHuman)
}

func (m model) retryLastPrompt(thumbCmd tea.Cmd) (model, tea.Cmd) {
	if m.lastPromptLiteral {
		next, cmd := m.launchPinnedWire(m.lastPrompt)
		return next, tea.Batch(thumbCmd, cmd)
	}
	if strings.TrimSpace(m.lastHumanPrompt) == "" {
		if name, _ := splitUserCommand(m.lastPrompt); name != "" {
			if _, ok := m.lookupUserCommand(name); ok {
				next, cmd, handled := m.handleUserCommand(m.lastPrompt, "")
				if handled {
					return next, tea.Batch(thumbCmd, cmd)
				}
			}
		}
		next, cmd := m.launchSystemPrompt(m.lastPrompt)
		return next, tea.Batch(thumbCmd, cmd)
	}
	if len(m.lastPrompts) > 1 {
		next, cmd := m.launchPromptsInternal(m.lastPrompts, nil, nil, false, m.lastHumanPrompt)
		return next, tea.Batch(thumbCmd, cmd)
	}
	next, cmd := m.dispatchCommand(parseCommand(m.lastPrompt))
	if nm, ok := next.(model); ok {
		return nm, tea.Batch(thumbCmd, cmd)
	}
	return m, tea.Batch(thumbCmd, cmd)
}

func (m model) launchPromptsInternal(prompts []string, peer *peermsg.InboundMessage, rowIDs []string, skipSkillExpansion bool, humanPrompt string) (model, tea.Cmd) {
	prompt := prompts[0]
	displayPrompts := append([]string(nil), prompts...)
	skillExpanded := make([]bool, len(prompts))
	var attachments transcriptAttachmentSummary
	if peer == nil {
		m.lastHumanPrompt = humanPrompt
		m.lastPrompt = strings.Join(prompts, "\n")
		m.lastPrompts = append([]string(nil), prompts...)
		m.lastPromptLiteral = false
		m.lastImages = m.pendingImages
		m.lastImageLabels = m.pendingImageLabels
		m.lastImageOrigins = m.pendingImageOrigins
		m.lastDocuments = m.pendingDocuments
		m.lastVideos = m.pendingVideoInfos
		attachments = transcriptAttachmentSummary{
			images:    maxInt(0, len(m.pendingImages)-pendingVideoFrameCount(m.pendingVideoInfos)),
			documents: len(m.pendingDocuments),
			videos:    pendingVideoSummaries(m.pendingVideoInfos),
		}
		if !m.modelSupportsVisionTUI() {
			attachments.images = 0
			attachments.videos = nil
		}
	} else {
		m.transcript = appendTranscriptRow(m.transcript, peerTranscriptRow(peerDisplayName(peer.From), peer.Body))
	}
	specialistMentions := make([]bool, len(prompts))
	if peer == nil && !skipSkillExpansion {
		for index := range prompts {
			bodies, rest, ok := expandSkillTokensParts(prompts[index], m.installedSkills())
			if !ok {
				continue
			}
			skillExpanded[index] = true
			if expanded, mentioned := expandSpecialistMention(rest, m.agentOptions.Specialists); mentioned {
				rest = expanded
				specialistMentions[index] = true
			}
			prompts[index] = composeSkillPrompt(bodies, rest)
		}
		prompt = prompts[0]
	}
	if peer == nil {
		for index, text := range prompts {
			if skillExpanded[index] {
				text = displayPrompts[index]
			}
			row := transcriptRow{kind: rowUser, text: text}
			rowAttachments := transcriptAttachmentSummary{}
			if index == 0 {
				rowAttachments = attachments
			}
			row.attachments = rowAttachments
			if index < len(rowIDs) && rowIDs[index] != "" {
				row.id = rowIDs[index]
			}
			m.transcript = appendTranscriptRow(m.transcript, row)
		}
	}
	if m.provider == nil {
		text := "No provider configured. Set " + providercatalog.KeyEnvHint + " in your environment or run `qg login`, then run `qg setup qg` (see `qg setup --help`), then relaunch."
		if m.connector != nil {
			text += " Ou conecte um provedor agora com /connect (conta ou chave de API)."
		}
		m.transcript = reduceTranscript(m.transcript, transcriptAction{kind: actionAppendAssistant, text: text})
		return m, nil
	}
	if peer == nil {
		for index := range prompts {
			if specialistMentions[index] {
				continue
			}
			if expanded, ok := expandSpecialistMention(prompts[index], m.agentOptions.Specialists); ok {
				prompts[index] = expanded
			}
		}
		prompt = prompts[0]
	}
	promptPrefix := ""
	if peer == nil {
		if preamble := m.consumePendingVideoPreamble(); preamble != "" {
			prompt = preamble + prompt
			promptPrefix = preamble + promptPrefix
		}
		if preamble := m.consumePendingDocuments(); preamble != "" {
			prompt = preamble + prompt
			promptPrefix = preamble + promptPrefix
		}
	}
	sessionPrompt := prompt
	if peer == nil && len(prompts) > 0 && skillExpanded[0] {
		sessionPrompt = promptPrefix + displayPrompts[0]
	}
	var err error
	m, err = m.ensureActiveSession(sessionPrompt)
	var runContinuation []qgruntime.Message
	var runLoadedTools []string
	if err != nil {
		m.transcript = reduceTranscript(m.transcript, transcriptAction{
			kind: actionAppendError,
			text: "erro ao criar sessão: " + err.Error(),
		})
	} else {
		if m.activeLoopID == "" && sessions.IsResumableKind(m.activeSession.SessionKind) &&
			m.activeSession.Goal != nil && m.activeSession.Goal.Status == sessions.GoalStatusActive {
			if updated, resetErr := m.sessionStore.ResetGoalContinuations(m.activeSession.SessionID); resetErr != nil {
				m = m.appendGoalError("erro ao zerar contagem de continuações automáticas: " + resetErr.Error())
			} else {
				m.activeSession = updated
			}
		}
		agentPrompt := prompt
		if peer == nil && sessions.IsResumableKind(m.activeSession.SessionKind) {
			if c, ok := m.validContinuation(); ok {
				agentPrompt = prompt
				runContinuation = sessions.FilterContinuationForModel(c.messages, c.modelID, m.modelName)
				runLoadedTools = c.loadedTools
			} else if rebuilt, c, ok := m.rebuiltContinuation(); ok {
				m = rebuilt
				agentPrompt = prompt
				runContinuation = sessions.FilterContinuationForModel(c.messages, c.modelID, m.modelName)
				runLoadedTools = c.loadedTools
				if strings.TrimSpace(m.reconstructNotice) != "" {
					m.transcript = appendTranscriptRow(m.transcript, transcriptRow{kind: rowSystem, text: m.reconstructNotice})
				}
			}
		} else {
			agentPrompt = m.sessionPrompt(prompt)
		}
		for index, text := range prompts {
			if index < len(rowIDs) && rowIDs[index] != "" {
				continue
			}
			content := text
			if index == 0 {
				content = prompt
			}
			messagePayload := map[string]any{
				"role":    "user",
				"content": content,
			}
			if index == 0 && peer == nil && !attachments.empty() {
				messagePayload["attachments"] = attachmentSummaryPayload(attachments)
			}
			if peer != nil {
				messagePayload["origin"] = "cross_session"
				messagePayload["from"] = peerDisplayName(peer.From)
				messagePayload["messageId"] = peer.ID
				messagePayload["displayContent"] = peer.Body
			} else if skillExpanded[index] {
				messagePayload["displayContent"] = displayPrompts[index]
			}
			if next, appendErr := m.appendSessionEvent(sessions.EventMessage, messagePayload); appendErr != nil {
				m.transcript = reduceTranscript(m.transcript, transcriptAction{
					kind: actionAppendError,
					text: "erro ao gravar a sessão: " + appendErr.Error(),
				})
			} else {
				m = next
			}
		}
		prompt = agentPrompt
	}
	turnImages := m.pendingImages
	if peer != nil {
		turnImages = nil
	}
	if len(turnImages) > 0 && !m.modelSupportsVisionTUI() {
		name := m.modelName
		if name == "" {
			name = "the active model"
		}
		m.transcript = reduceTranscript(m.transcript, transcriptAction{
			kind: actionAppendSystem,
			text: fmt.Sprintf("O modelo %s não suporta imagens; %d imagem(ns) ignorada(s).", name, len(turnImages)),
		})
		turnImages = nil
	}
	if peer == nil {
		m.pendingImages = nil
		m.pendingImageLabels = nil
		m.pendingImageOrigins = nil
		m.discardPendingImageTemps()
		m.pendingVideoInfos = nil
	}
	runCtx, cancel := context.WithCancel(m.ctx)
	if peer != nil {
		runCtx = peermsg.WithInboundMessage(runCtx, *peer)
	}
	m = m.beginRun(cancel)
	extraUserMessages := make([]qgruntime.Message, 0, len(prompts)-1)
	for _, text := range prompts[1:] {
		extraUserMessages = append(extraUserMessages, qgruntime.Message{Role: qgruntime.MessageRoleUser, Content: text})
	}
	var agentCmd tea.Cmd
	if peer != nil {
		agentCmd = m.runAgentWithOptions(m.activeRunID, runCtx, prompt, turnImages, tuiAgentRunOptions{
			transientSystemPrompt: peerTurnSystemPrompt,
		})
	} else {
		agentCmd = m.runAgentWithOptions(m.activeRunID, runCtx, prompt, turnImages, tuiAgentRunOptions{
			continuation:      runContinuation,
			loadedTools:       runLoadedTools,
			extraUserMessages: extraUserMessages,
			humanPrompt:       humanPrompt,
		})
	}
	return m, tea.Batch(agentCmd, m.spinner.Tick)
}

func (m *model) clearTurnTransient() {
	m.retryWait = nil
	m.pendingStreamClear = false
}

func (m model) beginRun(cancel context.CancelFunc) model {
	m = m.cancelIdleRecap()
	if m.prepareRunCompletionWarning != nil {
		m.prepareRunCompletionWarning()
	}
	m.runID++
	m.activeRunID = m.runID
	m.terminalAutoAttach = nil
	m.runCancel = cancel
	m.pending = true
	m.interleave = &interleaveBuffer{}
	m.clearTurnTransient()
	_, _ = m.streamTransition(StreamEvBegin, streamArgs{})
	m.yieldNow = yieldnow.New()
	m.specialists.clear()
	m.plan.clear()
	m.stepWork = nil
	m.stepNarration = nil
	m.stepExplanation = nil
	m.planDetailOpen = false
	m.planDetailGen++
	m.runDetailsOpen = false
	m.streamUsage = qgruntime.Usage{}
	m.muteStreamLive()
	m.turnStartedAt = m.now()
	m.turnTimer = newActiveTurnTimer(m.turnStartedAt)
	m.workingWordSeed = workingWordStartIndex(m.turnStartedAt, m.runID)
	m.lastStreamActivity = m.turnStartedAt
	m.spinnerTicking = true
	return m
}

func (m *model) ensureSpinnerTick() tea.Cmd {
	if m.spinnerTicking || m.reducedMotion {
		return nil
	}
	if !m.sidebarHasAgents() {
		return nil
	}
	m.spinnerTicking = true
	return m.spinner.Tick
}

func (m model) hasParkedSendNow() bool {
	return len(m.pendingSendNow) > 0
}

const sendNowDrainTimeout = 3 * time.Second

type sendNowDrainTimeoutMsg struct {
	seq int
}

func (m model) drainSendNowTimeout(seq int) bool {
	return m.pendingSendNowSeq == seq && len(m.pendingSendNow) > 0
}

func (m model) launchPendingSendNow(continuationStored bool) (model, tea.Cmd) {
	if len(m.pendingSendNow) == 0 {
		return m, nil
	}
	if m.compactInFlight {
		m.parkedSendNowContinuationStored = continuationStored
		return m, nil
	}
	batch := m.pendingSendNow
	m.pendingSendNow = nil
	var rowIDs []string
	resumable := sessions.IsResumableKind(m.activeSession.SessionKind)
	if !continuationStored && !resumable && m.interleave != nil {
		if delivered := m.interleave.takeDelivered(); len(delivered) > 0 {
			prepended := make([]string, 0, len(delivered))
			rowIDs = make([]string, 0, len(delivered)+len(batch))
			for _, item := range delivered {
				prepended = append(prepended, item.text)
				rowIDs = append(rowIDs, item.id)
			}
			batch = append(prepended, batch...)
		}
	} else if !continuationStored && resumable && m.interleave != nil {
		_ = m.interleave.takeDelivered()
	}
	if len(rowIDs) > 0 {
		rowIDs = append(rowIDs, make([]string, len(batch)-len(rowIDs))...)
		return m.launchPromptsTagged(batch, rowIDs)
	}
	return m.launchPrompts(batch)
}

func (m model) launchParkedSendNowAfterCompaction() (model, tea.Cmd) {
	if len(m.pendingSendNow) == 0 {
		return m, nil
	}
	if m.exiting {
		return m.returnQueuedMessagesToComposer(), nil
	}
	stored := m.parkedSendNowContinuationStored
	m.parkedSendNowContinuationStored = false
	return m.launchPendingSendNow(stored)
}

func (m model) completeVideoFrames(msg videoFramesMsg) (model, tea.Cmd) {
	ext, ok := m.pendingVideoExtractions[msg.id]
	if !ok {
		return m, nil
	}
	delete(m.pendingVideoExtractions, msg.id)
	ext.cancel()
	var thumbCmd tea.Cmd
	if msg.err != nil {
		m = m.appendImageNotice(msg.err.Error())
	} else {
		m, thumbCmd = m.stageVideoFrames(msg.label, msg.source, msg.frames, msg.duration, false)
	}
	next, queueCmd := m.launchQueuedMessageIfReady()
	return next, tea.Batch(thumbCmd, queueCmd)
}

func (m model) launchQueuedMessageIfReady() (model, tea.Cmd) {
	if m.pending || m.exiting || m.pendingPermission != nil || m.pendingAskUser != nil || m.pendingSpecReview != nil {
		return m, nil
	}
	if _, _, busy := m.newestPendingVideoExtraction(); busy {
		return m, nil
	}
	if m.interleave != nil {
		var stranded []string
		for _, message := range m.interleave.drain() {
			if text := strings.TrimSpace(message.Content); text != "" {
				stranded = append(stranded, text)
			}
		}
		if len(stranded) > 0 {
			return m.launchPrompts(stranded)
		}
	}
	if !m.hasQueuedMessage() {
		return m, nil
	}
	prompt := m.queuedMessages[0]
	m.queuedMessages = m.queuedMessages[1:]
	if _, wire, pinned := parsePinnedLiteral(prompt); pinned {
		return m.launchPinnedWire(wire)
	}
	next, cmd := m.dispatchCommand(parseCommand(prompt))
	if nm, ok := next.(model); ok {
		return nm, cmd
	}
	return m, cmd
}

func (m model) historyRecallActive() bool {
	return len(m.inputHistory) > 0 &&
		m.pendingAskUser == nil && m.pendingPermission == nil && m.pendingSpecReview == nil
}

func (m model) recallHistory(direction int) model {
	if m.historyIdx == len(m.inputHistory) {
		if direction > 0 {
			return m
		}
		m.historyDraft = m.composerValue()
	}
	next := clamp(m.historyIdx+direction, 0, len(m.inputHistory))
	if next == m.historyIdx {
		return m
	}
	m.historyIdx = next
	if next == len(m.inputHistory) {
		m.input.SetValue(m.historyDraft)
	} else {
		m.input.SetValue(m.inputHistory[next])
	}
	m.input.CursorEnd()
	m.resetComposerFromInput()
	m.recomputeSuggestions()
	return m
}

func (m *model) rememberInput(value string) {
	trimmed := strings.TrimSpace(value)
	if trimmed != "" && (len(m.inputHistory) == 0 || m.inputHistory[len(m.inputHistory)-1] != trimmed) {
		m.inputHistory = append(m.inputHistory, trimmed)
	}
	m.historyIdx = len(m.inputHistory)
	m.historyDraft = ""
}

func (m *model) cancelRun(keepQueuedMessages ...bool) {
	keepQueue := len(keepQueuedMessages) > 0 && keepQueuedMessages[0]
	goalWasActive := m.pending && m.activeSession.Goal != nil &&
		m.activeSession.Goal.Status == sessions.GoalStatusActive
	if m.runCancel != nil {
		m.runCancel()
	}
	m.clearStreamingToolCall()
	m.subagents.cancelAll(m.now())
	if m.activeLoopID != "" {
		if l := m.findLoop(m.activeLoopID); l != nil {
			if l.mode == loopModeSelfPaced {
				l.nextRunAt = m.now().Add(clampSelfPaceDelay(adaptiveSelfPaceDelay(l.iteration)))
			} else {
				l.nextRunAt = m.now().Add(l.interval)
			}
		}
		m.activeLoopID = ""
	}
	if m.pending && m.activeRunID != 0 {
		if m.flushRunIDs == nil {
			m.flushRunIDs = make(map[int]string)
		}
		m.flushRunIDs[m.activeRunID] = m.activeSession.SessionID
	}
	if m.pending && m.activeRunID != 0 {
		if row, ok := reasoningTranscriptRow("", m.activeRunID, m.streamingReasoningString()); ok {
			m.transcript = appendTranscriptRow(m.transcript, row)
		}
		if text := strings.TrimRight(m.streamingTextString(), "\n"); strings.TrimSpace(text) != "" {
			m.transcript = appendTranscriptRow(m.transcript, transcriptRow{kind: rowAssistant, text: text})
		}
		m.transcript = appendTranscriptRow(m.transcript, transcriptRow{kind: rowSystem, text: "Run cancelled."})
	}
	if m.pending && m.activeRunID != 0 && m.activeSession.SessionID != "" {
		if next, err := (*m).appendSessionEvent(sessions.EventError, map[string]any{
			"message": "Run cancelled.",
		}); err == nil {
			*m = next
		}
	}
	if goalWasActive && m.sessionStore != nil && m.activeSession.SessionID != "" {
		updated, event, err := m.sessionStore.PauseGoalIfActive(m.activeSession.SessionID, "run cancelled by user")
		if err != nil {
			m.transcript = appendTranscriptRow(m.transcript, transcriptRow{kind: rowError, text: "Meta: pausa após cancelamento: " + err.Error()})
		} else {
			m.activeSession = updated
			if event != nil {
				m.sessionEvents = append(m.sessionEvents, *event)
				m.transcript = appendTranscriptRow(m.transcript, transcriptRow{kind: rowSystem, text: "Meta pausada. Use /goal resume para continuar."})
			}
		}
	}
	m.pending = false
	m.runCancel = nil
	m.activeRunID = 0
	m.terminalAutoAttach = nil
	*m = m.requeueStrandedInterleaves()
	if !keepQueue {
		*m = m.returnQueuedMessagesToComposer()
	}
	m.cancelConfirmActive = false
	m.plan.frozenAt = m.now()
	_ = m.promptTransition(PromptEvCancelRun, promptArgs{})
	m.clearTurnTransient()
	_, _ = m.streamTransition(StreamEvCancel, streamArgs{})
}

func (m model) runAgent(runID int, runCtx context.Context, prompt string, images []qgruntime.ImageBlock) tea.Cmd {
	return m.runAgentWithOptions(runID, runCtx, prompt, images, tuiAgentRunOptions{})
}

func selfCorrectAutonomyForMode(mode agent.PermissionMode) string {
	switch mode {
	case agent.PermissionModeUnsafe:
		return "high"
	case agent.PermissionModeAuto:
		return "medium"
	default:
		return "low"
	}
}

func (m model) runAgentWithOptions(runID int, runCtx context.Context, prompt string, images []qgruntime.ImageBlock, runOptions tuiAgentRunOptions) tea.Cmd {
	return newRunController(m, runID, runCtx, prompt, images, runOptions).cmd()
}

func (m model) sendPermissionRequest(runID int, request agent.PermissionRequest, decide func(agent.PermissionDecision)) {
	if m.runtimeMessageSink == nil {
		return
	}
	m.runtimeMessageSink(permissionRequestMsg{runID: runID, request: request, decide: decide})
}

func autoResolvedPermissionDecision(action agent.PermissionAction) agent.PermissionDecision {
	if action == agent.PermissionActionCancel {
		return agent.PermissionDecision{Action: agent.PermissionDecisionCancel, Reason: "run cancelled"}
	}
	return agent.PermissionDecision{
		Action: agent.PermissionDecisionDeny,
		Reason: "permission request could not be surfaced for approval",
	}
}

type askUserAnswer struct {
	answers []string
	human   bool
}

func (m model) sendAskUserRequest(runID int, request agent.AskUserRequest, answer func(answers []string, human bool)) {
	if m.runtimeMessageSink == nil {
		return
	}
	m.runtimeMessageSink(askUserRequestMsg{runID: runID, request: request, answer: answer})
}

func (m model) sendAgentRow(runID int, row transcriptRow) {
	if m.runtimeMessageSink == nil {
		return
	}
	m.runtimeMessageSink(agentRowMsg{runID: runID, row: row})
}

func (m model) sendAgentText(runID int, delta string) {
	if m.runtimeMessageSink == nil {
		return
	}
	m.runtimeMessageSink(agentTextMsg{runID: runID, delta: delta})
}

func (m model) streamingTextString() string {
	return string(m.streamingText)
}

func (m model) streamingReasoningString() string {
	return string(m.streamingReasoning)
}

func (m model) sendToolCallStreamStart(runID int, id, name string) {
	if m.runtimeMessageSink == nil {
		return
	}
	m.runtimeMessageSink(toolCallStreamStartMsg{runID: runID, id: id, name: name})
}

func (m model) sendToolCallStreamDelta(runID int, id, fragment string) {
	if m.runtimeMessageSink == nil {
		return
	}
	m.runtimeMessageSink(toolCallStreamDeltaMsg{runID: runID, id: id, fragment: fragment})
}

func (m *model) clearStreamingToolCall() {
	m.streamCallID = ""
	m.streamCallName = ""
	m.streamCallDecoder = nil
}

func (m model) sendAgentReasoning(runID int, delta string) {
	if m.runtimeMessageSink == nil {
		return
	}
	m.runtimeMessageSink(agentReasoningMsg{runID: runID, delta: delta})
}

func (m model) sendAgentUsage(runID int, modelID string, event qgruntime.Usage, receipt transcriptRow) {
	if m.runtimeMessageSink == nil {
		return
	}
	m.runtimeMessageSink(agentUsageMsg{runID: runID, modelID: modelID, usage: event, receipt: receipt})
}

func toolResultDetail(result agent.ToolResult) string {
	display := result.HumanDisplay()
	if strings.TrimSpace(display.Preview) != "" && (result.Status != tools.StatusError || result.Outcome.Finalized()) {
		return display.Preview
	}
	return result.ModelOutput()
}

func toolResultSessionPayload(result agent.ToolResult) map[string]any {
	output := result.ModelOutput()
	input := sessions.ToolResultPayloadInput{
		ToolCallID:   result.ToolCallID,
		Name:         result.Name,
		Status:       string(result.Status),
		Output:       output,
		Meta:         result.Meta,
		Redacted:     result.Redacted,
		ChangedFiles: result.ChangedFiles,
	}
	if preview := toolResultDetail(result); strings.TrimSpace(preview) != "" && preview != output {
		input.DisplayPreview = preview
	}
	if len(result.ChangeSummaries) > 0 {
		input.ChangeSummaries = result.ChangeSummaries
	}
	return sessions.ToolResultPayload(input)
}

func toolResultRowText(result agent.ToolResult) string {
	status := result.Status
	if status == "" {
		status = tools.StatusOK
	}
	return fmt.Sprintf("tool result: %s %s %s", result.Name, status, truncateTUIOutput(result.ModelOutput(), tuiToolOutputLimit))
}

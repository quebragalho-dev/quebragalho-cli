package agent

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
	"github.com/quebragalho-dev/quebragalho-cli/internal/tools"
	"github.com/quebragalho-dev/quebragalho-cli/internal/trace"
)

const defaultCompactionPreserveLast = 6

const compactionTriggerRatio = 0.7

const summaryLabel = "[Summary of earlier conversation]"

const CompactionSummaryInstructions = "You are compacting a coding-assistant conversation to save context. " +
	"Write a dense, factual summary of the conversation so far. Preserve: the user's goals and explicit constraints; " +
	"decisions made and why; files created or modified (with paths) and key code changes; commands run and their important " +
	"results; and anything still in progress or unresolved. Omit pleasantries. Use terse bullet points. Do not invent details. " +
	"If the conversation already begins with an earlier summary block, treat its facts as established context and carry them " +
	"forward into the new summary — never drop earlier information."

type CompactionOptions struct {
	PreserveLast int
	Summarize    func(toSummarize []qgruntime.Message) (string, error)
	taskState    *taskStateSnapshot
}

type CompactionResult struct {
	Messages       []qgruntime.Message
	RemovedCount   int
	PreservedCount int
	SummaryText    string
	ProjectedChars int
	Truncated      bool
	Compacted      bool
}

const imageTokenEstimate = 1000

func ApproxTextTokens(value string) int {
	nonSpace := 0
	for i := 0; i < len(value); i++ {
		switch value[i] {
		case ' ', '\t', '\n', '\r', '\f', '\v':
		default:
			nonSpace++
		}
	}
	return nonSpace / 4
}

func estimateTokens(messages []qgruntime.Message) int {
	total := 0
	for _, message := range messages {
		total += ApproxTextTokens(message.Content)
		for _, call := range message.ToolCalls {
			total += ApproxTextTokens(call.Name)
			total += ApproxTextTokens(call.Arguments)
			total += 4 // small per-call overhead
		}
		total += len(message.Images) * imageTokenEstimate
		total += 4 // per-message overhead
	}
	return total
}

func estimateToolDefTokens(tools []qgruntime.ToolDefinition) int {
	total := 0
	for _, tool := range tools {
		total += ApproxTextTokens(tool.Name)
		total += ApproxTextTokens(tool.Description)
		total += ApproxTextTokens(string(tool.Type))
		if len(tool.Parameters) > 0 {
			if encoded, err := json.Marshal(tool.Parameters); err == nil {
				total += ApproxTextTokens(string(encoded))
			}
		}
		if tool.Format != nil {
			total += ApproxTextTokens(tool.Format.Type)
			total += ApproxTextTokens(tool.Format.Syntax)
			total += ApproxTextTokens(tool.Format.Definition)
		}
		total += 4 // per-tool overhead
	}
	return total
}

func compactionThreshold(contextWindow int) int {
	if contextWindow <= 0 {
		return 0
	}
	return int(float64(contextWindow) * compactionTriggerRatio)
}

func autoCompactThreshold(contextWindow int, limit int) int {
	automatic := compactionThreshold(contextWindow)
	if limit > 0 && limit < automatic {
		return limit
	}
	return automatic
}

func AutoCompactThreshold(contextWindow int, limit int) int {
	if limit < 0 {
		return 0
	}
	return autoCompactThreshold(contextWindow, limit)
}

func ContinuationFitsContext(prompt string, options Options) bool {
	if len(options.Continuation) == 0 {
		return false
	}
	if options.ContextWindow <= 0 {
		return true
	}
	budget := AutoCompactThreshold(options.ContextWindow, options.AutoCompactLimit)
	if options.AutoCompactLimit < 0 {
		budget = options.ContextWindow - options.ContextWindow/20
	}
	if budget <= 0 {
		return true
	}
	registry := options.Registry
	if registry == nil {
		registry = tools.NewRegistry()
	}
	permissionMode := options.PermissionMode
	if permissionMode == "" {
		permissionMode = PermissionModeAuto
	}
	loaded := map[string]bool{}
	for _, name := range options.LoadedDeferredTools {
		if trimmed := strings.TrimSpace(name); trimmed != "" {
			loaded[trimmed] = true
		}
	}
	promptParts := buildSystemPromptParts(options)
	messages := seedRunMessages(promptParts, prompt, options)
	exposed, _ := partitionToolsCached(registry, permissionMode, options, loaded, map[string]qgruntime.ToolDefinition{})
	size := estimateTokens(messages) + estimateToolDefTokens(exposed)
	return size <= budget
}

func Compact(messages []qgruntime.Message, opts CompactionOptions) ([]qgruntime.Message, error) {
	result, err := CompactMessages(messages, opts)
	if err != nil {
		return nil, err
	}
	return result.Messages, nil
}

func CompactMessages(messages []qgruntime.Message, opts CompactionOptions) (CompactionResult, error) {
	preserveLast := opts.PreserveLast
	if preserveLast <= 0 {
		preserveLast = defaultCompactionPreserveLast
	}
	if opts.Summarize == nil {
		return CompactionResult{}, errors.New("compaction requires a Summarize function")
	}

	systemEnd := 0
	for systemEnd < len(messages) && messages[systemEnd].Role == qgruntime.MessageRoleSystem {
		systemEnd++
	}

	boundary := len(messages) - preserveLast
	if boundary < systemEnd {
		boundary = systemEnd
	}
	boundary = safeSuffixBoundary(messages, systemEnd, boundary)

	middle := messages[systemEnd:boundary]
	if len(middle) == 0 {
		return CompactionResult{
			Messages:       messages,
			PreservedCount: len(messages),
		}, nil
	}

	summaryResult, err := SummarizeCompactionMessages(middle, opts.Summarize)
	if err != nil {
		return CompactionResult{}, err
	}
	summary := summaryResult.SummaryText

	content := appendPreservedState(summaryLabel+"\n"+summary, middle, opts.taskState)

	compacted := make([]qgruntime.Message, 0, systemEnd+1+(len(messages)-boundary))
	compacted = append(compacted, messages[:systemEnd]...)
	compacted = append(compacted, qgruntime.Message{
		Role:    qgruntime.MessageRoleUser,
		Content: content,
	})
	compacted = append(compacted, messages[boundary:]...)
	return CompactionResult{
		Messages:       compacted,
		RemovedCount:   len(middle),
		PreservedCount: len(messages) - len(middle),
		SummaryText:    summary,
		ProjectedChars: summaryResult.ProjectedChars,
		Truncated:      summaryResult.Truncated,
		Compacted:      true,
	}, nil
}

type CompactionSummaryResult struct {
	SummaryText    string
	ProjectedChars int
	Truncated      bool
}

func SummarizeCompactionMessages(messages []qgruntime.Message, summarize func([]qgruntime.Message) (string, error)) (CompactionSummaryResult, error) {
	if summarize == nil {
		return CompactionSummaryResult{}, errors.New("compaction requires a Summarize function")
	}
	projection := projectCompactionInput(messages)
	summaryInput := projection.messages
	if len(summaryInput) == 0 {
		summaryInput = messages
	}
	summary, err := summarize(summaryInput)
	if err != nil {
		return CompactionSummaryResult{}, err
	}
	return CompactionSummaryResult{
		SummaryText:    strings.TrimSpace(summary),
		ProjectedChars: compactionMessageChars(summaryInput),
		Truncated:      projection.truncated,
	}, nil
}

func compactionMessageChars(messages []qgruntime.Message) int {
	total := 0
	for _, message := range messages {
		total += len(message.Content)
		for _, call := range message.ToolCalls {
			total += len(call.Name) + len(call.Arguments)
		}
	}
	return total
}

func safeSuffixBoundary(messages []qgruntime.Message, systemEnd int, boundary int) int {
	for boundary > systemEnd && messages[boundary].Role != qgruntime.MessageRoleAssistant {
		boundary--
	}
	return boundary
}

func isContextLimitError(message string) bool {
	lowered := strings.ToLower(strings.TrimSpace(message))
	if lowered == "" {
		return false
	}
	needles := []string{
		"context length",
		"context window",
		"context_length_exceeded",
		"maximum context",
		"context limit",
		"prompt is too long",
		"too many tokens",
		"reduce the length of the messages",
		"exceeds the maximum",
		"input is too long",
	}
	for _, needle := range needles {
		if strings.Contains(lowered, needle) {
			return true
		}
	}
	return false
}

func isStreamTimeoutError(message string) bool {
	lowered := strings.ToLower(strings.TrimSpace(message))
	if lowered == "" {
		return false
	}
	for _, needle := range []string{"idle timeout after", "no output for", "stream stalled"} {
		if strings.Contains(lowered, needle) {
			return true
		}
	}
	return false
}

type compactionState struct {
	enabled           bool
	threshold         int
	limit             int
	preserveLast      int
	phase             compactPhase
	lowWaterMark      int
	reactiveAttempted bool
	onUsage           func(Usage)
	task              *taskState
	planner           *contextPlanner
	trace             *trace.Recorder
	onCompacted       func()

	calibrationRatio float64

	summarizerFactory  func(ctx context.Context, mainModelID string) (Provider, error)
	summarizerProvider Provider
	summarizerResolved bool
	summarizerBroken   bool
	window             int
	mainModel          string
}

type compactPhase int

const (
	phaseDisabled compactPhase = iota
	phaseBelow
	phasePruned
	phasePaid
	phaseRecovered
	phaseSpent
)

func (p compactPhase) String() string {
	switch p {
	case phaseBelow:
		return "below"
	case phasePruned:
		return "pruned"
	case phasePaid:
		return "paid"
	case phaseRecovered:
		return "recovered"
	case phaseSpent:
		return "spent"
	default:
		return "disabled"
	}
}

type compactEventKind int

const (
	evBelowThreshold compactEventKind = iota
	evPruneFits
	evPaidShrink
	evPaidNoShrink
	evPaidError
	evReactivePruneFits
	evReactivePaidShrink
	evReactivePaidFail
	evReactiveNoop
	evWindowUpdate
)

func (k compactEventKind) String() string {
	switch k {
	case evBelowThreshold:
		return "below-threshold"
	case evPruneFits:
		return "prune-fits"
	case evPaidShrink:
		return "paid-shrink"
	case evPaidNoShrink:
		return "paid-no-shrink"
	case evPaidError:
		return "paid-error"
	case evReactivePruneFits:
		return "reactive-prune-fits"
	case evReactivePaidShrink:
		return "reactive-paid-shrink"
	case evReactivePaidFail:
		return "reactive-paid-fail"
	case evReactiveNoop:
		return "reactive-noop"
	case evWindowUpdate:
		return "window-update"
	default:
		return "unknown"
	}
}

type compactEvent struct {
	kind    compactEventKind
	size    int
	rewrote bool
	window  int
}

type compactTransitionKey struct {
	phase compactPhase
	event compactEventKind
}

type compactTransition struct {
	next            compactPhase
	setWatermark    bool
	clearWatermark  bool
	consumeBudget   bool
	enable          bool
	notify          bool
	notifyIfRewrote bool
}

var compactTransitionTable = map[compactTransitionKey]compactTransition{
	{phaseBelow, evBelowThreshold}:     {next: phaseBelow},
	{phasePruned, evBelowThreshold}:    {next: phasePruned},
	{phasePaid, evBelowThreshold}:      {next: phasePaid},
	{phaseRecovered, evBelowThreshold}: {next: phaseRecovered},
	{phaseSpent, evBelowThreshold}:     {next: phaseSpent},

	{phaseBelow, evPruneFits}:     {next: phasePruned, setWatermark: true, notify: true},
	{phasePruned, evPruneFits}:    {next: phasePruned, setWatermark: true, notify: true},
	{phasePaid, evPruneFits}:      {next: phasePruned, setWatermark: true, notify: true},
	{phaseRecovered, evPruneFits}: {next: phasePruned, setWatermark: true, notify: true},
	{phaseSpent, evPruneFits}:     {next: phasePruned, setWatermark: true, notify: true},

	{phaseBelow, evPaidShrink}:     {next: phasePaid, setWatermark: true, notify: true},
	{phasePruned, evPaidShrink}:    {next: phasePaid, setWatermark: true, notify: true},
	{phasePaid, evPaidShrink}:      {next: phasePaid, setWatermark: true, notify: true},
	{phaseRecovered, evPaidShrink}: {next: phasePaid, setWatermark: true, notify: true},
	{phaseSpent, evPaidShrink}:     {next: phasePaid, setWatermark: true, notify: true},

	{phaseBelow, evPaidNoShrink}:     {next: phasePaid, setWatermark: true, notifyIfRewrote: true},
	{phasePruned, evPaidNoShrink}:    {next: phasePaid, setWatermark: true, notifyIfRewrote: true},
	{phasePaid, evPaidNoShrink}:      {next: phasePaid, setWatermark: true, notifyIfRewrote: true},
	{phaseRecovered, evPaidNoShrink}: {next: phasePaid, setWatermark: true, notifyIfRewrote: true},
	{phaseSpent, evPaidNoShrink}:     {next: phasePaid, setWatermark: true, notifyIfRewrote: true},

	{phaseBelow, evPaidError}:     {next: phaseBelow, notifyIfRewrote: true},
	{phasePruned, evPaidError}:    {next: phasePruned, notifyIfRewrote: true},
	{phasePaid, evPaidError}:      {next: phasePaid, notifyIfRewrote: true},
	{phaseRecovered, evPaidError}: {next: phaseRecovered, notifyIfRewrote: true},
	{phaseSpent, evPaidError}:     {next: phaseSpent, notifyIfRewrote: true},

	{phaseBelow, evReactivePruneFits}:     {next: phaseRecovered, setWatermark: true, notify: true},
	{phasePruned, evReactivePruneFits}:    {next: phaseRecovered, setWatermark: true, notify: true},
	{phasePaid, evReactivePruneFits}:      {next: phaseRecovered, setWatermark: true, notify: true},
	{phaseRecovered, evReactivePruneFits}: {next: phaseRecovered, setWatermark: true, notify: true},
	{phaseSpent, evReactivePruneFits}:     {next: phaseRecovered, setWatermark: true, notify: true},

	{phaseBelow, evReactivePaidShrink}:     {next: phaseSpent, setWatermark: true, consumeBudget: true, notify: true},
	{phasePruned, evReactivePaidShrink}:    {next: phaseSpent, setWatermark: true, consumeBudget: true, notify: true},
	{phasePaid, evReactivePaidShrink}:      {next: phaseSpent, setWatermark: true, consumeBudget: true, notify: true},
	{phaseRecovered, evReactivePaidShrink}: {next: phaseSpent, setWatermark: true, consumeBudget: true, notify: true},

	{phaseBelow, evReactivePaidFail}:     {next: phaseSpent, consumeBudget: true, notifyIfRewrote: true},
	{phasePruned, evReactivePaidFail}:    {next: phaseSpent, consumeBudget: true, notifyIfRewrote: true},
	{phasePaid, evReactivePaidFail}:      {next: phaseSpent, consumeBudget: true, notifyIfRewrote: true},
	{phaseRecovered, evReactivePaidFail}: {next: phaseSpent, consumeBudget: true, notifyIfRewrote: true},

	{phaseBelow, evReactiveNoop}:     {next: phaseBelow},
	{phasePruned, evReactiveNoop}:    {next: phasePruned},
	{phasePaid, evReactiveNoop}:      {next: phasePaid},
	{phaseRecovered, evReactiveNoop}: {next: phaseRecovered},
	{phaseSpent, evReactiveNoop}:     {next: phaseSpent},

	{phaseBelow, evWindowUpdate}:     {next: phaseBelow, enable: true, clearWatermark: true},
	{phasePruned, evWindowUpdate}:    {next: phaseBelow, enable: true, clearWatermark: true},
	{phasePaid, evWindowUpdate}:      {next: phaseBelow, enable: true, clearWatermark: true},
	{phaseRecovered, evWindowUpdate}: {next: phaseBelow, enable: true, clearWatermark: true},
	{phaseSpent, evWindowUpdate}:     {next: phaseBelow, enable: true, clearWatermark: true},
}

func compactLegal(phase compactPhase, event compactEventKind) bool {
	_, ok := compactTransitionTable[compactTransitionKey{phase: phase, event: event}]
	return ok
}

func (state *compactionState) transition(ev compactEvent) (notify bool) {
	key := compactTransitionKey{phase: state.phase, event: ev.kind}
	if !compactLegal(state.phase, ev.kind) {
		return false
	}
	row := compactTransitionTable[key]
	if row.enable {
		state.enabled = true
		state.window = ev.window
		state.threshold = autoCompactThreshold(ev.window, state.limit)
	}
	if row.clearWatermark {
		state.lowWaterMark = 0
	}
	if row.setWatermark {
		state.lowWaterMark = ev.size
	}
	if row.consumeBudget {
		state.reactiveAttempted = true
	}
	state.phase = row.next
	if row.notify || (row.notifyIfRewrote && ev.rewrote) {
		return true
	}
	return false
}

func (state *compactionState) measuredSize(messages []qgruntime.Message, tools []qgruntime.ToolDefinition) int {
	return state.calibratedTokens(estimateTokens(messages) + estimateToolDefTokens(tools))
}

func (state *compactionState) calibrate(rawEstimate int, actualPromptTokens int) {
	if !state.enabled || rawEstimate <= 0 || actualPromptTokens <= 0 {
		return
	}
	sample := float64(actualPromptTokens) / float64(rawEstimate)
	if sample < 0.5 {
		sample = 0.5
	} else if sample > 2.0 {
		sample = 2.0
	}
	if state.calibrationRatio <= 0 {
		state.calibrationRatio = 1.0
	}
	const alpha = 0.3 // weight on the newest sample; smooths jitter across turns
	state.calibrationRatio = state.calibrationRatio*(1-alpha) + sample*alpha
}

func (state *compactionState) calibratedTokens(raw int) int {
	if state.calibrationRatio <= 0 {
		return raw
	}
	return int(float64(raw) * state.calibrationRatio)
}

func newCompactionState(options Options, task *taskState) *compactionState {
	phase := phaseBelow
	if options.ContextWindow <= 0 {
		phase = phaseDisabled
	}
	state := &compactionState{
		enabled:           options.ContextWindow > 0,
		threshold:         autoCompactThreshold(options.ContextWindow, options.AutoCompactLimit),
		limit:             options.AutoCompactLimit,
		window:            options.ContextWindow,
		mainModel:         options.Model,
		preserveLast:      options.CompactionPreserveLast,
		phase:             phase,
		onUsage:           tagSummarizerUsage(options.OnUsage),
		task:              task,
		planner:           newContextPlanner(contextPlannerConfig{contextWindow: options.ContextWindow}),
		trace:             options.Trace,
		summarizerFactory: options.Summarizer,
		onCompacted:       options.OnCompaction,
	}
	return state
}

func tagSummarizerUsage(onUsage func(Usage)) func(Usage) {
	if onUsage == nil {
		return nil
	}
	return func(usage Usage) {
		usage.Summarizer = true
		onUsage(usage)
	}
}

func (state *compactionState) notifyCompacted() {
	if state == nil || state.onCompacted == nil {
		return
	}
	state.onCompacted()
}

func (state *compactionState) updateWindow(window int) {
	if window <= 0 {
		return
	}
	state.transition(compactEvent{kind: evWindowUpdate, window: window})
	if state.enabled && state.planner != nil {
		state.planner.config.contextWindow = window
	}
}

func (state *compactionState) switchModel(modelID string, window int) {
	state.mainModel = modelID
	state.updateWindow(window)
	state.summarizerProvider = nil
	state.summarizerResolved = false
	state.summarizerBroken = false
}

func (state *compactionState) summarizeProvider(ctx context.Context, main Provider) (Provider, bool) {
	if state.summarizerFactory == nil || state.summarizerBroken {
		return main, false
	}
	if !state.summarizerResolved {
		state.summarizerResolved = true
		built, err := state.summarizerFactory(ctx, state.mainModel)
		if err != nil {
			state.summarizerBroken = true
			return main, false
		}
		state.summarizerProvider = built
	}
	if state.summarizerProvider == nil {
		return main, false
	}
	return state.summarizerProvider, true
}

func (state *compactionState) fitsWindow(size int) bool {
	if state.window <= 0 {
		return size <= state.threshold
	}
	return size <= state.window-state.window/20
}

func (state *compactionState) maybeCompact(
	ctx context.Context,
	provider Provider,
	messages []qgruntime.Message,
	tools []qgruntime.ToolDefinition,
) []qgruntime.Message {
	if !state.enabled || state.limit < 0 {
		return messages
	}
	size := state.measuredSize(messages, tools)
	if size <= state.threshold {
		state.transition(compactEvent{kind: evBelowThreshold})
		return messages
	}
	if state.lowWaterMark > 0 && size <= state.lowWaterMark {
		state.transition(compactEvent{kind: evBelowThreshold})
		return messages
	}

	rewrote := false
	if pruned, reclaimed := pruneSupersededReadResults(messages); reclaimed > 0 {
		messages = pruned
		rewrote = true
		size = state.measuredSize(messages, tools)
		if size <= state.threshold {
			if state.transition(compactEvent{kind: evPruneFits, size: size}) {
				state.notifyCompacted()
			}
			return messages
		}
	}
	if pruned, reclaimed := pruneStaleToolOutput(messages, state.preserveLast); reclaimed > 0 {
		messages = pruned
		rewrote = true
		size = state.measuredSize(messages, tools)
		if size <= state.threshold {
			if state.transition(compactEvent{kind: evPruneFits, size: size}) {
				state.notifyCompacted()
			}
			return messages
		}
	}

	compacted, err := Compact(messages, CompactionOptions{
		PreserveLast: state.preserveLast,
		Summarize:    state.summarizeClosure(ctx, provider),
		taskState:    state.task.snapshotForCompaction(messages),
	})
	if err != nil {
		if state.transition(compactEvent{kind: evPaidError, rewrote: rewrote}) {
			state.notifyCompacted()
		}
		return messages
	}
	newSize := state.measuredSize(compacted, tools)
	if newSize >= size {
		if state.transition(compactEvent{kind: evPaidNoShrink, size: size, rewrote: rewrote}) {
			state.notifyCompacted()
		}
		return messages
	}
	if r := trace.FromContext(ctx); r != nil {
		r.Counter(trace.CounterCompactionCount, 1)
	}
	if state.transition(compactEvent{kind: evPaidShrink, size: newSize}) {
		state.notifyCompacted()
	}
	return compacted
}

func (state *compactionState) recover(
	ctx context.Context,
	provider Provider,
	messages []qgruntime.Message,
	tools []qgruntime.ToolDefinition,
	errorMessage string,
) (compacted []qgruntime.Message, retried bool, err error) {
	if !state.enabled {
		return messages, false, nil
	}
	if !isContextLimitError(errorMessage) {
		return messages, false, nil
	}

	prunedAny := false
	if pruned, reclaimed := pruneSupersededReadResults(messages); reclaimed > 0 {
		messages, prunedAny = pruned, true
	}
	if pruned, reclaimed := pruneStaleToolOutput(messages, state.preserveLast); reclaimed > 0 {
		messages, prunedAny = pruned, true
	}
	if prunedAny {
		size := state.measuredSize(messages, tools)
		if state.fitsWindow(size) {
			if state.transition(compactEvent{kind: evReactivePruneFits, size: size}) {
				state.notifyCompacted()
			}
			return messages, true, nil
		}
	}

	if state.reactiveAttempted {
		return messages, false, nil
	}

	result, compactErr := Compact(messages, CompactionOptions{
		PreserveLast: state.preserveLast,
		Summarize:    state.summarizeClosure(ctx, provider),
		taskState:    state.task.snapshotForCompaction(messages),
	})
	if compactErr != nil {
		if state.transition(compactEvent{kind: evReactivePaidFail, rewrote: prunedAny}) {
			state.notifyCompacted()
		}
		return messages, true, compactErr
	}
	if estimateTokens(result) >= estimateTokens(messages) {
		state.transition(compactEvent{kind: evReactiveNoop})
		return messages, false, nil
	}
	if r := trace.FromContext(ctx); r != nil {
		r.Counter(trace.CounterCompactionCount, 1)
	}
	if state.transition(compactEvent{kind: evReactivePaidShrink, size: state.measuredSize(result, tools)}) {
		state.notifyCompacted()
	}
	return result, true, nil
}

func (state *compactionState) summarizeClosure(ctx context.Context, provider Provider) func([]qgruntime.Message) (string, error) {
	if state.planner == nil {
		state.planner = newContextPlanner(contextPlannerConfig{})
	}
	return func(toSummarize []qgruntime.Message) (string, error) {
		chosen, dedicated := state.summarizeProvider(ctx, provider)
		summary, err := summarizeWithPlanner(ctx, chosen, toSummarize, state.onUsage, state.planner, state.trace)
		if err == nil || !dedicated {
			return summary, err
		}
		state.summarizerBroken = true
		return summarizeWithPlanner(ctx, provider, toSummarize, state.onUsage, state.planner, state.trace)
	}
}

func summarizeWithPlanner(ctx context.Context, provider Provider, messages []qgruntime.Message, onUsage func(Usage), planner *contextPlanner, recorder *trace.Recorder) (string, error) {
	summary, err := summarizeMessagesOnce(ctx, provider, messages, onUsage, planner, recorder)
	if err == nil {
		return summary, nil
	}
	if len(messages) < 2 || !isContextLimitError(err.Error()) {
		return "", err
	}

	mid := len(messages) / 2
	left, leftErr := summarizeWithPlanner(ctx, provider, messages[:mid], onUsage, planner, recorder)
	if leftErr != nil {
		return "", leftErr
	}
	right, rightErr := summarizeWithPlanner(ctx, provider, messages[mid:], onUsage, planner, recorder)
	if rightErr != nil {
		return "", rightErr
	}

	combined := strings.TrimSpace(left + "\n\n" + right)
	reduced, reduceErr := summarizeMessagesOnce(ctx, provider, []qgruntime.Message{
		{Role: qgruntime.MessageRoleUser, Content: combined},
	}, onUsage, planner, recorder)
	if reduceErr != nil {
		if isContextLimitError(reduceErr.Error()) {
			return combined, nil
		}
		return "", reduceErr
	}
	return reduced, nil
}

func CompactionSummaryRequestMessages(messages []qgruntime.Message) []qgruntime.Message {
	return []qgruntime.Message{
		{Role: qgruntime.MessageRoleSystem, Content: CompactionSummaryInstructions},
		{Role: qgruntime.MessageRoleUser, Content: "Summarize this conversation:\n\n" + renderTranscript(messages)},
	}
}

func summarizeMessagesOnce(ctx context.Context, provider Provider, messages []qgruntime.Message, onUsage func(Usage), planner *contextPlanner, recorder *trace.Recorder) (string, error) {
	requestMessages := CompactionSummaryRequestMessages(messages)
	parts := systemPromptParts{prompt: CompactionSummaryInstructions, baseInstructions: CompactionSummaryInstructions}
	plan := planner.planWithPromptParts(requestMessages, nil, "", parts)
	recordContextPlanTrace(recorder, plan)
	stream, err := provider.StreamCompletion(ctx, plan.Request)
	if err != nil {
		return "", err
	}
	collected := qgruntime.CollectStreamWithOptions(ctx, stream, qgruntime.CollectOptions{OnUsage: onUsage})
	if collected.Error != "" {
		return "", errors.New(collected.Error)
	}
	summary := strings.TrimSpace(collected.Text)
	if summary == "" {
		return "", errors.New("summarizer returned no text")
	}
	return summary, nil
}

const summaryToolResultClamp = 2000

const summaryToolArgsClamp = 500

func clampForSummary(text string, max int) string {
	if max <= 0 || len(text) <= max {
		return text
	}
	head := max * 3 / 4
	tail := max - head
	for head > 0 && !utf8.RuneStart(text[head]) {
		head--
	}
	start := len(text) - tail
	for start < len(text) && !utf8.RuneStart(text[start]) {
		start++
	}
	return text[:head] + "\n…[" + strconv.Itoa(len(text)-head-(len(text)-start)) + " chars omitted for summarization]…\n" + text[start:]
}

func renderTranscript(messages []qgruntime.Message) string {
	lines := make([]string, 0, len(messages))
	for _, message := range messages {
		switch message.Role {
		case qgruntime.MessageRoleAssistant:
			line := "assistant: " + message.Content
			if len(message.ToolCalls) > 0 {
				calls := make([]string, 0, len(message.ToolCalls))
				for _, call := range message.ToolCalls {
					calls = append(calls, call.Name+"("+clampForSummary(call.Arguments, summaryToolArgsClamp)+")")
				}
				line += "\n[tool calls: " + strings.Join(calls, "; ") + "]"
			}
			lines = append(lines, line)
		case qgruntime.MessageRoleTool:
			lines = append(lines, "tool result: "+clampForSummary(message.Content, summaryToolResultClamp))
		default:
			lines = append(lines, string(message.Role)+": "+message.Content)
		}
	}
	return strings.Join(lines, "\n\n")
}

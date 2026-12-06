package trace

import "time"

const (
	SpanToolPartition   = "tool_partition"
	SpanProviderConnect = "provider_connect"
	SpanProviderQueue   = "provider_queue"
	SpanProviderPrewarm = "provider_prewarm"
	SpanGeneration      = "generation"
	SpanToolExecution   = "tool_execution"
	SpanPermissionWait  = "permission_wait"
	SpanVerification    = "verification"
	SpanCompaction      = "compaction"
)

const (
	CounterModelRequests      = "model_requests"
	CounterToolCalls          = "tool_calls"
	CounterRetryCount         = "retry_count"
	CounterReconnectCount     = "reconnect_count"
	CounterCompactionCount    = "compaction_count"
	CounterCompletionNudges   = "completion_nudges"
	CounterAcceptanceChecks   = "acceptance_checks"
	CounterPollingTurn        = "polling_turn"
	CounterModelSwitches      = "model_switches"
	CounterInputTokens        = "input_tokens"
	CounterCachedInputTokens  = "cached_input_tokens"
	CounterCacheWriteTokens   = "cache_write_tokens"
	CounterOutputTokens       = "output_tokens"
	CounterPrewarmAttempts    = "prewarm_attempts"
	CounterPrefixStable       = "prefix_stable"
	CounterPrefixDrift        = "prefix_drift"
	CounterPostureEscalations = "posture_escalations"
)

const (
	CounterResponseChainReused   = "response_chain_reused"
	CounterResponseChainReset    = "response_chain_reset"
	CounterResponsesHTTPFallback = "responses_http_fallback"
)

type Span struct {
	Name      string        `json:"name"`
	Start     time.Time     `json:"start,omitempty"`
	End       time.Time     `json:"end,omitempty"`
	Duration  time.Duration `json:"duration"`
	Parent    string        `json:"parent,omitempty"`
	Exclusive time.Duration `json:"exclusive,omitempty"`
}

type Counter struct {
	Name  string `json:"name"`
	Value int64  `json:"value"`
}

type OutputBudgetEvent struct {
	Tool                    string `json:"tool"`
	Category                string `json:"category"`
	OriginalBytes           int    `json:"original_bytes"`
	RetainedBytes           int    `json:"retained_bytes"`
	EstimatedOriginalTokens int    `json:"estimated_original_tokens"`
	EstimatedRetainedTokens int    `json:"estimated_retained_tokens"`
	Truncated               bool   `json:"truncated"`
	Reason                  string `json:"reason,omitempty"`
	SpillCreated            bool   `json:"spill_created"`
}

type TaskStateEvent struct {
	Revision            int    `json:"revision"`
	Status              string `json:"status"`
	PlanPending         int    `json:"plan_pending"`
	PlanInProgress      int    `json:"plan_in_progress"`
	PlanCompleted       int    `json:"plan_completed"`
	PlanFailed          int    `json:"plan_failed"`
	ToolsSucceeded      int    `json:"tools_succeeded"`
	ToolsFailed         int    `json:"tools_failed"`
	VerificationPassed  int    `json:"verification_passed"`
	VerificationFailed  int    `json:"verification_failed"`
	VerificationOutcome string `json:"verification_outcome,omitempty"`
	ChangedFileCount    int    `json:"changed_file_count"`
	CompletionDecision  string `json:"completion_decision,omitempty"`
	PlanParity          string `json:"plan_parity"`
}

type TurnTrace struct {
	SessionID           string              `json:"session_id"`
	RunID               string              `json:"run_id"`
	Profile             string              `json:"profile,omitempty"`
	StartedAt           time.Time           `json:"started_at"`
	FirstVisibleEventAt time.Time           `json:"first_visible_event_at,omitempty"`
	FirstUsefulActionAt time.Time           `json:"first_useful_action_at,omitempty"`
	FirstTokenAt        time.Time           `json:"first_token_at,omitempty"`
	CompletedAt         time.Time           `json:"completed_at"`
	Spans               []Span              `json:"spans"`
	Counters            []Counter           `json:"counters"`
	PrefixHashes        []PrefixHash        `json:"prefix_hashes,omitempty"`
	OutputBudgets       []OutputBudgetEvent `json:"output_budgets,omitempty"`
	TaskStates          []TaskStateEvent    `json:"task_states,omitempty"`
}

type PrefixHash struct {
	SystemPromptHash       string `json:"system_prompt"`
	BaseInstructionsHash   string `json:"base_instructions"`
	ConfirmationPolicyHash string `json:"confirmation_policy"`
	ProjectContextHash     string `json:"project_context"`
	SkillsHash             string `json:"skills"`
	ToolsHash              string `json:"tools"`
	SchemaHash             string `json:"schema"`
	CompletePrefixHash     string `json:"complete_prefix"`
	InvalidationReason     string `json:"invalidation_reason,omitempty"`
	CacheChainHash         string `json:"cache_chain_hash,omitempty"`
	CacheDiffState         string `json:"cache_diff_state,omitempty"`
	CacheDiffPart          string `json:"cache_diff_part,omitempty"`
	CacheDiffIndex         int    `json:"cache_diff_index,omitempty"`
	CacheDiffRole          string `json:"cache_diff_role,omitempty"`
	CacheDiffField         string `json:"cache_diff_field,omitempty"`
}

func (t *TurnTrace) WallDuration() time.Duration {
	if t == nil || t.CompletedAt.IsZero() || t.StartedAt.IsZero() {
		return 0
	}
	return t.CompletedAt.Sub(t.StartedAt)
}

func (t *TurnTrace) AttributedDuration() time.Duration {
	if t == nil {
		return 0
	}
	var total time.Duration
	for _, span := range t.Spans {
		if span.Parent == "" {
			total += span.Duration
		}
	}
	return total
}

func (t *TurnTrace) Coverage() float64 {
	if t == nil {
		return 0
	}
	wall := t.WallDuration()
	if wall <= 0 {
		return 0
	}
	union := unionIntervalDuration(t.Spans)
	if union <= 0 {
		return 0
	}
	ratio := float64(union) / float64(wall)
	if ratio > 1 {
		ratio = 1
	}
	return ratio
}

func (t *TurnTrace) AttributionRatio() float64 {
	return t.Coverage()
}

func (t *TurnTrace) Span(name string) time.Duration {
	if t == nil {
		return 0
	}
	var total time.Duration
	for _, span := range t.Spans {
		if span.Name == name {
			total += span.Duration
		}
	}
	return total
}

func (t *TurnTrace) Exclusive(name string) time.Duration {
	if t == nil {
		return 0
	}
	var total time.Duration
	for _, span := range t.Spans {
		if span.Name == name {
			total += span.Exclusive
		}
	}
	return total
}

func (t *TurnTrace) Counter(name string) int64 {
	if t == nil {
		return 0
	}
	for _, c := range t.Counters {
		if c.Name == name {
			return c.Value
		}
	}
	return 0
}

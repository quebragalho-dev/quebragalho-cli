package agent

import (
	"errors"
	"strings"

	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
	"github.com/quebragalho-dev/quebragalho-cli/internal/tools"
)

const CacheWarmupMaxTokens = 1

func CacheWarmupRequest(options Options, continuation []Message, loadedTools []string, reasoningEffort string) (qgruntime.CompletionRequest, error) {
	if len(continuation) == 0 {
		return qgruntime.CompletionRequest{}, errors.New("cache warmup requires continuation messages")
	}
	promptParts := buildSystemPromptParts(options)
	runOptions := options
	runOptions.Continuation = copyMessages(continuation)
	runOptions.LoadedDeferredTools = append([]string(nil), loadedTools...)
	messages := seedRunMessages(promptParts, ".", runOptions)

	registry := options.Registry
	if registry == nil {
		registry = tools.NewRegistry()
	}
	permissionMode := options.PermissionMode
	if permissionMode == "" {
		permissionMode = PermissionModeAuto
	}
	loaded := make(map[string]bool, len(loadedTools))
	for _, name := range loadedTools {
		if trimmed := strings.TrimSpace(name); trimmed != "" {
			loaded[trimmed] = true
		}
	}
	exposed, _ := partitionToolsCached(registry, permissionMode, options, loaded, schemaRenderMemo{})
	planner := newContextPlanner(contextPlannerConfig{
		contextWindow:  options.ContextWindow,
		promptCacheKey: options.SessionID,
		promptParts:    promptParts,
	})
	if budget := AutoCompactThreshold(options.ContextWindow, options.AutoCompactLimit); budget > 0 &&
		estimateTokens(messages)+estimateToolDefTokens(exposed) > budget {
		return qgruntime.CompletionRequest{}, errors.New("cache warmup skipped before automatic compaction")
	}
	plan := planner.Plan(messages, exposed, reasoningEffort)
	request := plan.Request
	request.MaxTokens = CacheWarmupMaxTokens
	return request, nil
}

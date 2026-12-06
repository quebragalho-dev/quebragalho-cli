package swarm

import (
	"errors"
	"sort"
	"strings"
	"sync"
)

var ErrUnknownAgentType = errors.New("swarm: unknown agent type")

const modelInherit = "inherit"

type Definition struct {
	AgentType      string
	WhenToUse      string
	Model          string
	PermissionMode string
	SystemPrompt   func(ctx PromptContext) string
}

type PromptContext struct {
	Team string
	Task string
}

type Registry struct {
	mu   sync.RWMutex
	defs map[string]Definition
}

func NewRegistry() *Registry {
	r := &Registry{defs: map[string]Definition{}}
	for _, def := range builtinDefinitions() {
		r.defs[def.AgentType] = def
	}
	return r
}

func (r *Registry) Register(def Definition) error {
	agentType := strings.TrimSpace(def.AgentType)
	if agentType == "" {
		return errors.New("swarm: definition requires an agentType")
	}
	if def.Model == "" {
		def.Model = modelInherit
	}
	def.AgentType = agentType
	r.mu.Lock()
	r.defs[agentType] = def
	r.mu.Unlock()
	return nil
}

func (r *Registry) Lookup(agentType string) (Definition, error) {
	r.mu.RLock()
	def, ok := r.defs[strings.TrimSpace(agentType)]
	r.mu.RUnlock()
	if !ok {
		return Definition{}, ErrUnknownAgentType
	}
	return def, nil
}

func (r *Registry) AgentTypes() []string {
	r.mu.RLock()
	types := make([]string, 0, len(r.defs))
	for t := range r.defs {
		types = append(types, t)
	}
	r.mu.RUnlock()
	sort.Strings(types)
	return types
}

func builtinDefinitions() []Definition {
	return []Definition{
		{
			AgentType: "teammate",
			WhenToUse: "In-process teammate for parallel task execution; delegate work to run alongside the orchestrator.",
			Model:     modelInherit,
			SystemPrompt: func(ctx PromptContext) string {
				return "You are a teammate agent collaborating with an orchestrator on team " +
					displayTeam(ctx.Team) + ". Complete your assigned task and report results.\n\nTask: " + ctx.Task
			},
		},
		{
			AgentType: "subagent",
			WhenToUse: "General-purpose subagent for an isolated, delegated task; starts with qg prior context.",
			Model:     modelInherit,
			SystemPrompt: func(ctx PromptContext) string {
				return "You are a subagent spawned to complete a specific task. You start with qg context — " +
					"the briefing below is all you know.\n\nTask: " + ctx.Task
			},
		},
	}
}

func displayTeam(team string) string {
	if strings.TrimSpace(team) == "" {
		return "default"
	}
	return team
}

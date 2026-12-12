package providermodelcatalog

import (
	"strings"

	"github.com/quebragalho-dev/quebragalho-cli/internal/providercatalog"
)

type Model struct {
	ID                     string
	Description            string
	ContextWindow          int
	ToolCall               bool
	Reasoning              bool
	ReasoningEfforts       []string
	DefaultReasoningEffort string
	InputModalities        []string
	OutputModalities       []string
	InputCost              float64
	OutputCost             float64
	Tags                   []string
	Source                 string
}

var qgCuratedModels = []Model{
	{ID: "muse-spark-1.3-contributor", Description: "catalog default (QG default coding model)"},
	{ID: "muse-wonder", Description: "QG model"},
	{ID: "claude-haiku-5.5", Description: "QG model"},
	{ID: "deepseek-v4-pro", Description: "QG model"},
	{ID: "deepseek-v4.1-flash", Description: "QG model"},
	{ID: "gemini-4-argon", Description: "QG model"},
	{ID: "glm-5.2", Description: "QG model"},
	{ID: "glm-5.3", Description: "QG model"},
	{ID: "glm-5.3-flash", Description: "QG model"},
	{ID: "gpt-6-luna", Description: "QG model"},
	{ID: "gpt-6.1-terra", Description: "QG model"},
	{ID: "grok-4.7", Description: "QG model"},
	{ID: "kimi-k3", Description: "QG model"},
	{ID: "kimi-k3.1-pro", Description: "QG model"},
	{ID: "mimo-v2.6-flash", Description: "QG model"},
	{ID: "qwen3.8-omni-flash", Description: "QG model"},
}

var geminiCuratedModels = []Model{
	{ID: "gemini-2.5-pro", Description: "catalog default"},
	{ID: "gemini-3.1-pro-preview", Description: "preview model"},
	{ID: "gemini-3-pro-preview", Description: "preview model"},
	{ID: "gemini-3.5-flash", Description: "fast model"},
	{ID: "gemini-3-flash-preview", Description: "preview fast model"},
	{ID: "gemini-2.5-flash", Description: "fast model"},
	{ID: "gemini-3.1-flash-lite", Description: "small fast model"},
}

var curatedModels = map[string][]Model{
	"qg": qgCuratedModels,
	"openai": {
		{ID: "gpt-4.1", Description: "catalog default"},
		{ID: "gpt-5.5", Description: "frontier model"},
		{ID: "gpt-5", Description: "reasoning model"},
		{ID: "gpt-5-mini", Description: "fast reasoning model"},
		{ID: "gpt-4.1-mini", Description: "fast model"},
		{ID: "o4-mini", Description: "reasoning model"},
	},
	"anthropic": {
		{ID: "claude-sonnet-4-5", Description: "catalog default"},
		{ID: "claude-opus-4-5", Description: "strong coding model"},
		{ID: "claude-opus-4-1", Description: "strong coding model"},
		{ID: "claude-haiku-4-5", Description: "fast model"},
	},
	"google": geminiCuratedModels,
	"openrouter": {
		{ID: "openai/gpt-4.1", Description: "catalog default"},
		{ID: "anthropic/claude-sonnet-4.5", Description: "coding model"},
		{ID: "google/gemini-2.5-pro", Description: "long-context model"},
		{ID: "minimax/minimax-m2.1", Description: "agentic coding model"},
		{ID: "deepseek/deepseek-chat", Description: "coding model"},
	},
	"xai": {
		{ID: "grok-4", Description: "catalog default"},
		{ID: "grok-code-fast-1", Description: "coding model"},
		{ID: "grok-3", Description: "general model"},
		{ID: "grok-3-mini", Description: "fast reasoning model"},
	},
	"groq": {
		{ID: "llama-3.3-70b-versatile", Description: "catalog default"},
		{ID: "openai/gpt-oss-120b", Description: "large open-weight model"},
		{ID: "openai/gpt-oss-20b", Description: "fast open-weight model"},
		{ID: "qwen/qwen3-32b", Description: "coding-capable model"},
		{ID: "deepseek-r1-distill-llama-70b", Description: "reasoning model"},
	},
	"deepseek": {
		{ID: "deepseek-chat", Description: "catalog default"},
		{ID: "deepseek-reasoner", Description: "reasoning model"},
	},
	"mistral": {
		{ID: "mistral-large-latest", Description: "catalog default"},
		{ID: "codestral-latest", Description: "coding model"},
		{ID: "mistral-medium-latest", Description: "balanced model"},
		{ID: "magistral-medium-latest", Description: "reasoning model"},
		{ID: "ministral-8b-latest", Description: "small fast model"},
	},
}

func Models(provider providercatalog.Descriptor) []Model {
	if models, ok := curatedModels[provider.ID]; ok {
		return dedupeModels(provider.DefaultModel, models)
	}
	if provider.OAuth != nil && !provider.APIKey {
		return OAuthModels(provider)
	}
	return dedupeModels(provider.DefaultModel, nil)
}

func OAuthModels(provider providercatalog.Descriptor) []Model {
	if provider.OAuth == nil {
		return nil
	}
	models := make([]Model, 0, len(provider.OAuth.Models))
	for _, id := range provider.OAuth.Models {
		models = append(models, Model{ID: id})
	}
	return dedupeModels(provider.OAuth.DefaultModel, models)
}

func dedupeModels(defaultModel string, models []Model) []Model {
	result := []Model{}
	seen := map[string]bool{}
	add := func(model Model) {
		model.ID = strings.TrimSpace(model.ID)
		if model.ID == "" || seen[model.ID] {
			return
		}
		if model.Description == "" {
			model.Description = "catalog model"
		}
		model.InputModalities = append([]string{}, model.InputModalities...)
		model.OutputModalities = append([]string{}, model.OutputModalities...)
		model.ReasoningEfforts = append([]string{}, model.ReasoningEfforts...)
		model.Tags = append([]string{}, model.Tags...)
		seen[model.ID] = true
		result = append(result, model)
	}
	defaultEntry := Model{ID: defaultModel, Description: "catalog default"}
	for _, model := range models {
		if strings.TrimSpace(model.ID) == strings.TrimSpace(defaultModel) {
			defaultEntry = model
			defaultEntry.Description = "catalog default"
			break
		}
	}
	add(defaultEntry)
	for _, model := range models {
		add(model)
	}
	return result
}

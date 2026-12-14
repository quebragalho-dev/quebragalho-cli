package modelregistry

import (
	"slices"
	"testing"
)

func TestOfferedReasoningEfforts(t *testing.T) {
	reasoning := ModelCapabilities{ModelCapabilityReasoning}
	cases := []struct {
		name  string
		model ModelEntry
		want  []ReasoningEffort
	}{
		{"declared levels win", ModelEntry{ID: "x", Provider: ProviderQG, Capabilities: reasoning, ReasoningEfforts: []ReasoningEffort{ReasoningEffortLow}}, []ReasoningEffort{ReasoningEffortLow}},
		{"name rule for unknown deepseek id", ModelEntry{ID: "deepseek-v4.1-flash-1214", Provider: ProviderQG, Capabilities: reasoning}, []ReasoningEffort{ReasoningEffortLow, ReasoningEffortHigh, ReasoningEffortMax}},
		{"qg default for reasoning model", ModelEntry{ID: "kimi-k3", Provider: ProviderQG, Capabilities: reasoning}, DefaultQGReasoningEfforts},
		{"no reasoning, no efforts", ModelEntry{ID: "kimi-k3", Provider: ProviderQG}, nil},
		{"qg default only for qg", ModelEntry{ID: "kimi-k3", Provider: ProviderOpenAICompatible, Capabilities: reasoning}, nil},
	}
	for _, tc := range cases {
		if got := OfferedReasoningEfforts(tc.model); !slices.Equal(got, tc.want) {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

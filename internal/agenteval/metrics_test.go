package agenteval

import (
	"strings"
	"testing"
)

func TestUsageMetricsRejectInvalidCosts(t *testing.T) {
	for _, line := range []string{
		`{"type":"usage","costBrl":-1}`,
		`{"type":"usage","costBrl":NaN}`,
		`{"type":"usage","costBrl":1e999}`,
	} {
		metrics := RoundMetrics{}
		metrics.addUsageLine(line)
		if len(metrics.Costs) != 0 || metrics.MissingCostEvents["BRL"] != 1 {
			t.Fatalf("line %s metrics=%#v", line, metrics)
		}
	}
}

func TestAddUsageLineIgnoresNonUsageJSONContainingUsageToken(t *testing.T) {
	metrics := RoundMetrics{}
	if metrics.addUsageLine(`{"type":"tool_call","args":{"type":"usage"}}`) {
		t.Fatal("non-usage JSON was treated as a usage event")
	}
	if metrics.UsageEvents != 0 {
		t.Fatalf("UsageEvents = %d, want 0", metrics.UsageEvents)
	}
	if metrics.MetricsLost {
		t.Fatal("non-usage JSON marked metrics as lost")
	}
	if len(metrics.MissingCostEvents) != 0 {
		t.Fatalf("MissingCostEvents = %#v, want empty", metrics.MissingCostEvents)
	}

	malformed := RoundMetrics{}
	if !malformed.addUsageLine(`{"type":"usage","costBrl":`) {
		t.Fatal("malformed usage JSON was not treated as a usage event")
	}
	if malformed.UsageEvents != 1 {
		t.Fatalf("UsageEvents = %d, want 1", malformed.UsageEvents)
	}
	if !malformed.MetricsLost {
		t.Fatal("malformed usage JSON did not mark metrics as lost")
	}
	if malformed.MissingCostEvents["BRL"] != 1 || malformed.MissingCostEvents["USD"] != 1 {
		t.Fatalf("MissingCostEvents = %#v", malformed.MissingCostEvents)
	}
}

func TestCurrencyNormalizationTrimsAndUppercases(t *testing.T) {
	metrics := RoundMetrics{
		CostEvents:        map[string]int{"BRL": 2},
		MissingCostEvents: map[string]int{"BRL": 1},
	}
	if got := costEventsForCurrency(metrics, " brl "); got != 2 {
		t.Fatalf("costEventsForCurrency = %d, want 2", got)
	}
	if got := missingCostEventsForCurrency(metrics, " brl "); got != 1 {
		t.Fatalf("missingCostEventsForCurrency = %d, want 1", got)
	}
	reason := costGuardFailure(BenchmarkTaskReport{TaskID: "task", Round: 1, Metrics: metrics}, " brl ")
	if !strings.Contains(reason, "without finite non-negative BRL cost") {
		t.Fatalf("costGuardFailure = %q", reason)
	}
	metrics.MissingCostEvents = nil
	if reason := costGuardFailure(BenchmarkTaskReport{TaskID: "task", Round: 1, Metrics: metrics}, " brl "); reason != "" {
		t.Fatalf("costGuardFailure = %q, want empty", reason)
	}
}

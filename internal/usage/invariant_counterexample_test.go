package usage

import (
	"testing"

	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
)

func TestInvariantNormalizeUsageTotalCannotBecomeNegative(t *testing.T) {
	maxInt := int(^uint(0) >> 1)
	normalized, _, err := Normalize(qgruntime.Usage{InputTokens: maxInt, OutputTokens: 1})
	if err != nil {
		t.Fatalf("Normalize rejected positive token counts that must saturate: %v", err)
	}
	if normalized.TotalTokens != maxInt {
		t.Fatalf("normalized total did not saturate: input=%d output=%d total=%d", normalized.InputTokens, normalized.OutputTokens, normalized.TotalTokens)
	}
}

func TestInvariantUsageSummaryTotalSaturates(t *testing.T) {
	maxInt := int(^uint(0) >> 1)
	tracker := NewTracker(TrackerOptions{})
	for i := 0; i < 2; i++ {
		if _, err := tracker.Record(RecordInput{ModelID: "muse-spark-1.3-contributor", Usage: qgruntime.Usage{InputTokens: maxInt, OutputTokens: 1}}); err != nil {
			t.Fatalf("Record %d: %v", i, err)
		}
	}
	summary := tracker.Summary()
	if summary.InputTokens != maxInt || summary.TotalTokens != maxInt {
		t.Fatalf("summary totals did not saturate: %#v", summary)
	}
	if len(summary.ByModel) != 1 || summary.ByModel[0].InputTokens != maxInt || summary.ByModel[0].TotalTokens != maxInt {
		t.Fatalf("model summary totals did not saturate: %#v", summary.ByModel)
	}
}

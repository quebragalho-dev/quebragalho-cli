package modelregistry

import (
	"math"
	"testing"

	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
)

func TestCalculateCostCacheWritePremium(t *testing.T) {
	model := ModelEntry{
		ID: "test-cw", Provider: ProviderAnthropic,
		Cost: ModelCost{Currency: "USD", InputPerMillion: 10, OutputPerMillion: 30, CachedInputPerMillion: 1, CacheWritePerMillion: 12.5},
	}
	usage := qgruntime.Usage{InputTokens: 1_000_000, CachedInputTokens: 300_000, CacheWriteTokens: 100_000, OutputTokens: 200_000}
	cost, err := CalculateCost(model, usage)
	if err != nil {
		t.Fatal(err)
	}
	want := 6.00 + 0.30 + 1.25 + 6.00
	if math.Abs(cost.TotalCost-want) > 1e-9 {
		t.Fatalf("total = %v, want %v", cost.TotalCost, want)
	}
	if cost.CacheWriteTokens != 100_000 || math.Abs(cost.CacheWriteCost-1.25) > 1e-9 {
		t.Fatalf("cacheWrite = %d tok / $%v", cost.CacheWriteTokens, cost.CacheWriteCost)
	}
}

func TestCalculateCostCacheWriteFallsBackToInputRate(t *testing.T) {
	model := ModelEntry{ID: "test", Provider: ProviderOpenAI, Cost: ModelCost{Currency: "USD", InputPerMillion: 10, OutputPerMillion: 30}}
	usage := qgruntime.Usage{InputTokens: 1_000_000, CacheWriteTokens: 100_000, OutputTokens: 0}
	cost, err := CalculateCost(model, usage)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(cost.TotalCost-10.0) > 1e-9 {
		t.Fatalf("total = %v, want 10.0 (cache-write folds into input when unpriced)", cost.TotalCost)
	}
	if cost.CacheWriteTokens != 0 {
		t.Fatalf("cache-write should not split out when unpriced, got %d", cost.CacheWriteTokens)
	}
}

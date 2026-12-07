package agenteval

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/quebragalho-dev/quebragalho-cli/internal/streamjson"
)

type CostAmount struct {
	Amount   float64 `json:"amount"`
	Currency string  `json:"currency"`
}

type RoundMetrics struct {
	WallTimeMs        float64        `json:"wallTimeMs"`
	UsageEvents       int            `json:"usageEvents,omitempty"`
	CostEvents        map[string]int `json:"costEvents,omitempty"`
	MissingCostEvents map[string]int `json:"missingCostEvents,omitempty"`
	MetricsLost       bool           `json:"metricsLost,omitempty"`
	InputTokens       int            `json:"inputTokens,omitempty"`
	CachedInputTokens int            `json:"cachedInputTokens,omitempty"`
	CacheWriteTokens  int            `json:"cacheWriteTokens,omitempty"`
	OutputTokens      int            `json:"outputTokens,omitempty"`
	Costs             []CostAmount   `json:"costs,omitempty"`
}

type BenchmarkMetricsSummary struct {
	WallTimeMs         float64        `json:"wallTimeMs"`
	UsageEvents        int            `json:"usageEvents,omitempty"`
	CostEvents         map[string]int `json:"costEvents,omitempty"`
	MissingCostEvents  map[string]int `json:"missingCostEvents,omitempty"`
	MetricsLost        bool           `json:"metricsLost,omitempty"`
	WallTimeMsPerRound float64        `json:"wallTimeMsPerRound"`
	InputTokens        int            `json:"inputTokens"`
	CachedInputTokens  int            `json:"cachedInputTokens"`
	CacheWriteTokens   int            `json:"cacheWriteTokens"`
	OutputTokens       int            `json:"outputTokens"`
	Costs              []CostAmount   `json:"costs,omitempty"`
	CostPerRound       []CostAmount   `json:"costPerRound,omitempty"`
	CostPerSolvedTask  []CostAmount   `json:"costPerSolvedTask,omitempty"`
}

func ParseCostAmount(value string) (CostAmount, error) {
	value = strings.TrimSpace(value)
	currencyStart := len(value)
	for currencyStart > 0 && isASCIILetter(value[currencyStart-1]) {
		currencyStart--
	}
	if currencyStart == 0 || currencyStart == len(value) || len(value)-currencyStart != 3 {
		return CostAmount{}, fmt.Errorf("cost must be an amount followed by a three-letter currency")
	}
	amount, err := strconv.ParseFloat(value[:currencyStart], 64)
	if err != nil || math.IsNaN(amount) || math.IsInf(amount, 0) {
		return CostAmount{}, fmt.Errorf("cost amount is invalid")
	}
	if amount <= 0 {
		return CostAmount{}, fmt.Errorf("cost amount must be greater than zero")
	}
	return CostAmount{Amount: amount, Currency: strings.ToUpper(value[currencyStart:])}, nil
}

func isASCIILetter(char byte) bool {
	return char >= 'A' && char <= 'Z' || char >= 'a' && char <= 'z'
}

type usageEventJSON struct {
	Type              streamjson.EventType `json:"type"`
	PromptTokens      *int                 `json:"promptTokens"`
	CompletionTokens  *int                 `json:"completionTokens"`
	CachedInputTokens *int                 `json:"cachedInputTokens"`
	CacheWriteTokens  *int                 `json:"cacheWriteTokens"`
	CostBRL           json.RawMessage      `json:"costBrl"`
	CostUSD           json.RawMessage      `json:"costUsd"`
}

func parseUsageMetrics(stdout string) RoundMetrics {
	metrics := RoundMetrics{}
	for line := range strings.Lines(stdout) {
		metrics.addUsageLine(line)
	}
	return metrics
}

func (metrics *RoundMetrics) addUsageLine(line string) bool {
	line = strings.TrimSpace(line)
	if line == "" {
		return false
	}
	compact := strings.Join(strings.Fields(line), "")
	if !strings.Contains(compact, `"type":"usage"`) {
		return false
	}
	var envelope struct {
		Type streamjson.EventType `json:"type"`
	}
	if err := json.Unmarshal([]byte(line), &envelope); err == nil && envelope.Type != streamjson.EventUsage {
		return false
	}
	var event usageEventJSON
	if err := json.Unmarshal([]byte(line), &event); err != nil {
		metrics.UsageEvents++
		metrics.MetricsLost = true
		metrics.addMissingCost("BRL")
		metrics.addMissingCost("USD")
		return true
	}
	metrics.UsageEvents++
	if event.PromptTokens != nil {
		metrics.InputTokens += *event.PromptTokens
	}
	if event.CachedInputTokens != nil {
		metrics.CachedInputTokens += *event.CachedInputTokens
	}
	if event.CacheWriteTokens != nil {
		metrics.CacheWriteTokens += *event.CacheWriteTokens
	}
	if event.CompletionTokens != nil {
		metrics.OutputTokens += *event.CompletionTokens
	}
	metrics.addUsageCost("BRL", event.CostBRL)
	metrics.addUsageCost("USD", event.CostUSD)
	return true
}

func (metrics *RoundMetrics) addUsageCost(currency string, raw json.RawMessage) {
	amount, ok := parseUsageCost(raw)
	if !ok {
		metrics.addMissingCost(currency)
		return
	}
	if metrics.CostEvents == nil {
		metrics.CostEvents = map[string]int{}
	}
	metrics.CostEvents[currency]++
	metrics.Costs = addCostAmount(metrics.Costs, CostAmount{Amount: amount, Currency: currency})
}

func parseUsageCost(raw json.RawMessage) (float64, bool) {
	if len(raw) == 0 || string(raw) == "null" {
		return 0, false
	}
	var amount float64
	if err := json.Unmarshal(raw, &amount); err != nil {
		return 0, false
	}
	if math.IsNaN(amount) || math.IsInf(amount, 0) || amount < 0 {
		return 0, false
	}
	return amount, true
}

func (metrics *RoundMetrics) addMissingCost(currency string) {
	if metrics.MissingCostEvents == nil {
		metrics.MissingCostEvents = map[string]int{}
	}
	metrics.MissingCostEvents[currency]++
}

func normalizeCurrency(currency string) string {
	return strings.ToUpper(strings.TrimSpace(currency))
}

func summarizeBenchmarkMetrics(rounds []BenchmarkTaskReport) BenchmarkMetricsSummary {
	summary := BenchmarkMetricsSummary{}
	for _, round := range rounds {
		metrics := round.Metrics
		summary.WallTimeMs += metrics.WallTimeMs
		summary.InputTokens += metrics.InputTokens
		summary.CachedInputTokens += metrics.CachedInputTokens
		summary.CacheWriteTokens += metrics.CacheWriteTokens
		summary.OutputTokens += metrics.OutputTokens
		summary.UsageEvents += metrics.UsageEvents
		summary.CostEvents = addCountMap(summary.CostEvents, metrics.CostEvents)
		summary.MissingCostEvents = addCountMap(summary.MissingCostEvents, metrics.MissingCostEvents)
		summary.MetricsLost = summary.MetricsLost || metrics.MetricsLost
		summary.Costs = addCostAmounts(summary.Costs, metrics.Costs)
	}
	if len(rounds) > 0 {
		summary.WallTimeMsPerRound = summary.WallTimeMs / float64(len(rounds))
		summary.CostPerRound = scaleCostAmounts(summary.Costs, 1/float64(len(rounds)))
	}
	solvedRounds := 0
	for _, round := range rounds {
		if round.Report.OK {
			solvedRounds++
		}
	}
	if solvedRounds > 0 {
		summary.CostPerSolvedTask = scaleCostAmounts(summary.Costs, 1/float64(solvedRounds))
	}
	return summary
}

func addCostAmounts(left []CostAmount, right []CostAmount) []CostAmount {
	result := append([]CostAmount{}, left...)
	for _, cost := range right {
		result = addCostAmount(result, cost)
	}
	return result
}

func addCostAmount(costs []CostAmount, cost CostAmount) []CostAmount {
	cost.Currency = normalizeCurrency(cost.Currency)
	if cost.Currency == "" {
		return costs
	}
	for index := range costs {
		if costs[index].Currency == cost.Currency {
			costs[index].Amount += cost.Amount
			return costs
		}
	}
	costs = append(costs, cost)
	sort.Slice(costs, func(i int, j int) bool { return costs[i].Currency < costs[j].Currency })
	return costs
}

func scaleCostAmounts(costs []CostAmount, factor float64) []CostAmount {
	scaled := make([]CostAmount, 0, len(costs))
	for _, cost := range costs {
		scaled = append(scaled, CostAmount{Amount: cost.Amount * factor, Currency: cost.Currency})
	}
	return scaled
}

func costAmountForCurrency(costs []CostAmount, currency string) float64 {
	currency = normalizeCurrency(currency)
	for _, cost := range costs {
		if cost.Currency == currency {
			return cost.Amount
		}
	}
	return 0
}

func addCountMap(left map[string]int, right map[string]int) map[string]int {
	if len(right) == 0 {
		return left
	}
	if left == nil {
		left = map[string]int{}
	}
	for currency, count := range right {
		left[currency] += count
	}
	return left
}

func costEventsForCurrency(metrics RoundMetrics, currency string) int {
	return metrics.CostEvents[normalizeCurrency(currency)]
}

func missingCostEventsForCurrency(metrics RoundMetrics, currency string) int {
	return metrics.MissingCostEvents[normalizeCurrency(currency)]
}

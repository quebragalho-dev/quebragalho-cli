package tui

import (
	"encoding/json"
	"fmt"
	"github.com/quebragalho-dev/quebragalho-cli/internal/i18n"
	"math/big"
	"strings"
	"time"

	"charm.land/lipgloss/v2"

	"github.com/quebragalho-dev/quebragalho-cli/internal/modelregistry"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgaccount"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
	"github.com/quebragalho-dev/quebragalho-cli/internal/sessions"
	"github.com/quebragalho-dev/quebragalho-cli/internal/usage"
)

func (m model) apiModel(modelID string) *qgaccount.ModelInfo {
	for _, candidate := range m.discoveredModelsForActiveProvider() {
		if candidate.Source == "live" && strings.EqualFold(candidate.ID, strings.TrimSpace(modelID)) {
			return candidate.APIModel
		}
	}
	return nil
}

func (m model) apiContextWindow() int {
	info := m.apiModel(m.modelName)
	if info != nil && info.ContextLength != nil && *info.ContextLength > 0 && *info.ContextLength <= int64(^uint(0)>>1) {
		return int(*info.ContextLength)
	}
	if strings.EqualFold(strings.TrimSpace(m.modelName), "default") {
		if current := strings.TrimSpace(m.agentCurrentModelID()); current != "" && !strings.EqualFold(current, "default") {
			if info := m.apiModel(current); info != nil && info.ContextLength != nil && *info.ContextLength > 0 && *info.ContextLength <= int64(^uint(0)>>1) {
				return int(*info.ContextLength)
			}
		}
	}
	if descriptor, ok := m.activeProviderDescriptor(); ok && descriptor.Agent != nil {
		if window := m.agentModelWindow(m.modelName); window > 0 {
			return window
		}
		if strings.EqualFold(strings.TrimSpace(m.modelName), "default") {
			if current := strings.TrimSpace(m.agentCurrentModelID()); current != "" {
				if window := m.agentModelWindow(current); window > 0 {
					return window
				}
			}
		}
	}
	return 0
}

func (m model) contextWindowDisplay() (int, string) {
	if n := m.apiContextWindow(); n > 0 {
		return n, ""
	}
	if m.providerProfile.CatalogID != "qg" {
		return 0, ""
	}
	n := 1_000_000
	if strings.EqualFold(strings.TrimSpace(m.modelName), "grok-4.7") {
		n = 500_000
	}
	return n, " (fallback/docs)"
}

func usageRate(event qgruntime.Usage) string {
	return usageRateText(event.EffectiveOutputTokens(), event.Elapsed)
}

func usageRateText(outputTokens int, elapsed time.Duration) string {
	if elapsed <= 0 || outputTokens <= 0 {
		return ""
	}
	rate := int(float64(outputTokens) / max(elapsed.Seconds(), time.Second.Seconds()))
	if rate == 0 {
		return ""
	}
	return formatUsageTokens(rate) + " tok/s"
}

func callUsageRow(runID, ordinal int, modelID string, event qgruntime.Usage, info qgaccount.ModelInfo) transcriptRow {
	if event.ModelID != "" {
		modelID = event.ModelID
	}
	row := transcriptRow{kind: rowSystem, tool: "model-usage", id: fmt.Sprintf("usage_%d_%d", runID, ordinal), runID: runID, text: modelID, meta: map[string]string{"model": modelID}}
	if normalized, _, err := usage.Normalize(event); err == nil {
		row.meta["tokens"] = formatUsageTokens(normalized.TotalTokens)
	}
	if rate := usageRate(event); rate != "" {
		row.meta["rate"] = rate
	}
	if info.ID != "" {
		for _, pricing := range []qgaccount.ModelPricing{info.PricingBRL, info.Pricing} {
			if amount, err := pricing.Cost(event); err == nil {
				row.meta["currency"] = pricing.Currency
				row.meta["amount"] = amount.RatString()
				break
			}
		}
	}
	return row
}

func callCostText(row transcriptRow) string {
	cost := i18n.T(i18n.KeyTUIUsageCostNotReported)
	if amount, ok := new(big.Rat).SetString(row.meta["amount"]); ok && amount.Sign() >= 0 {
		switch row.meta["currency"] {
		case "BRL":
			cost = formatBRLRat(amount)
		case "USD":
			cost = "US$ " + amount.FloatString(2)
			if amount.Sign() > 0 && amount.Cmp(big.NewRat(1, 100)) < 0 {
				cost = "< US$ 0.01"
			}
		}
	}
	return cost
}

func formatBRLRat(amount *big.Rat) string {
	cost := "R$ " + strings.ReplaceAll(amount.FloatString(2), ".", ",")
	if amount.Sign() > 0 && amount.Cmp(big.NewRat(1, 100)) < 0 {
		cost = "< R$ 0,01"
	}
	return cost
}

func renderCallUsage(row transcriptRow, width int) string {
	modelID := displayValue(row.meta["model"], row.text)
	label := modelID
	if rate := strings.TrimSpace(row.meta["rate"]); rate != "" {
		label += " · " + rate
	}
	if row.meta["agent"] == "1" {
		return renderSystemNote(strings.Join(wrapPlainText(label, maxInt(1, width-2)), "\n"), width)
	}
	return renderSystemNote(strings.Join(wrapPlainText(label+" · "+callCostText(row), maxInt(1, width-2)), "\n"), width)
}

func (m model) statusReadout(left string, width int) string {
	context := m.contextStatusText(width)
	branchFull := m.statusBranchFull()
	cacheSeg, _ := cacheStatusSegment(m.cacheStatusData())
	reserveRight := m.statusReserveRight(cacheSeg)
	reserveLeft := lipgloss.Width(left) + lipgloss.Width(branchFull)
	reserveAvail := width - 2 - reserveLeft - lipgloss.Width(reserveRight)
	showBranch := branchFull != "" && width >= 58
	right := context
	showCache := false
	if cacheSeg != "" && width >= 58 {
		need := lipgloss.Width(left) + lipgloss.Width(branchFull) + lipgloss.Width(reserveRight)
		if path := strings.TrimSpace(m.cwd); path != "" {
			need += lipgloss.Width(qgTheme.line.Render(" │ ")) + lipgloss.Width(shortenPath(path))
		}
		if forms := m.updateNoticeForms(); len(forms) > 0 {
			need += lipgloss.Width("  ") + lipgloss.Width(forms[0])
		}
		if need+9 <= width {
			right = segJoin(context, cacheSeg)
			showCache = true
		}
	}
	if !showCache {
		reserveAvail = width - 2 - reserveLeft - lipgloss.Width(m.statusReserveRight(""))
	}
	if lipgloss.Width(left)+lipgloss.Width(right)+9 > width {
		right = ""
	}
	if showBranch {
		budget := width - lipgloss.Width(left) - lipgloss.Width(right) - 12
		take := minInt(24, budget-2)
		if showCache {
			take = minInt(24, lipgloss.Width(strings.TrimSpace(m.gitBranch)))
		}
		if take >= 5 || (showCache && take > 0) {
			left += qgTheme.line.Render(" │ ") + qgTheme.muted.Render(" "+truncateDisplayWidth(strings.TrimSpace(m.gitBranch), take))
		}
	}
	if forms := m.updateNoticeForms(); forms != nil {
		if line, ok := m.joinStatusWithNotice(left, right, forms, width, reserveAvail, showCache); ok {
			return fitStyledLine(line, width)
		}
		if right == "" {
			return fitStyledLine(left, width)
		}
		return fitStyledLine(joinHeaderLine(left, right, width), width)
	}
	left = m.appendStatusWorkspace(left, right, reserveAvail)
	if right == "" {
		return fitStyledLine(left, width)
	}
	return fitStyledLine(joinHeaderLine(left, right, width), width)
}

func segJoin(first, second string) string {
	if first == "" {
		return second
	}
	return first + qgTheme.line.Render(" │ ") + second
}

func sessionUsageFromEvents(events []sessions.Event) (usage.Normalized, bool, transcriptRow, bool) {
	compactedAfterMain := false
	for i := len(events) - 1; i >= 0; i-- {
		event := events[i]
		if event.Type == sessions.EventCompaction {
			compactedAfterMain = true
			continue
		}
		if event.Type != sessions.EventUsage {
			continue
		}
		modelID, eventUsage, summarizer, ok := parseUsageEventUsage(event.Payload)
		if !ok {
			continue
		}
		if summarizer {
			compactedAfterMain = true
			continue
		}
		var cost struct {
			Amount   string `json:"cost_exact"`
			Currency string `json:"cost_currency"`
			Agent    bool   `json:"agent"`
		}
		_ = json.Unmarshal(event.Payload, &cost)
		normalized, _, err := usage.Normalize(eventUsage)
		if err == nil {
			if cost.Agent {
				normalized.IsAgent = true
			}
			meta := map[string]string{"model": modelID, "amount": cost.Amount, "currency": cost.Currency}
			if cost.Agent {
				meta["agent"] = "1"
			}
			return normalized, true, transcriptRow{kind: rowSystem, tool: "model-usage", meta: meta}, compactedAfterMain
		}
	}
	return usage.Normalized{}, false, transcriptRow{}, compactedAfterMain
}

func (m model) statusEffort() string {
	if current := m.currentEffort(); current != "" {
		return effortDisplayLabel(string(current))
	}
	effective := strings.TrimSpace(m.modelName)
	if strings.EqualFold(effective, "default") {
		if current := strings.TrimSpace(m.agentCurrentModelID()); current != "" {
			effective = current
		}
	}
	suffix := " (API)"
	if descriptor, ok := m.activeProviderDescriptor(); ok && descriptor.Agent != nil {
		suffix = ""
	}
	for _, candidate := range m.discoveredModelsForActiveProvider() {
		if candidate.Source != "live" || !strings.EqualFold(candidate.ID, effective) {
			continue
		}
		raw := strings.TrimSpace(candidate.DefaultReasoningEffort)
		if strings.EqualFold(raw, "default") {
			return effortDisplayLabel("auto") + suffix
		}
		effort := modelregistry.ReasoningEffort(raw)
		if effort != "" && modelregistry.ValidReasoningEffort(effort) {
			return effortDisplayLabel(string(effort)) + suffix
		}
	}
	if strings.EqualFold(strings.TrimSpace(m.modelName), "default") {
		for _, candidate := range m.discoveredModelsForActiveProvider() {
			if candidate.Source != "live" {
				continue
			}
			raw := strings.TrimSpace(candidate.DefaultReasoningEffort)
			if strings.EqualFold(raw, "default") {
				return effortDisplayLabel("auto") + suffix
			}
			effort := modelregistry.ReasoningEffort(raw)
			if effort != "" && modelregistry.ValidReasoningEffort(effort) {
				return effortDisplayLabel(string(effort)) + suffix
			}
		}
	}
	return "n/d"
}

func (m *model) countStreamEstimate(delta string) {
	if n := len([]rune(delta)); n > 0 {
		if m.streamEstimateStart.IsZero() {
			m.streamEstimateStart = m.now()
		}
		m.streamEstimateChars += n
		m.streamLive = true
	}
}

func (m *model) muteStreamLive() {
	m.streamLive = false
	m.streamEstimateChars = 0
	m.streamEstimateStart = time.Time{}
}

func (m model) liveEstimateRate() string {
	if m.streamEstimateStart.IsZero() || m.streamEstimateChars <= 0 {
		return ""
	}
	elapsed := m.now().Sub(m.streamEstimateStart)
	if elapsed < time.Second {
		return ""
	}
	return usageRateText(m.streamEstimateChars/4, elapsed)
}

func formatUsageTokens(n int) string {
	if n < 0 {
		n = -n
	}
	return i18n.FormatInt(int64(n))
}

func (msg agentResponseMsg) usageReceiptAt(index int) transcriptRow {
	id := fmt.Sprintf("usage_%d_%d", msg.runID, index+1)
	for _, row := range msg.rows {
		if row.tool == "model-usage" && row.id == id {
			return row
		}
	}
	return transcriptRow{}
}

package tui

import (
	"encoding/json"
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"time"

	"charm.land/lipgloss/v2"

	"github.com/quebragalho-dev/quebragalho-cli/internal/agent"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgaccount"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
	"github.com/quebragalho-dev/quebragalho-cli/internal/sessions"
	"github.com/quebragalho-dev/quebragalho-cli/internal/usage"
)

type cacheDrop struct {
	at     time.Time
	hit    float64
	reason string
}

const maxCacheDropsShown = 5

const cacheMissThreshold = 0.8

const cacheStaleGap = 5 * time.Minute

type cacheStatusData struct {
	hasData  bool
	hit      float64
	showDrop bool
	reason   string
}

func cacheHitPercent(hit float64) int {
	return int(hit*100 + 0.5)
}

func cacheHitBand(hit float64) string {
	switch pct := cacheHitPercent(hit); {
	case pct >= 95:
		return "green"
	case pct >= 80:
		return "amber"
	default:
		return "orange"
	}
}

var cacheOrange = lipgloss.NewStyle().Foreground(lipgloss.Color("#F29B4E"))

func (m model) statusBranchFull() string {
	if branch := strings.TrimSpace(m.gitBranch); branch != "" {
		return qgTheme.line.Render(" │ ") + qgTheme.muted.Render(" "+truncateDisplayWidth(branch, 24))
	}
	return ""
}

func (m model) statusReserveRight(cacheSeg string) string {
	reserveRight := m.contextStatusFull()
	if cacheSeg != "" {
		if reserveRight != "" {
			reserveRight += qgTheme.line.Render(" │ ")
		}
		reserveRight += cacheSeg
	}
	return reserveRight
}

func cacheStatusSegment(data cacheStatusData) (string, int) {
	if !data.hasData {
		seg := qgTheme.muted.Render("cache —")
		return seg, lipgloss.Width(seg)
	}
	var seg string
	pct := fmt.Sprintf("cache %d%%", cacheHitPercent(data.hit))
	switch cacheHitBand(data.hit) {
	case "green":
		seg = qgTheme.green.Render(pct)
	case "amber":
		seg = qgTheme.amber.Render(pct)
	default:
		seg = cacheOrange.Render(pct)
	}
	if data.showDrop && strings.TrimSpace(data.reason) != "" {
		seg += cacheOrange.Render(" · " + strings.TrimSpace(data.reason))
	}
	return seg, lipgloss.Width(seg)
}

type cacheCall struct {
	modelID string
	input   int
	cached  int
	output  int
}

func (m model) cacheStatusData() cacheStatusData {
	if len(m.cacheCalls) == 0 {
		return cacheStatusData{}
	}
	var input, cached int
	for _, call := range m.cacheCalls {
		input += call.input
		cached += call.cached
	}
	if input <= 0 {
		return cacheStatusData{}
	}
	data := cacheStatusData{hasData: true, hit: float64(cached) / float64(input)}
	if last := m.cacheCalls[len(m.cacheCalls)-1]; last.input > 0 &&
		float64(last.cached)/float64(last.input) < cacheMissThreshold &&
		len(m.cacheDrops) > 0 {
		drop := m.cacheDrops[len(m.cacheDrops)-1]
		data.showDrop = true
		data.reason = drop.reason
	}
	return data
}

type cacheDropInputs struct {
	prevModel, curModel   string
	compacted             bool
	gapLong               bool
	prevTools, curTools   string
	prevSystem, curSystem string
	prefixState           string
	prefixPart            string
	prefixIndex           int
	prefixField           string
}

func decideCacheDropReason(in cacheDropInputs) string {
	toolsChanged := in.prevTools != "" && in.curTools != "" && in.prevTools != in.curTools
	systemChanged := in.prevSystem != "" && in.curSystem != "" && in.prevSystem != in.curSystem
	switch {
	case in.prevModel != "" && in.curModel != "" && in.prevModel != in.curModel:
		return "troca de modelo"
	case in.compacted:
		return "conversa compactada"
	case in.gapLong:
		return "pausa longa"
	case in.prefixState == "changed" || in.prefixState == "truncated":
		return cachePrefixDropReason(in)
	case toolsChanged && !systemChanged:
		return "ferramentas mudaram"
	case systemChanged:
		return "prefixo mudou"
	case in.prefixState == "unchanged" || in.prefixState == "appended":
		return "o prefixo não mudou: perda do fornecedor"
	default:
		return "motivo desconhecido"
	}
}

func cachePrefixDropReason(in cacheDropInputs) string {
	switch in.prefixPart {
	case "system":
		return "prefixo mudou no sistema (campo " + in.prefixField + ")"
	case "tools":
		return "prefixo mudou nas ferramentas (campo " + in.prefixField + ")"
	case "message":
		return fmt.Sprintf("prefixo mudou na mensagem %d (campo %s)", in.prefixIndex, in.prefixField)
	default:
		return "prefixo mudou"
	}
}

func cachePrefixSnapshotFromRow(row transcriptRow) (agent.CachePrefixSnapshot, bool) {
	if !row.hasCachePrefixSnapshot || row.cachePrefixSnapshot.Version == 0 {
		return agent.CachePrefixSnapshot{}, false
	}
	return row.cachePrefixSnapshot, true
}

func (m model) trackCacheUsage(normalized usage.Normalized, receipt transcriptRow, callsBefore int, boundary bool) model {
	modelID := strings.TrimSpace(receipt.meta["model"])
	m.cacheCalls = append(m.cacheCalls, cacheCall{
		modelID: modelID,
		input:   normalized.InputTokens,
		cached:  normalized.CachedInputTokens,
		output:  normalized.OutputTokens,
	})
	toolsHash := strings.TrimSpace(receipt.meta["cache_prefix_tools"])
	systemHash := strings.TrimSpace(receipt.meta["cache_prefix_system"])
	compacted := strings.TrimSpace(receipt.meta["cache_compacted"]) == "1" || m.cacheCompactedPending
	m.cacheCompactedPending = false
	hit := 0.0
	if normalized.InputTokens > 0 {
		hit = float64(normalized.CachedInputTokens) / float64(normalized.InputTokens)
	}
	now := m.now()
	if !boundary && callsBefore > 0 && normalized.InputTokens > 0 && hit < cacheMissThreshold {
		prefixIndex := -1
		if raw := strings.TrimSpace(receipt.meta["cache_prefix_index"]); raw != "" {
			if parsed, err := strconv.Atoi(raw); err == nil {
				prefixIndex = parsed
			}
		}
		prefixState := strings.TrimSpace(receipt.meta["cache_prefix_state"])
		prefixPart := strings.TrimSpace(receipt.meta["cache_prefix_part"])
		prefixField := strings.TrimSpace(receipt.meta["cache_prefix_field"])
		if snapshot, ok := cachePrefixSnapshotFromRow(receipt); ok && prefixState == "" {
			diff := agent.DiffCachePrefixSnapshots(m.lastCachePrefix, snapshot)
			if !m.hasLastCachePrefix {
				diff = agent.CachePrefixDiff{State: "initial", Index: -1}
			}
			prefixState = diff.State
			prefixPart = diff.Part
			prefixIndex = diff.Index
			prefixField = diff.Field
		}
		reason := decideCacheDropReason(cacheDropInputs{
			prevModel:   m.lastCacheModel,
			curModel:    modelID,
			compacted:   compacted,
			gapLong:     !m.lastCacheAt.IsZero() && now.Sub(m.lastCacheAt) > cacheStaleGap,
			prevTools:   m.lastCacheTools,
			curTools:    toolsHash,
			prevSystem:  m.lastCacheSystem,
			curSystem:   systemHash,
			prefixState: prefixState,
			prefixPart:  prefixPart,
			prefixIndex: prefixIndex,
			prefixField: prefixField,
		})
		m.cacheDrops = append(m.cacheDrops, cacheDrop{at: now, hit: hit, reason: reason})
		if len(m.cacheDrops) > maxCacheDropsShown {
			m.cacheDrops = append([]cacheDrop(nil), m.cacheDrops[len(m.cacheDrops)-maxCacheDropsShown:]...)
		}
	}
	if toolsHash != "" {
		m.lastCacheTools = toolsHash
	}
	if systemHash != "" {
		m.lastCacheSystem = systemHash
	}
	if snapshot, ok := cachePrefixSnapshotFromRow(receipt); ok {
		m.lastCachePrefix = snapshot
		m.hasLastCachePrefix = true
	}
	if modelID != "" {
		m.lastCacheModel = modelID
	}
	m.lastCacheAt = now
	return m
}

func readCachePrefixSnapshot(store *sessions.Store, sessionID string) (agent.CachePrefixSnapshot, bool) {
	if store == nil || sessionID == "" {
		return agent.CachePrefixSnapshot{}, false
	}
	data, err := store.ReadCachePrefixSnapshot(sessionID)
	if err != nil {
		return agent.CachePrefixSnapshot{}, false
	}
	return agent.CachePrefixSnapshotFromJSON(data)
}

func (m model) seedUsageFromSessionEvents(events []sessions.Event) model {
	if m.usageTracker == nil {
		return m
	}
	m.usageTracker.Reset()
	m.unpricedRequests = 0
	m.unpricedTokens = 0
	m.cacheDrops = nil
	m.cacheCalls = nil
	m.lastCacheTools = ""
	m.lastCacheSystem = ""
	m.lastCacheModel = ""
	m.lastCacheAt = time.Time{}
	m.lastCachePrefix = agent.CachePrefixSnapshot{}
	m.hasLastCachePrefix = false
	m.cacheClearBoundary = false
	for _, event := range events {
		if event.Type != sessions.EventUsage {
			continue
		}
		modelID, eventUsage, summarizer, ok := parseUsageEventUsage(event.Payload)
		if !ok {
			continue
		}
		normalized, runtimeUsage, err := usage.Normalize(eventUsage)
		if err != nil {
			continue
		}
		if !summarizer {
			m.cacheCalls = append(m.cacheCalls, cacheCall{
				modelID: modelID,
				input:   normalized.InputTokens,
				cached:  normalized.CachedInputTokens,
				output:  normalized.OutputTokens,
			})
		}
		record, err := m.usageTracker.Record(usage.RecordInput{
			ModelID: modelID,
			Usage:   runtimeUsage,
			Source:  "resume",
		})
		if err != nil || record.Cost.Currency == "" {
			m.unpricedRequests++
			m.unpricedTokens += normalized.TotalTokens
			continue
		}
		if summarizer {
			continue
		}
		m.lastCacheModel = modelID
		if at, err := time.Parse(time.RFC3339, strings.TrimSpace(event.CreatedAt)); err == nil {
			m.lastCacheAt = at
		}
	}
	if snapshot, ok := readCachePrefixSnapshot(m.sessionStore, m.activeSession.SessionID); ok {
		m.lastCachePrefix = snapshot
		m.hasLastCachePrefix = true
	}
	return m
}

func parseUsageEventUsage(payload json.RawMessage) (string, qgruntime.Usage, bool, bool) {
	var call struct {
		Input      *int   `json:"promptTokens"`
		Output     *int   `json:"completionTokens"`
		Cached     int    `json:"cachedInputTokens"`
		CacheWrite int    `json:"cacheWriteTokens"`
		Reasoning  int    `json:"reasoningTokens"`
		Model      string `json:"model"`
		Summarizer bool   `json:"summarizer"`
	}
	if json.Unmarshal(payload, &call) != nil || call.Input == nil || call.Output == nil {
		return "", qgruntime.Usage{}, false, false
	}
	return call.Model, qgruntime.Usage{
		InputTokens:       *call.Input,
		OutputTokens:      *call.Output,
		CachedInputTokens: call.Cached,
		CacheWriteTokens:  call.CacheWrite,
		ReasoningTokens:   call.Reasoning,
	}, call.Summarizer, true
}

func (m model) cacheSessionLines() []string {
	if len(m.cacheCalls) == 0 {
		return nil
	}
	var input, cached int
	for _, call := range m.cacheCalls {
		input += call.input
		cached += call.cached
	}
	if input <= 0 {
		return nil
	}
	hit := float64(cached) / float64(input)
	shown := cacheHitPercent(hit)
	var band lipgloss.Style
	switch cacheHitBand(hit) {
	case "green":
		band = qgTheme.green
	case "amber":
		band = qgTheme.amber
	default:
		band = cacheOrange
	}
	filled := int(hit*20 + 0.5)
	if filled > 20 {
		filled = 20
	}
	if filled < 0 {
		filled = 0
	}
	lines := []string{
		"Cache desta sessão",
		band.Render(strings.Repeat("█", filled)+strings.Repeat("░", 20-filled)) +
			" " + band.Render(fmt.Sprintf("%d%%", shown)) +
			" " + qgTheme.faint.Render("· meta 95%"),
		formatCacheCount(cached) + " de " + formatCacheCount(input) + " tokens de entrada vieram do cache",
	}
	if economy, ok := m.cacheEconomy(); ok {
		lines = append(lines, economy)
	}
	if len(m.cacheDrops) > 0 {
		lines = append(lines, "Quedas nesta sessão")
		for i := len(m.cacheDrops) - 1; i >= 0; i-- {
			drop := m.cacheDrops[i]
			lines = append(lines, drop.at.Local().Format("15:04")+" · "+fmt.Sprintf("%d%%", cacheHitPercent(drop.hit))+" · "+drop.reason)
		}
	}
	return lines
}

func (m model) cacheEconomy() (string, bool) {
	if len(m.cacheCalls) == 0 {
		return "", false
	}
	actual, without := new(big.Rat), new(big.Rat)
	for _, call := range m.cacheCalls {
		pricing, ok := m.brlPricingForModel(call.modelID)
		if !ok {
			return "", false
		}
		billed, err := pricing.Cost(qgruntime.Usage{
			InputTokens:       call.input,
			OutputTokens:      call.output,
			CachedInputTokens: call.cached,
		})
		if err != nil {
			return "", false
		}
		full, err := pricing.Cost(qgruntime.Usage{
			InputTokens:  call.input,
			OutputTokens: call.output,
		})
		if err != nil {
			return "", false
		}
		actual.Add(actual, billed)
		without.Add(without, full)
	}
	saved := new(big.Rat).Sub(without, actual)
	return "Economia estimada: ~" + formatCacheBRL(saved) + " (sem cache seria ~" + formatCacheBRL(without) + ")", true
}

func (m model) brlPricingForModel(modelID string) (qgaccount.ModelPricing, bool) {
	for _, candidate := range m.discoveredModelsForActiveProvider() {
		if candidate.Source == "live" && strings.EqualFold(candidate.ID, strings.TrimSpace(modelID)) && candidate.APIModel != nil {
			pricing := candidate.APIModel.PricingBRL
			if pricing.Currency == "BRL" && strings.TrimSpace(pricing.CachedInput) != "" {
				return pricing, true
			}
			return qgaccount.ModelPricing{}, false
		}
	}
	return qgaccount.ModelPricing{}, false
}

func formatCacheLastCall(u usage.Normalized, amount, currency string) string {
	line := "Entrada: " + formatCacheCount(u.InputTokens) +
		" · cache lido: " + formatCacheCount(u.CachedInputTokens)
	if u.InputTokens > 0 {
		line += fmt.Sprintf(" (%d%%)", cacheHitPercent(float64(u.CachedInputTokens)/float64(u.InputTokens)))
	}
	line += " · saída: " + formatCacheCount(u.OutputTokens)
	if cost := cacheLastCallCost(amount, currency); cost != "" {
		line += " · " + cost
	} else {
		line += " · custo não informado"
	}
	return line
}

func cacheLastCallCost(amount, currency string) string {
	if rat, ok := new(big.Rat).SetString(strings.TrimSpace(amount)); ok && rat.Sign() >= 0 && strings.EqualFold(strings.TrimSpace(currency), "BRL") {
		return formatCacheBRL(rat)
	}
	if cost := callCostText(transcriptRow{meta: map[string]string{"amount": amount, "currency": currency}}); cost != "custo não informado" {
		return cost
	}
	return ""
}

func formatCacheCount(n int) string {
	if n < 0 {
		n = 0
	}
	if n < 1000 {
		return strconv.Itoa(n)
	}
	if n < 1_000_000 {
		return strings.ReplaceAll(trimZeroTenths(float64(n)/1000), ".", ",") + "k"
	}
	return strings.ReplaceAll(fmt.Sprintf("%.1f", float64(n)/1_000_000), ".", ",") + "M"
}

func trimZeroTenths(value float64) string {
	text := fmt.Sprintf("%.1f", value)
	return strings.TrimSuffix(text, ".0")
}

func formatCacheBRL(amount *big.Rat) string {
	if amount == nil || amount.Sign() <= 0 {
		return "R$ 0,00"
	}
	if new(big.Rat).Mul(amount, big.NewRat(100, 1)).Cmp(big.NewRat(1, 1)) < 0 {
		milli := new(big.Rat).Mul(amount, big.NewRat(1000, 1))
		num, den := milli.Num(), milli.Denom()
		rounded := new(big.Int).Quo(new(big.Int).Add(new(big.Int).Mul(num, big.NewInt(2)), den), new(big.Int).Mul(den, big.NewInt(2)))
		if rounded.Sign() == 0 {
			return "< R$ 0,01"
		}
		return "R$ " + strings.ReplaceAll(new(big.Rat).SetFrac(rounded, big.NewInt(1000)).FloatString(3), ".", ",")
	}
	return "R$ " + strings.ReplaceAll(amount.FloatString(2), ".", ",")
}

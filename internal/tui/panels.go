package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/quebragalho-dev/quebragalho-cli/internal/config"
	"github.com/quebragalho-dev/quebragalho-cli/internal/i18n"
	"github.com/quebragalho-dev/quebragalho-cli/internal/modelregistry"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providermodeldiscovery"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgaccount"
)

type usageAccountResult struct {
	picker     *commandPicker
	usage      qgaccount.UsageReport
	balance    qgaccount.Balance
	err        error
	balanceErr error
}

func (m model) panelReasoningEfforts() []modelregistry.ReasoningEffort {
	return m.panelReasoningEffortsFor(m.modelName)
}

func (m model) panelReasoningEffortsFor(modelID string) []modelregistry.ReasoningEffort {
	return m.effortModel(modelID).Offered()
}

func (m model) effortModel(modelID string) modelregistry.EffortModel {
	if strings.TrimSpace(modelID) == "" {
		return modelregistry.EffortModel{}
	}
	effort, _ := providermodeldiscovery.EffortModel(m.modelCatalog, m.providerProfile, m.effortModelID(modelID), m.discoveredModelsForActiveProvider())
	return effort
}

func (m model) effortPreferenceKey() string { return m.providerName + "/" + m.modelName }

func (m model) contextUsageTokens() int {
	if m.lastUsage.ContextUsed > 0 {
		return m.lastUsage.ContextUsed
	}
	return m.lastUsage.InputTokens
}

func (m model) usageWindowMatchesActive() bool {
	if strings.TrimSpace(m.lastUsageReceipt.meta["model"]) == strings.TrimSpace(m.modelName) {
		return true
	}
	if descriptor, ok := m.activeProviderDescriptor(); ok && descriptor.Agent != nil {
		return true
	}
	return false
}

func effortDisplayLabel(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "auto":
		return i18n.T("tui.final.effort.auto")
	case "none":
		return i18n.T("tui.final.effort.none")
	case "minimal":
		return i18n.T("tui.final.effort.minimal")
	case "low":
		return i18n.T("tui.final.effort.low")
	case "medium":
		return i18n.T("tui.final.effort.medium")
	case "high":
		return i18n.T("tui.final.effort.high")
	case "xhigh":
		return i18n.T("tui.final.effort.xhigh")
	case "max":
		return i18n.T("tui.final.effort.max")
	case "persistent":
		return i18n.T("tui.final.effort.persistent")
	default:
		return value
	}
}

func canonicalEffortInput(input string) string {
	switch strings.ToLower(strings.TrimSpace(input)) {
	case "automático", "automatico":
		return "auto"
	case "nenhum":
		return "none"
	case "mínimo", "minimo":
		return "minimal"
	case "baixo":
		return "low"
	case "médio", "medio":
		return "medium"
	case "alto":
		return "high"
	case "muito alto":
		return "xhigh"
	case "máximo", "maximo":
		return "max"
	case "persistente":
		return "persistent"
	default:
		return strings.TrimSpace(input)
	}
}

func (m model) savedEffortPreference() (modelregistry.ReasoningEffort, bool) {
	if m.userConfigPath == "" {
		return "", false
	}
	data, err := os.ReadFile(m.userConfigPath)
	if err != nil {
		return "", false
	}
	var cfg config.FileConfig
	if json.Unmarshal(data, &cfg) != nil {
		return "", false
	}
	raw, ok := cfg.Preferences.ReasoningEfforts[m.effortPreferenceKey()]
	if !ok {
		return "", false
	}
	if raw == "auto" || raw == string(modelregistry.ReasoningEffortNone) {
		return "", true
	}
	effort := modelregistry.ReasoningEffort(raw)
	if !modelregistry.ValidReasoningEffort(effort) {
		return "", false
	}
	return effort, true
}

func (m model) loadPanelEffort() model {
	saved, ok := m.savedEffortPreference()
	if !ok {
		return m
	}
	m.reasoningEffort = saved
	return m
}

func (m model) liveQGModelPicker() *commandPicker {
	if m.providerProfile.CatalogID != "qg" {
		return nil
	}
	items := []pickerItem{}
	selected := 0
	for _, candidate := range m.discoveredModelsForActiveProvider() {
		info := candidate.APIModel
		if candidate.Source != "live" || info == nil {
			continue
		}
		label := info.ID
		if info.DisplayName != nil && strings.TrimSpace(*info.DisplayName) != "" {
			label = *info.DisplayName
		}
		bonus := i18n.T("tui.final.panel.bonusNo")
		if info.AcceptsBonus {
			bonus = i18n.T("tui.final.panel.bonusYes")
		}
		caps := fmt.Sprintf("tools %t · vision %t · reasoning %t", info.Capabilities.Tools, info.Capabilities.Vision, info.SupportsReasoning())
		price := i18n.T("tui.final.panel.priceNone")
		if info.PricingBRL.Currency == "BRL" {
			money := func(value string) string {
				if strings.TrimSpace(value) == "" {
					return "n/d"
				}
				return "R$ " + strings.ReplaceAll(value, ".", ",")
			}
			price = i18n.T("tui.final.panel.price", money(info.PricingBRL.Input), money(info.PricingBRL.Output), money(info.PricingBRL.CachedInput))
		}
		items = append(items, pickerItem{Label: label, Value: info.ID, OwnerProvider: m.providerName, Meta: price, Detail: i18n.T("tui.final.panel.bonusDetail", bonus, caps),
			Window:       apiModelContextWindow(info),
			PriceIn:      formatPalettePriceBRL(info.PricingBRL.Input),
			PriceOut:     formatPalettePriceBRL(info.PricingBRL.Output),
			HasTools:     info.Capabilities.Tools,
			HasVision:    info.Capabilities.Vision,
			HasReasoning: info.SupportsReasoning(),
			HasBonus:     info.AcceptsBonus,
			Favorite:     m.favoriteModels[info.ID],
		})
	}

	if len(items) == 0 {
		return nil
	}
	if candidate := strings.TrimSpace(m.modelName); candidate != "" && !strings.EqualFold(candidate, "default") {
		present := false
		for _, item := range items {
			if item.Value == candidate {
				present = true
				break
			}
		}
		if !present {
			items = append(items, pickerItem{Label: modelPickerDisplayName(candidate, ""), Value: candidate, OwnerProvider: m.providerName})
		}
	}
	items, selected = orderLivePaletteItems(m, items)
	items = append(items, m.secondaryModelPickerItems()...)
	items, selected = m.promoteFavoriteItems(items, selected)
	return &commandPicker{kind: pickerModel, title: i18n.T("tui.final.panel.chooseModel"), items: items, allItems: append([]pickerItem{}, items...), selected: selected, panel: true}
}

func orderLivePaletteItems(m model, items []pickerItem) ([]pickerItem, int) {
	descriptor, hasDescriptor := m.descriptorForProfile(m.providerProfile)
	group := modelPickerProviderGroup(m.providerProfile, descriptor, hasDescriptor)
	if group == "Provedor" {
		group = "Quebra Galho"
	}
	var favorites, catalog []pickerItem
	for _, item := range items {
		if m.favoriteModels[item.Value] {
			item.Group = "Favoritos"
			item.Favorite = true
			favorites = append(favorites, item)
			continue
		}
		item.Group = group
		catalog = append(catalog, item)
	}
	ordered := append(append([]pickerItem{}, favorites...), catalog...)
	selected := 0
	for index, item := range ordered {
		if strings.TrimSpace(item.Value) == strings.TrimSpace(m.modelName) {
			selected = index
		}
	}
	return ordered, selected
}

func (m model) panelBlock(width int, title string, lines []string) string {
	w := minInt(width, 100)
	inner := maxInt(1, w-4)
	fitted := []string{}
	for _, line := range lines {
		fitted = append(fitted, wrapPlainText(line, inner)...)
	}
	for i, line := range fitted {
		fitted[i] = fitStyledLine(line, inner)
	}
	if m.height > 0 {
		limit := maxInt(5, m.height-10)
		if len(fitted) > limit {
			fitted = append(append(fitted[:limit-3], "…"), fitted[len(fitted)-2:]...)
		}
	}
	border := qgTheme.accent.Render
	heading := truncateDisplayWidth(" "+title+" ", maxInt(1, w-4))
	rows := []string{border("╭─" + heading + strings.Repeat("─", maxInt(0, w-3-lipgloss.Width(heading))) + "╮")}
	for _, line := range fitted {
		rows = append(rows, border("│ ")+line+strings.Repeat(" ", maxInt(0, inner-lipgloss.Width(line)))+border(" │"))
	}
	rows = append(rows, border("╰"+strings.Repeat("─", maxInt(0, w-2))+"╯"))
	block := centerRenderedBlock(strings.Join(rows, "\n"), width)
	rows = strings.Split(block, "\n")
	for i, row := range rows {
		rows[i] = fitStyledLine(row, width) + strings.Repeat(" ", maxInt(0, width-lipgloss.Width(row)))
	}
	return strings.Join(rows, "\n")
}

func (m model) effortPanelOverlay(width int) string {
	return m.effortLadderOverlay(width)
}

func (m model) modelPanelOverlay(width int) string {
	if m.picker == nil || m.picker.kind != pickerModel || !m.picker.panel {
		return m.modelPickerOverlay(width)
	}
	return m.modelPaletteOverlay(width)
}

func (m model) handlePanelKey(key tea.KeyPressMsg) (model, tea.Cmd, bool) {
	p := m.picker
	if p == nil || (p.kind != pickerUsage && p.kind != pickerEffort && p.kind != pickerModel) {
		return m, nil, false
	}
	if keyIs(key, tea.KeyEsc) {
		if p.resume != nil {
			m.picker = p.resume
			return m, nil, true
		}
		m.picker = nil
		m.clearModelPickerLoadState()
		return m, nil, true
	}
	if keyCtrl(key, 'c') {
		return m, nil, false
	}
	if p.kind == pickerUsage {
		if keyIs(key, tea.KeyTab) || keyIs(key, tea.KeyLeft) || keyIs(key, tea.KeyRight) {
			delta := 1
			if keyIs(key, tea.KeyLeft) {
				delta = -1
			}
			p.usageTab = (p.usageTab + delta + 3) % 3
			if p.usageTab == 1 && !p.accountLoading {
				p.accountLoading = true
				p.account = nil
				return m, m.fetchPanelAccount(), true
			}
			if p.usageTab == 2 && !p.providersLoading && !p.providersReady {
				p.providersLoading = true
				p.providersReady = false
				refs := m.connectedOfficialRefs()
				p.providerQuotas = make([]providerQuotaEntry, 0, len(refs))
				for _, ref := range refs {
					p.providerQuotas = append(p.providerQuotas, providerQuotaEntry{CatalogID: ref.Descriptor.ID, Name: ref.Descriptor.Name, Loading: true})
				}
				return m, m.fetchProviderQuotasCmd(), true
			}
		}
		return m, nil, true
	}
	if p.kind == pickerEffort {
		if keyCtrl(key, 'd') {
			next, cmd := m.applyPanelChoice(true)
			return next, cmd, true
		}
		if keyIs(key, tea.KeyEnter) || strings.EqualFold(keyText(key), "s") {
			next, cmd := m.applyPanelChoice(false)
			return next, cmd, true
		}
		if keyIs(key, tea.KeyLeft) || keyIs(key, tea.KeyRight) {
			delta := 1
			if keyIs(key, tea.KeyLeft) {
				delta = -1
			}
			p.selected = clampInt(p.selected+delta, 0, len(p.items)-1)
			return m, nil, true
		}
		if keyIs(key, tea.KeyUp) || keyIs(key, tea.KeyDown) || keyBackspace(key) {
			return m, nil, false
		}
		return m, nil, true
	}
	if m.modelPickerIsLoading() {
		return m, nil, true
	}
	if !p.panel {
		return m, nil, false
	}
	if keyAlt(key) {
		switch {
		case strings.EqualFold(keyText(key), "s"):
			next, cmd := m.applyPanelChoice(false)
			return next, cmd, true
		case strings.EqualFold(keyText(key), "f"):
			return m.toggleModelFavorite(), nil, true
		}
		return m, nil, true
	}
	if keyIs(key, tea.KeyTab) {
		if p.fusionStep == 1 {
			return m, nil, true
		}
		if item, ok := p.current(); ok && strings.TrimSpace(item.Value) != "" {
			preselect := p.effort
			if preselect == "" {
				preselect = m.effortDisplay()
			}
			m.picker = m.ownerPreview(item.OwnerProvider).newEffortPickerFor(item.Value, preselect, p)
			m.picker.effortOwner = strings.TrimSpace(item.OwnerProvider)
		}
		return m, nil, true
	}
	if keyCtrl(key, 'd') {
		next, cmd := m.applyPanelChoice(true)
		return next, cmd, true
	}
	if keyIs(key, tea.KeyEnter) {
		if next, ok := m.advanceDevinFusionPicker(); ok {
			return next, nil, true
		}
		next, cmd := m.applyPanelChoice(false)
		return next, cmd, true
	}
	if keyIs(key, tea.KeyLeft) || keyIs(key, tea.KeyRight) {
		if p.fusionStep == 1 {
			return m, nil, true
		}
		delta := 1
		if keyIs(key, tea.KeyLeft) {
			delta = -1
		}
		if item, ok := p.current(); ok {
			preview := m.ownerPreview(item.OwnerProvider)
			preview.modelName = item.Value
			efforts := preview.newEffortPicker()
			value := p.effort
			if value == "" {
				value = m.effortDisplay()
			}
			index := 0
			for i, item := range efforts.items {
				if item.Value == value {
					index = i
				}
			}
			p.effort = efforts.items[clampInt(index+delta, 0, len(efforts.items)-1)].Value
		}
		return m, nil, true
	}
	return m, nil, false
}

func (m model) applyPanelChoice(persist bool) (model, tea.Cmd) {
	p := m.picker
	if p != nil && p.fusionStep == 1 {
		return m, nil
	}
	if m.modelPickerIsLoading() {
		return m, nil
	}
	item, ok := p.current()
	if !ok {
		return m, nil
	}
	if m.pending {
		return m, nil
	}
	var cmd tea.Cmd
	var err error
	detail := ""
	if p.kind == pickerModel {
		owner := strings.TrimSpace(item.OwnerProvider)
		crossProfile := owner != "" && !m.isActiveProfileName(owner)
		preview := m.ownerPreview(owner)
		preview.modelName = item.Value
		if p.effort != "" && p.effort != "auto" && !reasoningEffortAllowed(preview.panelReasoningEfforts(), modelregistry.ReasoningEffort(p.effort)) {
			return m.showTransientNoticeInline(i18n.T("tui.final.panel.levelUnavailable"), transientNoticeWarning), nil
		}
		var switched bool
		m, detail, switched, err = m.switchPickerModel(owner, item.Value, persist)
		if !switched {
			return m.showTransientNoticeInline(detail, transientNoticeWarning), nil
		}
		if crossProfile {
			cmd = m.activeProviderDiscoveryCmd()
		}
		if m.modelName != item.Value {
			return m.showTransientNoticeInline(detail, transientNoticeWarning), cmd
		}
		if p.effort != "" {
			m, _ = m.handleEffortCommand(p.effort)
		} else {
			m = m.announceEffortSubstitution()
		}
	} else if target := strings.TrimSpace(p.effortModel); target != "" && (!strings.EqualFold(target, strings.TrimSpace(m.modelName)) || (p.effortOwner != "" && !m.isActiveProfileName(p.effortOwner))) {
		var switched bool
		crossProfile := p.effortOwner != "" && !m.isActiveProfileName(p.effortOwner)
		m, detail, switched, err = m.applyModelEffortSwitch(p.effortOwner, target, item.Value, persist)
		if !switched {
			return m.showTransientNoticeInline(detail, transientNoticeWarning), nil
		}
		if crossProfile {
			cmd = m.activeProviderDiscoveryCmd()
		}
	} else {
		m, _ = m.handleEffortCommand(item.Value)
	}
	if persist && p.kind == pickerModel && m.userConfigPath != "" && err == nil {
		saved, checkErr := config.ProviderPersisted(m.userConfigPath, m.providerProfile.Name)
		if checkErr != nil {
			err = checkErr
		} else if !saved {
			err = errors.New(i18n.T("tui.final.panel.providerNotRegistered"))
		}
	}
	if persist && m.userConfigPath != "" && err == nil {
		if _, setErr := config.SetReasoningEffort(m.userConfigPath, m.effortPreferenceKey(), m.effortPreference()); setErr != nil {
			err = setErr
		} else {
			m.defaultReasoningEffort = m.reasoningEffort
		}
	}
	m = m.persistSessionModelSelection()
	m.picker = nil
	m.clearModelPickerLoadState()
	notice := i18n.T("tui.final.panel.appliedSessionOnly")
	tone := transientNoticeSuccess
	if persist {
		notice = i18n.T("tui.final.panel.defaultSaved")
		if m.userConfigPath == "" {
			notice = i18n.T("tui.final.panel.appliedConfigUnavailable")
		}
	}
	if err != nil {
		notice = i18n.T("tui.final.panel.appliedSaveFail", err.Error())
		tone = transientNoticeWarning
	}
	return m.showTransientNoticeInline(notice, tone), cmd
}

func (m model) ownerPreview(owner string) model {
	if owner = strings.TrimSpace(owner); owner == "" || m.isActiveProfileName(owner) {
		return m
	}
	if profile, ok := m.savedProviderByName(owner); ok {
		m.providerProfile = profile
		m.providerName = profile.Name
	}
	return m
}

func (m model) switchPickerModel(owner, modelID string, persist bool) (model, string, bool, error) {
	if owner = strings.TrimSpace(owner); owner != "" && !m.isActiveProfileName(owner) {
		return m.switchSavedProviderScope(owner, modelID, persist)
	}
	return m.switchActiveModelScope(modelID, persist)
}

func (m model) applyModelEffortSwitch(owner, target, effort string, persist bool) (model, string, bool, error) {
	m, detail, switched, err := m.switchPickerModel(owner, target, persist)
	if !switched {
		return m, detail, false, err
	}
	if strings.TrimSpace(effort) != "" {
		m, _ = m.handleEffortCommand(effort)
	} else {
		m = m.announceEffortSubstitution()
	}
	if persist && m.userConfigPath != "" && err == nil {
		saved, checkErr := config.ProviderPersisted(m.userConfigPath, m.providerProfile.Name)
		if checkErr != nil {
			err = checkErr
		} else if !saved {
			err = errors.New(i18n.T("tui.final.panel.providerNotRegistered"))
		}
	}
	return m, detail, true, err
}

func (m model) fetchPanelAccount() tea.Cmd {
	p := m.picker
	if m.providerProfile.CatalogID != "qg" {
		return func() tea.Msg {
			return usageAccountResult{picker: p, err: errors.New(i18n.T("tui.final.panel.accountQGOnly"))}
		}
	}
	profile := m.profileWithCredential(m.providerProfile)
	client := qgaccount.NewClient(profile.APIKey)
	if profile.BaseURL != "" {
		client.BaseURL = profile.BaseURL
	}
	ctx := m.ctx
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		report, err := client.Usage(ctx, qgaccount.UsageParams{Scope: "user"})
		balance, balanceErr := client.Balance(ctx)
		return usageAccountResult{picker: p, usage: report, balance: balance, err: err, balanceErr: balanceErr}
	}
}

func (m model) usagePanelOverlay(width int) string {
	tabs := i18n.T("tui.final.usage.tabsSession")
	switch m.picker.usageTab {
	case 1:
		tabs = i18n.T("tui.final.usage.tabsAccount")
	case 2:
		tabs = i18n.T("tui.final.usage.tabsProviders")
	}
	lines := []string{tabs, ""}
	switch m.picker.usageTab {
	case 0:
		if cache := m.cacheSessionLines(); len(cache) > 0 {
			lines = append(lines, cache...)
			lines = append(lines, "")
		}
		lines = append(lines, i18n.T("tui.final.usage.lastCall"))
		if m.lastUsageSeen {
			u := m.lastUsage
			lines = append(lines, "Modelo: "+displayValue(m.displayModelID(m.lastUsageReceipt.meta["model"]), i18n.T("tui.final.usage.notReported")),
				formatCacheLastCall(u, m.lastUsageReceipt.meta["amount"], m.lastUsageReceipt.meta["currency"]),
				i18n.T("tui.final.usage.total", formatUsageTokens(u.TotalTokens)))
		} else {
			lines = append(lines, i18n.T("tui.final.usage.none"))
		}
		lines = append(lines, "", i18n.T("tui.final.usage.activeModel", m.displayModelID(m.modelName)))
		if window, _ := m.contextWindowDisplay(); window > 0 {
			lines = append(lines, i18n.T("tui.final.usage.window", formatUsageTokens(window)))
			if m.lastUsageSeen && m.usageWindowMatchesActive() && m.contextUsageTokens() > 0 {
				used := m.contextUsageTokens()
				percent := float64(used) / float64(window) * 100
				value := strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.1f", percent), "0"), ".")
				pctText := value
				if i18n.Language() == i18n.PTBR {
					pctText = strings.ReplaceAll(value, ".", ",")
				}
				lines = append(lines, i18n.T("tui.final.usage.windowUse", pctText, formatUsageTokens(used), formatUsageTokens(window)))
			}
		} else {
			lines = append(lines, i18n.T("tui.final.usage.windowNone"))
		}
	case 1:
		if result := m.picker.account; result == nil {
			lines = append(lines, i18n.T("tui.final.usage.checkingAccount"))
		} else {
			if result.err != nil {
				lines = append(lines, i18n.T("tui.final.usage.unavailable", result.err.Error()))
			} else {
				u := result.usage
				count := func(n int64) string { return i18n.FormatInt(n) }
				lines = append(lines, i18n.T("tui.final.usage.period", u.From, u.To), i18n.T("tui.final.usage.scope", u.Scope), "")
				for _, row := range [][2]string{{i18n.T("tui.final.usage.rowCalls"), count(u.Requests)}, {i18n.T("tui.final.usage.rowInput"), count(u.InputTokens)}, {i18n.T("tui.final.usage.rowOutput"), count(u.OutputTokens)}, {i18n.T("tui.final.usage.rowCache"), count(u.CachedInputTokens)}, {i18n.T("tui.final.usage.rowTotal"), count(u.Total())}} {
					lines = append(lines, fmt.Sprintf("%-24s%s", row[0], row[1]))
				}
				lines = append(lines, "", i18n.T("tui.final.usage.costUnavailable"), i18n.T("tui.final.usage.costDetail"))
			}
			if result.balanceErr != nil {
				lines = append(lines, i18n.T("tui.final.usage.balanceUnavailable"))
			} else if result.balance.Currency == "BRL" {
				if balance, err := qgaccount.FormatBRL(result.balance.Available); err == nil {
					lines = append(lines, fmt.Sprintf("%-24s%s", i18n.T("tui.final.usage.balanceAvailable"), balance))
				}
			}
		}
	default:
		lines = append(lines, m.providerQuotasLines()...)
	}
	lines = append(lines, "", i18n.T("tui.final.usage.footer"))
	return m.panelBlock(width, i18n.T("tui.final.usage.title"), lines)
}

func panelListStart(total, count, selected int) int {
	start := selectableListStart(total, count, selected)
	if selected >= start+count {
		start = selected - count + 1
	}
	return maxInt(0, start)
}

func (m *model) selectEffortPanelAtMouse(msg tea.MouseMsg) (mouseSelectionTarget, bool) {
	width := chatWidth(m.width)
	overlay := m.effortLadderOverlay(width)
	hit, ok := m.overlayMouseHit(msg, overlay, width)
	index := hit.y - 3
	if !ok || index < 0 || index >= len(m.picker.items) {
		return mouseSelectionTarget{}, false
	}
	m.picker.selected = index
	item := m.picker.items[index]
	return mouseSelectionTarget{Scope: "picker", Kind: int(pickerEffort), Value: item.Value, Index: index}, true
}

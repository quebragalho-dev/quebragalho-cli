package tui

import (
	"context"
	"os"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/quebragalho-dev/quebragalho-cli/internal/config"
	"github.com/quebragalho-dev/quebragalho-cli/internal/modelregistry"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providercatalog"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providermodelcatalog"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providermodeldiscovery"
)

type pickerKind int

const (
	pickerModel pickerKind = iota
	pickerEffort
	pickerSession
	pickerTheme
	pickerSkill
	pickerSTTModel
	pickerSTTDownload
	pickerUsage
	pickerConfig
	pickerStyle
)

type pickerItem struct {
	Group         string
	Label         string
	Value         string
	Meta          string
	Detail        string
	Provider      string
	OwnerProvider string
	Remote        bool
	Local         bool
	Favorite      bool
	Window        int
	PriceIn       string
	PriceOut      string
	HasTools      bool
	HasVision     bool
	HasReasoning  bool
	HasBonus      bool
}

type commandPicker struct {
	kind           pickerKind
	title          string
	items          []pickerItem
	allItems       []pickerItem
	query          string
	selected       int
	scroll         listScroll
	loading        bool
	effort         string
	usageTab       int
	account        *usageAccountResult
	accountLoading bool
	searching      bool
	panel          bool
	resume         *commandPicker
	effortModel    string
	effortOwner    string
	header         string
	voiceFirstUse  bool
	keepsFlagModel bool
}

func (p *commandPicker) wrappedHeader(innerWidth int) []string {
	if p == nil || strings.TrimSpace(p.header) == "" {
		return nil
	}
	return wrapPlainText(strings.TrimSpace(p.header), innerWidth)
}

func (p *commandPicker) move(delta int) {
	p.scroll.unpin()
	n := len(p.items)
	if n == 0 {
		return
	}
	p.selected = ((p.selected+delta)%n + n) % n
}

func (p *commandPicker) current() (pickerItem, bool) {
	if p.selected < 0 || p.selected >= len(p.items) {
		return pickerItem{}, false
	}
	return p.items[p.selected], true
}

func (p *commandPicker) appendQuery(runes []rune) {
	for _, r := range runes {
		if r < 32 {
			continue
		}
		p.query += string(r)
	}
	p.applyQuery()
}

func (p *commandPicker) deleteQueryRune() {
	if p.query == "" {
		return
	}
	runes := []rune(p.query)
	p.query = string(runes[:len(runes)-1])
	p.applyQuery()
}

func (p *commandPicker) applyQuery() {
	p.scroll.unpin()
	source := p.allItems
	if len(source) == 0 {
		source = p.items
	}
	query := strings.ToLower(strings.TrimSpace(p.query))
	if query == "" {
		p.items = append([]pickerItem{}, source...)
		p.selected = clampInt(p.selected, 0, maxInt(0, len(p.items)-1))
		return
	}

	type entry struct {
		item  pickerItem
		score int
		order int
	}
	groupFirst := map[string]int{}
	groupBest := map[string]int{}
	entries := make([]entry, 0, len(source))
	for index, item := range source {
		score, ok := scorePickerItem(item, query)
		if !ok {
			continue
		}
		if _, seen := groupFirst[item.Group]; !seen {
			groupFirst[item.Group] = index
		}
		if best, seen := groupBest[item.Group]; !seen || score < best {
			groupBest[item.Group] = score
		}
		entries = append(entries, entry{item: item, score: score, order: index})
	}
	sort.SliceStable(entries, func(a, b int) bool {
		ga, gb := entries[a].item.Group, entries[b].item.Group
		if ga != gb {
			if groupBest[ga] != groupBest[gb] {
				return groupBest[ga] < groupBest[gb]
			}
			return groupFirst[ga] < groupFirst[gb]
		}
		if entries[a].score != entries[b].score {
			return entries[a].score < entries[b].score
		}
		return entries[a].order < entries[b].order
	})
	filtered := make([]pickerItem, 0, len(entries))
	for _, e := range entries {
		filtered = append(filtered, e.item)
	}
	p.items = filtered
	p.selected = 0
}

func scorePickerItem(item pickerItem, query string) (int, bool) {
	label := strings.ToLower(item.Label)
	hay := strings.ToLower(strings.Join([]string{item.Group, item.Label, item.Value, item.Meta, item.Detail}, " "))
	switch {
	case label == query:
		return 0, true
	case strings.HasPrefix(label, query):
		return 20, true
	case strings.Contains(label, query):
		return 40, true
	case strings.HasPrefix(hay, query):
		return 60, true
	case strings.Contains(hay, query):
		return 80, true
	default:
		if gap, ok := fuzzySubsequenceGap(hay, query); ok {
			return 120 + gap, true
		}
		return 0, false
	}
}

func (m model) newModelPicker() *commandPicker {
	if p := m.liveQGModelPicker(); p != nil {
		return p
	}
	registry, err := modelregistry.DefaultRegistry()
	if err != nil {
		return nil
	}
	activeModel := strings.TrimSpace(m.modelName)
	activeProvider := strings.TrimSpace(m.providerName)
	recent := []pickerItem{}
	for _, pair := range m.recentModelPairsForPicker() {
		recent = append(recent, m.modelPickerRecentItem(registry, pair.Provider, pair.Model))
	}
	catalog := []pickerItem{}
	for _, source := range m.modelPickerProviders() {
		catalog = append(catalog, m.savedProviderModelPickerItems(source, activeModel)...)
	}
	if len(catalog) == 0 {
		for _, entry := range registry.List(modelregistry.ListOptions{}) {
			if !entry.ConversationUsable() {
				continue
			}
			if entry.ID == activeModel && (activeProvider == "" || strings.EqualFold(string(entry.Provider), activeProvider)) {
				continue
			}
			catalog = append(catalog, registryModelPickerItem(entry, "Catálogo"))
		}
	}
	items := m.assembleModelPickerItems(recent, catalog)
	if len(items) == 0 {
		return nil
	}
	return &commandPicker{kind: pickerModel, title: "Escolher modelo", items: items, allItems: append([]pickerItem{}, items...), selected: 0}
}

func (m model) newSkillPicker() *commandPicker {
	installed := m.installedSkills()
	items := make([]pickerItem, 0, len(installed))
	for _, skill := range installed {
		name := strings.TrimSpace(skill.Name)
		if name == "" {
			continue
		}
		label := name
		if slash := skillSlashName(name); slash != "" {
			label = "/" + slash
		}
		items = append(items, pickerItem{Label: label, Value: name, Meta: strings.TrimSpace(skill.Description)})
	}
	if len(items) == 0 {
		return nil
	}
	return &commandPicker{kind: pickerSkill, title: "pick a skill · ⏎ fills /name — add your request", items: items, allItems: append([]pickerItem{}, items...), selected: 0}
}

type modelPickerSource struct {
	profile config.ProviderProfile
	key     string
	group   string
	active  bool
}

func (m model) modelPickerProviders() []modelPickerSource {
	sources := []modelPickerSource{}
	seen := map[string]bool{}
	if config.HasProviderProfile(m.providerProfile) && !m.activeProviderDisconnected {
		key := m.activeProfileKey()
		seen[strings.ToLower(key)] = true
		sources = append(sources, modelPickerSource{profile: m.providerProfile, key: key, active: true})
	}
	for _, profile := range m.savedProviders {
		name := strings.TrimSpace(profile.Name)
		if name == "" || seen[strings.ToLower(name)] {
			continue
		}
		seen[strings.ToLower(name)] = true
		sources = append(sources, modelPickerSource{profile: profile, key: name})
	}
	counts := map[string]int{}
	for index := range sources {
		descriptor, hasDescriptor := m.descriptorForProfile(sources[index].profile)
		sources[index].group = modelPickerProviderGroup(sources[index].profile, descriptor, hasDescriptor)
		counts[strings.ToLower(sources[index].group)]++
	}
	for index := range sources {
		name := strings.TrimSpace(sources[index].profile.Name)
		if counts[strings.ToLower(sources[index].group)] > 1 && name != "" && !strings.EqualFold(name, sources[index].group) {
			sources[index].group += " · " + name
		}
	}
	return sources
}

func (m model) activeProfileKey() string {
	return firstNonEmptyString(m.providerProfile.Name, m.providerName, m.providerProfile.CatalogID)
}

func (m model) isActiveProfileName(name string) bool {
	name = strings.TrimSpace(name)
	if name == "" {
		return false
	}
	return strings.EqualFold(name, strings.TrimSpace(m.providerName)) || strings.EqualFold(name, strings.TrimSpace(m.providerProfile.Name))
}

func (m model) liveModelsForProfile(profile config.ProviderProfile, aliases ...string) []providermodeldiscovery.Model {
	for _, key := range append([]string{profile.Name}, aliases...) {
		if models := m.modelPickerLiveByProvider[strings.TrimSpace(key)]; strings.TrimSpace(key) != "" && len(models) > 0 {
			return models
		}
	}
	catalogID := strings.TrimSpace(profile.CatalogID)
	if models := m.modelPickerLiveByProvider[catalogID]; catalogID != "" && len(models) > 0 && !genericProviderCatalogID(catalogID) {
		return models
	}
	return nil
}

func (m model) secondaryModelPickerItems() []pickerItem {
	activeModel := strings.TrimSpace(m.modelName)
	items := []pickerItem{}
	for _, source := range m.modelPickerProviders() {
		if source.active {
			continue
		}
		for _, item := range m.savedProviderModelPickerItems(source, activeModel) {
			item.Favorite = m.favoriteModels[item.Value]
			items = append(items, item)
		}
	}
	return items
}

func (m model) savedProviderModelPickerItems(source modelPickerSource, activeModel string) []pickerItem {
	profile := source.profile
	descriptor, hasDescriptor := m.descriptorForProfile(profile)
	group := source.group
	live := m.liveModelsForProfile(profile, source.key)

	var raw []pickerItem
	switch {
	case len(live) > 0:
		for _, model := range live {
			if strings.TrimSpace(model.ID) == "" {
				continue
			}
			raw = append(raw, discoveredModelPickerItem(descriptor, model, group))
		}
	case hasDescriptor && descriptor.OAuth != nil && profile.UsesOAuth():
		for _, model := range providermodelcatalog.OAuthModels(descriptor) {
			raw = append(raw, providerModelPickerItem(descriptor, model, group))
		}
	case hasDescriptor && descriptor.Local:
	case hasDescriptor:
		for _, model := range providermodelcatalog.Models(descriptor) {
			if strings.TrimSpace(model.ID) == "" {
				continue
			}
			raw = append(raw, providerModelPickerItem(descriptor, model, group))
		}
	default:
		if mdl := strings.TrimSpace(profile.Model); mdl != "" {
			raw = append(raw, pickerItem{Label: modelPickerDisplayName(mdl, ""), Value: mdl})
		}
	}

	owner := strings.TrimSpace(profile.Name)
	out := make([]pickerItem, 0, len(raw))
	for _, item := range raw {
		if source.active && item.Value == activeModel {
			continue
		}
		item.Group = group
		item.OwnerProvider = owner
		out = append(out, item)
	}
	return out
}

func (m model) descriptorForProfile(profile config.ProviderProfile) (providercatalog.Descriptor, bool) {
	if descriptor, ok := providercatalog.Get(profile.CatalogID); ok && !genericProviderCatalogID(descriptor.ID) {
		return descriptor, true
	}
	if descriptor, ok := providerDescriptorByBaseURL(profile.BaseURL); ok {
		return descriptor, true
	}
	if strings.TrimSpace(profile.CatalogID) != "" || strings.TrimSpace(profile.BaseURL) != "" {
		return providercatalog.Descriptor{}, false
	}
	for _, candidate := range []string{profile.Name, profile.Provider, string(profile.ProviderKind)} {
		if descriptor, ok := providercatalog.Get(candidate); ok {
			return descriptor, true
		}
	}
	return providercatalog.Descriptor{}, false
}

func modelPickerProviderGroup(profile config.ProviderProfile, descriptor providercatalog.Descriptor, hasDescriptor bool) string {
	if hasDescriptor && strings.TrimSpace(descriptor.Name) != "" {
		return descriptor.Name
	}
	if name := strings.TrimSpace(profile.Name); name != "" {
		return name
	}
	return "Provedor"
}

func (m model) openModelPicker() (model, tea.Cmd) {
	picker := m.currentModelPicker()
	if picker == nil {
		return m, nil
	}
	m.picker = picker
	m.clearModelPickerLoadState()
	return m, m.modelPickerDiscoveryCmds()
}

func (m model) currentModelPicker() *commandPicker {
	picker := m.newModelPicker()
	if picker == nil {
		return nil
	}
	if m.providerProfile.CatalogID == "qg" && !m.activeProviderDisconnected && len(m.discoveredModelsForActiveProvider()) == 0 {
		others := m.secondaryModelPickerItems()
		return &commandPicker{kind: pickerModel, title: "Escolher modelo", items: others, allItems: append([]pickerItem{}, others...), panel: true}
	}
	return picker
}

func (m model) modelPickerDiscoveryCmds() tea.Cmd {
	cmds := []tea.Cmd{}
	for _, source := range m.modelPickerProviders() {
		if cmd := m.modelPickerProfileDiscoveryCmd(source.profile, source.key); cmd != nil {
			cmds = append(cmds, cmd)
		}
	}
	if len(cmds) == 0 {
		return nil
	}
	return tea.Batch(cmds...)
}

func (m model) activeProviderDiscoveryCmd() tea.Cmd {
	if !config.HasProviderProfile(m.providerProfile) || len(m.discoveredModelsForActiveProvider()) > 0 {
		return nil
	}
	return m.modelPickerProfileDiscoveryCmd(m.providerProfile, m.activeProfileKey())
}

func (m model) modelPickerProfileDiscoveryCmd(profile config.ProviderProfile, key string) tea.Cmd {
	key = strings.TrimSpace(key)
	if key == "" {
		return nil
	}
	discover := m.discoverProviderModels
	discoveryProfile := profile
	if discover == nil {
		descriptor, ok := m.descriptorForProfile(profile)
		if !ok {
			return nil
		}
		authed := m.profileWithCredential(profile)
		discoveryProfile = authed
		if !authed.UsesOAuth() {
			discoveryProfile = providerWizardDiscoveryProfile(descriptor, strings.TrimSpace(authed.APIKey), authed.BaseURL)
		}
		discoveryOptions := m.modelPickerDiscoveryOptions(authed)
		discover = func(ctx context.Context, p config.ProviderProfile) ([]providermodeldiscovery.Model, error) {
			return providermodeldiscovery.DiscoverCatalog(ctx, descriptor, p, discoveryOptions)
		}
	}
	parent := m.ctx
	if parent == nil {
		parent = context.Background()
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(parent, 8*time.Second)
		defer cancel()
		models, err := discover(ctx, discoveryProfile)
		return modelPickerModelsDiscoveredMsg{profile: key, models: models, err: err}
	}
}

func (m model) modelPickerDiscoveryOptions(config.ProviderProfile) providermodeldiscovery.Options {
	return providermodeldiscovery.Options{
		UserAgent: m.userAgent,
	}
}

func (m model) modelPickerIsLoading() bool {
	return m.picker != nil && m.picker.kind == pickerModel && m.modelPickerLoading
}

func (m *model) clearModelPickerLoadState() {
	m.modelPickerLoading = false
	m.modelPickerLoadingProviderID = ""
	m.modelPickerLoadError = ""
}

func pickerItemDedupKey(item pickerItem) string {
	if owner := strings.TrimSpace(item.OwnerProvider); owner != "" {
		return strings.ToLower(owner) + "\x00" + item.Value
	}
	return item.Value
}

func (m model) assembleModelPickerItems(recent []pickerItem, catalog []pickerItem) []pickerItem {
	result := []pickerItem{}
	favoriteSeen := map[string]bool{}
	addFavorites := func(items []pickerItem) {
		for _, item := range items {
			if item.Value == "" || !m.favoriteModels[item.Value] || favoriteSeen[item.Value] {
				continue
			}
			item.Group = "Favoritos"
			item.Favorite = true
			result = append(result, item)
			favoriteSeen[item.Value] = true
		}
	}
	addFavorites(recent)
	addFavorites(catalog)
	seen := map[string]bool{}
	for _, item := range recent {
		if item.Value == "" || favoriteSeen[item.Value] {
			continue
		}
		key := pickerItemDedupKey(item)
		if seen[key] {
			continue
		}
		item.Group = "Recentes"
		item.Favorite = m.favoriteModels[item.Value]
		result = append(result, item)
		seen[key] = true
	}
	for _, item := range catalog {
		if item.Value == "" || favoriteSeen[item.Value] {
			continue
		}
		key := pickerItemDedupKey(item)
		if seen[key] {
			continue
		}
		item.Favorite = m.favoriteModels[item.Value]
		result = append(result, item)
		seen[key] = true
	}
	return result
}

func (m model) recentModelPairsForPicker() []config.RecentModelEntry {
	pairs := make([]config.RecentModelEntry, 0, len(m.recentModels)+1)
	if !m.activeProviderDisconnected {
		pairs = append(pairs, config.RecentModelEntry{Provider: m.providerName, Model: m.modelName})
	}
	for _, pair := range m.recentModels {
		if m.recentProviderConnected(pair.Provider) {
			pairs = append(pairs, pair)
		}
	}
	for index := range pairs {
		pairs[index] = m.canonicalRecentModelPair(pairs[index])
	}
	return config.NormalizeRecentModels(pairs)
}

func (m model) recentProviderConnected(provider string) bool {
	provider = strings.TrimSpace(provider)
	if strings.EqualFold(provider, strings.TrimSpace(m.providerName)) {
		return !m.activeProviderDisconnected
	}
	for _, profile := range m.savedProviders {
		if strings.EqualFold(strings.TrimSpace(profile.Name), provider) {
			return true
		}
	}
	return false
}

func (m model) canonicalRecentModelPair(pair config.RecentModelEntry) config.RecentModelEntry {
	pair.Provider = strings.TrimSpace(pair.Provider)
	pair.Model = strings.TrimSpace(pair.Model)
	if !m.recentPairUsesChatGPT(pair.Provider) {
		return pair
	}
	if len(pair.Model) >= len("openai/") && strings.EqualFold(pair.Model[:len("openai/")], "openai/") {
		pair.Model = strings.TrimSpace(pair.Model[len("openai/"):])
	}
	return pair
}

func (m model) recentPairUsesChatGPT(providerName string) bool {
	if profile, ok := m.savedProviderByName(providerName); ok {
		if descriptor, hasDescriptor := m.descriptorForProfile(profile); hasDescriptor {
			return providercatalog.NormalizeID(descriptor.ID) == "chatgpt"
		}
	}
	if !strings.EqualFold(strings.TrimSpace(providerName), strings.TrimSpace(m.providerName)) {
		return false
	}
	if descriptor, ok := m.activeProviderDescriptor(); ok {
		return providercatalog.NormalizeID(descriptor.ID) == "chatgpt"
	}
	return providercatalog.NormalizeID(m.providerProfile.CatalogID) == "chatgpt"
}

func (m model) modelPickerRecentItem(registry modelregistry.Registry, providerName, modelID string) pickerItem {
	providerName = strings.TrimSpace(providerName)
	if entry, ok := registry.Resolve(modelID); ok {
		item := registryModelPickerItem(entry, "Recentes")
		item.Value = modelID
		item.OwnerProvider = providerName
		return item
	}
	if profile, ok := m.savedProviderByName(providerName); ok {
		if descriptor, hasDescriptor := m.descriptorForProfile(profile); hasDescriptor {
			for _, model := range providermodelcatalog.Models(descriptor) {
				if model.ID == modelID {
					item := providerModelPickerItem(descriptor, model, "Recentes")
					item.Value = modelID
					item.OwnerProvider = profile.Name
					return item
				}
			}
			item := providerModelPickerItem(descriptor, providermodelcatalog.Model{ID: modelID}, "Recentes")
			item.Value = modelID
			item.OwnerProvider = profile.Name
			return item
		}
	}
	return pickerItem{Group: "Recentes", Label: modelPickerDisplayName(modelID, ""), Value: modelID, OwnerProvider: providerName}
}

func registryModelPickerItem(entry modelregistry.ModelEntry, group string) pickerItem {
	item := pickerItem{
		Group:         group,
		Label:         firstProviderDisplayValue(entry.DisplayName, entry.ID),
		Value:         entry.ID,
		OwnerProvider: string(entry.Provider),
		Window:        entry.ContextLimits.ContextWindow,
		HasTools:      entry.Supports(modelregistry.ModelCapabilityToolCalling),
		HasVision:     entry.Supports(modelregistry.ModelCapabilityVision),
		HasReasoning:  entry.Supports(modelregistry.ModelCapabilityReasoning),
	}
	item.Meta = registryModelPickerMeta(entry)
	if descriptor, ok := providercatalog.Get(string(entry.Provider)); ok {
		applyProviderPickerMeta(&item, descriptor)
	}
	return item
}

func providerModelPickerItem(provider providercatalog.Descriptor, model providermodelcatalog.Model, group string) pickerItem {
	item := pickerItem{
		Group: group,
		Label: modelPickerDisplayName(model.ID, model.Description),
		Value: model.ID,
	}
	item.Meta = providerWizardModelMeta(model.ContextWindow, model.ToolCall, model.Reasoning, model.InputCost, model.OutputCost, model.Tags)
	item.Window = model.ContextWindow
	item.PriceIn = formatPalettePriceUSD(model.InputCost)
	item.PriceOut = formatPalettePriceUSD(model.OutputCost)
	item.HasTools = model.ToolCall
	item.HasReasoning = model.Reasoning
	applyProviderPickerMeta(&item, provider)
	return item
}

func discoveredModelPickerItem(provider providercatalog.Descriptor, model providermodeldiscovery.Model, group string) pickerItem {
	item := pickerItem{
		Group: group,
		Label: modelPickerDisplayName(model.ID, model.Description),
		Value: model.ID,
	}
	item.Meta = providerWizardModelMeta(model.ContextWindow, model.ToolCall, model.Reasoning, model.InputCost, model.OutputCost, model.Tags)
	item.Window = model.ContextWindow
	item.PriceIn = formatPalettePriceUSD(model.InputCost)
	item.PriceOut = formatPalettePriceUSD(model.OutputCost)
	item.HasTools = model.ToolCall
	item.HasReasoning = model.Reasoning
	applyProviderPickerMeta(&item, provider)
	return item
}

func applyProviderPickerMeta(item *pickerItem, provider providercatalog.Descriptor) {
	item.Remote = !provider.Local
	item.Local = provider.Local
	item.Provider = providerPickerTag(provider)
}

func providerPickerTag(provider providercatalog.Descriptor) string {
	if id := strings.TrimSpace(provider.ID); id != "" {
		return id
	}
	return strings.ToLower(strings.TrimSpace(provider.Name))
}

func registryModelPickerMeta(entry modelregistry.ModelEntry) string {
	parts := []string{}
	if ctx := formatContextWindow(entry.ContextLimits.ContextWindow); ctx != "" {
		parts = append(parts, ctx+" ctx")
	}
	if entry.Supports(modelregistry.ModelCapabilityToolCalling) {
		parts = append(parts, "tools")
	}
	if entry.Supports(modelregistry.ModelCapabilityReasoning) {
		parts = append(parts, "reasoning")
	}
	if entry.Supports(modelregistry.ModelCapabilityVision) {
		parts = append(parts, "vision")
	}
	return strings.Join(parts, " · ")
}

func modelPickerDisplayName(id string, description string) string {
	id = strings.TrimSpace(id)
	if id == "" {
		if description = strings.TrimSpace(description); description != "" && !providerWizardGenericModelDescription(description) {
			return description
		}
		return "model"
	}
	name := id
	if slash := strings.LastIndex(name, "/"); slash >= 0 && slash < len(name)-1 {
		name = name[slash+1:]
	}
	name = strings.NewReplacer("-", " ", "_", " ", ":", " ").Replace(name)
	words := strings.Fields(name)
	for index, word := range words {
		words[index] = modelPickerTitleWord(word)
	}
	return strings.Join(words, " ")
}

func modelPickerTitleWord(word string) string {
	if word == "" {
		return ""
	}
	lower := strings.ToLower(word)
	switch lower {
	case "api", "gpt", "glm", "vl":
		return strings.ToUpper(lower)
	default:
		if strings.HasPrefix(lower, "gpt") || strings.HasPrefix(lower, "glm") {
			return strings.ToUpper(lower[:3]) + word[3:]
		}
		return strings.ToUpper(word[:1]) + word[1:]
	}
}

func (m model) activeProviderDescriptor() (providercatalog.Descriptor, bool) {
	return m.descriptorForProfile(m.providerProfile)
}
func providerDescriptorByBaseURL(baseURL string) (providercatalog.Descriptor, bool) {
	normalized := normalizeProviderBaseURL(baseURL)
	if normalized == "" {
		return providercatalog.Descriptor{}, false
	}
	for _, descriptor := range providercatalog.All() {
		if genericProviderCatalogID(descriptor.ID) {
			continue
		}
		if normalizeProviderBaseURL(descriptor.DefaultBaseURL) == normalized {
			return descriptor, true
		}
	}
	return providercatalog.Descriptor{}, false
}

func normalizeProviderBaseURL(baseURL string) string {
	return strings.TrimRight(strings.ToLower(strings.TrimSpace(baseURL)), "/")
}

func genericProviderCatalogID(id string) bool {
	if strings.TrimSpace(id) == "" {
		return false
	}
	descriptor, ok := providercatalog.Get(id)
	return ok && descriptor.CustomBaseURL
}

type modelPickerModelsDiscoveredMsg struct {
	profile string
	models  []providermodeldiscovery.Model
	err     error
}

func (m model) normalizeProfileForProvider(provider providercatalog.Descriptor) config.ProviderProfile {
	profile := m.providerProfile
	canonicalEndpoint := strings.TrimSpace(profile.BaseURL) == "" || profileMatchesProviderBaseURL(profile, provider)
	normalizeIdentity := canonicalEndpoint && (profileMatchesProviderBaseURL(profile, provider) ||
		genericProviderCatalogID(profile.Name) ||
		genericProviderCatalogID(profile.CatalogID) ||
		strings.TrimSpace(profile.Name) == "" ||
		strings.TrimSpace(profile.CatalogID) == "")
	if normalizeIdentity {
		if strings.TrimSpace(profile.Name) == "" || genericProviderCatalogID(profile.Name) {
			profile.Name = provider.ID
		}
		profile.CatalogID = provider.ID
	}
	if strings.TrimSpace(profile.BaseURL) == "" {
		profile.BaseURL = provider.DefaultBaseURL
	}
	if strings.TrimSpace(string(profile.ProviderKind)) == "" {
		profile.ProviderKind = providerWizardProviderKind(provider)
	}
	if strings.TrimSpace(profile.APIFormat) == "" {
		profile.APIFormat = providerWizardAPIFormat(provider)
	}
	if !canonicalEndpoint {
		return profile
	}
	if len(provider.AuthEnvVars) > 0 && (strings.TrimSpace(profile.APIKeyEnv) == "" || normalizeIdentity) {
		profile.APIKeyEnv = provider.AuthEnvVars[0]
	}
	if strings.TrimSpace(profile.APIKey) == "" && strings.TrimSpace(profile.APIKeyEnv) != "" {
		profile.APIKey = strings.TrimSpace(os.Getenv(profile.APIKeyEnv))
	}
	return profile
}

func profileMatchesProviderBaseURL(profile config.ProviderProfile, provider providercatalog.Descriptor) bool {
	baseURL := normalizeProviderBaseURL(profile.BaseURL)
	return baseURL != "" && baseURL == normalizeProviderBaseURL(provider.DefaultBaseURL)
}

func (m model) applyModelPickerModelsDiscovered(msg modelPickerModelsDiscoveredMsg) model {
	m.modelPickerLoading = false
	m.modelPickerLoadingProviderID = ""
	if msg.err != nil || len(msg.models) == 0 {
		return m
	}
	if m.modelPickerLiveByProvider == nil {
		m.modelPickerLiveByProvider = map[string][]providermodeldiscovery.Model{}
	}
	m.modelPickerLiveByProvider[msg.profile] = append([]providermodeldiscovery.Model{}, msg.models...)
	if m.picker != nil && m.picker.kind == pickerModel {
		selected, _ := m.picker.current()
		query := m.picker.query
		effort := m.picker.effort
		searching := m.picker.searching
		m.picker = m.rebuiltModelPicker()
		if m.picker != nil {
			m.picker.query = query
			m.picker.effort = effort
			m.picker.searching = searching
			m.picker.applyQuery()
			m.selectPickerItem(selected)
		}
	}
	return m
}

func (m model) toggleModelFavorite() model {
	if m.picker == nil || m.picker.kind != pickerModel {
		return m
	}
	item, ok := m.picker.current()
	if !ok || strings.TrimSpace(item.Value) == "" {
		return m
	}
	if m.favoriteModels == nil {
		m.favoriteModels = map[string]bool{}
	}
	if m.favoriteModels[item.Value] {
		delete(m.favoriteModels, item.Value)
	} else {
		m.favoriteModels[item.Value] = true
	}
	if err := m.persistFavoriteModels(); err != nil {
		m.transcript = reduceTranscript(m.transcript, transcriptAction{kind: actionAppendError, text: "favorite save error: " + err.Error()})
	}
	query := m.picker.query
	m.picker = m.rebuiltModelPicker()
	if m.picker == nil {
		return m
	}
	m.picker.query = query
	m.picker.applyQuery()
	m.selectPickerItem(item)
	return m
}

func (m model) rebuiltModelPicker() *commandPicker {
	if m.picker != nil && m.picker.panel {
		return m.currentModelPicker()
	}
	return m.newModelPicker()
}

func (m model) persistFavoriteModels() error {
	if strings.TrimSpace(m.userConfigPath) == "" {
		return nil
	}
	_, err := config.SetFavoriteModels(m.userConfigPath, favoriteModelValues(m.favoriteModels))
	return err
}

func (m model) recordRecentModels(pairs ...config.RecentModelEntry) model {
	m, changed := m.updateRecentModels(pairs...)
	if !changed {
		return m
	}
	if path := strings.TrimSpace(m.userConfigPath); path != "" {
		if _, err := config.SetRecentModels(path, m.recentModels); err != nil {
			m.transcript = reduceTranscript(m.transcript, transcriptAction{kind: actionAppendError, text: "recent model save error: " + err.Error()})
		}
	}
	return m
}

func (m model) updateRecentModels(pairs ...config.RecentModelEntry) (model, bool) {
	entries := append([]config.RecentModelEntry{}, m.recentModels...)
	changed := false
	for _, pair := range pairs {
		modelID := strings.TrimSpace(pair.Model)
		if modelID == "" {
			continue
		}
		changed = true
		entries = append([]config.RecentModelEntry{{Provider: strings.TrimSpace(pair.Provider), Model: modelID}}, entries...)
	}
	if !changed {
		return m, false
	}
	m.recentModels = normalizeRecentModelEntries(entries)
	return m, true
}

func normalizeRecentModelEntries(entries []config.RecentModelEntry) []config.RecentModelEntry {
	return config.NormalizeRecentModels(entries)
}

func favoriteModelSet(models []string) map[string]bool {
	if len(models) == 0 {
		return nil
	}
	favorites := map[string]bool{}
	for _, model := range models {
		model = strings.TrimSpace(model)
		if model == "" {
			continue
		}
		favorites[model] = true
	}
	if len(favorites) == 0 {
		return nil
	}
	return favorites
}

func favoriteModelValues(favorites map[string]bool) []string {
	values := make([]string, 0, len(favorites))
	for model, favorite := range favorites {
		model = strings.TrimSpace(model)
		if !favorite || model == "" {
			continue
		}
		values = append(values, model)
	}
	sort.Strings(values)
	return values
}

func (m *model) selectPickerItem(target pickerItem) {
	if m.picker == nil || target.Value == "" {
		return
	}
	for index, item := range m.picker.items {
		if item.Value == target.Value && strings.EqualFold(item.OwnerProvider, target.OwnerProvider) {
			m.picker.selected = index
			return
		}
	}
	m.selectPickerValue(target.Value)
}

func (m *model) selectPickerValue(value string) {
	if m.picker == nil || value == "" {
		return
	}
	for index, item := range m.picker.items {
		if item.Value == value {
			m.picker.selected = index
			return
		}
	}
}

func (m model) newEffortPicker() *commandPicker {
	efforts := m.panelReasoningEfforts()
	items := []pickerItem{{Label: "auto", Value: "auto"}}
	selected := 0
	if m.reasoningEffort == "" {
		selected = 0
	}
	for _, effort := range efforts {
		items = append(items, pickerItem{Label: string(effort), Value: string(effort)})
		if m.reasoningEffort != "" && effort == m.reasoningEffort {
			selected = len(items) - 1
		}
	}
	return &commandPicker{kind: pickerEffort, title: "selecionar nível de raciocínio", items: items, selected: selected}
}

func (m model) newEffortPickerFor(modelID string, preselect string, resume *commandPicker) *commandPicker {
	efforts := m.panelReasoningEffortsFor(modelID)
	ordered := orderAcceptedEfforts(efforts)
	items := []pickerItem{{Label: effortDisplayLabel("auto"), Value: "auto"}}
	for _, effort := range ordered {
		items = append(items, pickerItem{Label: effortDisplayLabel(string(effort)), Value: string(effort)})
	}
	selected := 0
	for index, item := range items {
		if item.Value == strings.ToLower(strings.TrimSpace(preselect)) && (item.Value == "auto" || reasoningEffortAllowed(efforts, modelregistry.ReasoningEffort(item.Value))) {
			selected = index
		}
	}
	return &commandPicker{kind: pickerEffort, title: "Nível", items: items, allItems: append([]pickerItem{}, items...), selected: selected, resume: resume, effortModel: modelID}
}

func (m model) newStylePicker() *commandPicker {
	items := []pickerItem{
		{Label: "Equilibrado", Value: "balanced", Detail: "respostas diretas com o contexto essencial"},
		{Label: "Conciso", Value: "concise", Detail: "vai direto ao resultado, sem rodeios"},
		{Label: "Explicativo", Value: "explanatory", Detail: "explica o raciocínio, as trocas e o contexto"},
		{Label: "Revisão", Value: "review", Detail: "olhar crítico: riscos, premissas e evidências"},
	}
	selected := 0
	for index, item := range items {
		if item.Value == m.responseStyle {
			selected = index
			break
		}
	}
	return &commandPicker{kind: pickerStyle, title: "Escolher estilo", items: items, allItems: append([]pickerItem{}, items...), selected: selected}
}

func (m model) newThemePicker() *commandPicker {
	items := make([]pickerItem, 0, len(themeModes))
	selected := 0
	for _, name := range themeModes {
		item := pickerItem{Label: name, Value: name}
		if name == string(themeSystem) {
			item.Label = "Sistema"
		} else if entry, ok := lookupTheme(name); ok {
			item.Label = entry.Label
		}
		items = append(items, item)
		if name == string(m.themeMode) {
			selected = len(items) - 1
		}
	}
	return &commandPicker{kind: pickerTheme, title: "Escolher tema", items: items, allItems: append([]pickerItem{}, items...), selected: selected}
}

func (m model) pickerMoved(delta int) (model, tea.Cmd) {
	if m.picker == nil {
		return m, nil
	}
	m.picker.move(delta)
	if m.picker.kind == pickerModel {
		m.picker.effort = ""
	}
	return m, nil
}

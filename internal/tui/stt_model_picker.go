package tui

import (
	"context"
	"fmt"
	"net/http"
	"path/filepath"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/quebragalho-dev/quebragalho-cli/internal/config"
	"github.com/quebragalho-dev/quebragalho-cli/internal/dictation"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providercatalog"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providermodelcatalog"
)

const sttValueSep = ":"

var baselineSTTModels = map[string][]string{
	string(config.STTProviderGroq):   {"whisper-large-v3-turbo", "whisper-large-v3", "distil-whisper-large-v3-en"},
	string(config.STTProviderOpenAI): {"whisper-1", "gpt-4o-transcribe", "gpt-4o-mini-transcribe"},
}

func (m model) newSTTModelPicker() *commandPicker {
	current := m.dictation.cfg
	var items []pickerItem

	localMeta := "motor offline sherpa-onnx"
	if current.STTProvider() == config.STTProviderLocal {
		localMeta = "atual · " + localMeta
	}
	items = append(items, pickerItem{
		Group: "Local",
		Label: "Local (sherpa-onnx)",
		Value: string(config.STTProviderLocal) + sttValueSep,
		Meta:  localMeta,
	})

	for _, prov := range []string{string(config.STTProviderGroq), string(config.STTProviderOpenAI)} {
		group := titleCase(prov)
		for _, id := range sttModelsForProvider(prov) {
			meta := ""
			if current.STTProvider() == config.STTProviderKind(prov) && current.Model == id {
				meta = "atual"
			}
			items = append(items, pickerItem{
				Group: group,
				Label: id,
				Value: prov + sttValueSep + id,
				Meta:  meta,
			})
		}
	}
	if len(items) == 0 {
		return nil
	}
	return &commandPicker{
		kind:     pickerSTTModel,
		title:    "Escolher modelo de ditado (fala para texto)",
		items:    items,
		allItems: append([]pickerItem{}, items...),
	}
}

func sttModelsForProvider(provider string) []string {
	seen := map[string]bool{}
	var out []string
	for _, id := range baselineSTTModels[provider] {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	if descriptor, ok := providercatalog.Get(provider); ok {
		for _, model := range providermodelcatalog.Models(descriptor) {
			id := strings.TrimSpace(model.ID)
			if id == "" || seen[id] || !providermodelcatalog.IsSTTModel(model) {
				continue
			}
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

func (m model) openSTTModelPicker() (model, tea.Cmd) {
	picker := m.newSTTModelPicker()
	if picker == nil {
		return m, nil
	}
	m.picker = picker
	m.clearSuggestions()
	return m, nil
}

func (m model) maybeOpenSTTDownloadPicker(value string) (model, tea.Cmd, bool) {
	provider, _, _ := strings.Cut(value, sttValueSep)
	if config.STTProviderKind(provider) != config.STTProviderLocal {
		return m, nil, false
	}
	if m.dictation.downloadRoot == "" || !dictation.AutoDownloadSupported() {
		return m, nil, false
	}
	m.clearSuggestions()
	if len(m.dictation.browseVariants) > 0 {
		m.picker = newSTTDownloadPickerFrom(m.dictation.browseVariants, false, m.dictation.downloadRoot, m.engineDownloaded(), m.dictation.cfg.LocalModelPath, m.dictation.lang)
		return m, nil, true
	}
	m.dictation.browseLoading = true
	m.picker = newSTTDownloadLoadingPicker()
	return m, fetchSTTModelsCmd(), true
}

func newSTTDownloadLoadingPicker() *commandPicker {
	return &commandPicker{
		kind:    pickerSTTDownload,
		title:   "Baixar um modelo de ditado local — carregando…",
		loading: true,
	}
}

type sttModelsFetchedMsg struct {
	variants []dictation.ModelVariant
	err      error
}

func fetchSTTModelsCmd() tea.Cmd {
	return func() tea.Msg {
		client := &http.Client{Timeout: 30 * time.Second}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		variants, err := dictation.ListModels(ctx, client, "")
		return sttModelsFetchedMsg{variants: variants, err: err}
	}
}

func (m model) handleSTTModelsFetched(msg sttModelsFetchedMsg) model {
	m.dictation.browseLoading = false
	if msg.err == nil && len(msg.variants) > 0 {
		m.dictation.browseVariants = msg.variants
	}
	if m.picker == nil || m.picker.kind != pickerSTTDownload {
		return m
	}
	variants := m.dictation.browseVariants
	if len(variants) == 0 {
		variants = dictation.ModelVariants()
	}
	query := m.picker.query
	selectedValue := ""
	if item, ok := m.picker.current(); ok {
		selectedValue = item.Value
	}
	m.picker = newSTTDownloadPickerFrom(variants, false, m.dictation.downloadRoot, m.engineDownloaded(), m.dictation.cfg.LocalModelPath, m.dictation.lang)
	m.picker.query = query
	m.picker.applyQuery()
	m.selectPickerValue(selectedValue)
	return m
}

func (m model) handleSTTModelSelection(value string) (model, string) {
	provider, modelID, _ := strings.Cut(value, sttValueSep)
	kind := config.STTProviderKind(provider)

	if kind == config.STTProviderLocal {
		m.dictation.cfg.Provider = kind
		if _, err := config.SetSTTProvider(m.userConfigPath, kind); err != nil {
			return m, "Não foi possível salvar o provedor de ditado: " + err.Error()
		}
		hint := "Ditado configurado para o motor local sherpa-onnx."
		if strings.TrimSpace(m.dictation.cfg.LocalModelPath) == "" {
			hint += " Configure stt.localModelPath para uma pasta de modelo ou escolha um provedor de nuvem em /stt-model."
		} else {
			hint += " Rode /voice; " + voiceCaptureUsage + "."
		}
		return m, hint
	}

	if m.dictation.saveKey == nil {
		m.dictation.cfg.Provider = kind
		m.dictation.cfg.Model = modelID
		if _, err := config.SetSTTModel(m.userConfigPath, kind, modelID); err != nil {
			return m, "Não foi possível salvar o modelo de ditado: " + err.Error()
		}
		return m, "Modelo de ditado configurado para " + titleCase(provider) + " " + modelID + "."
	}
	hasKey := m.dictation.keyAvailable != nil && m.dictation.keyAvailable(provider)
	return m.openSTTKeyPrompt(provider, value, hasKey), ""
}

func (m model) voiceSetupPickerOpen() bool {
	if m.picker == nil || m.picker.kind != pickerSTTDownload {
		return false
	}
	return m.picker.voiceFirstUse || m.dictation.voiceAfterSetup
}

const (
	voiceFirstUseChoose = "voice:choose-model"
	voiceFirstUseLater  = "voice:not-now"
)

const voiceFirstUseHeader = "Para ditar, o QG baixa uma vez o reconhecimento de fala. Ele roda no seu\ncomputador: sua voz não é enviada a lugar nenhum."

func newVoiceFirstUsePicker(v dictation.ModelVariant, downloadRoot string, engineHave bool) *commandPicker {
	row1Label := fmt.Sprintf("Baixar agora — %s (%d MB)", v.Label, v.Bytes>>20+engineHaveBytes(engineHave))
	if dictation.ModelDownloaded(downloadRoot, v.DirName) && engineHave {
		row1Label = fmt.Sprintf("Usar %s (já baixado)", v.Label)
	}
	items := []pickerItem{
		{Label: row1Label, Value: v.ID, Meta: v.Description},
		{Label: "Escolher outro modelo…", Value: voiceFirstUseChoose},
		{Label: "Agora não", Value: voiceFirstUseLater},
	}
	return &commandPicker{
		kind:          pickerSTTDownload,
		title:         "Ditado por voz",
		header:        voiceFirstUseHeader,
		voiceFirstUse: true,
		items:         items,
		allItems:      append([]pickerItem{}, items...),
	}
}

func engineHaveBytes(engineHave bool) int64 {
	if engineHave {
		return 0
	}
	return engineDownloadBytes >> 20
}

func (m model) openVoiceFirstUsePanel() (model, tea.Cmd) {
	if lang := strings.TrimSpace(m.dictation.lang); lang != "" {
		if variant, ok := dictation.DefaultVariantFor(lang); ok {
			m.dictation.voiceAfterSetup = true
			m.picker = newVoiceFirstUsePicker(variant, m.dictation.downloadRoot, m.engineDownloaded())
			m.clearSuggestions()
			return m, nil
		}
	}
	m.dictation.voiceAfterSetup = true
	next, cmd, opened := m.maybeOpenSTTDownloadPicker(string(config.STTProviderLocal) + sttValueSep)
	if !opened {
		return m.appendSystemNotice("Não foi possível abrir a lista de modelos de ditado."), nil
	}
	next = next.showTransientNoticeInline("Escolha um modelo de ditado. O modo de voz liga sozinho quando ele estiver pronto.", transientNoticeInfo)
	return next, cmd
}

func (m model) engineDownloaded() bool {
	return dictation.EngineDownloaded(m.dictation.downloadRoot, m.dictation.cfg.EngineVersion)
}

func newSTTDownloadPickerFrom(variants []dictation.ModelVariant, loading bool, downloadRoot string, engineHave bool, currentPath string, lang string) *commandPicker {
	isCurrent := func(v dictation.ModelVariant) bool {
		return currentPath != "" && v.DirName != "" && filepath.Base(currentPath) == v.DirName
	}
	sorted := append([]dictation.ModelVariant(nil), variants...)
	installed := func(v dictation.ModelVariant) bool {
		return dictation.ModelDownloaded(downloadRoot, v.DirName)
	}
	sort.SliceStable(sorted, func(i, j int) bool {
		a, b := sorted[i], sorted[j]
		if a.Recommended != b.Recommended {
			return a.Recommended
		}
		if ra, rb := dictation.LanguageRank(a, lang), dictation.LanguageRank(b, lang); ra != rb {
			return ra < rb
		}
		if ia, ib := installed(a), installed(b); ia != ib {
			return ia
		}
		return a.Bytes < b.Bytes
	})
	var items []pickerItem
	for _, v := range sorted {
		label := v.Label
		if v.Recommended {
			label = "★ " + label
		}
		totalMB := v.Bytes >> 20
		if !engineHave {
			totalMB += engineDownloadBytes >> 20
		}
		tag := "Em lote"
		if v.Streaming {
			tag = "Ao vivo"
		}
		parts := []string{tag}
		if v.Description != "" {
			parts = append(parts, v.Description)
		}
		parts = append(parts, fmt.Sprintf("%d MB", totalMB))
		switch {
		case isCurrent(v):
			parts = append(parts, "● atual")
		case installed(v):
			parts = append(parts, "✓ baixado")
		}
		items = append(items, pickerItem{
			Label: label,
			Value: v.ID,
			Meta:  strings.Join(parts, " · "),
		})
	}
	title := "Baixar um modelo de ditado local"
	if loading {
		title = "Baixar um modelo de ditado local — carregando a lista completa…"
	}
	return &commandPicker{
		kind:     pickerSTTDownload,
		title:    title,
		items:    items,
		allItems: append([]pickerItem{}, items...),
	}
}

const engineDownloadBytes = 23 << 20

func (m model) handleSTTDownloadSelection(value string) (model, tea.Cmd) {
	switch value {
	case voiceFirstUseLater:
		m.dictation.voiceAfterSetup = false
		return m, nil
	case voiceFirstUseChoose:
		if next, cmd, opened := m.maybeOpenSTTDownloadPicker(string(config.STTProviderLocal) + sttValueSep); opened {
			return next, cmd
		}
		return m.appendSystemNotice("Não foi possível abrir a lista de modelos de ditado."), nil
	}
	if v, ok := sttVariantByID(m.sttDownloadVariants(), value); ok {
		return m.applyVoiceVariant(v)
	}
	if v, ok := sttVariantByID(dictation.ModelVariants(), value); ok {
		return m.applyVoiceVariant(v)
	}
	return m, nil
}

func sttVariantByID(variants []dictation.ModelVariant, id string) (dictation.ModelVariant, bool) {
	for _, v := range variants {
		if v.ID == id {
			return v, true
		}
	}
	return dictation.ModelVariant{}, false
}

func (m model) applyVoiceVariant(v dictation.ModelVariant) (model, tea.Cmd) {
	if m.engineDownloaded() && dictation.ModelDownloaded(m.dictation.downloadRoot, v.DirName) {
		return m.applyInstalledModel(v)
	}
	return m.startVariantDownload(v)
}

func (m model) applyInstalledModel(v dictation.ModelVariant) (model, tea.Cmd) {
	comp, err := dictation.EnsureLocalEngine(context.Background(), dictation.DownloadOptions{
		DestRoot:          m.dictation.downloadRoot,
		EngineVersion:     m.dictation.cfg.EngineVersion,
		ModelAssetName:    v.AssetName,
		ModelPinnedDigest: v.Digest,
		ModelDirName:      v.DirName,
		ModelLabel:        v.Label,
	})
	if err != nil {
		return m.startVariantDownload(v)
	}
	m, aerr := m.applyEngineComponents(comp)
	if aerr != nil {
		return m.appendSystemNotice("Não foi possível salvar a configuração: " + aerr.Error()), nil
	}
	if m.dictation.voiceAfterSetup {
		m.dictation.voiceAfterSetup = false
		return m.enableVoiceMode(v.Label + " pronto. ")
	}
	return m.showTransientNoticeInline(v.Label+" está pronto. Rode /voice para começar a ditar.", transientNoticeSuccess), nil
}

func (m model) sttDownloadVariants() []dictation.ModelVariant {
	if len(m.dictation.browseVariants) > 0 {
		return m.dictation.browseVariants
	}
	return dictation.ModelVariants()
}

func titleCase(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

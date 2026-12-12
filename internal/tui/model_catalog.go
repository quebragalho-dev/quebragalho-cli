package tui

import (
	"fmt"
	"sort"
	"strings"

	"github.com/quebragalho-dev/quebragalho-cli/internal/modelregistry"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providermodeldiscovery"
)

func (m model) modelListText() string {
	registry := m.modelCatalog
	activeID := activeModelID(registry, m.modelName)
	models := registry.List(modelregistry.ListOptions{})
	qgModels := make([]modelregistry.ModelEntry, 0, len(models))
	for _, entry := range models {
		if !entry.ConversationUsable() {
			continue
		}
		if entry.Provider == modelregistry.ProviderQG {
			qgModels = append(qgModels, entry)
		}
	}
	models = qgModels
	sort.SliceStable(models, func(i, j int) bool {
		return models[i].ID < models[j].ID
	})
	modelLines := []string{}
	for _, model := range models {
		marker := " "
		if activeID != "" && model.ID == activeID {
			marker = "*"
		}
		modelLines = append(modelLines, fmt.Sprintf("%s %s (%s) - %s", marker, model.ID, model.Provider, model.DisplayName))
	}
	sections := []commandSection{
		{
			Title: "Ativo",
			Lines: []string{
				"Modelo ativo: " + displayValue(m.modelName, "nenhum"),
				"provedor: " + displayValue(m.providerName, "nenhum"),
				"nível: " + effortDisplayLabel(m.effortDisplay()),
			},
		},
		{
			Title: "Modelos disponíveis:",
			Lines: modelLines,
		},
	}
	hints := []string{"use /model <id> para trocar o modelo desta sessão"}
	otherLines := []string{}
	for _, item := range m.secondaryModelPickerItems() {
		otherLines = append(otherLines, "  "+item.OwnerProvider+"/"+item.Value+" - "+item.Group)
	}
	if len(otherLines) > 0 {
		sections = append(sections, commandSection{Title: "Outros provedores conectados:", Lines: otherLines})
		hints = append(hints, "use /model <provedor>/<id> para trocar de provedor")
	}
	return renderCommandOutput(commandOutput{
		Title:    "Modelos",
		Status:   commandStatusOK,
		Sections: sections,
		Hints:    hints,
	})
}

func (m model) modelContextWindow(modelName string) int {
	trimmed := strings.TrimSpace(modelName)
	if trimmed == "" {
		return 0
	}
	if entry, ok := m.modelCatalog.Resolve(trimmed); ok && entry.ContextLimits.ContextWindow > 0 {
		return entry.ContextLimits.ContextWindow
	}
	if window := discoveredContextWindow(m.discoveredModelsForActiveProvider(), trimmed); window > 0 {
		return window
	}
	for _, models := range m.modelPickerLiveByProvider {
		if window := discoveredContextWindow(models, trimmed); window > 0 {
			return window
		}
	}
	return 0
}

func discoveredContextWindow(models []providermodeldiscovery.Model, name string) int {
	for _, dm := range models {
		if strings.EqualFold(strings.TrimSpace(dm.ID), name) && dm.ContextWindow > 0 {
			return dm.ContextWindow
		}
	}
	return 0
}

func activeModelID(registry modelregistry.Registry, modelName string) string {
	modelName = strings.TrimSpace(modelName)
	if modelName == "" {
		return ""
	}
	if model, ok := registry.Get(modelName); ok {
		return model.ID
	}
	return strings.ToLower(modelName)
}

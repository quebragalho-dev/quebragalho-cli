package modelregistry

import "strings"

func (registry Registry) UpgradeTarget(id string) (ModelEntry, bool) {
	source, ok := registry.Resolve(id)
	if !ok {
		return ModelEntry{}, false
	}
	targetID := strings.TrimSpace(source.UpgradeTargetID)
	if targetID == "" {
		return ModelEntry{}, false
	}
	target, ok := registry.Resolve(targetID)
	if !ok {
		return ModelEntry{}, false
	}
	if target.Status == ModelStatusDeprecated {
		return ModelEntry{}, false
	}
	return target, true
}

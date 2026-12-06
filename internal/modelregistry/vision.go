package modelregistry

import "strings"

func SupportsVision(registry Registry, modelID string) bool {
	if registry.SupportsCapability(modelID, ModelCapabilityVision) {
		return true
	}
	if _, known := registry.Get(modelID); known {
		return false
	}
	return VisionCapableByName(modelID)
}

func VisionCapableByName(modelID string) bool {
	id := strings.ToLower(strings.TrimSpace(modelID))
	if slash := strings.LastIndexByte(id, '/'); slash >= 0 {
		id = id[slash+1:]
	}
	switch {
	case strings.Contains(id, "gemini"):
		return true
	case strings.Contains(id, "claude-3"), strings.Contains(id, "claude-4"),
		strings.Contains(id, "claude-opus"), strings.Contains(id, "claude-sonnet"),
		strings.Contains(id, "claude-haiku"):
		return true
	case strings.Contains(id, "gpt-4o"), strings.Contains(id, "gpt-4.1"),
		strings.Contains(id, "gpt-4-turbo"), strings.Contains(id, "gpt-4-vision"),
		strings.Contains(id, "gpt-5"):
		return true
	case id == "o1" || id == "o3" || strings.HasPrefix(id, "o1-") ||
		strings.HasPrefix(id, "o3-") || strings.HasPrefix(id, "o4-"):
		return true
	case strings.Contains(id, "grok-4"),
		strings.Contains(id, "grok") && mentionsVision(id):
		return true
	case strings.Contains(id, "kimi-k2"):
		return true
	case strings.Contains(id, "qwen2-vl"), strings.Contains(id, "qwen2.5-vl"),
		strings.Contains(id, "qwen-vl"), strings.Contains(id, "qwenvl"):
		return true
	case strings.Contains(id, "minimax-m3"):
		return true
	case strings.Contains(id, "llava"), strings.Contains(id, "pixtral"),
		strings.Contains(id, "internvl"), strings.Contains(id, "minicpm-v"),
		strings.Contains(id, "moondream"), strings.Contains(id, "bakllava"),
		strings.Contains(id, "-vl"), strings.Contains(id, "vl-"),
		mentionsVision(id):
		return true
	default:
		return false
	}
}

func mentionsVision(id string) bool {
	if !strings.Contains(id, "vision") {
		return false
	}
	switch {
	case strings.Contains(id, "vision-less"), strings.Contains(id, "visionless"),
		strings.Contains(id, "no-vision"), strings.Contains(id, "non-vision"),
		strings.Contains(id, "novision"), strings.Contains(id, "nonvision"):
		return false
	}
	return true
}

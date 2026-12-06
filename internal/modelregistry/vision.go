package modelregistry

import "strings"

type VisionEvidence struct {
	Vision          *bool
	InputModalities []string
}

func SupportsVision(registry Registry, modelID string) bool {
	return SupportsVisionWithEvidence(registry, modelID, VisionEvidence{})
}

func SupportsVisionWithEvidence(registry Registry, modelID string, evidence VisionEvidence) bool {
	if evidence.Vision != nil {
		return *evidence.Vision
	}
	if len(evidence.InputModalities) > 0 {
		for _, modality := range evidence.InputModalities {
			if strings.EqualFold(strings.TrimSpace(modality), "image") {
				return true
			}
		}
		return false
	}
	if entry, known := registry.Resolve(modelID); known {
		return entry.Supports(ModelCapabilityVision)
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

package providermodelcatalog

import "strings"

func IsKnownNonCodingModelID(id string) bool {
	normalized := strings.ToLower(strings.TrimSpace(id))
	if normalized == "" {
		return false
	}
	for _, term := range []string{
		"audio", "dall-e", "deep-research", "embedding", "image",
		"moderation", "realtime", "rerank", "sora", "speech",
		"transcribe", "translate", "tts", "whisper",
	} {
		if strings.Contains(normalized, term) {
			return true
		}
	}
	return false
}

func LooksLikeCodingModelID(id string) bool {
	normalized := strings.ToLower(strings.TrimSpace(id))
	if normalized == "" || IsKnownNonCodingModelID(normalized) {
		return false
	}
	for _, prefix := range []string{"o1", "o3", "o4", "o5"} {
		if normalized == prefix || strings.HasPrefix(normalized, prefix+"-") {
			return true
		}
	}
	for _, term := range []string{
		"gpt", "claude", "sonnet", "opus", "haiku", "gemini", "gemma",
		"llama", "qwen", "deepseek", "kimi", "moonshot", "minimax",
		"mistral", "codestral", "devstral", "magistral", "ministral",
		"grok", "glm", "command", "nemotron", "mixtral", "coder",
		"code", "chat", "instruct", "reasoner", "reasoning", "mimo",
		"hy3", "tencent", "maverick", "scout",
	} {
		if strings.Contains(normalized, term) {
			return true
		}
	}
	return false
}

func IsSTTModel(model Model) bool {
	audioIn := containsFold(model.InputModalities, "audio")
	audioOut := containsFold(model.OutputModalities, "audio")
	textOut := containsFold(model.OutputModalities, "text")

	if audioOut {
		return false
	}
	if audioIn && (textOut || len(model.OutputModalities) == 0) {
		return true
	}
	if len(model.InputModalities) > 0 && !audioIn {
		return false
	}
	return IsSTTModelID(model.ID)
}

func IsSTTModelID(id string) bool {
	normalized := strings.ToLower(strings.TrimSpace(id))
	if normalized == "" {
		return false
	}
	for _, tts := range []string{"tts", "text-to-speech"} {
		if strings.Contains(normalized, tts) {
			return false
		}
	}
	for _, term := range []string{
		"whisper", "transcribe", "transcription",
		"scribe", "parakeet", "canary", "moonshine",
		"sense-voice", "sensevoice", "wav2vec", "conformer",
	} {
		if strings.Contains(normalized, term) {
			return true
		}
	}
	return false
}

func containsFold(values []string, want string) bool {
	for _, value := range values {
		if strings.EqualFold(strings.TrimSpace(value), want) {
			return true
		}
	}
	return false
}

package tui

import (
	"strings"

	"github.com/quebragalho-dev/quebragalho-cli/internal/qgaccount"
	"github.com/quebragalho-dev/quebragalho-cli/internal/tools"
)

func mediaCaptionFromMeta(meta map[string]string) (string, bool) {
	path := strings.TrimSpace(meta[tools.MediaPathMetaKey])
	if path == "" {
		return "", false
	}
	path = strings.ReplaceAll(path, "\n", " ")
	var caption strings.Builder
	caption.WriteString("Imagem salva em ")
	caption.WriteString(path)
	if model := strings.TrimSpace(meta[tools.MediaModelMetaKey]); model != "" {
		caption.WriteString(" · modelo ")
		caption.WriteString(strings.ReplaceAll(model, "\n", " "))
	}
	if cost := mediaCostText(meta); cost != "" {
		caption.WriteString(" · custo ")
		caption.WriteString(cost)
	}
	return caption.String(), true
}

func mediaCostText(meta map[string]string) string {
	brl := strings.TrimSpace(meta[tools.MediaCostBRLMetaKey])
	if brl == "" {
		return ""
	}
	formatted, err := qgaccount.FormatBRL(brl)
	if err != nil {
		return ""
	}
	return formatted
}

func withMediaCaption(toolName, detail string, meta map[string]string) string {
	if toolName != tools.GenerateImageToolName {
		return detail
	}
	caption, ok := mediaCaptionFromMeta(meta)
	if !ok {
		return detail
	}
	if detail == caption || strings.HasPrefix(detail, caption+"\n") {
		return detail
	}
	if strings.TrimSpace(detail) == "" {
		return caption
	}
	return caption + "\n" + detail
}

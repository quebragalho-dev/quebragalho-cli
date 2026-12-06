package tui

import (
	"strings"
	"testing"

	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
)

func TestVisionDropWarning(t *testing.T) {
	if got := (model{}).visionDropWarning(); got != "" {
		t.Fatalf("no images should give no warning, got %q", got)
	}

	withImg := model{pendingImages: make([]qgruntime.ImageBlock, 2)}
	warn := withImg.visionDropWarning()
	if !strings.Contains(warn, "descartadas") || !strings.Contains(warn, "2 imagem(ns)") {
		t.Fatalf("expected a drop warning naming the count, got %q", warn)
	}
}

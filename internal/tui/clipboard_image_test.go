package tui

import (
	"context"
	"testing"

	"github.com/quebragalho-dev/quebragalho-cli/internal/providermodeldiscovery"
)

func TestClipboardImageMsgAttachesImage(t *testing.T) {
	m := newModel(context.Background(), Options{ModelName: "muse-spark-1.3-contributor"})
	pngData := []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a} // PNG header
	updated, _ := m.attachClipboardImage(pngData, "image/png")
	m2 := updated
	if len(m2.pendingImages) != 1 {
		t.Fatalf("expected 1 pending image, got %d", len(m2.pendingImages))
	}
	if m2.pendingImages[0].MediaType != "image/png" {
		t.Errorf("mediaType = %q, want image/png", m2.pendingImages[0].MediaType)
	}
	if len(m2.pendingImageLabels) != 1 || m2.pendingImageLabels[0] != "clipboard" {
		t.Errorf("expected label 'clipboard', got %v", m2.pendingImageLabels)
	}
}

func TestClipboardImageAPIVisionCapabilityAllowsPaste(t *testing.T) {
	info := decodeTestAPIModel(t, `{"id":"minimax-m4","capabilities":{"tools":true,"vision":true,"reasoning":true},"input_modalities":null}`)
	m := newModel(context.Background(), Options{ModelName: "minimax-m4", ProviderName: "qg"})
	m.modelPickerLiveByProvider = map[string][]providermodeldiscovery.Model{
		"qg": {{ID: "minimax-m4", APIModel: info}},
	}

	updated, _ := m.attachClipboardImage([]byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a}, "image/png")
	got := updated
	defer got.discardPendingImageTemps()
	if len(got.pendingImages) != 1 {
		t.Fatalf("API vision=true should accept pasted image, got %d pending", len(got.pendingImages))
	}
}

func TestClipboardImageAPIVisionFalseRefusesPaste(t *testing.T) {
	info := decodeTestAPIModel(t, `{"id":"gpt-5-api-text","capabilities":{"tools":true,"vision":false,"reasoning":true},"input_modalities":null}`)
	m := newModel(context.Background(), Options{ModelName: "gpt-5-api-text", ProviderName: "qg"})
	m.modelPickerLiveByProvider = map[string][]providermodeldiscovery.Model{
		"qg": {{ID: "gpt-5-api-text", APIModel: info}},
	}

	updated, _ := m.attachClipboardImage([]byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a}, "image/png")
	got := updated
	if len(got.pendingImages) != 0 {
		t.Fatalf("API vision=false should refuse pasted image, got %d pending", len(got.pendingImages))
	}
}

func TestClipboardImageVisionGateRefuses(t *testing.T) {
	m := newModel(context.Background(), Options{ModelName: "deepseek-v4-pro"})
	pngData := []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a}
	updated, _ := m.attachClipboardImage(pngData, "image/png")
	m2 := updated
	if len(m2.pendingImages) != 0 {
		t.Fatalf("expected 0 pending images on non-vision model, got %d", len(m2.pendingImages))
	}
}

func TestClipboardImageTooLargeRefuses(t *testing.T) {
	m := newModel(context.Background(), Options{ModelName: "muse-spark-1.3-contributor"})
	largeData := make([]byte, 11*1024*1024) // 11 MiB > 10 MiB cap
	updated, _ := m.attachClipboardImage(largeData, "image/png")
	m2 := updated
	if len(m2.pendingImages) != 0 {
		t.Fatalf("expected 0 pending images for oversize clipboard image, got %d", len(m2.pendingImages))
	}
}

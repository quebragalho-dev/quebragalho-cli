package tui

import (
	"testing"

	"github.com/quebragalho-dev/quebragalho-cli/internal/config"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providercatalog"
)

func TestLegacyAdHocDescriptorAPIFormatFallback(t *testing.T) {
	empty := providercatalog.Descriptor{ID: "custom-x"}
	if got := providerWizardAPIFormat(empty); got != "" {
		t.Fatalf("providerWizardAPIFormat(empty transport, no formats) = %q, want empty", got)
	}
	withFormats := providercatalog.Descriptor{
		ID:                  "custom-x",
		SupportedAPIFormats: []providercatalog.APIFormat{"first-format", "second-format"},
	}
	if got := providerWizardAPIFormat(withFormats); got != "first-format" {
		t.Fatalf("providerWizardAPIFormat(empty transport, with formats) = %q, want first-format", got)
	}
	openaiCompat := providercatalog.Descriptor{
		ID:                  "custom-x",
		Transport:           providercatalog.TransportOpenAICompatible,
		SupportedAPIFormats: []providercatalog.APIFormat{"first-format"},
	}
	if got := providerWizardAPIFormat(openaiCompat); got != string(providercatalog.APIFormatOpenAIChatCompletions) {
		t.Fatalf("providerWizardAPIFormat(openai-compatible) = %q, want chat-completions", got)
	}
}

func TestLegacyAdHocDescriptorKindDefault(t *testing.T) {
	if got := providerWizardProviderKind(providercatalog.Descriptor{ID: "custom-x"}); got != "" {
		t.Fatalf("providerWizardProviderKind(empty transport) = %q, want empty", got)
	}
	qg, err := providercatalog.Require(providercatalog.QGID)
	if err != nil {
		t.Fatalf("Require(qg) = %v", err)
	}
	if got := providerWizardProviderKind(qg); got != config.ProviderKindOpenAICompatible {
		t.Fatalf("providerWizardProviderKind(qg) = %q, want openai-compatible", got)
	}
}

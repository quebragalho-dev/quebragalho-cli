package modelregistry

import "testing"

func TestSupportsVision(t *testing.T) {
	registry, err := DefaultRegistry()
	if err != nil {
		t.Fatalf("DefaultRegistry returned error: %v", err)
	}

	nonVision := validModelEntry()
	nonVision.ID = "no-vision-model"
	nonVision.APIModel = "no-vision-model"
	nonVision.Aliases = []string{"openai:no-vision-model"}
	nonVision.Capabilities = ModelCapabilities{ModelCapabilityChat}
	if nonVision.Supports(ModelCapabilityVision) {
		t.Fatal("test fixture should not advertise vision")
	}
	nonVisionRegistry, err := NewRegistry([]ModelEntry{nonVision})
	if err != nil {
		t.Fatalf("NewRegistry returned error: %v", err)
	}

	cases := []struct {
		name     string
		registry Registry
		modelID  string
		want     bool
	}{
		{name: "vision model is supported", registry: registry, modelID: "gemini-2.5-pro", want: true},
		{name: "vision model resolves via alias", registry: registry, modelID: "gemini-pro", want: true},
		{name: "non-vision model is not supported", registry: nonVisionRegistry, modelID: "no-vision-model", want: false},
		{name: "unknown model is not supported", registry: registry, modelID: "totally-made-up-model", want: false},
		{name: "empty model id is not supported", registry: registry, modelID: "", want: false},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := SupportsVision(testCase.registry, testCase.modelID); got != testCase.want {
				t.Fatalf("SupportsVision(%q) = %v, want %v", testCase.modelID, got, testCase.want)
			}
		})
	}
}

func TestSupportsVisionWithEvidence(t *testing.T) {
	textOnly := validModelEntry()
	textOnly.ID = "text-only-fixture"
	textOnly.APIModel = "text-only-fixture"
	textOnly.Aliases = []string{"text-only-fixture"}
	textOnly.Capabilities = ModelCapabilities{ModelCapabilityChat}
	visionModel := validModelEntry()
	visionModel.ID = "vision-fixture"
	visionModel.APIModel = "vision-fixture"
	visionModel.Aliases = []string{"vision-fixture"}
	visionModel.Capabilities = ModelCapabilities{ModelCapabilityChat, ModelCapabilityVision}
	registry, err := NewRegistry([]ModelEntry{textOnly, visionModel})
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	trueValue := true
	falseValue := false
	cases := []struct {
		name     string
		modelID  string
		evidence VisionEvidence
		want     bool
	}{
		{name: "API vision true overrides text-only catalog", modelID: "text-only-fixture", evidence: VisionEvidence{Vision: &trueValue}, want: true},
		{name: "API vision false overrides vision catalog", modelID: "vision-fixture", evidence: VisionEvidence{Vision: &falseValue}, want: false},
		{name: "API vision false overrides name heuristic", modelID: "gpt-5-unknown", evidence: VisionEvidence{Vision: &falseValue}, want: false},
		{name: "image input modality allows unknown model", modelID: "unknown-api-model", evidence: VisionEvidence{InputModalities: []string{"text", " Image "}}, want: true},
		{name: "text-only input modality overrides name heuristic", modelID: "gpt-5-unknown", evidence: VisionEvidence{InputModalities: []string{"text"}}, want: false},
		{name: "no API evidence uses catalog", modelID: "vision-fixture", want: true},
		{name: "no API evidence uses name heuristic", modelID: "minimax-m3", want: true},
		{name: "no API evidence rejects unknown text model", modelID: "totally-unknown", want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := SupportsVisionWithEvidence(registry, tc.modelID, tc.evidence); got != tc.want {
				t.Fatalf("SupportsVisionWithEvidence(%q) = %v, want %v", tc.modelID, got, tc.want)
			}
		})
	}
}

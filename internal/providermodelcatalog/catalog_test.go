package providermodelcatalog

import (
	"strings"
	"testing"

	"github.com/quebragalho-dev/quebragalho-cli/internal/providercatalog"
)

func TestModelsDoNotAliasMutableCatalogState(t *testing.T) {
	descriptor, ok := providercatalog.Get("qg")
	if !ok {
		t.Fatal("qg missing from catalog")
	}
	first := Models(descriptor)
	if len(first) == 0 {
		t.Fatal("Models(qg) returned no models")
	}
	first[0].ID = "mutated"
	first[0].Description = "mutated"

	second := Models(descriptor)
	if second[0].ID == "mutated" || second[0].Description == "mutated" {
		t.Fatal("Models returned aliased mutable catalog state")
	}
}

func TestDedupeModelsDoesNotAliasCapabilitySlices(t *testing.T) {
	models := []Model{{
		ID:               "reasoner",
		ReasoningEfforts: []string{"low", "high"},
	}}
	first := dedupeModels("reasoner", models)
	first[0].ReasoningEfforts[0] = "mutated"

	second := dedupeModels("reasoner", models)
	if got, want := second[0].ReasoningEfforts[0], "low"; got != want {
		t.Fatalf("reasoning efforts alias source state: got %q, want %q", got, want)
	}
}

func TestEveryAPIKeyProviderListsItsDefaultModelFirst(t *testing.T) {
	for _, descriptor := range providercatalog.All() {
		if !descriptor.APIKey || descriptor.CustomBaseURL {
			continue
		}
		models := Models(descriptor)
		if len(models) < 2 {
			t.Fatalf("Models(%s) = %#v, want a curated list", descriptor.ID, modelIDs(models))
		}
		if models[0].ID != descriptor.DefaultModel || models[0].Description != "catalog default" {
			t.Fatalf("Models(%s)[0] = %#v, want default %q first", descriptor.ID, models[0], descriptor.DefaultModel)
		}
		seen := map[string]bool{}
		for _, model := range models {
			if seen[model.ID] {
				t.Fatalf("Models(%s) repeats %q", descriptor.ID, model.ID)
			}
			seen[model.ID] = true
		}
	}
}

func TestOAuthOnlyProviderModelsComeFromItsOAuthMethod(t *testing.T) {
	descriptor, ok := providercatalog.Get("chatgpt")
	if !ok {
		t.Fatal("chatgpt missing from catalog")
	}
	got := modelIDs(Models(descriptor))
	want := modelIDs(OAuthModels(descriptor))
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("Models(chatgpt) = %#v, want the OAuth list %#v", got, want)
	}
	if strings.Join(want, ",") != strings.Join(descriptor.OAuth.Models, ",") {
		t.Fatalf("OAuthModels(chatgpt) = %#v, want %#v", want, descriptor.OAuth.Models)
	}
	if want[0] != "gpt-5.5" {
		t.Fatalf("OAuthModels(chatgpt)[0] = %q, want the gpt-5.5 default", want[0])
	}
}

func TestOAuthModelsSeparateCodeAssistFromAPIKeyList(t *testing.T) {
	descriptor, ok := providercatalog.Get("google")
	if !ok {
		t.Fatal("google missing from catalog")
	}
	oauthModels := OAuthModels(descriptor)
	if len(oauthModels) == 0 || oauthModels[0].ID != "gemini-2.5-pro" || oauthModels[0].Description != "catalog default" {
		t.Fatalf("OAuthModels(google) = %#v, want gemini-2.5-pro default first", oauthModels)
	}
	if strings.Join(modelIDs(oauthModels), ",") != strings.Join(descriptor.OAuth.Models, ",") {
		t.Fatalf("OAuthModels(google) = %#v, want %#v", modelIDs(oauthModels), descriptor.OAuth.Models)
	}
	if apiKeyModels := Models(descriptor); apiKeyModels[0].ID != descriptor.DefaultModel {
		t.Fatalf("Models(google) = %#v, want the API-key list", modelIDs(apiKeyModels))
	}
	openai, _ := providercatalog.Get("openai")
	if models := OAuthModels(openai); models != nil {
		t.Fatalf("OAuthModels(openai) = %#v, want nil without an OAuth method", models)
	}
	custom, _ := providercatalog.Get("custom")
	if models := Models(custom); len(models) != 0 {
		t.Fatalf("Models(custom) = %#v, want none for a user endpoint", models)
	}
}

func TestOAuthModelsDoNotAliasCatalogState(t *testing.T) {
	descriptor, _ := providercatalog.Get("chatgpt")
	models := OAuthModels(descriptor)
	models[0].ID = "mutated"
	if again := OAuthModels(descriptor); again[0].ID != "gpt-5.5" {
		t.Fatalf("OAuthModels aliased its result: %#v", modelIDs(again))
	}
}

func TestLooksLikeCodingModelID(t *testing.T) {
	for _, id := range []string{"gpt-4.1", "o4-mini", "claude-sonnet-4-5", "gemini-2.5-pro", "llama-3.3-70b-versatile", "codestral-latest", "deepseek-chat", "grok-code-fast-1"} {
		if !LooksLikeCodingModelID(id) {
			t.Errorf("%q should look like a coding model", id)
		}
	}
	for _, id := range []string{"", "babbage-002", "davinci-002", "text-embedding-3-large", "whisper-1", "gpt-image-1", "omni-moderation-latest"} {
		if LooksLikeCodingModelID(id) {
			t.Errorf("%q should not look like a coding model", id)
		}
	}
}

func modelIDs(models []Model) []string {
	ids := make([]string, 0, len(models))
	for _, model := range models {
		ids = append(ids, model.ID)
	}
	return ids
}

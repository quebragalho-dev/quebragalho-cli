package config

import (
	"math/rand"
	"strings"
	"testing"
)

func TestMergeConfigAppliesCompactionModelProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(20261205))
	for iteration := 0; iteration < 160; iteration++ {
		previous := "previous-model-" + randomCompactionToken(rng, 4)
		if rng.Intn(5) == 0 {
			previous = ""
		}
		dst := FileConfig{Preferences: PreferencesConfig{CompactionModel: previous}}
		want := previous
		layers := 1 + rng.Intn(5)
		for layer := 0; layer < layers; layer++ {
			model := randomCompactionModel(rng)
			mergeConfig(&dst, FileConfig{Preferences: PreferencesConfig{CompactionModel: model}})
			if trimmed := strings.TrimSpace(model); trimmed != "" {
				want = trimmed
			}
			if dst.Preferences.CompactionModel != want {
				t.Fatalf("iteration %d layer %d: CompactionModel = %q, want %q after merging %q", iteration, layer, dst.Preferences.CompactionModel, want, model)
			}
		}
	}
}

func randomCompactionModel(rng *rand.Rand) string {
	cores := []string{
		"gpt-5.2",
		"claude-sonnet-4.5",
		"gemini-3-pro",
		"local/model",
		"provider:" + randomCompactionToken(rng, 5),
		randomCompactionToken(rng, 3+rng.Intn(12)),
		"",
		"   ",
	}
	core := cores[rng.Intn(len(cores))]
	return strings.Repeat(" \t", rng.Intn(2)) + core + strings.Repeat(" \t", rng.Intn(2))
}

func randomCompactionToken(rng *rand.Rand, length int) string {
	alphabet := "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789._-"
	out := make([]byte, length)
	for index := range out {
		out[index] = alphabet[rng.Intn(len(alphabet))]
	}
	return string(out)
}

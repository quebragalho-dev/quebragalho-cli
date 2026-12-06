package sessions

import (
	"math/rand"
	"sort"
	"strings"
	"testing"
)

func TestExtractTextOrdersMapKeysRecursivelyProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(20261205))
	for iteration := 0; iteration < 180; iteration++ {
		payload := randomSessionPayloadMap(rng, 0)
		want := expectedSessionExtractText(payload)
		for attempt := 0; attempt < 4; attempt++ {
			if got := extractText(payload); got != want {
				t.Fatalf("iteration %d attempt %d: extractText(%#v) = %q, want %q", iteration, attempt, payload, got, want)
			}
		}
	}
}

func randomSessionPayloadMap(rng *rand.Rand, depth int) map[string]any {
	size := 4 + rng.Intn(7)
	value := make(map[string]any, size)
	for len(value) < size {
		value["k"+randomSessionToken(rng, 2+rng.Intn(8))] = randomSessionPayloadValue(rng, depth)
	}
	return value
}

func randomSessionPayloadValue(rng *rand.Rand, depth int) any {
	if depth >= 2 {
		return randomSessionToken(rng, 3+rng.Intn(12))
	}
	switch rng.Intn(5) {
	case 0:
		size := 1 + rng.Intn(4)
		items := make([]any, size)
		for index := range items {
			items[index] = randomSessionPayloadValue(rng, depth+1)
		}
		return items
	case 1:
		return randomSessionPayloadMap(rng, depth+1)
	default:
		return randomSessionToken(rng, 3+rng.Intn(12))
	}
}

func randomSessionToken(rng *rand.Rand, length int) string {
	alphabet := "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	out := make([]byte, length)
	for index := range out {
		out[index] = alphabet[rng.Intn(len(alphabet))]
	}
	return string(out)
}

func expectedSessionExtractText(value any) string {
	switch typed := value.(type) {
	case string:
		return typed
	case []any:
		parts := []string{}
		for _, item := range typed {
			if text := expectedSessionExtractText(item); text != "" {
				parts = append(parts, text)
			}
		}
		return strings.Join(parts, " ")
	case map[string]any:
		keys := make([]string, 0, len(typed))
		for key := range typed {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		parts := make([]string, 0, len(keys))
		for _, key := range keys {
			if text := expectedSessionExtractText(typed[key]); text != "" {
				parts = append(parts, text)
			}
		}
		return strings.Join(parts, " ")
	default:
		return ""
	}
}

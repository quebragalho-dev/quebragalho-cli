package sandbox

import (
	"math/rand"
	"strings"
	"testing"
)

func TestScrubSensitiveEnvDropsConfiguredAndDynamicCredentialKeysProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(20261209))
	for iteration := 0; iteration < 240; iteration++ {
		configured := "ACME_" + randomEnvToken(rng, 4+rng.Intn(8)) + "_RUNTIME"
		configuredEnvKey := mixedEnvCase(rng, configured)
		dynamicMiddle := randomEnvToken(rng, 1+rng.Intn(10))
		dynamic := "QG_OAUTH_" + dynamicMiddle + "_CLIENT_SECRET"
		dynamicEnvKey := mixedEnvCase(rng, dynamic)
		safe := "SAFE_" + randomEnvToken(rng, 4) + "_VALUE"
		env := []string{
			"PATH=/usr/bin",
			configuredEnvKey + "=configured-secret",
			dynamicEnvKey + "=dynamic-secret",
			safe + "=ordinary",
		}
		additionalForm := configured
		switch rng.Intn(4) {
		case 1:
			additionalForm = "  " + mixedEnvCase(rng, configured) + "\t"
		case 2:
			additionalForm = configured + "=pasted-value"
		case 3:
			additionalForm = mixedEnvCase(rng, configured)
		}
		scrubbed := scrubSensitiveEnvWithHeuristic(env, false, additionalForm)
		keys := make(map[string]bool, len(scrubbed))
		for _, entry := range scrubbed {
			key, _, _ := strings.Cut(entry, "=")
			keys[strings.ToUpper(key)] = true
		}
		if keys[strings.ToUpper(configured)] {
			t.Fatalf("iteration %d: configured sensitive key %q survived as %v", iteration, configuredEnvKey, scrubbed)
		}
		if keys[strings.ToUpper(dynamic)] {
			t.Fatalf("iteration %d: dynamic OAuth client-secret key %q survived as %v", iteration, dynamicEnvKey, scrubbed)
		}
		if !keys[strings.ToUpper(safe)] || !keys["PATH"] {
			t.Fatalf("iteration %d: ordinary keys were not preserved: %v", iteration, scrubbed)
		}
	}
}

func randomEnvToken(rng *rand.Rand, length int) string {
	alphabet := "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	out := make([]byte, length)
	for index := range out {
		out[index] = alphabet[rng.Intn(len(alphabet))]
	}
	return string(out)
}

func mixedEnvCase(rng *rand.Rand, value string) string {
	runes := []rune(value)
	for index, r := range runes {
		if r >= 'A' && r <= 'Z' && rng.Intn(2) == 0 {
			runes[index] = r - 'A' + 'a'
		}
	}
	return string(runes)
}

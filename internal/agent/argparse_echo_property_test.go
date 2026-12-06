package agent

import (
	"context"
	"math/rand"
	"strings"
	"testing"

	"github.com/quebragalho-dev/quebragalho-cli/internal/tools"
)

func TestExecuteToolCallNeverEchoesUnparseableSecretBytesProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(20261205))
	registry := tools.NewRegistry()
	registry.Register(tools.NewScopedReadFileTool(t.TempDir(), nil))
	for iteration := 0; iteration < 120; iteration++ {
		secret := randomEchoSecret(rng, iteration)
		padding := strings.Repeat("x", 220+rng.Intn(70))
		tail := strings.Repeat("y", 900+rng.Intn(600))
		payload := `{"pad":"` + padding + `","token":"` + secret + `","tail":"` + tail
		result, err := executeToolCall(context.Background(), registry, ToolCall{ID: "call-property", Name: "read_file", Arguments: payload}, PermissionModeAuto, Options{})
		if err != nil {
			t.Fatalf("iteration %d: executeToolCall() error = %v", iteration, err)
		}
		if !strings.Contains(result.Output, "Failed to parse arguments for read_file") {
			t.Fatalf("iteration %d: output %q does not contain the parse failure", iteration, result.Output)
		}
		prefixLength := 8
		if len(secret) < prefixLength {
			prefixLength = len(secret)
		}
		if strings.Contains(result.Output, secret) || strings.Contains(result.Output, secret[:prefixLength]) {
			t.Fatalf("iteration %d: output leaked bytes of secret %q: %q", iteration, secret, result.Output)
		}
		if !result.Redacted {
			t.Fatalf("iteration %d: a payload containing %q was not marked redacted: %q", iteration, secret, result.Output)
		}
	}
}

func randomEchoSecret(rng *rand.Rand, iteration int) string {
	switch iteration % 3 {
	case 0:
		return "sk-proj-" + randomEchoToken(rng, 30)
	case 1:
		return "ghp_" + randomEchoToken(rng, 38)
	default:
		return "github_pat_" + randomEchoToken(rng, 30)
	}
}

func randomEchoToken(rng *rand.Rand, length int) string {
	alphabet := "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	out := make([]byte, length)
	for index := range out {
		out[index] = alphabet[rng.Intn(len(alphabet))]
	}
	return string(out)
}

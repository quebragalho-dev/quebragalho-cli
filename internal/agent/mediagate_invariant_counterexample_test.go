package agent

import "testing"

func TestInvariantExplicitModelGateTreatsJamaisAsNegation(t *testing.T) {
	catalog := []MediaModel{{ID: "minimax-h3", DisplayNames: []string{"Minimax H3"}, Kind: MediaKindVideo}}
	for _, text := range []string{"jamais use o minimax h3", "jamás use o minimax h3"} {
		if _, ok := checkExplicitModelGate(map[string]any{"model": "minimax-h3"}, "model", MediaKindVideo, catalog, text); ok {
			t.Fatalf("a clearly negated Portuguese mention unlocked the media-spending gate: %q", text)
		}
	}
}

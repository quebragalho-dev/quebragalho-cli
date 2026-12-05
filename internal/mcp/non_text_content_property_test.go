package mcp

import (
	"fmt"
	"math/rand"
	"strconv"
	"strings"
	"testing"
)

func TestDroppedContentSummaryAccountsForEveryNonTextBlockProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(20261214))
	types := []string{"image", "audio", "resource", "video"}
	for iteration := 0; iteration < 240; iteration++ {
		content := make([]Content, 0, 12)
		count := rng.Intn(12)
		labels := []string{}
		counts := map[string]int{}
		total := 0
		for index := 0; index < count; index++ {
			if rng.Intn(3) == 0 {
				content = append(content, Content{Type: "text", Text: fmt.Sprintf("text-%d-%d", iteration, index)})
				continue
			}
			blockType := types[rng.Intn(len(types))]
			mime := ""
			if rng.Intn(4) != 0 {
				mime = blockType + "/" + randomMCPMimeToken(rng, 3+rng.Intn(7))
			}
			content = append(content, Content{Type: blockType, MimeType: mime})
			label := mime
			if label == "" {
				label = blockType
			}
			if counts[label] == 0 {
				labels = append(labels, label)
			}
			counts[label]++
			total++
		}
		summary := DroppedContentSummary(content)
		if total == 0 {
			if summary != "" {
				t.Fatalf("iteration %d: DroppedContentSummary(%#v) = %q, want empty for text-only content", iteration, content, summary)
			}
			continue
		}
		if summary == "" {
			t.Fatalf("iteration %d: DroppedContentSummary(%#v) is empty for %d non-text blocks", iteration, content, total)
		}
		parts := strings.Split(summary, ", ")
		if len(parts) != len(labels) {
			t.Fatalf("iteration %d: summary %q has %d parts, want %d distinct labels in first-seen order", iteration, summary, len(parts), len(labels))
		}
		summed := 0
		for partIndex, label := range labels {
			countText, rest, found := strings.Cut(parts[partIndex], " ")
			if !found {
				t.Fatalf("iteration %d: summary part %q has no count prefix", iteration, parts[partIndex])
			}
			count, err := strconv.Atoi(countText)
			if err != nil {
				t.Fatalf("iteration %d: summary part %q has non-numeric count %q", iteration, parts[partIndex], countText)
			}
			if count != counts[label] {
				t.Fatalf("iteration %d: summary part %q counts %d %q blocks, want %d", iteration, parts[partIndex], count, label, counts[label])
			}
			if !strings.HasPrefix(rest, label+" block") {
				t.Fatalf("iteration %d: summary part %q is not the first-seen label %q at position %d", iteration, parts[partIndex], label, partIndex)
			}
			if rest != label+" block" && rest != label+" blocks" {
				t.Fatalf("iteration %d: summary part %q is not a block count for label %q", iteration, parts[partIndex], label)
			}
			summed += count
		}
		if summed != total {
			t.Fatalf("iteration %d: summary %q accounts for %d non-text blocks, want %d", iteration, summary, summed, total)
		}
	}
}

func randomMCPMimeToken(rng *rand.Rand, length int) string {
	alphabet := "abcdefghijklmnopqrstuvwxyz0123456789+-"
	out := make([]byte, length)
	for index := range out {
		out[index] = alphabet[rng.Intn(len(alphabet))]
	}
	return string(out)
}

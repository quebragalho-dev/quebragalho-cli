package tools

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
)

func TestFuzzyEditMatchRejectsNonWhitespaceInteriorDriftProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(20261205))
	identifiers := []string{"alpha", "beta", "gamma", "delta", "result"}
	for iteration := 0; iteration < 160; iteration++ {
		name := identifiers[rng.Intn(len(identifiers))]
		left := rng.Intn(80) + 1
		right := rng.Intn(80) + 1
		drift := right + 1 + rng.Intn(40)
		if drift == left {
			drift++
		}
		indent := strings.Repeat("\t", rng.Intn(3))
		contentLines := []string{
			"func " + name + "() {",
			indent + "left := " + fmt.Sprint(left),
			indent + "right := " + fmt.Sprint(right),
			indent + "return left + right",
			"}",
		}
		findLines := append([]string{}, contentLines...)
		switch iteration % 4 {
		case 0:
			findLines[2] = indent + "right := " + fmt.Sprint(drift)
		case 1:
			findLines[1] = indent + "left := " + fmt.Sprint(drift)
		case 2:
			findLines[3] = indent + "return left - right"
		default:
			findLines[2] = indent + "right := " + fmt.Sprint(right) + " + 1"
		}
		content := "prefix " + fmt.Sprint(iteration) + "\n" + strings.Join(contentLines, "\n") + "\nsuffix\n"
		find := strings.Join(findLines, "\n")
		if matched, err := fuzzyEditMatch(content, find, false); err == nil {
			t.Fatalf("iteration %d: fuzzyEditMatch() = %q, nil; want rejection for non-whitespace drift\ncontent: %q\nfind: %q", iteration, matched, content, find)
		}
	}
}

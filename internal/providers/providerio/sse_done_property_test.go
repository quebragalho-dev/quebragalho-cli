package providerio

import (
	"bufio"
	"errors"
	"fmt"
	"math/rand"
	"strings"
	"testing"
)

var errReadAfterSSEDone = errors.New("reader was polled after [DONE]")

type sseDoneBoundaryReader struct {
	remaining []byte
}

func (reader *sseDoneBoundaryReader) Read(p []byte) (int, error) {
	if len(reader.remaining) == 0 {
		return 0, errReadAfterSSEDone
	}
	n := copy(p, reader.remaining)
	reader.remaining = reader.remaining[n:]
	return n, nil
}

func TestScanSSEPayloadsStopsAtDoneWithoutEOFProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(20261205))
	for iteration := 0; iteration < 32; iteration++ {
		stream, expected := randomSSEStreamBeforeDone(rng, iteration)
		reader := &sseDoneBoundaryReader{remaining: []byte(stream)}
		handled := []string{}
		err := scanSSEPayloads(bufio.NewScanner(reader), func(data string) bool {
			handled = append(handled, data)
			return true
		}, nil)
		if err != nil {
			t.Fatalf("iteration %d: scanSSEPayloads() error = %v", iteration, err)
		}
		if len(handled) != len(expected) {
			t.Fatalf("iteration %d: handled %d payloads, want %d", iteration, len(handled), len(expected))
		}
		for index, want := range expected {
			if handled[index] != want {
				t.Fatalf("iteration %d: handled payload %q, want %q", iteration, handled[index], want)
			}
		}
	}
}

func randomSSEStreamBeforeDone(rng *rand.Rand, iteration int) (string, []string) {
	var stream strings.Builder
	expected := []string{}
	events := rng.Intn(5)
	for eventIndex := 0; eventIndex < events; eventIndex++ {
		if rng.Intn(3) == 0 {
			stream.WriteString(": keep-alive\r\n")
		}
		payload := fmt.Sprintf(`{"iteration":%d,"event":%d,"token":"%s"}`, iteration, eventIndex, randomSSEToken(rng, 4+rng.Intn(12)))
		fragments := randomSSEFragments(rng, payload)
		for _, fragment := range fragments {
			stream.WriteString("data:")
			stream.WriteString(strings.Repeat(" ", rng.Intn(3)))
			stream.WriteString(fragment)
			if rng.Intn(2) == 0 {
				stream.WriteString("\r\n")
			} else {
				stream.WriteString("\n")
			}
		}
		stream.WriteString("\n")
		expected = append(expected, strings.Join(fragments, "\n"))
	}
	stream.WriteString("data:")
	stream.WriteString(strings.Repeat(" \t", 1+rng.Intn(2)))
	stream.WriteString("[DONE]")
	stream.WriteString(strings.Repeat(" \t", rng.Intn(2)))
	if rng.Intn(2) == 0 {
		stream.WriteString("\r\n")
	} else {
		stream.WriteString("\n")
	}
	if rng.Intn(2) == 0 {
		stream.WriteString("data: {\"afterDone\":true}\n\n")
	}
	return stream.String(), expected
}

func randomSSEFragments(rng *rand.Rand, payload string) []string {
	count := 1 + rng.Intn(3)
	if count == 1 || len(payload) < 4 {
		return []string{payload}
	}
	boundaries := make([]int, 0, count-1)
	for len(boundaries) < count-1 {
		boundary := 1 + rng.Intn(len(payload)-1)
		duplicate := false
		for _, existing := range boundaries {
			if existing == boundary {
				duplicate = true
				break
			}
		}
		if !duplicate {
			boundaries = append(boundaries, boundary)
		}
	}
	for left := 0; left < len(boundaries); left++ {
		for right := left + 1; right < len(boundaries); right++ {
			if boundaries[left] > boundaries[right] {
				boundaries[left], boundaries[right] = boundaries[right], boundaries[left]
			}
		}
	}
	fragments := []string{}
	start := 0
	for _, boundary := range boundaries {
		fragments = append(fragments, payload[start:boundary])
		start = boundary
	}
	return append(fragments, payload[start:])
}

func randomSSEToken(rng *rand.Rand, length int) string {
	alphabet := "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	out := make([]byte, length)
	for index := range out {
		out[index] = alphabet[rng.Intn(len(alphabet))]
	}
	return string(out)
}

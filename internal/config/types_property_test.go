package config

import (
	"encoding/json"
	"math/rand"
	"reflect"
	"testing"
)

func TestFileConfigUnknownTopLevelRoundTripProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(20261205))
	for iteration := 0; iteration < 120; iteration++ {
		fields := randomUnknownConfigFields(rng)
		input, err := json.Marshal(fields)
		if err != nil {
			t.Fatal(err)
		}
		var cfg FileConfig
		if err := json.Unmarshal(input, &cfg); err != nil {
			t.Fatalf("iteration %d: Unmarshal() error = %v", iteration, err)
		}
		output, err := json.Marshal(cfg)
		if err != nil {
			t.Fatalf("iteration %d: Marshal() error = %v", iteration, err)
		}
		var decoded map[string]any
		if err := json.Unmarshal(output, &decoded); err != nil {
			t.Fatalf("iteration %d: output is not object JSON: %v", iteration, err)
		}
		for key, want := range fields {
			got, exists := decoded[key]
			if !exists {
				t.Fatalf("iteration %d: key %q missing after round trip; output %s", iteration, key, output)
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("iteration %d: key %q = %#v after round trip, want %#v; output %s", iteration, key, got, want, output)
			}
		}
	}
}

func randomUnknownConfigFields(rng *rand.Rand) map[string]any {
	count := 1 + rng.Intn(5)
	fields := make(map[string]any, count)
	for len(fields) < count {
		key := "xExtra" + randomConfigToken(rng, 4+rng.Intn(12))
		fields[key] = randomConfigJSONValue(rng, 0)
	}
	return fields
}

func randomConfigToken(rng *rand.Rand, length int) string {
	alphabet := "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-"
	out := make([]byte, length)
	for index := range out {
		out[index] = alphabet[rng.Intn(len(alphabet))]
	}
	return string(out)
}

func randomConfigJSONValue(rng *rand.Rand, depth int) any {
	choices := 6
	if depth >= 2 {
		choices = 4
	}
	switch rng.Intn(choices) {
	case 0:
		return nil
	case 1:
		return rng.Intn(2) == 0
	case 2:
		return float64(rng.Intn(200000)-100000) / 100
	case 3:
		return randomConfigToken(rng, rng.Intn(20))
	case 4:
		size := rng.Intn(4)
		value := make([]any, size)
		for index := range value {
			value[index] = randomConfigJSONValue(rng, depth+1)
		}
		return value
	default:
		size := rng.Intn(4)
		value := make(map[string]any, size)
		for len(value) < size {
			value["nested"+randomConfigToken(rng, 3+rng.Intn(6))] = randomConfigJSONValue(rng, depth+1)
		}
		return value
	}
}

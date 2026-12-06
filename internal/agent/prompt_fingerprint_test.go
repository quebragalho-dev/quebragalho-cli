package agent

import (
	"strings"
	"testing"

	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
)

func TestComputePrefixFingerprintStableAcrossCalls(t *testing.T) {
	opts := Options{Cwd: t.TempDir(), SystemPrompt: "core"}
	exposed := []qgruntime.ToolDefinition{
		{Name: "read_file", Parameters: map[string]any{"type": "object"}},
		{Name: "grep", Parameters: map[string]any{"type": "object"}},
	}
	first := ComputePrefixFingerprint(opts, exposed)
	second := ComputePrefixFingerprint(opts, exposed)
	if first != second {
		t.Fatalf("fingerprint must be stable across calls with the same input:\n  first=%+v\n second=%+v", first, second)
	}
	if first.CompletePrefixHash == "" {
		t.Fatalf("CompletePrefixHash must be non-empty for a non-trivial prompt")
	}
}

func TestComputePrefixFingerprintToolsHashMatchesEmittedOrderAndDescriptions(t *testing.T) {
	opts := Options{Cwd: t.TempDir(), SystemPrompt: "core"}
	a := []qgruntime.ToolDefinition{
		{Name: "read_file", Description: "read", Parameters: map[string]any{"schema": "schema-read"}},
		{Name: "grep", Description: "search", Parameters: map[string]any{"schema": "schema-grep"}},
	}
	b := []qgruntime.ToolDefinition{
		{Name: "grep", Description: "search", Parameters: map[string]any{"schema": "schema-grep"}},
		{Name: "read_file", Description: "read", Parameters: map[string]any{"schema": "schema-read"}},
	}
	fpA := ComputePrefixFingerprint(opts, a)
	fpB := ComputePrefixFingerprint(opts, b)
	if fpA.ToolsHash == fpB.ToolsHash {
		t.Fatalf("ToolsHash must change when emitted order changes: a=%s b=%s", fpA.ToolsHash, fpB.ToolsHash)
	}
	c := append([]qgruntime.ToolDefinition(nil), a...)
	c[0].Description = "read a file"
	fpC := ComputePrefixFingerprint(opts, c)
	if fpA.ToolsHash == fpC.ToolsHash {
		t.Fatalf("ToolsHash must change when a description changes: a=%s c=%s", fpA.ToolsHash, fpC.ToolsHash)
	}
}

func TestComputePrefixFingerprintSchemaChangeChangesSchemaHash(t *testing.T) {
	opts := Options{Cwd: t.TempDir(), SystemPrompt: "core"}
	a := []qgruntime.ToolDefinition{
		{Name: "read_file", Parameters: map[string]any{"version": "v1"}},
	}
	b := []qgruntime.ToolDefinition{
		{Name: "read_file", Parameters: map[string]any{"version": "v2"}},
	}
	fpA := ComputePrefixFingerprint(opts, a)
	fpB := ComputePrefixFingerprint(opts, b)
	if fpA.SchemaHash == fpB.SchemaHash {
		t.Fatalf("SchemaHash must change when tool Parameters change: a=%s b=%s", fpA.SchemaHash, fpB.SchemaHash)
	}
}

func TestComputePrefixFingerprintIncludesToolTypeAndFormat(t *testing.T) {
	opts := Options{Cwd: t.TempDir(), SystemPrompt: "core"}
	base := qgruntime.ToolDefinition{Name: "apply_patch", Description: "Patch files"}
	baseFingerprint := ComputePrefixFingerprint(opts, []qgruntime.ToolDefinition{base})

	typed := base
	typed.Type = qgruntime.ToolDefinitionFreeform
	if got := ComputePrefixFingerprint(opts, []qgruntime.ToolDefinition{typed}); got.ToolsHash == baseFingerprint.ToolsHash {
		t.Fatal("ToolsHash must change when tool Type changes")
	}

	formatCases := []struct {
		name   string
		format qgruntime.ToolDefinitionFormat
	}{
		{name: "type", format: qgruntime.ToolDefinitionFormat{Type: "grammar"}},
		{name: "syntax", format: qgruntime.ToolDefinitionFormat{Syntax: "lark"}},
		{name: "definition", format: qgruntime.ToolDefinitionFormat{Definition: "start: PATCH"}},
		{name: "empty", format: qgruntime.ToolDefinitionFormat{}},
	}
	for _, test := range formatCases {
		t.Run(test.name, func(t *testing.T) {
			withFormat := base
			withFormat.Format = &test.format
			got := ComputePrefixFingerprint(opts, []qgruntime.ToolDefinition{withFormat})
			if got.SchemaHash == baseFingerprint.SchemaHash {
				t.Fatalf("SchemaHash must change for %s format input", test.name)
			}
		})
	}
}

func TestComputePrefixFingerprintSystemPromptChangeChangesBaseHash(t *testing.T) {
	optsA := Options{Cwd: t.TempDir(), SystemPrompt: "core v1"}
	optsB := Options{Cwd: t.TempDir(), SystemPrompt: "core v2"}
	exposed := []qgruntime.ToolDefinition{{Name: "noop", Parameters: map[string]any{}}}
	fpA := ComputePrefixFingerprint(optsA, exposed)
	fpB := ComputePrefixFingerprint(optsB, exposed)
	if fpA.BaseInstructionsHash == fpB.BaseInstructionsHash {
		t.Fatalf("BaseInstructionsHash must change when SystemPrompt changes: a=%s b=%s", fpA.BaseInstructionsHash, fpB.BaseInstructionsHash)
	}
	if fpA.CompletePrefixHash == fpB.CompletePrefixHash {
		t.Fatalf("CompletePrefixHash must change when any sub-hash changes: a=%s b=%s", fpA.CompletePrefixHash, fpB.CompletePrefixHash)
	}
}

func TestComputePrefixFingerprintCompleteIsAggregateOfSubHashes(t *testing.T) {
	opts := Options{Cwd: t.TempDir(), SystemPrompt: "core"}
	exposed := []qgruntime.ToolDefinition{{Name: "read_file", Parameters: map[string]any{"k": "v"}}}
	fp := ComputePrefixFingerprint(opts, exposed)
	expected := sha256hex(strings.Join([]string{
		fp.SystemPromptHash,
		fp.ToolsHash,
		fp.SchemaHash,
	}, "|"))
	if fp.CompletePrefixHash != expected {
		t.Fatalf("CompletePrefixHash must equal sha256hex of the exact system, tools, and schema hashes:\n  got:      %s\n  expected: %s", fp.CompletePrefixHash, expected)
	}
}

func TestComputePrefixFingerprintCoversEverySystemPromptSection(t *testing.T) {
	base := Options{Cwd: t.TempDir(), SystemPrompt: "core", Model: "gpt-5"}
	changed := base
	changed.ResponseStyle = "concise"

	fpBase := ComputePrefixFingerprint(base, nil)
	fpChanged := ComputePrefixFingerprint(changed, nil)
	if fpBase.SystemPromptHash == fpChanged.SystemPromptHash {
		t.Fatal("SystemPromptHash must change when any rendered system section changes")
	}
	if fpBase.CompletePrefixHash == fpChanged.CompletePrefixHash {
		t.Fatal("CompletePrefixHash must include the exact full system prompt")
	}
}

func TestComputePrefixFingerprintCoversTransientSystemPrompt(t *testing.T) {
	base := Options{Cwd: t.TempDir(), SystemPrompt: "core"}
	changed := base
	changed.TransientSystemPrompt = "turn-only guidance"

	fpBase := ComputePrefixFingerprint(base, nil)
	fpChanged := ComputePrefixFingerprint(changed, nil)
	if fpBase.SystemPromptHash == fpChanged.SystemPromptHash {
		t.Fatal("SystemPromptHash must change for transient system guidance")
	}
	if fpBase.CompletePrefixHash == fpChanged.CompletePrefixHash {
		t.Fatal("CompletePrefixHash must cover transient system guidance")
	}
}

func TestBuildPromptSubstringsDefaultOptions(t *testing.T) {
	opts := Options{
		Cwd:          t.TempDir(),
		SystemPrompt: "test core",
	}
	subs := buildPromptSubstrings(opts, nil)
	if subs.baseInstructions != "test core" {
		t.Fatalf("baseInstructions substring must equal the core system prompt: got %q want %q", subs.baseInstructions, "test core")
	}
	if subs.systemPrompt != buildSystemPrompt(opts) {
		t.Fatal("systemPrompt substring must equal the exact joined system prompt")
	}
	if subs.confirmationPolicy == "" {
		t.Fatalf("confirmationPolicy substring must be non-empty (the embedded policy is always present)")
	}
	if subs.skills != "" {
		t.Fatalf("skills substring must be empty for default Options: got %q", subs.skills)
	}
	fp := ComputePrefixFingerprint(opts, nil)
	if fp.SystemPromptHash != sha256hex(subs.systemPrompt) {
		t.Fatalf("SystemPromptHash in fingerprint must equal sha256hex of the joined prompt")
	}
	if fp.BaseInstructionsHash != sha256hex(subs.baseInstructions) {
		t.Fatalf("BaseInstructionsHash in fingerprint must equal sha256hex of the substring")
	}
	if fp.ConfirmationPolicyHash != sha256hex(subs.confirmationPolicy) {
		t.Fatalf("ConfirmationPolicyHash in fingerprint must equal sha256hex of the substring")
	}
}

func TestCanonicalSchemaStringStableForMapParameters(t *testing.T) {
	params := map[string]any{
		"description": "read a file",
		"properties": map[string]any{
			"path": map[string]any{"type": "string"},
		},
		"required": []any{"path"},
		"type":     "object",
	}
	first := localStableSchemaString(params)
	second := localStableSchemaString(params)
	if first != second {
		t.Fatalf("localStableSchemaString must be stable across calls for the same Parameters:\n  first=%s\n second=%s", first, second)
	}
	if first == "" {
		t.Fatal("localStableSchemaString must produce a non-empty string for a non-empty map")
	}
	reordered := map[string]any{
		"type":     "object",
		"required": []any{"path"},
		"properties": map[string]any{
			"path": map[string]any{"type": "string"},
		},
		"description": "read a file",
	}
	if localStableSchemaString(params) != localStableSchemaString(reordered) {
		t.Fatal("localStableSchemaString must produce identical output for maps with the same key/value pairs in different declaration orders")
	}
}

func TestCanonicalSchemaStringFallbackStableForNonJSONValue(t *testing.T) {
	ch := make(chan int) // channels are not JSON-encodable
	params := map[string]any{
		"description": "a tool with a non-JSON value",
		"channel":     ch,
		"z_first":     1,
		"a_second":    2,
	}
	first := localStableSchemaString(params)
	second := localStableSchemaString(params)
	if first == "" {
		t.Fatal("localStableSchemaString must produce a non-empty string for the fallback path")
	}
	if first != second {
		t.Fatalf("localStableSchemaString fallback must be stable across calls:\n  first=%s\n second=%s", first, second)
	}
	reordered := map[string]any{
		"a_second":    2,
		"z_first":     1,
		"channel":     ch,
		"description": "a tool with a non-JSON value",
	}
	if localStableSchemaString(params) != localStableSchemaString(reordered) {
		t.Fatalf("localStableSchemaString fallback must produce identical output for maps with the same key/value pairs in different declaration orders:\n  first=%s\n second=%s", first, localStableSchemaString(reordered))
	}
	if !strings.HasPrefix(first, "__non_json:") {
		t.Fatalf("localStableSchemaString fallback must start with the __non_json: prefix, got: %s", first)
	}
}

package agent

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
)

type promptSubstrings struct {
	systemPrompt       string
	baseInstructions   string
	confirmationPolicy string
	projectContext     string
	skills             string
	tools              string
	schema             string
}

func buildPromptSubstringsFromParts(parts systemPromptParts, exposed []qgruntime.ToolDefinition) promptSubstrings {
	toolsSubstr, schemaSubstr := toolSubstrings(exposed)

	return promptSubstrings{
		systemPrompt:       parts.prompt,
		baseInstructions:   parts.baseInstructions,
		confirmationPolicy: parts.confirmationPolicy,
		projectContext:     parts.projectContext,
		skills:             parts.skills,
		tools:              toolsSubstr,
		schema:             schemaSubstr,
	}
}

func toolSubstrings(exposed []qgruntime.ToolDefinition) (toolsSubstr, schemaSubstr string) {
	if len(exposed) == 0 {
		return "", ""
	}
	var toolsSB, schemaSB strings.Builder
	for _, def := range exposed {
		writeLengthPrefixed(&toolsSB, def.Name)
		writeLengthPrefixed(&toolsSB, def.Description)
		writeLengthPrefixed(&toolsSB, string(def.Type))
		writeLengthPrefixed(&schemaSB, def.Name)
		writeLengthPrefixed(&schemaSB, localStableSchemaString(def.Parameters))
		if def.Format != nil {
			writeLengthPrefixed(&schemaSB, def.Format.Type)
			writeLengthPrefixed(&schemaSB, def.Format.Syntax)
			writeLengthPrefixed(&schemaSB, def.Format.Definition)
		}
	}
	return toolsSB.String(), schemaSB.String()
}

func writeLengthPrefixed(sb *strings.Builder, value string) {
	fmt.Fprintf(sb, "%d:", len(value))
	sb.WriteString(value)
}

func localStableSchemaString(params map[string]any) string {
	if len(params) == 0 {
		return ""
	}
	data, err := json.Marshal(params)
	if err != nil {
		return "__non_json:" + stableStringify(params)
	}
	return string(data)
}

func stableStringify(v any) string {
	var sb strings.Builder
	writeStable(&sb, v)
	return sb.String()
}

func writeStable(sb *strings.Builder, v any) {
	switch x := v.(type) {
	case nil:
		sb.WriteString("null")
	case bool:
		if x {
			sb.WriteString("true")
		} else {
			sb.WriteString("false")
		}
	case string:
		sb.WriteByte('"')
		sb.WriteString(x)
		sb.WriteByte('"')
	case float64:
		fmt.Fprintf(sb, "%g", x)
	case float32:
		fmt.Fprintf(sb, "%g", float64(x))
	case int:
		fmt.Fprintf(sb, "%d", x)
	case int64:
		fmt.Fprintf(sb, "%d", x)
	case int32:
		fmt.Fprintf(sb, "%d", x)
	case uint:
		fmt.Fprintf(sb, "%d", x)
	case uint64:
		fmt.Fprintf(sb, "%d", x)
	case uint32:
		fmt.Fprintf(sb, "%d", x)
	case map[string]any:
		sb.WriteByte('{')
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for i, k := range keys {
			if i > 0 {
				sb.WriteByte(',')
			}
			sb.WriteByte('"')
			sb.WriteString(k)
			sb.WriteString(`":`)
			writeStable(sb, x[k])
		}
		sb.WriteByte('}')
	case []any:
		sb.WriteByte('[')
		for i, item := range x {
			if i > 0 {
				sb.WriteByte(',')
			}
			writeStable(sb, item)
		}
		sb.WriteByte(']')
	default:
		fmt.Fprintf(sb, "<%T:%v>", x, x)
	}
}

func computePrefixFingerprint(subs promptSubstrings) prefixFingerprint {
	systemPrompt := sha256hex(subs.systemPrompt)
	base := sha256hex(subs.baseInstructions)
	policy := sha256hex(subs.confirmationPolicy)
	project := sha256hex(subs.projectContext)
	skills := sha256hex(subs.skills)
	toolsH := sha256hex(subs.tools)
	schema := sha256hex(subs.schema)
	complete := sha256hex(strings.Join([]string{
		systemPrompt, toolsH, schema,
	}, "|"))
	return prefixFingerprint{
		SystemPromptHash:       systemPrompt,
		BaseInstructionsHash:   base,
		ConfirmationPolicyHash: policy,
		ProjectContextHash:     project,
		SkillsHash:             skills,
		ToolsHash:              toolsH,
		SchemaHash:             schema,
		CompletePrefixHash:     complete,
	}
}

type prefixFingerprint struct {
	SystemPromptHash       string
	BaseInstructionsHash   string
	ConfirmationPolicyHash string
	ProjectContextHash     string
	SkillsHash             string
	ToolsHash              string
	SchemaHash             string
	CompletePrefixHash     string
}

func sha256hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

package tools

import (
	"os"
	"strconv"
	"strings"
)

const defaultOutputCeilingTokens = 16_000

const outputCeilingEnv = "QG_TOOL_OUTPUT_CEILING_TOKENS"

type selfBudgeting interface{ managesOutputBudget() }

func (bashTool) managesOutputBudget()        {}
func (execCommandTool) managesOutputBudget() {}

func resolveOutputCeilingTokens() int {
	raw := strings.TrimSpace(os.Getenv(outputCeilingEnv))
	if raw == "" {
		return defaultOutputCeilingTokens
	}
	parsed, err := strconv.Atoi(raw)
	if err != nil {
		return defaultOutputCeilingTokens
	}
	return parsed
}

const defaultMCPOutputCeilingTokens = 25_000

const mcpOutputWarnTokens = 10_000

const mcpOutputCeilingEnv = "MAX_MCP_OUTPUT_TOKENS"

func resolveMCPOutputCeilingTokens() int {
	raw := strings.TrimSpace(os.Getenv(mcpOutputCeilingEnv))
	if raw == "" {
		return defaultMCPOutputCeilingTokens
	}
	parsed, err := strconv.Atoi(raw)
	if err != nil {
		return defaultMCPOutputCeilingTokens
	}
	return parsed
}

func enforceMCPOutputCeiling(toolName string, result Result) Result {
	ceiling := resolveMCPOutputCeilingTokens()
	if ceiling <= 0 {
		return result
	}
	tokens := estimatedTokensFromBytes(len(result.Output))
	if tokens <= ceiling {
		if tokens > mcpOutputWarnTokens && !result.Truncated {
			result.Output += "\n\n[qg] aviso: saída da ferramenta MCP com ~" +
				strconv.Itoa(tokens) + " tokens (o teto é " + strconv.Itoa(ceiling) + ")."
			if result.Meta == nil {
				result.Meta = make(map[string]string)
			}
			result.Meta["mcp.output_warning"] = strconv.Itoa(tokens) + " tokens (limite " + strconv.Itoa(ceiling) + ")"
		}
		return result
	}
	rawBytes := len(result.Output)
	truncated, _ := truncateExecOutputSpill(result.Output, ceiling, toolName)
	result.Output = truncated
	result.Truncated = true
	if result.Meta == nil {
		result.Meta = map[string]string{}
	}
	result.Meta["raw_bytes"] = strconv.Itoa(rawBytes)
	result.Meta["emitted_bytes"] = strconv.Itoa(len(result.Output))
	result.Meta["estimated_tokens"] = strconv.Itoa(estimatedTokensFromBytes(len(result.Output)))
	return result
}

func enforceOutputCeiling(toolName string, result Result) Result {
	if strings.HasPrefix(toolName, mcpToolNamePrefix) {
		return enforceMCPOutputCeiling(toolName, result)
	}
	ceiling := resolveOutputCeilingTokens()
	switch toolName {
	case "read_file", "read_minified_file":
		ceiling = readOutputBudgetBytes / 4
	case "grep", "glob", "list_directory":
		ceiling = searchOutputBudgetBytes / 4
	}
	if ceiling <= 0 {
		return result
	}
	if len(result.Output) <= ceiling*4 {
		return result
	}
	rawBytes := len(result.Output)
	truncated, _ := truncateExecOutputSpill(result.Output, ceiling, toolName)
	result.Output = truncated
	result.Truncated = true
	if result.Meta == nil {
		result.Meta = map[string]string{}
	}
	result.Meta["raw_bytes"] = strconv.Itoa(rawBytes)
	result.Meta["emitted_bytes"] = strconv.Itoa(len(result.Output))
	result.Meta["estimated_tokens"] = strconv.Itoa(estimatedTokensFromBytes(len(result.Output)))
	return result
}

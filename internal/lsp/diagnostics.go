package lsp

import (
	"fmt"
	"strings"
)

func severityLabel(severity DiagnosticSeverity) string {
	switch severity {
	case SeverityWarning:
		return "warning"
	case SeverityInformation:
		return "info"
	case SeverityHint:
		return "hint"
	default:
		return "error"
	}
}

func collapseWhitespace(message string) string {
	return strings.Join(strings.Fields(message), " ")
}

func hasErrors(diags []Diagnostic) bool {
	for _, diag := range diags {
		if diag.Severity == SeverityError || diag.Severity == 0 {
			return true
		}
	}
	return false
}

func FilterBySeverity(diags []Diagnostic, minimum DiagnosticSeverity) []Diagnostic {
	out := make([]Diagnostic, 0, len(diags))
	for _, diag := range diags {
		sev := diag.Severity
		if sev == 0 {
			sev = SeverityError
		}
		if sev <= minimum {
			out = append(out, diag)
		}
	}
	return out
}

func FormatDiagnostics(path string, diags []Diagnostic) string {
	lines := make([]string, 0, len(diags))
	for _, diag := range diags {
		lines = append(lines, fmt.Sprintf("%s:%d:%d: %s: %s",
			path,
			diag.Range.Start.Line+1,
			diag.Range.Start.Character+1,
			severityLabel(diag.Severity),
			collapseWhitespace(diag.Message),
		))
	}
	return strings.Join(lines, "\n")
}

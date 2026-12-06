package tools

import "context"

func inlineDiagnostics(ctx context.Context, options RunOptions, absolutePath, relativePath string) string {
	if options.Diagnostics == nil {
		return ""
	}
	block := options.Diagnostics(ctx, absolutePath)
	if block == "" {
		return ""
	}
	return "\n\nDiagnostics in " + relativePath + " after this change (fix any errors you introduced):\n" + block
}

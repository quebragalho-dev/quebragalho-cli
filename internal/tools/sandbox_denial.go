package tools

import "github.com/quebragalho-dev/quebragalho-cli/internal/execution"

func markStructuredSandboxDenial(meta map[string]string, denial execution.Denial) {
	if meta == nil {
		return
	}
	meta[SandboxLikelyDeniedMeta] = "true"
	meta[SandboxDenialKindMeta] = SandboxDenialKindSandbox
	meta[SandboxDenialReasonMeta] = denial.Reason
	meta["sandbox_denial_capability"] = string(denial.Capability.Kind)
	if denial.Capability.Scope != "" {
		meta["sandbox_denial_scope"] = denial.Capability.Scope
	}
}

package sandbox

import (
	"strings"

	"github.com/quebragalho-dev/quebragalho-cli/internal/execution"
)

func NetworkDenialFromBlocks(blocks []string) *execution.Denial {
	for _, block := range blocks {
		if op := seatbeltDenyOperation(block); strings.HasPrefix(op, "network") {
			reason := "sandbox blocked network access"
			if op != "network" {
				reason += " (" + op + ")"
			}
			return &execution.Denial{
				Capability:  execution.Capability{Kind: execution.CapabilityExternalNetwork},
				Source:      execution.DenialSourcePlatformSandbox,
				Reason:      reason,
				Recoverable: true,
				NextAction:  execution.DenialNextActionRequestApproval,
			}
		}
	}
	return nil
}

func seatbeltDenyOperation(block string) string {
	fields := strings.Fields(block)
	for i, field := range fields {
		if field == "deny" || strings.HasPrefix(field, "deny(") {
			if i+1 < len(fields) {
				return fields[i+1]
			}
		}
	}
	return ""
}

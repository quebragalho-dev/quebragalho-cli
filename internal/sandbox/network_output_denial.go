package sandbox

import (
	"regexp"
	"runtime"
	"strings"

	"github.com/quebragalho-dev/quebragalho-cli/internal/execution"
)

var (
	goLookupNoSuchHost = regexp.MustCompile(`lookup [^\s:]+(?: on \S+)?: no such host`)
	pythonBareEPERM    = regexp.MustCompile(`(?m)^permissionerror: \[errno 1\] operation not permitted\s*$`)
)

func OutputIndicatesBlockedNetwork(output string) bool {
	lower := strings.ToLower(output)
	if strings.Contains(lower, "nodename nor servname provided") {
		return true
	}
	if strings.Contains(lower, "could not resolve host") {
		return true
	}
	if strings.Contains(lower, "temporary failure in name resolution") {
		return true
	}
	if strings.Contains(lower, "getaddrinfo") &&
		(strings.Contains(lower, "enotfound") || strings.Contains(lower, "eai_noname")) {
		return true
	}
	if goLookupNoSuchHost.MatchString(lower) {
		return true
	}
	if strings.Contains(lower, "urlopen error [errno 1]") {
		return true
	}
	if strings.Contains(lower, "connect: operation not permitted") {
		return true
	}
	if strings.Contains(lower, "connect eperm") {
		return true
	}
	if strings.Contains(lower, "syscall: 'connect'") {
		return true
	}
	if pythonBareEPERM.MatchString(lower) && strings.Contains(lower, ".connect(") {
		return true
	}
	return false
}

func NetworkDenialFromOutput(output string) *execution.Denial {
	if !OutputIndicatesBlockedNetwork(output) {
		return nil
	}
	return &execution.Denial{
		Capability:  execution.Capability{Kind: execution.CapabilityExternalNetwork},
		Source:      execution.DenialSourcePlatformSandbox,
		Reason:      "sandbox blocked network access",
		Recoverable: true,
		NextAction:  execution.DenialNextActionRequestApproval,
	}
}

func IsNetworkOutputFallbackEligible(wrapped bool, targetBackend BackendName, networkMode NetworkMode, monitorTag string, goos string) bool {
	if goos != "darwin" {
		return false
	}
	if !wrapped {
		return false
	}
	if targetBackend != BackendMacOSSeatbelt {
		return false
	}
	if NormalizeNetworkMode(networkMode) != NetworkDeny {
		return false
	}
	if strings.TrimSpace(monitorTag) == "" {
		return false
	}
	return true
}

func (plan CommandPlan) EligibleForNetworkOutputFallback() bool {
	return IsNetworkOutputFallbackEligible(plan.Wrapped, plan.TargetBackend, plan.PermissionProfile.Network.Mode, plan.MonitorTag, runtime.GOOS)
}

func NetworkOutputFallbackDenial(exitCode int, tagSeen bool, wrapped bool, targetBackend BackendName, networkMode NetworkMode, monitorTag string, goos string, output string) *execution.Denial {
	if exitCode == 0 {
		return nil
	}
	if tagSeen {
		return nil
	}
	if !IsNetworkOutputFallbackEligible(wrapped, targetBackend, networkMode, monitorTag, goos) {
		return nil
	}
	return NetworkDenialFromOutput(output)
}

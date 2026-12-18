package errhint

import (
	"strings"

	"github.com/quebragalho-dev/quebragalho-cli/internal/i18n"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providercatalog"
)

type Category int

const (
	Unknown Category = iota
	Auth
	RateLimit
	Connectivity
	ModelNotFound
	ContextOverflow
)

var providerMarkers = []string{
	"auth error:",
	"rate limit error:",
	"provider error:",
	"provider request error:",
	"provider stream error:",
}

func Classify(err error) Category {
	if err == nil {
		return Unknown
	}
	m := strings.ToLower(err.Error())
	if !containsAny(m, providerMarkers...) {
		return Unknown
	}
	switch {
	case containsAny(m, "auth error:", "unauthorized", "api key", "api_key", "invalid_api_key",
		"authentication", "permission denied", "forbidden") || containsStatusCode(m, "401", "403"):
		return Auth
	case containsAny(m, "rate limit", "rate_limit", "too many requests", "quota",
		"resource_exhausted", "overloaded") || containsStatusCode(m, "429", "529"):
		return RateLimit
	case containsAny(m, "context length", "context window", "maximum context", "context_length_exceeded",
		"too many tokens", "prompt is too long", "reduce the length", "maximum context length"):
		return ContextOverflow
	case containsAny(m, "model not found", "model_not_found", "does not exist", "unknown model",
		"no such model", "unsupported model", "invalid model", "model is not", "model not allowed"):
		return ModelNotFound
	case containsAny(m, "dial tcp", "no such host", "connection refused", "network is unreachable",
		"i/o timeout", "context deadline exceeded", "tls handshake", "connection reset",
		"unexpected eof", "lookup ", "timeout"):
		return Connectivity
	default:
		return Unknown
	}
}

func TUIHint(err error) string {
	switch Classify(err) {
	case Auth:
		return i18n.T(i18n.ErrhintTUIAuth)
	case RateLimit:
		return i18n.T(i18n.ErrhintTUIRateLimit)
	case Connectivity:
		return i18n.T(i18n.ErrhintTUIConnectivity)
	case ModelNotFound:
		return i18n.T(i18n.ErrhintTUIModelNotFound)
	case ContextOverflow:
		return i18n.T(i18n.ErrhintTUIContextOverflow)
	default:
		return ""
	}
}

func keyEnvHintHuman() string {
	if i18n.Language() != i18n.PTBR {
		return providercatalog.KeyEnvHint
	}
	return strings.Replace(providercatalog.KeyEnvHint, "(or ", "(ou ", 1)
}

func CLIHint(err error) string {
	switch Classify(err) {
	case Auth:
		return i18n.T(i18n.ErrhintCLIAuth, keyEnvHintHuman())
	case RateLimit:
		return i18n.T(i18n.ErrhintCLIRateLimit)
	case Connectivity:
		return i18n.T(i18n.ErrhintCLIConnectivity)
	case ModelNotFound:
		return i18n.T(i18n.ErrhintCLIModelNotFound)
	case ContextOverflow:
		return i18n.T(i18n.ErrhintCLIContextOverflow)
	default:
		return ""
	}
}

func containsAny(haystack string, needles ...string) bool {
	for _, n := range needles {
		if strings.Contains(haystack, n) {
			return true
		}
	}
	return false
}

func containsStatusCode(haystack string, codes ...string) bool {
	return HasStatusCode(haystack, codes...)
}

func HasStatusCode(haystack string, codes ...string) bool {
	for _, code := range codes {
		for from := 0; ; {
			rel := strings.Index(haystack[from:], code)
			if rel < 0 {
				break
			}
			pos := from + rel
			beforeOK := pos == 0 || !isASCIIDigit(haystack[pos-1])
			end := pos + len(code)
			afterOK := end >= len(haystack) || !isASCIIDigit(haystack[end])
			if beforeOK && afterOK {
				return true
			}
			from = pos + 1
		}
	}
	return false
}

func isASCIIDigit(b byte) bool {
	return b >= '0' && b <= '9'
}

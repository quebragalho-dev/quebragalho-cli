package providerconnect

import (
	"net/netip"
	"net/url"
	"strings"

	"github.com/quebragalho-dev/quebragalho-cli/internal/config"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providercatalog"
)

type BaseURLProblem string

const (
	BaseURLMalformed   BaseURLProblem = "malformed"
	BaseURLCredentials BaseURLProblem = "credentials"
	BaseURLNoHost      BaseURLProblem = "no-host"
	BaseURLQuery       BaseURLProblem = "query"
	BaseURLInsecure    BaseURLProblem = "insecure"
)

type BaseURLError struct {
	Problem BaseURLProblem
}

func (e *BaseURLError) Error() string {
	switch e.Problem {
	case BaseURLCredentials:
		return "a URL base não pode ter usuário e senha (usuário:senha@)"
	case BaseURLNoHost:
		return "a URL base precisa de um host, por exemplo https://gateway.example.com/v1"
	case BaseURLQuery:
		return "a URL base não pode ter query string nem fragmento"
	case BaseURLInsecure:
		return "a URL base precisa usar https (http só vale para localhost e redes privadas)"
	default:
		return "URL base inválida (exemplo: https://gateway.example.com/v1)"
	}
}

func ValidateBaseURL(raw string) error {
	parsed, err := url.Parse(raw)
	switch {
	case err != nil:
		return &BaseURLError{Problem: BaseURLMalformed}
	case parsed.User != nil:
		return &BaseURLError{Problem: BaseURLCredentials}
	case parsed.Hostname() == "":
		return &BaseURLError{Problem: BaseURLNoHost}
	case parsed.RawQuery != "" || parsed.Fragment != "":
		return &BaseURLError{Problem: BaseURLQuery}
	case parsed.Scheme == "https":
		return nil
	case parsed.Scheme == "http" && IsLocalBaseURL(raw):
		return nil
	default:
		return &BaseURLError{Problem: BaseURLInsecure}
	}
}

func IsLocalBaseURL(baseURL string) bool {
	trimmed := strings.TrimSpace(baseURL)
	if trimmed == "" {
		return false
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Host == "" {
		return false
	}
	host := strings.TrimSuffix(strings.ToLower(parsed.Hostname()), ".")
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		return addr.IsLoopback() || addr.IsPrivate()
	}
	return false
}

func EffectiveBaseURL(profile config.ProviderProfile) string {
	if baseURL := strings.TrimSpace(profile.BaseURL); baseURL != "" {
		return baseURL
	}
	descriptor, ok := providercatalog.Get(profile.CatalogID)
	if !ok {
		return ""
	}
	if profile.UsesOAuth() && descriptor.OAuth != nil {
		return descriptor.OAuth.BaseURL
	}
	return descriptor.DefaultBaseURL
}

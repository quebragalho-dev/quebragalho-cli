package oauth

import (
	"fmt"
	"maps"
	"regexp"
	"strings"

	"github.com/quebragalho-dev/quebragalho-cli/internal/envstr"
)

type Flow string

const (
	FlowLoopback Flow = "loopback"
	FlowDevice   Flow = "device"
)

var providerNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

func ValidateProviderName(name string) error {
	if !providerNamePattern.MatchString(name) {
		return fmt.Errorf("oauth: invalid provider name %q", name)
	}
	return nil
}

type Registry struct{}

func NewRegistry() *Registry { return &Registry{} }

func envKey(name, suffix string) string {
	up := strings.ToUpper(name)
	up = strings.NewReplacer("-", "_", ".", "_").Replace(up)
	return "QG_OAUTH_" + up + "_" + suffix
}

func (r *Registry) ResolveConfig(name string, env map[string]string) (Config, Flow, error) {
	if err := ValidateProviderName(name); err != nil {
		return Config{}, "", err
	}
	var preset providerPreset
	if presetsAllowed(env) {
		preset, _ = lookupOAuthPreset(name)
	}
	cfg := Config{
		ClientID:                    firstNonEmpty(strings.TrimSpace(envstr.Value(env, envKey(name, "CLIENT_ID"))), preset.ClientID),
		ClientSecret:                firstNonEmpty(strings.TrimSpace(envstr.Value(env, envKey(name, "CLIENT_SECRET"))), preset.ClientSecret),
		AuthorizationEndpoint:       firstNonEmpty(strings.TrimSpace(envstr.Value(env, envKey(name, "AUTHORIZE_URL"))), preset.AuthorizationEndpoint),
		TokenEndpoint:               firstNonEmpty(strings.TrimSpace(envstr.Value(env, envKey(name, "TOKEN_URL"))), preset.TokenEndpoint),
		DeviceAuthorizationEndpoint: firstNonEmpty(strings.TrimSpace(envstr.Value(env, envKey(name, "DEVICE_URL"))), preset.DeviceAuthorizationEndpoint),
		IssuerURL:                   firstNonEmpty(strings.TrimSpace(envstr.Value(env, envKey(name, "ISSUER_URL"))), preset.IssuerURL),
		Scopes:                      scopesOrPreset(envstr.Value(env, envKey(name, "SCOPES")), preset.Scopes),
		ExtraAuthParams:             maps.Clone(preset.ExtraAuthParams),
		Redirect:                    preset.Redirect,
	}
	if cfg.ClientID == "" {
		hint := ""
		if _, ok := lookupOAuthPreset(name); ok {
			hint = " (or set QG_OAUTH_ALLOW_PRESETS=1 to use the built-in preset)"
		}
		return Config{}, "", fmt.Errorf("oauth: provider %q is not configured; set %s (and its endpoints or an issuer)%s", name, envKey(name, "CLIENT_ID"), hint)
	}
	var flow Flow
	switch strings.ToLower(strings.TrimSpace(envstr.Value(env, envKey(name, "FLOW")))) {
	case "":
		flow = preset.Flow
		if flow == "" {
			flow = FlowLoopback
		}
	case string(FlowLoopback):
		flow = FlowLoopback
	case string(FlowDevice):
		flow = FlowDevice
	default:
		return Config{}, "", fmt.Errorf("oauth: provider %q has invalid %s (want loopback or device)", name, envKey(name, "FLOW"))
	}
	if cfg.IssuerURL == "" && cfg.TokenEndpoint == "" {
		return Config{}, "", fmt.Errorf("oauth: provider %q needs %s or %s", name, envKey(name, "TOKEN_URL"), envKey(name, "ISSUER_URL"))
	}
	for _, ep := range []string{cfg.TokenEndpoint, cfg.AuthorizationEndpoint, cfg.DeviceAuthorizationEndpoint, cfg.IssuerURL} {
		if ep == "" {
			continue
		}
		if err := validateTokenEndpoint(ep); err != nil {
			return Config{}, "", err
		}
	}
	return cfg, flow, nil
}

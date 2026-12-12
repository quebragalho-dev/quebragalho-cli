package provideronboarding

import (
	"strings"
	"unicode"

	"github.com/quebragalho-dev/quebragalho-cli/internal/config"
	"github.com/quebragalho-dev/quebragalho-cli/internal/envstr"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providercatalog"
)

type Action struct {
	Label   string
	Command string
	Detail  string
}

type ProviderState struct {
	Profile config.ProviderProfile
	Active  bool
}

func (state ProviderState) Actions() []Action {
	return ProviderActions(state.Profile, state.Active)
}

func SetupCommandWithModel(descriptor providercatalog.Descriptor, name string, model string, setActive bool) string {
	return setupCommand(descriptor, name, model, setActive)
}

func setupCommand(descriptor providercatalog.Descriptor, name string, model string, setActive bool) string {
	parts := []string{"qg", "providers", "add", strings.TrimSpace(descriptor.ID)}
	if name = strings.TrimSpace(name); name != "" {
		parts = append(parts, "--name", name)
	}
	if model = strings.TrimSpace(model); model != "" {
		if strings.HasPrefix(model, "-") {
			parts = append(parts, "--model="+model)
		} else {
			parts = append(parts, "--model", model)
		}
	}
	if descriptor.RequiresAuth && len(descriptor.AuthEnvVars) > 0 {
		if env := strings.TrimSpace(descriptor.AuthEnvVars[0]); env != "" {
			parts = append(parts, "--api-key-env", env)
		}
	}
	if setActive {
		parts = append(parts, "--set-active")
	}
	return joinSetupCommand(parts)
}

func UseCommand(name string) string {
	parts := []string{"qg", "providers", "use"}
	if name = strings.TrimSpace(name); name != "" {
		parts = append(parts, name)
	}
	return JoinCommand(parts...)
}

func CheckCommand(name string, connectivity bool) string {
	parts := []string{"qg", "providers", "check"}
	if name = strings.TrimSpace(name); name != "" {
		parts = append(parts, name)
	}
	if connectivity {
		parts = append(parts, "--connectivity")
	}
	return JoinCommand(parts...)
}

func MissingCredentialAction(profile config.ProviderProfile) (Action, bool) {
	if profile.UsesOAuth() {
		return Action{}, false
	}
	advice := credentialAdviceForProfile(profile)
	if !advice.requiresAuth || profile.HasConfiguredCredential() {
		return Action{}, false
	}

	detail := "Set an API key before using this provider."
	command := "set API_KEY in your shell"
	if advice.envVar != "" {
		display := providercatalog.DisplayKeyEnv(advice.envVar)
		detail = "Set " + display + " to your provider API key before using this provider."
		command = "set " + display + " in your shell"
	}
	return Action{
		Label:   "Set API key",
		Command: command,
		Detail:  detail,
	}, true
}

func ProviderActions(profile config.ProviderProfile, active bool) []Action {
	name := strings.TrimSpace(profile.Name)
	actions := make([]Action, 0, 3)
	if name != "" && !active {
		if command := UseCommand(name); command != "" {
			actions = append(actions, Action{
				Label:   "Use provider",
				Command: command,
				Detail:  "Make " + name + " the active provider.",
			})
		}
	}
	if name != "" {
		if command := CheckCommand(name, false); command != "" {
			actions = append(actions, Action{
				Label:   "Check provider",
				Command: command,
				Detail:  "Validate the provider profile without probing network connectivity.",
			})
		}
	}
	if action, ok := MissingCredentialAction(profile); ok {
		actions = append(actions, action)
	}
	return actions
}

type credentialAdvice struct {
	requiresAuth bool
	envVar       string
}

func credentialAdviceForProfile(profile config.ProviderProfile) credentialAdvice {
	profileEnv := strings.TrimSpace(profile.APIKeyEnv)
	if catalogID := strings.TrimSpace(profile.CatalogID); catalogID != "" {
		if descriptor, err := providercatalog.Require(catalogID); err == nil {
			return credentialAdvice{
				requiresAuth: descriptor.RequiresAuth,
				envVar:       envstr.FirstNonEmpty(profileEnv, firstAuthEnvVar(descriptor)),
			}
		}
	}

	switch effectiveProviderKind(profile) {
	case config.ProviderKindOpenAI:
		return credentialAdvice{requiresAuth: true, envVar: envstr.FirstNonEmpty(profileEnv, "OPENAI_API_KEY")}
	case config.ProviderKindAnthropic:
		return credentialAdvice{requiresAuth: true, envVar: envstr.FirstNonEmpty(profileEnv, "ANTHROPIC_API_KEY")}
	case config.ProviderKindGoogle:
		return credentialAdvice{requiresAuth: true, envVar: envstr.FirstNonEmpty(profileEnv, "GEMINI_API_KEY")}
	default:
		return credentialAdvice{requiresAuth: profileEnv != "", envVar: profileEnv}
	}
}

func effectiveProviderKind(profile config.ProviderProfile) config.ProviderKind {
	if kind := strings.TrimSpace(string(profile.ProviderKind)); kind != "" {
		return config.ProviderKind(strings.ToLower(kind))
	}
	if provider := strings.TrimSpace(profile.Provider); provider != "" {
		return config.ProviderKind(strings.ToLower(provider))
	}
	return ""
}

func firstAuthEnvVar(descriptor providercatalog.Descriptor) string {
	for _, env := range descriptor.AuthEnvVars {
		if env = strings.TrimSpace(env); env != "" {
			return env
		}
	}
	return ""
}

func joinSetupCommand(parts []string) string {
	return joinCommand(parts, setupCommandArg)
}

func joinCommand(parts []string, quote func(string) string) string {
	quoted := make([]string, 0, len(parts))
	for _, part := range parts {
		if part = strings.TrimSpace(part); part == "" {
			continue
		}
		arg := quote(part)
		if value, inlineModel := strings.CutPrefix(part, "--model="); inlineModel {
			arg = quote(value)
			if arg != "" {
				arg = "--model=" + arg
			}
		}
		if arg == "" {
			return ""
		}
		quoted = append(quoted, arg)
	}
	return strings.Join(quoted, " ")
}

func setupCommandArg(value string) string {
	if !portableSetupCommandArg(value) {
		return ""
	}
	return QuoteCommandArg(value)
}

func portableSetupCommandArg(value string) bool {
	for i, r := range value {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			continue
		}
		switch r {
		case '-', '_', '.', '/', ':', ' ':
			continue
		case '@':
			if i > 0 {
				continue
			}
		}
		return false
	}
	return true
}

func JoinCommand(parts ...string) string {
	return joinCommand(parts, QuoteCommandArg)
}

func QuoteCommandArg(value string) string {
	if value == "" {
		return `""`
	}
	for index, r := range value {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			continue
		}
		switch r {
		case '-', '_', '.', '/', ':', ' ':
			continue
		case '@':
			if index > 0 {
				continue
			}
		}
		return ""
	}
	if strings.Contains(value, " ") {
		return `"` + value + `"`
	}
	return value
}

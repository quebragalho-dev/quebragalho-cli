package provideronboarding

import (
	"strings"

	"github.com/quebragalho-dev/quebragalho-cli/internal/providerhealth"
)

type SetupProbeClass string

const (
	SetupProbeAuth      SetupProbeClass = "auth"
	SetupProbeEndpoint  SetupProbeClass = "endpoint"
	SetupProbeModel     SetupProbeClass = "model"
	SetupProbeRateLimit SetupProbeClass = "rate_limit"
	SetupProbeConfig    SetupProbeClass = "config"
	SetupProbeUnknown   SetupProbeClass = "unknown"
)

type SetupProbeError struct {
	Class   SetupProbeClass
	Message string
	Detail  string
}

func (err SetupProbeError) Error() string {
	if strings.TrimSpace(err.Detail) == "" {
		return err.Message
	}
	return err.Message + " (" + err.Detail + ")"
}

func ClassifySetupProbe(result providerhealth.Result) (SetupProbeError, bool) {
	if result.Status == providerhealth.StatusPass {
		return SetupProbeError{}, false
	}

	check := result.PrimaryCheck()
	category := providerhealth.Category("")
	detail := ""
	if check != nil {
		category = check.Category
		detail = strings.TrimSpace(check.Message)
	}

	switch category {
	case providerhealth.CategoryAuth:
		return SetupProbeError{
			Class:   SetupProbeAuth,
			Message: "The provider rejected the API key. Double-check the key value (and that it is for this provider), then re-run setup.",
			Detail:  detail,
		}, true
	case providerhealth.CategoryNetwork, providerhealth.CategoryTimeout, providerhealth.CategoryConnectivity:
		return SetupProbeError{
			Class:   SetupProbeEndpoint,
			Message: "Could not reach the provider endpoint. Check the base URL (including scheme and port) and that the server is running.",
			Detail:  detail,
		}, true
	case providerhealth.CategoryRateLimit:
		return SetupProbeError{
			Class:   SetupProbeRateLimit,
			Message: "The provider is rate-limiting requests. The key is reaching it; wait a moment and re-run setup.",
			Detail:  detail,
		}, true
	case providerhealth.CategoryConfig, providerhealth.CategoryUnsupported:
		return SetupProbeError{
			Class:   SetupProbeConfig,
			Message: "The provider profile is incomplete. Set the missing field (model, base URL, or provider kind) and re-run setup.",
			Detail:  detail,
		}, true
	case providerhealth.CategoryProvider:
		if isModelNotFound(check, result.Model) {
			return SetupProbeError{
				Class:   SetupProbeModel,
				Message: "The configured model was not found at the provider. Pick a model the provider serves, then re-run setup.",
				Detail:  detail,
			}, true
		}
		return SetupProbeError{Class: SetupProbeUnknown, Message: "The provider returned an error.", Detail: detail}, true
	default:
		return SetupProbeError{Class: SetupProbeUnknown, Message: "The provider probe failed.", Detail: detail}, true
	}
}

func isModelNotFound(check *providerhealth.Check, model string) bool {
	if check == nil {
		return false
	}
	message := strings.ToLower(check.Message)
	model = strings.ToLower(strings.TrimSpace(model))
	mentionsModel := strings.Contains(message, "model") || (model != "" && strings.Contains(message, model))
	if code, ok := statusCode(check.Details); ok && code == 404 && mentionsModel {
		return true
	}
	if strings.Contains(message, "model") && (strings.Contains(message, "not found") || strings.Contains(message, "does not exist") || strings.Contains(message, "unknown")) {
		return true
	}
	if model != "" && strings.Contains(message, model) && strings.Contains(message, "not found") {
		return true
	}
	return false
}

func statusCode(details map[string]any) (int, bool) {
	if details == nil {
		return 0, false
	}
	switch value := details["statusCode"].(type) {
	case int:
		return value, true
	case int64:
		return int(value), true
	case float64:
		return int(value), true
	default:
		return 0, false
	}
}

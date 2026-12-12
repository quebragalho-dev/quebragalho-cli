package oauth

import (
	"encoding/base64"
	"encoding/json"
	"strings"
)

const (
	openAIAuthClaim     = "https://api.openai.com/auth"
	chatGPTAccountClaim = "chatgpt_account_id"
)

func chatGPTAccountID(idToken string) string {
	parts := strings.Split(trimmed(idToken), ".")
	if len(parts) != 3 {
		return ""
	}
	payload, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return ""
	}
	var claims map[string]json.RawMessage
	if json.Unmarshal(payload, &claims) != nil {
		return ""
	}
	var auth struct {
		AccountID string `json:"chatgpt_account_id"`
	}
	if raw, ok := claims[openAIAuthClaim]; !ok || json.Unmarshal(raw, &auth) != nil {
		return ""
	}
	return trimmed(auth.AccountID)
}

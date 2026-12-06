package oauth

import (
	"errors"
	"strings"
	"time"
)

type Token struct {
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token,omitempty"`
	TokenType    string    `json:"token_type,omitempty"`
	Scopes       []string  `json:"scopes,omitempty"`
	ExpiresAt    time.Time `json:"expires_at,omitempty"`
	Account      string    `json:"account,omitempty"`
	IDToken      string    `json:"id_token,omitempty"`
}

func (t Token) Expired(now time.Time) bool {
	return !t.ExpiresAt.IsZero() && !t.ExpiresAt.After(now)
}

func (t Token) NeedsRefresh(now time.Time, buffer time.Duration) bool {
	if t.ExpiresAt.IsZero() {
		return false
	}
	return !t.ExpiresAt.After(now.Add(buffer))
}

type Config struct {
	ClientID     string
	ClientSecret string
	Scopes       []string

	AuthorizationEndpoint       string
	TokenEndpoint               string
	DeviceAuthorizationEndpoint string
	RegistrationEndpoint        string
	IssuerURL                   string

	ExtraAuthParams map[string]string
}

var (
	ErrPKCEDowngrade         = errors.New("oauth: PKCE S256 is mandatory; plain is refused")
	ErrStateMismatch         = errors.New("oauth: callback state mismatch; possible CSRF, login aborted")
	ErrInsecureTokenEndpoint = errors.New("oauth: refusing to send credential to a non-https token endpoint")
	ErrUnsafeRedirect        = errors.New("oauth: refusing to follow a redirect from a credential endpoint")
	ErrNoRefreshToken        = errors.New("oauth: no refresh token available")
	ErrAuthorizationPending  = errors.New("oauth: authorization pending")
	ErrSlowDown              = errors.New("oauth: slow down")
)

func trimmed(s string) string { return strings.TrimSpace(s) }

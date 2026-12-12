package oauth

import (
	"errors"
	"fmt"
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
	Binding      *Binding  `json:"binding,omitempty"`
}

type Binding struct {
	BaseURL       string `json:"base_url"`
	ClientID      string `json:"client_id"`
	ClientSecret  string `json:"client_secret,omitempty"`
	TokenEndpoint string `json:"token_endpoint"`
}

func (b *Binding) Allows(baseURL string) bool {
	if b == nil {
		return false
	}
	want := normalizeBaseURL(b.BaseURL)
	return want != "" && want == normalizeBaseURL(baseURL)
}

type BindingMismatchError struct{ Bound string }

func (e *BindingMismatchError) Error() string {
	return fmt.Sprintf("%s (login vale para %q)", ErrBindingMismatch, e.Bound)
}

func (e *BindingMismatchError) Is(target error) bool { return target == ErrBindingMismatch }

func normalizeBaseURL(raw string) string {
	folded := []byte(raw)
	for i, c := range folded {
		if c >= 'A' && c <= 'Z' {
			folded[i] = c + ('a' - 'A')
		}
	}
	return strings.TrimRight(strings.TrimSpace(string(folded)), "/")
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
	Redirect        LoopbackRedirect
}

type LoopbackRedirect struct {
	Host string
	Port int
	Path string
}

var (
	ErrPKCEDowngrade         = errors.New("oauth: PKCE S256 is mandatory; plain is refused")
	ErrStateMismatch         = errors.New("oauth: callback state mismatch; possible CSRF, login aborted")
	ErrInsecureTokenEndpoint = errors.New("oauth: refusing to send credential to a non-https token endpoint")
	ErrUnsafeRedirect        = errors.New("oauth: refusing to follow a redirect from a credential endpoint")
	ErrNoRefreshToken        = errors.New("oauth: no refresh token available")
	ErrAuthorizationPending  = errors.New("oauth: authorization pending")
	ErrSlowDown              = errors.New("oauth: slow down")
	ErrNoBinding             = errors.New("oauth: stored login is not bound to a base URL")
	ErrBindingMismatch       = errors.New("oauth: stored login is bound to a different base URL")
)

func trimmed(s string) string { return strings.TrimSpace(s) }

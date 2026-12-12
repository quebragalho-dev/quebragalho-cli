package oauth

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const loginTimeout = 5 * time.Minute

const (
	loopbackBindHost    = "127.0.0.1"
	defaultCallbackPath = "/callback"
	maxLoopbackPort     = 65535
)

type listenFunc func(network, address string) (net.Listener, error)

func LoginLoopback(ctx context.Context, client *http.Client, cfg Config, open func(authURL string) error, now func() time.Time) (Token, error) {
	return loginLoopback(ctx, client, cfg, open, now, net.Listen)
}

func loginLoopback(ctx context.Context, client *http.Client, cfg Config, open func(authURL string) error, now func() time.Time, listen listenFunc) (Token, error) {
	if trimmed(cfg.ClientID) == "" {
		return Token{}, errors.New("oauth: no client_id configured")
	}
	if err := ValidateEndpointURL(cfg.TokenEndpoint); err != nil {
		return Token{}, err
	}
	callbackPath, err := cfg.Redirect.callbackPath()
	if err != nil {
		return Token{}, err
	}
	if now == nil {
		now = time.Now
	}
	pkce, err := NewPKCE()
	if err != nil {
		return Token{}, err
	}
	state, err := NewState()
	if err != nil {
		return Token{}, err
	}
	bindAddress := net.JoinHostPort(cfg.Redirect.bindHost(), strconv.Itoa(cfg.Redirect.Port))
	listener, err := listen("tcp", bindAddress)
	if err != nil {
		if cfg.Redirect.Port > 0 {
			return Token{}, fmt.Errorf("oauth: start loopback listener on %s (close any other login using this port and retry): %w", bindAddress, err)
		}
		return Token{}, fmt.Errorf("oauth: start loopback listener: %w", err)
	}
	defer func() { _ = listener.Close() }()
	redirectURI := cfg.Redirect.uri(listener.Addr(), callbackPath)
	authURL, err := BuildAuthorizationURL(cfg, pkce, state, redirectURI, nil)
	if err != nil {
		return Token{}, err
	}

	type result struct {
		code string
		err  error
	}
	results := make(chan result, 1)
	server := &http.Server{
		ReadHeaderTimeout: 10 * time.Second,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet || r.URL.Path != callbackPath {
				http.NotFound(w, r)
				return
			}
			code, parseErr := parseLoopbackCallback(r.URL.Query(), state)
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Referrer-Policy", "no-referrer")
			if errors.Is(parseErr, ErrStateMismatch) {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = io.WriteString(w, "Invalid authorization request.")
				return
			}
			if parseErr != nil {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = io.WriteString(w, "Authorization failed. You may close this window.")
			} else {
				_, _ = io.WriteString(w, "Authorization complete. You may close this window.")
			}
			select {
			case results <- result{code: code, err: parseErr}:
			default:
			}
		}),
	}
	go func() { _ = server.Serve(listener) }()
	defer func() { _ = server.Close() }()

	if err := open(authURL); err != nil {
		return Token{}, fmt.Errorf("oauth: open authorization URL: %w", err)
	}
	select {
	case res := <-results:
		if res.err != nil {
			return Token{}, res.err
		}
		return ExchangeCode(ctx, client, cfg, res.code, pkce.Verifier, redirectURI, now)
	case <-ctx.Done():
		return Token{}, ctx.Err()
	}
}

func (r LoopbackRedirect) callbackPath() (string, error) {
	if host := trimmed(r.Host); host != "" && !isLoopbackHost(host) {
		return "", fmt.Errorf("oauth: loopback redirect host %q is not a loopback address", host)
	}
	if r.Port < 0 || r.Port > maxLoopbackPort {
		return "", fmt.Errorf("oauth: loopback redirect port %d is out of range", r.Port)
	}
	path := trimmed(r.Path)
	if path == "" {
		return defaultCallbackPath, nil
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return path, nil
}

func (r LoopbackRedirect) bindHost() string {
	if ip := net.ParseIP(trimmed(r.Host)); ip != nil {
		return ip.String()
	}
	return loopbackBindHost
}

func (r LoopbackRedirect) uri(addr net.Addr, callbackPath string) string {
	host := loopbackBindHost
	if configured := trimmed(r.Host); configured != "" {
		host = configured
	}
	_, port, _ := net.SplitHostPort(addr.String())
	if r.Port > 0 {
		port = strconv.Itoa(r.Port)
	}
	return "http://" + net.JoinHostPort(host, port) + callbackPath
}

func parseLoopbackCallback(query url.Values, state string) (string, error) {
	if subtle.ConstantTimeCompare([]byte(query.Get("state")), []byte(state)) != 1 {
		return "", ErrStateMismatch
	}
	if code := query.Get("error"); code != "" {
		return "", fmt.Errorf("oauth: authorization denied (%s)", safeErrorCode(code))
	}
	code := query.Get("code")
	if strings.TrimSpace(code) == "" {
		return "", errors.New("oauth: authorization callback carried no code")
	}
	return code, nil
}

func safeErrorCode(code string) string {
	if len(code) > 64 {
		code = code[:64]
	}
	for _, r := range code {
		valid := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-' || r == '.'
		if !valid {
			return "invalid_error_code"
		}
	}
	return code
}

func (m *Manager) Login(ctx context.Context, name string, open func(authURL string) error) (Token, error) {
	cfg, flow, err := m.registry.ResolveConfig(name, m.env)
	if err != nil {
		return Token{}, err
	}
	if flow != FlowLoopback {
		return Token{}, fmt.Errorf("oauth: provider %q is set to the %s flow, which login does not support yet; use loopback", name, flow)
	}
	cfg, err = m.resolveEndpoints(ctx, cfg)
	if err != nil {
		return Token{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, loginTimeout)
	defer cancel()
	token, err := loginLoopback(ctx, m.client, cfg, open, m.now, m.listen)
	if err != nil {
		return Token{}, err
	}
	token.Binding = &Binding{ClientID: cfg.ClientID, ClientSecret: cfg.ClientSecret, TokenEndpoint: cfg.TokenEndpoint}
	return token, nil
}

func (m *Manager) LoginBound(ctx context.Context, name, baseURL string, open func(authURL string) error) (Token, error) {
	baseURL = trimmed(baseURL)
	if err := ValidateEndpointURL(baseURL); err != nil {
		return Token{}, fmt.Errorf("oauth: invalid base URL for login binding: %w", err)
	}
	token, err := m.Login(ctx, name, open)
	if err != nil {
		return Token{}, err
	}
	token.Binding.BaseURL = baseURL
	return token, nil
}

func (m *Manager) Save(name string, token Token) error {
	return m.store.Save(ProviderKey(name), token)
}

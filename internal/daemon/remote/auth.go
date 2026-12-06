package remote

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/quebragalho-dev/quebragalho-cli/internal/daemon"
)

const (
	EnvToken     = "QG_DAEMON_REMOTE_TOKEN"
	EnvTokenFile = "QG_DAEMON_REMOTE_TOKEN_FILE"
)

var ErrUnauthorized = errors.New("remote: não autorizado")

type Authenticator interface {
	Authenticate(token string) error
}

type TokenAuthenticator struct {
	token string
}

func NewTokenAuthenticator(token string) (*TokenAuthenticator, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, errors.New("remote: é necessário um token de autenticação não vazio")
	}
	return &TokenAuthenticator{token: token}, nil
}

func (a *TokenAuthenticator) Authenticate(token string) error {
	if subtle.ConstantTimeCompare([]byte(token), []byte(a.token)) == 1 {
		return nil
	}
	return ErrUnauthorized
}

func TokenFromEnv() (string, error) {
	if t := strings.TrimSpace(os.Getenv(EnvToken)); t != "" {
		return t, nil
	}
	if file := strings.TrimSpace(os.Getenv(EnvTokenFile)); file != "" {
		data, err := os.ReadFile(file)
		if err != nil {
			return "", fmt.Errorf("remote: ler o arquivo de token: %w", err)
		}
		t := strings.TrimSpace(string(data))
		if t == "" {
			return "", errors.New("remote: o arquivo de token está vazio")
		}
		return t, nil
	}
	return "", fmt.Errorf("remote: defina %s ou %s", EnvToken, EnvTokenFile)
}

type Attestation interface {
	Verify(meta map[string]string) error
}

type noopAttestation struct{}

func (noopAttestation) Verify(map[string]string) error { return nil }

const (
	ModeSession = "session"
	ModeBundle  = "bundle"
)

type authRequest struct {
	Token   string            `json:"token"`
	Version int               `json:"version"`
	Meta    map[string]string `json:"meta,omitempty"`
	Mode    string            `json:"mode,omitempty"`
}

type authResponse struct {
	OK      bool   `json:"ok"`
	Version int    `json:"version,omitempty"`
	Message string `json:"message,omitempty"`
}

func writeAuthRequest(w io.Writer, req authRequest) error {
	payload, err := json.Marshal(req)
	if err != nil {
		return err
	}
	return daemon.WriteFrame(w, daemon.KindCtrl, payload)
}

func readAuthRequest(r io.Reader) (authRequest, error) {
	kind, payload, err := daemon.ReadFrame(r)
	if err != nil {
		return authRequest{}, err
	}
	if kind != daemon.KindCtrl {
		return authRequest{}, errors.New("remote: expected auth frame")
	}
	var req authRequest
	if err := json.Unmarshal(payload, &req); err != nil {
		return authRequest{}, fmt.Errorf("remote: decode auth request: %w", err)
	}
	return req, nil
}

func writeAuthResponse(w io.Writer, resp authResponse) error {
	payload, err := json.Marshal(resp)
	if err != nil {
		return err
	}
	return daemon.WriteFrame(w, daemon.KindCtrl, payload)
}

func readAuthResponse(r io.Reader) (authResponse, error) {
	kind, payload, err := daemon.ReadFrame(r)
	if err != nil {
		return authResponse{}, err
	}
	if kind != daemon.KindCtrl {
		return authResponse{}, errors.New("remote: expected auth response frame")
	}
	var resp authResponse
	if err := json.Unmarshal(payload, &resp); err != nil {
		return authResponse{}, fmt.Errorf("remote: decode auth response: %w", err)
	}
	return resp, nil
}

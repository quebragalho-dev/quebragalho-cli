package mcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/oauth"
)

const tokenStoreSchemaVersion = 1
const mcpServerIdentityLength = 32
const maxOAuthTokenKeySegmentLength = 128
const maxMCPServerNameForIdentityToken = maxOAuthTokenKeySegmentLength - 1 - mcpServerIdentityLength

type StoredToken struct {
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token,omitempty"`
	TokenType    string    `json:"token_type,omitempty"`
	Scopes       []string  `json:"scopes,omitempty"`
	ExpiresAt    time.Time `json:"expires_at,omitempty"`
}

type TokenStatus struct {
	ServerName      string    `json:"serverName"`
	ServerIdentity  string    `json:"serverIdentity,omitempty"`
	HasToken        bool      `json:"hasToken"`
	HasRefreshToken bool      `json:"hasRefreshToken"`
	TokenType       string    `json:"tokenType,omitempty"`
	Scopes          []string  `json:"scopes,omitempty"`
	ExpiresAt       time.Time `json:"expiresAt,omitempty"`
	Expired         bool      `json:"expired"`
}

type TokenStoreOptions struct {
	FilePath   string
	LegacyPath string
	Env        map[string]string
	Now        func() time.Time
}

type TokenStore struct {
	store *oauth.Store
}

type tokenFile struct {
	SchemaVersion int                    `json:"schemaVersion"`
	Tokens        map[string]StoredToken `json:"tokens"`
}

func ResolveTokenStorePath(env map[string]string) (string, error) {
	return resolveMCPConfigPath(env, "QG_MCP_OAUTH_TOKENS_PATH", "mcp-oauth-tokens.json")
}

func NewTokenStore(options TokenStoreOptions) (*TokenStore, error) {
	now := options.Now
	if now == nil {
		now = time.Now
	}
	unified, err := oauth.NewStore(oauth.StoreOptions{
		FilePath: options.FilePath,
		Env:      options.Env,
		Now:      now,
	})
	if err != nil {
		return nil, err
	}
	store := &TokenStore{store: unified}

	legacyPath := strings.TrimSpace(options.LegacyPath)
	if legacyPath == "" && strings.TrimSpace(options.FilePath) == "" {
		legacyPath, err = ResolveTokenStorePath(options.Env)
		if err != nil {
			return nil, err
		}
	}
	if legacyPath != "" {
		if err := store.migrateLegacy(legacyPath); err != nil {
			return nil, err
		}
	}
	return store, nil
}

func (store *TokenStore) FilePath() string {
	return store.store.FilePath()
}

func (store *TokenStore) Save(serverName string, token StoredToken) error {
	key, err := mcpKey(serverName)
	if err != nil {
		return err
	}
	return store.store.Save(key, storedToOAuth(token))
}

func (store *TokenStore) SaveForServer(server Server, token StoredToken) error {
	key, err := mcpIdentityKey(server)
	if err != nil {
		return err
	}
	return store.store.Save(key, storedToOAuth(token))
}

func (store *TokenStore) Load(serverName string) (StoredToken, bool, error) {
	key, err := mcpKey(serverName)
	if err != nil {
		return StoredToken{}, false, err
	}
	token, ok, err := store.store.Load(key)
	if err != nil || !ok {
		return StoredToken{}, ok, err
	}
	return tokenToStored(token), true, nil
}

func (store *TokenStore) LoadForServer(server Server) (StoredToken, bool, error) {
	key, err := mcpIdentityKey(server)
	if err != nil {
		return StoredToken{}, false, err
	}
	token, ok, err := store.store.Load(key)
	if err != nil || ok {
		return tokenToStored(token), ok, err
	}
	if server.ProjectConfigured {
		return StoredToken{}, false, nil
	}
	legacy, ok, err := store.Load(server.Name)
	if err != nil || !ok {
		return StoredToken{}, ok, err
	}
	if err := store.store.Save(key, storedToOAuth(legacy)); err != nil {
		return StoredToken{}, false, err
	}
	return legacy, true, nil
}

func (store *TokenStore) Delete(serverName string) (bool, error) {
	key, err := mcpKey(serverName)
	if err != nil {
		return false, err
	}
	return store.store.Delete(key)
}

func (store *TokenStore) DeleteForServerName(serverName string) (bool, error) {
	name := strings.TrimSpace(serverName)
	if err := ValidateServerName(name); err != nil {
		return false, err
	}
	removed, err := store.Delete(name)
	if err != nil {
		return false, err
	}
	statuses, err := store.store.Status(oauth.KeyPrefixMCP)
	if err != nil {
		return removed, err
	}
	for _, status := range statuses {
		segment := strings.TrimPrefix(status.Key, oauth.KeyPrefixMCP)
		parsedName, _, ok := splitMCPIdentityKeySegment(segment)
		if !ok || parsedName != name {
			continue
		}
		deleted, err := store.store.Delete(status.Key)
		if err != nil {
			return removed, err
		}
		removed = removed || deleted
	}
	return removed, nil
}

func (store *TokenStore) Status() ([]TokenStatus, error) {
	statuses, err := store.store.Status(oauth.KeyPrefixMCP)
	if err != nil {
		return nil, err
	}
	out := make([]TokenStatus, 0, len(statuses))
	for _, s := range statuses {
		serverName, serverIdentity, _ := splitMCPIdentityKeySegment(strings.TrimPrefix(s.Key, oauth.KeyPrefixMCP))
		out = append(out, TokenStatus{
			ServerName:      serverName,
			ServerIdentity:  serverIdentity,
			HasToken:        s.HasToken,
			HasRefreshToken: s.HasRefreshToken,
			TokenType:       s.TokenType,
			Scopes:          s.Scopes,
			ExpiresAt:       s.ExpiresAt,
			Expired:         s.Expired,
		})
	}
	return out, nil
}

func (store *TokenStore) migrateLegacy(legacyPath string) error {
	legacyPath = filepath.Clean(legacyPath)
	if !filepath.IsAbs(legacyPath) {
		abs, err := filepath.Abs(legacyPath)
		if err != nil {
			return err
		}
		legacyPath = filepath.Clean(abs)
	}
	if legacyPath == store.store.FilePath() {
		return nil
	}
	data, err := os.ReadFile(legacyPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	var legacy tokenFile
	if err := json.Unmarshal(data, &legacy); err != nil {
		return nil
	}
	if legacy.SchemaVersion != tokenStoreSchemaVersion {
		return nil
	}
	for serverName, token := range legacy.Tokens {
		key, err := mcpKey(serverName)
		if err != nil {
			continue
		}
		if _, ok, loadErr := store.store.Load(key); loadErr == nil && ok {
			continue
		}
		if err := store.store.Save(key, storedToOAuth(token)); err != nil {
			return err
		}
	}
	if err := os.Rename(legacyPath, legacyPath+".migrated"); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func mcpKey(serverName string) (string, error) {
	name := strings.TrimSpace(serverName)
	if err := ValidateServerName(name); err != nil {
		return "", err
	}
	if hasMCPIdentitySuffix(name) {
		return "", fmt.Errorf("MCP OAuth server name %q cannot end with .<32 hex chars> because it collides with identity-bound token storage", name)
	}
	key := oauth.KeyPrefixMCP + name
	if err := oauth.ValidateKey(key); err != nil {
		return "", err
	}
	return key, nil
}

func mcpIdentityKey(server Server) (string, error) {
	name := strings.TrimSpace(server.Name)
	if err := ValidateServerName(name); err != nil {
		return "", err
	}
	if hasMCPIdentitySuffix(name) {
		return "", fmt.Errorf("MCP OAuth server name %q cannot end with .<32 hex chars> because it collides with identity-bound token storage", name)
	}
	identity := strings.TrimSpace(server.Identity)
	if len(name) > maxMCPServerNameForIdentityToken {
		return "", fmt.Errorf("MCP OAuth server name %q is too long for identity-bound token storage", name)
	}
	if len(identity) != mcpServerIdentityLength || !isMCPServerIdentity(identity) {
		return "", fmt.Errorf("MCP OAuth server %s has invalid identity %q", name, identity)
	}
	key := oauth.KeyPrefixMCP + name + "." + identity
	if err := oauth.ValidateKey(key); err != nil {
		return "", err
	}
	return key, nil
}

func splitMCPIdentityKeySegment(segment string) (string, string, bool) {
	index := strings.LastIndex(segment, ".")
	if index <= 0 || index == len(segment)-1 {
		return segment, "", false
	}
	identity := segment[index+1:]
	if len(identity) != mcpServerIdentityLength || !isMCPServerIdentity(identity) {
		return segment, "", false
	}
	return segment[:index], identity, true
}

func hasMCPIdentitySuffix(value string) bool {
	_, _, ok := splitMCPIdentityKeySegment(value)
	return ok
}

func isMCPServerIdentity(value string) bool {
	for _, ch := range value {
		if (ch >= '0' && ch <= '9') || (ch >= 'a' && ch <= 'f') || (ch >= 'A' && ch <= 'F') {
			continue
		}
		return false
	}
	return value != ""
}

func storedToOAuth(s StoredToken) oauth.Token {
	return oauth.Token{
		AccessToken:  s.AccessToken,
		RefreshToken: s.RefreshToken,
		TokenType:    s.TokenType,
		Scopes:       s.Scopes,
		ExpiresAt:    s.ExpiresAt,
	}
}

func FormatTokenStatuses(statuses []TokenStatus) string {
	if len(statuses) == 0 {
		return "No MCP OAuth tokens are stored."
	}
	var builder strings.Builder
	for index, status := range statuses {
		if index > 0 {
			builder.WriteByte('\n')
		}
		builder.WriteString(status.ServerName)
		if status.ServerIdentity != "" {
			builder.WriteString(" [")
			builder.WriteString(status.ServerIdentity)
			builder.WriteString("]")
		}
		builder.WriteString(": ")
		if !status.HasToken {
			builder.WriteString("no token")
			continue
		}
		builder.WriteString("token present")
		if status.HasRefreshToken {
			builder.WriteString(" (refreshable)")
		}
		if !status.ExpiresAt.IsZero() {
			if status.Expired {
				builder.WriteString(", expired at ")
			} else {
				builder.WriteString(", expires ")
			}
			builder.WriteString(status.ExpiresAt.UTC().Format(time.RFC3339))
		}
	}
	return builder.String()
}

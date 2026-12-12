package oauth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/envstr"
	"github.com/quebragalho-dev/quebragalho-cli/internal/fsutil"
	"github.com/quebragalho-dev/quebragalho-cli/internal/keyring"
	"github.com/quebragalho-dev/quebragalho-cli/internal/securefile"
	"github.com/quebragalho-dev/quebragalho-cli/internal/userdirs"
)

const (
	storeSchemaVersion = 1
	KeyPrefixProvider  = "provider:"
	KeyPrefixMCP       = "mcp:"
)

var keyPattern = regexp.MustCompile(`^(provider|mcp):[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

func ValidateKey(key string) error {
	if !keyPattern.MatchString(key) {
		return fmt.Errorf("oauth: invalid token key %q (want \"provider:<name>\" or \"mcp:<name>\")", key)
	}
	return nil
}

func ProviderKey(name string) string {
	return KeyPrefixProvider + strings.ToLower(strings.TrimSpace(name))
}

func FirstStored(store *Store, candidates []string) (Token, string, bool) {
	if store == nil {
		return Token{}, "", false
	}
	for _, name := range candidates {
		key := ProviderKey(name)
		if token, ok, err := store.Load(key); err == nil && ok {
			return token, key, true
		}
	}
	return Token{}, "", false
}

type Status struct {
	Key             string    `json:"key"`
	HasToken        bool      `json:"hasToken"`
	HasRefreshToken bool      `json:"hasRefreshToken"`
	TokenType       string    `json:"tokenType,omitempty"`
	Account         string    `json:"account,omitempty"`
	Scopes          []string  `json:"scopes,omitempty"`
	ExpiresAt       time.Time `json:"expiresAt,omitempty"`
	Expired         bool      `json:"expired"`
}

type StoreOptions struct {
	FilePath        string
	Env             map[string]string
	Now             func() time.Time
	Storage         string
	Encrypted       bool
	Keyring         KeyringClient
	KeyringLockPath string
}

type KeyringClient interface {
	Get(service, account string) (string, bool, error)
	Set(service, account, secret string) error
	Delete(service, account string) (bool, error)
	MaxSecretLen(service, account string) (int, bool)
}

const (
	keyringService = "qg"
	keyringAccount = "oauth-tokens"
)

const (
	keyringManifestPrefix = "zc1:"
	keyringChunkFamilyA   = "a"
	keyringChunkFamilyB   = "b"
	keyringMaxChunks      = 64
	keyringMinChunkLen    = 256
)

type Store struct {
	blob            blobStore
	crypter         *securefile.Crypter
	acceptPlaintext bool
	now             func() time.Time
	mu              sync.Mutex
}

type storeFile struct {
	SchemaVersion int              `json:"schemaVersion"`
	Tokens        map[string]Token `json:"tokens"`
}

func ResolveStorePath(env map[string]string) (string, error) {
	environment := userdirs.MapEnvironment(env)
	override, err := userdirs.OverridePath(envstr.Value(env, "QG_OAUTH_TOKENS_PATH"))
	if err != nil {
		return "", err
	}
	if override != "" {
		return override, nil
	}
	configHome, err := userdirs.ConfigHome(environment, userdirs.ConfigModeManual)
	if err != nil {
		if userdirs.IsHomeError(err) {
			return "", fmt.Errorf("oauth: resolve user home: %w", err)
		}
		return "", err
	}
	return filepath.Join(configHome, "qg", "oauth-tokens.json"), nil
}

func ResolveKeyringLockPath(env map[string]string) (string, error) {
	environment := userdirs.MapEnvironment(env)
	override, err := userdirs.OverridePath(envstr.Value(env, "QG_OAUTH_KEYRING_LOCK_PATH"))
	if err != nil {
		return "", err
	}
	if override != "" {
		return override, nil
	}
	home, err := userdirs.Home(environment)
	if err != nil {
		return "", fmt.Errorf("oauth: resolve user home for keyring lock: %w", err)
	}
	if resolved, err := filepath.EvalSymlinks(home); err == nil {
		home = resolved
	}
	return filepath.Join(home, ".qg", "oauth-keyring.lockfile"), nil
}

func NewStore(options StoreOptions) (*Store, error) {
	now := options.Now
	if now == nil {
		now = time.Now
	}
	storage := strings.ToLower(strings.TrimSpace(options.Storage))
	if storage == "" {
		storage = strings.ToLower(strings.TrimSpace(envstr.Value(options.Env, "QG_OAUTH_STORAGE")))
	}
	if storage == "" && options.Encrypted {
		storage = "encrypted-file"
	}
	acceptPlaintext := false
	if storage == "" {
		storage = "encrypted-file"
		acceptPlaintext = true
	}
	switch storage {
	case "file":
		path, err := resolveStoreFilePath(options)
		if err != nil {
			return nil, err
		}
		return &Store{blob: fileBlob{path: path}, now: now}, nil
	case "encrypted-file":
		path, err := resolveStoreFilePath(options)
		if err != nil {
			return nil, err
		}
		return &Store{blob: fileBlob{path: path}, crypter: securefile.NewCrypterWithTempDir(path+".secret", PublicationDir(path+".secret")), acceptPlaintext: acceptPlaintext, now: now}, nil
	case "keyring":
		kr := options.Keyring
		if kr == nil {
			osKeyring := keyring.New()
			if !osKeyring.Available() {
				return nil, fmt.Errorf("oauth: keyring storage requested but not available on %s; use file storage", runtime.GOOS)
			}
			kr = osKeyring
		}
		lockPath := strings.TrimSpace(options.KeyringLockPath)
		if lockPath == "" {
			lp, perr := ResolveKeyringLockPath(options.Env)
			if perr != nil {
				return nil, perr
			}
			lockPath = lp
		}
		return &Store{blob: keyringBlob{kr: kr, service: keyringService, account: keyringAccount, lockPath: lockPath}, now: now}, nil
	default:
		return nil, fmt.Errorf("oauth: unknown storage %q (want \"file\", \"encrypted-file\", or \"keyring\")", storage)
	}
}

func resolveStoreFilePath(options StoreOptions) (string, error) {
	filePath := options.FilePath
	var err error
	if strings.TrimSpace(filePath) == "" {
		filePath, err = ResolveStorePath(options.Env)
		if err != nil {
			return "", err
		}
	}
	if !filepath.IsAbs(filePath) {
		filePath, err = filepath.Abs(filePath)
		if err != nil {
			return "", err
		}
	}
	return filepath.Clean(filePath), nil
}

func (s *Store) FilePath() string { return s.blob.location() }

func (s *Store) Save(key string, token Token) error {
	if err := ValidateKey(key); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.blob.withLock(func() error {
		state, err := s.readState()
		if err != nil {
			return err
		}
		state.Tokens[key] = token
		return s.writeState(state)
	})
}

func (s *Store) Load(key string) (Token, bool, error) {
	if err := ValidateKey(key); err != nil {
		return Token{}, false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	state, err := s.readState()
	if err != nil {
		return Token{}, false, err
	}
	token, ok := state.Tokens[key]
	return token, ok, nil
}

func (s *Store) lockRefresh(ctx context.Context) (func(), error) {
	path := s.blob.refreshLockPath()
	if path == "" {
		return func() {}, nil
	}
	return acquireFileLockWithin(ctx, path, refreshLockTimeout)
}

func (s *Store) swap(key string, expected Token, next Token) (Token, error) {
	if err := ValidateKey(key); err != nil {
		return Token{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var result Token
	err := s.blob.withLock(func() error {
		state, err := s.readState()
		if err != nil {
			return err
		}
		stored, ok := state.Tokens[key]
		if !ok {
			return fmt.Errorf("%w for %q", ErrNoToken, key)
		}
		if !sameGrant(stored, expected) {
			result = stored
			return nil
		}
		state.Tokens[key] = next
		if err := s.writeState(state); err != nil {
			return err
		}
		result = next
		return nil
	})
	return result, err
}

func (s *Store) Delete(key string) (bool, error) {
	if err := ValidateKey(key); err != nil {
		return false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var removed bool
	err := s.blob.withLock(func() error {
		state, err := s.readState()
		if err != nil {
			return err
		}
		if _, ok := state.Tokens[key]; !ok {
			return nil
		}
		delete(state.Tokens, key)
		removed = true
		return s.writeState(state)
	})
	return removed, err
}

func (s *Store) Reset() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.blob.withLock(func() error {
		return s.blob.reset()
	})
}

func (s *Store) Status(prefix string) ([]Status, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	state, err := s.readState()
	if err != nil {
		return nil, err
	}
	keys := make([]string, 0, len(state.Tokens))
	for k := range state.Tokens {
		if prefix == "" || strings.HasPrefix(k, prefix) {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	now := s.now()
	out := make([]Status, 0, len(keys))
	for _, k := range keys {
		token := state.Tokens[k]
		out = append(out, Status{
			Key:             k,
			HasToken:        strings.TrimSpace(token.AccessToken) != "",
			HasRefreshToken: strings.TrimSpace(token.RefreshToken) != "",
			TokenType:       token.TokenType,
			Account:         token.Account,
			Scopes:          token.Scopes,
			ExpiresAt:       token.ExpiresAt,
			Expired:         token.Expired(now),
		})
	}
	return out, nil
}

func (s *Store) readState() (storeFile, error) {
	data, ok, err := s.blob.read()
	if err != nil {
		return storeFile{}, err
	}
	if !ok {
		return emptyStoreFile(), nil
	}
	if s.crypter != nil && (!s.acceptPlaintext || !json.Valid(data)) {
		data, err = s.crypter.Open(data)
		if err != nil {
			return storeFile{}, fmt.Errorf("oauth: decrypt token store at %s: %w", s.blob.location(), err)
		}
	}
	var state storeFile
	if err := json.Unmarshal(data, &state); err != nil {
		return storeFile{}, fmt.Errorf("oauth: invalid token store at %s: %w", s.blob.location(), err)
	}
	if state.SchemaVersion != storeSchemaVersion {
		return storeFile{}, fmt.Errorf("oauth: invalid token store at %s: unsupported schemaVersion", s.blob.location())
	}
	if state.Tokens == nil {
		state.Tokens = map[string]Token{}
	}
	for key := range state.Tokens {
		if err := ValidateKey(key); err != nil {
			return storeFile{}, fmt.Errorf("oauth: invalid token store at %s: %w", s.blob.location(), err)
		}
	}
	return state, nil
}

func (s *Store) writeState(state storeFile) error {
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	payload := append(data, '\n')
	if s.crypter != nil {
		payload, err = s.crypter.Seal(data)
		if err != nil {
			return err
		}
	}
	return s.blob.write(payload)
}

func emptyStoreFile() storeFile {
	return storeFile{SchemaVersion: storeSchemaVersion, Tokens: map[string]Token{}}
}

type blobStore interface {
	read() (data []byte, ok bool, err error)
	write(data []byte) error
	reset() error
	withLock(fn func() error) error
	refreshLockPath() string
	location() string
}

type fileBlob struct{ path string }

func (b fileBlob) reset() error {
	var errs []error
	if err := os.Remove(b.path); err != nil && !errors.Is(err, os.ErrNotExist) {
		errs = append(errs, err)
	}
	if err := os.Remove(b.path + ".secret"); err != nil && !errors.Is(err, os.ErrNotExist) {
		errs = append(errs, err)
	}
	for _, dir := range []string{b.path + ".publish", b.path + ".secret.publish"} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				errs = append(errs, err)
			}
			continue
		}
		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), "publish-") {
				if err := os.Remove(filepath.Join(dir, entry.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
					errs = append(errs, err)
				}
			}
		}
	}
	if err := os.Remove(b.path + ".secret.lock"); err != nil && !errors.Is(err, os.ErrNotExist) {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

func (b fileBlob) read() ([]byte, bool, error) {
	data, err := os.ReadFile(b.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, err
	}
	return data, true, nil
}

func (b fileBlob) write(data []byte) error {
	if err := os.MkdirAll(filepath.Dir(b.path), 0o700); err != nil {
		return err
	}
	if err := fsutil.WriteFileAtomicallyInDir(PublicationDir(b.path), b.path, data, 0o600); err != nil {
		return err
	}
	return nil
}

const PublicationDirSuffix = ".publish"

func PublicationDir(path string) string { return path + PublicationDirSuffix }

func (b fileBlob) withLock(fn func() error) error {
	unlock, err := acquireFileLock(b.path + ".lockfile")
	if err != nil {
		return err
	}
	defer unlock()
	return fn()
}

func (b fileBlob) refreshLockPath() string { return b.path + ".refresh.lockfile" }

func (b fileBlob) location() string { return b.path }

type keyringBlob struct {
	kr       KeyringClient
	service  string
	account  string
	lockPath string
}

type keyringManifest struct {
	live   string
	counts map[string]int
	digest string
}

func (b keyringBlob) corruptError(detail string) error {
	return fmt.Errorf("oauth: keyring token data at %s (account %q) %s; run `qg auth reset --confirm` (clears all OAuth logins and shared MCP tokens) or remove entries %q, %q.a.0..%d, and %q.b.0..%d to recover",
		b.location(), b.account, detail, b.account, b.account, keyringMaxChunks-1, b.account, keyringMaxChunks-1)
}

func (b keyringBlob) read() ([]byte, bool, error) {
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			time.Sleep(10 * time.Millisecond)
		}
		head, ok, err := b.kr.Get(b.service, b.account)
		if err != nil || !ok {
			return nil, ok, err
		}
		head = strings.TrimSpace(head)
		if !strings.HasPrefix(head, keyringManifestPrefix) {
			data, err := decodeKeyringBlob(head)
			if err != nil {
				lastErr = b.corruptError("contains invalid base64 data: " + err.Error())
				continue
			}
			return data, true, nil
		}
		manifest, err := parseKeyringManifest(head)
		if err != nil {
			lastErr = b.corruptError("has a malformed manifest (" + err.Error() + ")")
			continue
		}
		count := manifest.counts[manifest.live]
		var encoded strings.Builder
		var chunkErr error
		for index := range count {
			part, ok, err := b.kr.Get(b.service, b.chunkAccount(manifest.live, index))
			if err != nil {
				chunkErr = err
				break
			}
			if !ok {
				chunkErr = b.corruptError(fmt.Sprintf("is missing chunk %d of %d", index+1, count))
				break
			}
			encoded.WriteString(strings.TrimSpace(part))
		}
		if chunkErr != nil {
			lastErr = chunkErr
			continue
		}
		data, err := decodeKeyringBlob(encoded.String())
		if err != nil {
			lastErr = b.corruptError("contains invalid chunk data: " + err.Error())
			continue
		}
		if sum := sha256.Sum256(data); hex.EncodeToString(sum[:]) != manifest.digest {
			lastErr = b.corruptError("failed its integrity check")
			continue
		}
		return data, true, nil
	}
	return nil, false, lastErr
}

func (b keyringBlob) write(data []byte) error {
	encoded := base64.StdEncoding.EncodeToString(data)
	previous, err := b.readManifest()
	if err != nil {
		return err
	}
	if budget, bounded := b.kr.MaxSecretLen(b.service, b.account); !bounded || len(encoded) <= budget {
		return b.writeWhole(encoded, previous)
	}
	return b.writeChunked(data, encoded, previous)
}

func (b keyringBlob) writeWhole(encoded string, previous keyringManifest) error {
	if err := b.kr.Set(b.service, b.account, encoded); err != nil {
		return err
	}
	b.sweepCleanupAccount()
	err := b.deleteChunkRange(keyringChunkFamilyA, 0, previous.counts[keyringChunkFamilyA], nil)
	if err = b.deleteChunkRange(keyringChunkFamilyB, 0, previous.counts[keyringChunkFamilyB], err); err != nil {
		return fmt.Errorf("oauth: tokens were saved, but a superseded keyring entry at %s could not be removed: %w", b.location(), err)
	}
	return nil
}

func (b keyringBlob) writeChunked(data []byte, encoded string, previous keyringManifest) (retErr error) {
	b.sweepCleanupAccount()
	family := keyringChunkFamilyA
	if previous.live == keyringChunkFamilyA {
		family = keyringChunkFamilyB
	}
	budget, bounded := b.kr.MaxSecretLen(b.service, b.chunkAccount(family, keyringMaxChunks-1))
	if !bounded || budget < keyringMinChunkLen {
		return fmt.Errorf("oauth: keyring entries at %s hold at most %d bytes, too small to store the token blob; use file storage", b.location(), budget)
	}
	if len(encoded) > budget*keyringMaxChunks {
		return fmt.Errorf("oauth: token blob is %d encoded bytes, over the %d the keyring at %s can hold; use file storage", len(encoded), budget*keyringMaxChunks, b.location())
	}

	count := (len(encoded) + budget - 1) / budget
	if previous.live == "" {
		other := keyringChunkFamilyB
		if family == keyringChunkFamilyB {
			other = keyringChunkFamilyA
		}
		err := b.deleteChunkRange(family, count, keyringMaxChunks, nil)
		if err = b.deleteChunkRange(other, 0, keyringMaxChunks, err); err != nil {
			return err
		}
	} else if count > previous.counts[family] {
		reservation := keyringManifest{live: previous.live, counts: maps.Clone(previous.counts), digest: previous.digest}
		reservation.counts[family] = count
		if err := b.kr.Set(b.service, b.account, formatKeyringManifest(reservation)); err != nil {
			return err
		}
		previous.counts[family] = count
	}

	writtenChunks := 0
	defer func() {
		if retErr != nil && previous.live == "" && writtenChunks > 0 {
			if err := b.deleteChunkRange(family, 0, writtenChunks, nil); err != nil {
				_ = b.kr.Set(b.service, b.cleanupAccount(), fmt.Sprintf("%s:%d", family, writtenChunks))
				retErr = errors.Join(retErr, fmt.Errorf("cleanup orphaned migration chunks: %w", err))
			} else {
				_, _ = b.kr.Delete(b.service, b.cleanupAccount())
			}
		}
	}()

	for index := range count {
		offset := index * budget
		if err := b.kr.Set(b.service, b.chunkAccount(family, index), encoded[offset:min(offset+budget, len(encoded))]); err != nil {
			return err
		}
		writtenChunks++
	}
	if err := b.deleteChunkRange(family, count, previous.counts[family], nil); err != nil {
		return err
	}

	next := keyringManifest{live: family, counts: maps.Clone(previous.counts), digest: hexDigest(data)}
	next.counts[family] = count
	if err := b.kr.Set(b.service, b.account, formatKeyringManifest(next)); err != nil {
		return err
	}

	retired := previous.live
	if retired == "" || next.counts[retired] == 0 {
		return nil
	}
	if err := b.deleteChunkRange(retired, 0, next.counts[retired], nil); err != nil {
		return fmt.Errorf("oauth: tokens were saved, but a superseded keyring entry at %s could not be removed: %w", b.location(), err)
	}
	return nil
}

func (b keyringBlob) reset() error {
	b.sweepCleanupAccount()
	_, bounded := b.kr.MaxSecretLen(b.service, b.account)
	if !bounded {
		var errs []error
		if _, err := b.kr.Delete(b.service, b.account); err != nil {
			errs = append(errs, fmt.Errorf("remove %s: %w", b.account, err))
		}
		_, _ = b.kr.Delete(b.service, b.cleanupAccount())
		return errors.Join(errs...)
	}

	manifest, err := b.readManifest()
	if err == nil && (manifest.live != "" || len(manifest.counts) > 0) {
		var delErr error
		delErr = b.deleteChunkRange(keyringChunkFamilyA, 0, manifest.counts[keyringChunkFamilyA], nil)
		delErr = b.deleteChunkRange(keyringChunkFamilyB, 0, manifest.counts[keyringChunkFamilyB], delErr)
		if _, kerr := b.kr.Delete(b.service, b.account); kerr != nil && delErr == nil {
			delErr = fmt.Errorf("remove %s: %w", b.account, kerr)
		}
		_, _ = b.kr.Delete(b.service, b.cleanupAccount())
		return delErr
	}

	var delErr error
	delErr = b.deleteChunkRange(keyringChunkFamilyA, 0, keyringMaxChunks, nil)
	delErr = b.deleteChunkRange(keyringChunkFamilyB, 0, keyringMaxChunks, delErr)
	if _, kerr := b.kr.Delete(b.service, b.account); kerr != nil && delErr == nil {
		delErr = fmt.Errorf("remove %s: %w", b.account, kerr)
	}
	_, _ = b.kr.Delete(b.service, b.cleanupAccount())
	return delErr
}

func (b keyringBlob) cleanupAccount() string {
	return b.account + ".cleanup"
}

func (b keyringBlob) sweepCleanupAccount() {
	raw, ok, err := b.kr.Get(b.service, b.cleanupAccount())
	if err != nil || !ok {
		return
	}
	raw = strings.TrimSpace(raw)
	if raw != "" {
		parts := strings.Split(raw, ":")
		if len(parts) == 2 {
			family := parts[0]
			if family == keyringChunkFamilyA || family == keyringChunkFamilyB {
				if count, err := strconv.Atoi(parts[1]); err == nil && count > 0 {
					manifest, err := b.readManifest()
					if err != nil {
						return
					}
					if manifest.live == family {
						_, _ = b.kr.Delete(b.service, b.cleanupAccount())
						return
					}
					if count > keyringMaxChunks {
						count = keyringMaxChunks
					}
					if err := b.deleteChunkRange(family, 0, count, nil); err != nil {
						return
					}
				}
			}
		}
	}
	_, _ = b.kr.Delete(b.service, b.cleanupAccount())
}

func (b keyringBlob) readManifest() (keyringManifest, error) {
	head, ok, err := b.kr.Get(b.service, b.account)
	if err != nil || !ok {
		return keyringManifest{counts: map[string]int{}}, err
	}
	head = strings.TrimSpace(head)
	if !strings.HasPrefix(head, keyringManifestPrefix) {
		return keyringManifest{counts: map[string]int{}}, nil
	}
	m, err := parseKeyringManifest(head)
	if err != nil {
		return keyringManifest{counts: map[string]int{}}, b.corruptError("has a malformed manifest (" + err.Error() + ")")
	}
	return m, nil
}

func (b keyringBlob) deleteChunkRange(family string, from, to int, prior error) error {
	for index := from; index < to; index++ {
		account := b.chunkAccount(family, index)
		if _, err := b.kr.Delete(b.service, account); err != nil && prior == nil {
			prior = fmt.Errorf("remove %s: %w", account, err)
		}
	}
	return prior
}

func (b keyringBlob) chunkAccount(family string, index int) string {
	return b.account + "." + family + "." + strconv.Itoa(index)
}

func (b keyringBlob) withLock(fn func() error) error {
	if b.lockPath == "" {
		return fn()
	}
	unlock, err := acquireFileLock(b.lockPath)
	if err != nil {
		return err
	}
	defer unlock()
	return fn()
}

func (b keyringBlob) refreshLockPath() string {
	if b.lockPath == "" {
		return ""
	}
	return strings.TrimSuffix(b.lockPath, ".lockfile") + ".refresh.lockfile"
}

func (b keyringBlob) location() string { return "keyring:" + b.service + "/" + b.account }

func decodeKeyringBlob(encoded string) ([]byte, error) {
	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, fmt.Errorf("oauth: decode keyring token blob: %w", err)
	}
	return data, nil
}

func hexDigest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func formatKeyringManifest(m keyringManifest) string {
	return keyringManifestPrefix + m.live +
		":" + strconv.Itoa(m.counts[keyringChunkFamilyA]) +
		":" + strconv.Itoa(m.counts[keyringChunkFamilyB]) +
		":" + m.digest
}

func parseKeyringManifest(head string) (keyringManifest, error) {
	malformed := func(detail string) (keyringManifest, error) {
		return keyringManifest{}, fmt.Errorf("oauth: keyring token manifest %s", detail)
	}
	fields := strings.Split(strings.TrimPrefix(head, keyringManifestPrefix), ":")
	if len(fields) != 4 {
		return malformed("is malformed")
	}
	m := keyringManifest{live: fields[0], counts: map[string]int{}, digest: fields[3]}
	if m.live != keyringChunkFamilyA && m.live != keyringChunkFamilyB {
		return malformed(fmt.Sprintf("names unknown generation %q", m.live))
	}
	for i, family := range []string{keyringChunkFamilyA, keyringChunkFamilyB} {
		count, err := strconv.Atoi(fields[i+1])
		if err != nil || count < 0 || count > keyringMaxChunks {
			return malformed(fmt.Sprintf("has invalid chunk count %q", fields[i+1]))
		}
		m.counts[family] = count
	}
	if m.counts[m.live] == 0 {
		return malformed("names a generation with no chunks")
	}
	if len(m.digest) != hex.EncodedLen(sha256.Size) {
		return malformed("has an invalid digest")
	}
	if _, err := hex.DecodeString(m.digest); err != nil {
		return malformed("has an invalid digest")
	}
	return m, nil
}

func FormatStatuses(statuses []Status) string {
	if len(statuses) == 0 {
		return "No OAuth provider logins are stored."
	}
	var b strings.Builder
	for i, st := range statuses {
		if i > 0 {
			b.WriteByte('\n')
		}
		name := strings.TrimPrefix(st.Key, KeyPrefixProvider)
		b.WriteString(name)
		b.WriteString(": ")
		if !st.HasToken {
			b.WriteString("no token")
			continue
		}
		b.WriteString("logged in")
		if st.Account != "" {
			b.WriteString(" as " + st.Account)
		}
		if st.HasRefreshToken {
			b.WriteString(" (refreshable)")
		}
		if !st.ExpiresAt.IsZero() {
			if st.Expired {
				b.WriteString(", expired at ")
			} else {
				b.WriteString(", expires ")
			}
			b.WriteString(st.ExpiresAt.UTC().Format(time.RFC3339))
		}
	}
	return b.String()
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

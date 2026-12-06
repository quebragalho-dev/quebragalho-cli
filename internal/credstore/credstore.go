package credstore

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/quebragalho-dev/quebragalho-cli/internal/fsutil"
	"github.com/quebragalho-dev/quebragalho-cli/internal/keyring"
	"github.com/quebragalho-dev/quebragalho-cli/internal/securefile"
)

const (
	keyringService = "qg"
	keyringPrefix  = "apikey:"

	encryptedFileName = "credentials.enc"
	plaintextFileName = "credentials.json"
)

type KeyringClient interface {
	Available() bool
	Set(service, account, secret string) error
	Get(service, account string) (string, bool, error)
	Delete(service, account string) (bool, error)
}

type Options struct {
	Dir     string
	Storage string
	Keyring KeyringClient
	Env     func(string) string
	GOOS    string
}

type Store struct {
	backend string
	kr      KeyringClient
	file    string
	crypter *securefile.Crypter
}

func New(options Options) (*Store, error) {
	env := options.Env
	if env == nil {
		env = os.Getenv
	}
	kr := options.Keyring
	if kr == nil {
		kr = keyring.New()
	}
	goos := strings.TrimSpace(options.GOOS)
	if goos == "" {
		goos = runtime.GOOS
	}
	storage := strings.TrimSpace(options.Storage)
	if storage == "" {
		storage = strings.TrimSpace(env("QG_CRED_STORAGE"))
	}
	if storage == "" {
		if goos == "darwin" && kr.Available() {
			storage = "keyring"
		} else {
			storage = "encrypted-file"
		}
	}

	switch storage {
	case "keyring":
		if !kr.Available() {
			return nil, fmt.Errorf("credstore: keyring requested but no OS keyring backend on this platform; use encrypted-file")
		}
		return &Store{backend: "keyring", kr: kr}, nil
	case "encrypted-file":
		if strings.TrimSpace(options.Dir) == "" {
			return nil, fmt.Errorf("credstore: Dir is required for encrypted-file storage")
		}
		path := filepath.Join(options.Dir, encryptedFileName)
		return &Store{backend: "encrypted-file", file: path, crypter: securefile.NewCrypter(path + ".secret")}, nil
	case "file":
		if strings.TrimSpace(options.Dir) == "" {
			return nil, fmt.Errorf("credstore: Dir is required for file storage")
		}
		return &Store{backend: "file", file: filepath.Join(options.Dir, plaintextFileName)}, nil
	default:
		return nil, fmt.Errorf("credstore: unknown storage %q (want \"keyring\", \"encrypted-file\", or \"file\")", storage)
	}
}

func (s *Store) Backend() string { return s.backend }

func (s *Store) Encrypted() bool { return s.backend == "keyring" || s.backend == "encrypted-file" }

func (s *Store) Set(provider, key string) (err error) {
	provider = normalizeProvider(provider)
	if provider == "" {
		return fmt.Errorf("credstore: provider is required")
	}
	if s.backend == "keyring" {
		return s.kr.Set(keyringService, keyringPrefix+provider, key)
	}
	release, err := s.acquireFileLock(true)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, release()) }()
	data, err := s.read()
	if err != nil {
		return err
	}
	data[provider] = key
	return s.write(data)
}

func (s *Store) Get(provider string) (value string, found bool, err error) {
	provider = normalizeProvider(provider)
	if provider == "" {
		return "", false, nil
	}
	if s.backend == "keyring" {
		return s.kr.Get(keyringService, keyringPrefix+provider)
	}
	release, err := s.acquireFileLock(false)
	if err != nil {
		return "", false, err
	}
	defer func() { err = errors.Join(err, release()) }()
	data, err := s.read()
	if err != nil {
		return "", false, err
	}
	key, ok := data[provider]
	return key, ok, nil
}

func (s *Store) Delete(provider string) (existed bool, err error) {
	provider = normalizeProvider(provider)
	if provider == "" {
		return false, nil
	}
	if s.backend == "keyring" {
		return s.kr.Delete(keyringService, keyringPrefix+provider)
	}
	release, err := s.acquireFileLock(true)
	if err != nil {
		return false, err
	}
	defer func() { err = errors.Join(err, release()) }()
	data, err := s.read()
	if err != nil {
		return false, err
	}
	if _, ok := data[provider]; !ok {
		return false, nil
	}
	delete(data, provider)
	return true, s.write(data)
}

func (s *Store) Providers() (names []string, err error) {
	if s.backend == "keyring" {
		return nil, nil
	}
	release, err := s.acquireFileLock(false)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, release()) }()
	data, err := s.read()
	if err != nil {
		return nil, err
	}
	names = make([]string, 0, len(data))
	for name := range data {
		names = append(names, name)
	}
	sort.Strings(names)
	return names, nil
}

func (s *Store) read() (map[string]string, error) {
	raw, err := os.ReadFile(s.file)
	if err != nil {
		if os.IsNotExist(err) {
			return map[string]string{}, nil
		}
		return nil, fmt.Errorf("credstore: read %s: %w", s.file, err)
	}
	if s.crypter != nil {
		raw, err = s.crypter.Open(raw)
		if err != nil {
			return nil, err
		}
	}
	data := map[string]string{}
	if len(raw) == 0 {
		return data, nil
	}
	if err := json.Unmarshal(raw, &data); err != nil {
		return nil, fmt.Errorf("credstore: parse %s: %w", s.file, err)
	}
	return data, nil
}

func (s *Store) write(data map[string]string) error {
	payload, err := json.Marshal(data)
	if err != nil {
		return fmt.Errorf("credstore: encode: %w", err)
	}
	if s.crypter != nil {
		payload, err = s.crypter.Seal(payload)
		if err != nil {
			return err
		}
	}
	if err := os.MkdirAll(filepath.Dir(s.file), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.file), filepath.Base(s.file)+".*.tmp")
	if err != nil {
		return fmt.Errorf("credstore: temp file: %w", err)
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("credstore: chmod: %w", err)
	}
	if _, err := tmp.Write(payload); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("credstore: write: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("credstore: sync: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("credstore: write: %w", err)
	}
	if err := fsutil.RenameWithRetry(tmpPath, s.file, nil); err != nil {
		return fmt.Errorf("credstore: publish: %w", err)
	}
	return nil
}

func (s *Store) lockPath() string { return s.file + ".lock" }

func filepathDir(path string) string { return filepath.Dir(path) }

func normalizeProvider(provider string) string {
	return strings.ToLower(strings.TrimSpace(provider))
}

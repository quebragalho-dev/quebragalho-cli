package oauth

import (
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	legacySecretHex = "46587710bad78334bd4c14d3ab9d30995580a48ee5be73c9d7ff27ae0984f391"
	legacyBlobHex   = "9789dade33e38308fe271a830bf0d99fe0d0751c92e7ff3346be4aa7459fbde9c0079321f5c613211f87c07da910b3ad7c2f1d3a7b0368c485596aeca15c4db95cdce6a126802b40bec94c3a3f2fe47874addef2ebb02ec74957ab274af1a78ca0c31e063ca17a9031da0bd175011b3d0396ca00b89eb80bef50eb3f848b2333f03d853c14f5ed11297b38242edc4705c62a6ec7e66a5440b53e523e9b3c85fbd3d9b9f2a4b75c7d6de3755488c6c50615f5d6d2526e54a41441818dfb11a839b503591121080c38415f863caad5953c5018462c394e31d8d2644c147954edb26f8064da40c09b6ebaeb3f61faf93f1ae7af8e13595c67dbe110c5d481b150c13701"
)

func TestEncryptedStoreReadsFileWrittenByLegacyBackend(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "oauth-tokens.json")
	secret, err := hex.DecodeString(legacySecretHex)
	if err != nil {
		t.Fatalf("decode legacy secret: %v", err)
	}
	blob, err := hex.DecodeString(legacyBlobHex)
	if err != nil {
		t.Fatalf("decode legacy blob: %v", err)
	}
	if err := os.WriteFile(path+".secret", secret, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, blob, 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := NewStore(StoreOptions{FilePath: path, Storage: "encrypted-file"})
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	got, ok, err := s.Load(ProviderKey("demo"))
	if err != nil || !ok {
		t.Fatalf("Load = %+v ok=%v err=%v, want the legacy login", got, ok, err)
	}
	if got.AccessToken != "fixture-access-123" || got.RefreshToken != "fixture-refresh-456" || got.Account != "me@x" {
		t.Fatalf("legacy login mismatch: %+v", got)
	}
}

func TestEncryptedStoreReclaimsOrphanSecretLock(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "oauth-tokens.json")
	lockPath := path + ".secret.lock"
	if err := os.WriteFile(lockPath, []byte("orphan-from-crash"), 0o600); err != nil {
		t.Fatal(err)
	}
	stale := time.Now().Add(-time.Minute)
	if err := os.Chtimes(lockPath, stale, stale); err != nil {
		t.Fatal(err)
	}
	s, err := NewStore(StoreOptions{FilePath: path, Storage: "encrypted-file"})
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	if err := s.Save(ProviderKey("demo"), Token{AccessToken: "after-crash"}); err != nil {
		t.Fatalf("Save with orphaned secret lock must reclaim it, got: %v", err)
	}
	got, ok, err := s.Load(ProviderKey("demo"))
	if err != nil || !ok || got.AccessToken != "after-crash" {
		t.Fatalf("Load = %+v ok=%v err=%v", got, ok, err)
	}
}

func newEncryptedStore(t *testing.T) (*Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "oauth-tokens.json")
	s, err := NewStore(StoreOptions{FilePath: path, Encrypted: true})
	if err != nil {
		t.Fatalf("NewStore(encrypted): %v", err)
	}
	return s, path
}

func TestNewStoreEncryptedFileStorageSelector(t *testing.T) {
	path := filepath.Join(t.TempDir(), "oauth-tokens.json")
	s, err := NewStore(StoreOptions{FilePath: path, Storage: "encrypted-file"})
	if err != nil {
		t.Fatalf("NewStore(encrypted-file): %v", err)
	}
	if err := s.Save(ProviderKey("demo"), Token{AccessToken: "super-secret-access"}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if strings.Contains(string(raw), "super-secret-access") || strings.Contains(string(raw), "schemaVersion") {
		t.Fatalf("Storage=encrypted-file did not encrypt at rest:\n%s", raw)
	}
	got, ok, err := s.Load(ProviderKey("demo"))
	if err != nil || !ok || got.AccessToken != "super-secret-access" {
		t.Fatalf("Load = %+v ok=%v err=%v", got, ok, err)
	}
}

func TestEncryptedStoreRoundTripAndCiphertextOnDisk(t *testing.T) {
	s, path := newEncryptedStore(t)
	tok := Token{AccessToken: "super-secret-access", RefreshToken: "super-secret-refresh", Account: "me@x"}
	if err := s.Save(ProviderKey("demo"), tok); err != nil {
		t.Fatalf("Save: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read file: %v", err)
	}
	if strings.Contains(string(raw), "super-secret-access") || strings.Contains(string(raw), "schemaVersion") {
		t.Fatalf("token file is not encrypted at rest:\n%s", raw)
	}
	if _, err := os.Stat(path + ".secret"); err != nil {
		t.Fatalf("secret file missing: %v", err)
	}
	s2, err := NewStore(StoreOptions{FilePath: path, Encrypted: true})
	if err != nil {
		t.Fatalf("NewStore 2: %v", err)
	}
	got, ok, err := s2.Load(ProviderKey("demo"))
	if err != nil || !ok || got.AccessToken != "super-secret-access" || got.Account != "me@x" {
		t.Fatalf("Load = %+v ok=%v err=%v", got, ok, err)
	}
	statuses, err := s2.Status(KeyPrefixProvider)
	if err != nil || len(statuses) != 1 {
		t.Fatalf("Status = %+v err=%v", statuses, err)
	}
	if removed, err := s2.Delete(ProviderKey("demo")); err != nil || !removed {
		t.Fatalf("Delete = %v %v", removed, err)
	}
}

func TestEncryptedStoreTamperFailsClosed(t *testing.T) {
	s, path := newEncryptedStore(t)
	if err := s.Save(ProviderKey("demo"), Token{AccessToken: "a"}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read file: %v", err)
	}
	if len(raw) == 0 {
		t.Fatal("encrypted token file is empty")
	}
	raw[len(raw)-1] ^= 0xff
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatalf("rewrite: %v", err)
	}
	if _, _, err := s.Load(ProviderKey("demo")); err == nil {
		t.Fatal("a tampered encrypted store must fail closed")
	}
}

func TestEncryptedStoreMissingSecretFailsClosed(t *testing.T) {
	s, path := newEncryptedStore(t)
	if err := s.Save(ProviderKey("demo"), Token{AccessToken: "a"}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if err := os.Remove(path + ".secret"); err != nil {
		t.Fatalf("remove secret: %v", err)
	}
	if _, _, err := s.Load(ProviderKey("demo")); err == nil {
		t.Fatal("missing secret must fail closed, not return empty")
	}
}

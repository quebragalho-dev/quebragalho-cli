package securefile

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestCreateSecretFileRetriesOnPermissionContention(t *testing.T) {
	secretPath := filepath.Join(t.TempDir(), "k.secret")
	attempts := 0
	origOpen := openSecretLockFile
	openSecretLockFile = func(path string, flag int, perm os.FileMode) (*os.File, error) {
		attempts++
		if attempts == 1 {
			return nil, os.ErrPermission
		}
		return os.OpenFile(path, flag, perm)
	}
	t.Cleanup(func() {
		openSecretLockFile = origOpen
	})

	secret, err := createSecretFile(secretPath, "")
	if err != nil {
		t.Fatalf("createSecretFile should retry on permission contention: %v", err)
	}
	if len(secret) != secretBytes {
		t.Fatalf("secret length = %d, want %d", len(secret), secretBytes)
	}
	if attempts < 2 {
		t.Fatalf("expected at least 2 lock attempts, got %d", attempts)
	}
}

func TestSealOpenRoundTrip(t *testing.T) {
	secret := filepath.Join(t.TempDir(), "k.secret")
	c := NewCrypter(secret)
	plain := []byte(`{"openai":{"type":"api","key":"sk-test-123"}}`)
	blob, err := c.Seal(plain)
	if err != nil {
		t.Fatalf("seal: %v", err)
	}
	if string(blob) == string(plain) {
		t.Fatal("blob must not equal plaintext")
	}
	info, err := os.Stat(secret)
	if err != nil {
		t.Fatalf("secret not created: %v", err)
	}
	// Windows doesn't honor Unix permission bits (Chmod only toggles read-only), so
	// the 0600 guarantee only holds on Unix.
	if runtime.GOOS != "windows" {
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Fatalf("secret perm = %o, want 600", perm)
		}
	}
	got, err := c.Open(blob)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if string(got) != string(plain) {
		t.Fatalf("round-trip = %q, want %q", got, plain)
	}
}

func TestOpenTamperedFailsClosed(t *testing.T) {
	c := NewCrypter(filepath.Join(t.TempDir(), "k.secret"))
	blob, err := c.Seal([]byte("secret-data"))
	if err != nil {
		t.Fatal(err)
	}
	blob[len(blob)-1] ^= 0xff
	if _, err := c.Open(blob); err == nil {
		t.Fatal("expected tampered blob to fail authentication")
	}
}

func TestOpenMissingSecretFailsClosed(t *testing.T) {
	c := NewCrypter(filepath.Join(t.TempDir(), "absent.secret"))
	if _, err := c.Open([]byte("0123456789012")); err == nil {
		t.Fatal("expected open with no secret to fail, not mint a new key")
	}
}

func TestOpenShortBlobFails(t *testing.T) {
	c := NewCrypter(filepath.Join(t.TempDir(), "k.secret"))
	if _, err := c.Seal([]byte("x")); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Open([]byte("short")); err == nil {
		t.Fatal("expected too-short blob to fail")
	}
}

// A secret file with the wrong size must fail closed with a size error,
// never silently pad, truncate, or mint a replacement: a short read could
// otherwise hand crypto a truncated key, and a long one could hide trailing
// attacker-controlled bytes.
func TestOpenWrongSizeSecretFailsClosed(t *testing.T) {
	for _, size := range []int{secretBytes - 1, secretBytes + 1} {
		path := filepath.Join(t.TempDir(), "k.secret")
		c := NewCrypter(path)
		blob, err := c.Seal([]byte("data")) // creates a valid secret first
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, make([]byte, size), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err = c.Open(blob)
		if err == nil {
			t.Fatalf("expected size %d secret to fail closed", size)
		}
		if !strings.Contains(err.Error(), "unexpected size") {
			t.Fatalf("size %d: error %q must name the wrong size", size, err)
		}
	}
}

func TestWrongSecretCannotDecrypt(t *testing.T) {
	dir := t.TempDir()
	a := NewCrypter(filepath.Join(dir, "a.secret"))
	blob, err := a.Seal([]byte("data"))
	if err != nil {
		t.Fatal(err)
	}
	b := NewCrypter(filepath.Join(dir, "b.secret"))
	if _, err := b.Open(blob); err == nil {
		t.Fatal("expected decryption under a different secret to fail")
	}
}

func TestCreateSecretFileReclaimsStaleLock(t *testing.T) {
	secretPath := filepath.Join(t.TempDir(), "k.secret")
	lockPath := secretPath + ".lock"

	if err := os.WriteFile(lockPath, []byte("99999-12345-1"), 0o600); err != nil {
		t.Fatal(err)
	}

	staleTime := time.Now().Add(-2 * secureLockStaleAfter)
	if err := os.Chtimes(lockPath, staleTime, staleTime); err != nil {
		t.Fatal(err)
	}

	secret, err := createSecretFile(secretPath, "")
	if err != nil {
		t.Fatalf("createSecretFile failed to reclaim stale lock: %v", err)
	}
	if len(secret) != secretBytes {
		t.Fatalf("secret length = %d, want %d", len(secret), secretBytes)
	}

	if _, err := os.Stat(lockPath); err == nil {
		t.Fatal("expected lock file to be cleaned up after successful acquisition")
	}
}

func TestSecretUsesCustomTempDir(t *testing.T) {
	dir := t.TempDir()
	secretPath := filepath.Join(dir, "sub", "k.secret")
	pubDir := secretPath + ".publish"
	c := NewCrypterWithTempDir(secretPath, pubDir)
	if _, err := c.Seal([]byte("data")); err != nil {
		t.Fatalf("Seal: %v", err)
	}
	if info, err := os.Stat(secretPath); err != nil || info.Size() != secretBytes {
		t.Fatalf("secret stat = %v size check err=%v, want 32 bytes", info, err)
	}
	pubEntries, err := os.ReadDir(pubDir)
	if err != nil {
		t.Fatalf("custom temp dir %s missing: %v", pubDir, err)
	}
	if len(pubEntries) != 0 {
		t.Fatalf("custom temp dir holds leftovers: %v", pubEntries)
	}
	hostEntries, err := os.ReadDir(filepath.Dir(secretPath))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range hostEntries {
		if name := entry.Name(); name != "k.secret" && name != "k.secret.lock" && name != "k.secret.publish" {
			t.Fatalf("unexpected sibling %q beside the secret; temp escaped the publication dir", name)
		}
	}
	legacy := NewCrypter(filepath.Join(dir, "plain.secret"))
	if _, err := legacy.Seal([]byte("data")); err != nil {
		t.Fatalf("Seal: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "plain.secret")); err != nil {
		t.Fatalf("default temp dir must stay beside the secret: %v", err)
	}
}

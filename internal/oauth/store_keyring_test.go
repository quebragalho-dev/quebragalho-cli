package oauth

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
)

type fakeKR struct {
	data       map[string]string
	budget     int
	failSet    func(account string) error
	sets       map[string]int
	deletes    map[string]int
	failDelete func(account string) error
}

func newFakeKR() *fakeKR {
	return &fakeKR{data: map[string]string{}, sets: map[string]int{}, deletes: map[string]int{}}
}

func newCappedFakeKR(budget int) *fakeKR {
	f := newFakeKR()
	f.budget = budget
	return f
}

func (f *fakeKR) Get(service, account string) (string, bool, error) {
	v, ok := f.data[service+"/"+account]
	return v, ok, nil
}
func (f *fakeKR) Set(service, account, secret string) error {
	if f.failSet != nil {
		if err := f.failSet(account); err != nil {
			return err
		}
	}
	if limit, bounded := f.MaxSecretLen(service, account); bounded && len(secret) > limit {
		return fmt.Errorf("keyring: secret too large (%d > %d)", len(secret), limit)
	}
	f.data[service+"/"+account] = secret
	f.sets[account]++
	return nil
}
func (f *fakeKR) Delete(service, account string) (bool, error) {
	if f.deletes == nil {
		f.deletes = map[string]int{}
	}
	f.deletes[account]++
	if f.failDelete != nil {
		if err := f.failDelete(account); err != nil {
			return false, err
		}
	}
	key := service + "/" + account
	_, ok := f.data[key]
	delete(f.data, key)
	return ok, nil
}
func (f *fakeKR) MaxSecretLen(_, account string) (int, bool) {
	if f.budget == 0 {
		return 0, false
	}
	limit := f.budget - len(account)
	if limit < 0 {
		limit = 0
	}
	return limit, true
}

func (f *fakeKR) chunkAccounts(family string) []string {
	var accounts []string
	for index := 0; index < keyringMaxChunks; index++ {
		account := keyringAccount + "." + family + "." + strconv.Itoa(index)
		if _, ok := f.data[keyringService+"/"+account]; ok {
			accounts = append(accounts, account)
		}
	}
	return accounts
}

func TestStoreKeyringBackendRoundTrip(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	kr := newFakeKR()
	s, err := NewStore(StoreOptions{Storage: "keyring", Keyring: kr})
	if err != nil {
		t.Fatalf("NewStore(keyring): %v", err)
	}
	if !strings.HasPrefix(s.FilePath(), "keyring:") {
		t.Fatalf("FilePath = %q, want keyring identifier", s.FilePath())
	}

	if err := s.Save(ProviderKey("demo"), Token{AccessToken: "a", RefreshToken: "r"}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	got, ok, err := s.Load(ProviderKey("demo"))
	if err != nil || !ok {
		t.Fatalf("Load: ok=%v err=%v", ok, err)
	}
	if got.AccessToken != "a" || got.RefreshToken != "r" {
		t.Fatalf("Load = %#v", got)
	}

	raw := kr.data[keyringService+"/"+keyringAccount]
	if raw == "" {
		t.Fatal("nothing stored in keyring")
	}
	if strings.Contains(raw, "access_token") {
		t.Fatalf("keyring blob is not encoded: %s", raw)
	}

	removed, err := s.Delete(ProviderKey("demo"))
	if err != nil || !removed {
		t.Fatalf("Delete: removed=%v err=%v", removed, err)
	}
	if _, ok, _ := s.Load(ProviderKey("demo")); ok {
		t.Fatal("token still present after delete")
	}
}

func TestNewStoreStorageSelection(t *testing.T) {
	if _, err := NewStore(StoreOptions{Storage: "bogus"}); err == nil {
		t.Fatal("unknown storage should error")
	}
	s, err := NewStore(StoreOptions{
		Env:     map[string]string{"QG_OAUTH_STORAGE": "keyring"},
		Keyring: newFakeKR(),
	})
	if err != nil {
		t.Fatalf("NewStore(env keyring): %v", err)
	}
	if !strings.HasPrefix(s.FilePath(), "keyring:") {
		t.Fatalf("env did not select keyring backend: %q", s.FilePath())
	}
	fileStore, err := NewStore(StoreOptions{FilePath: t.TempDir() + "/oauth-tokens.json"})
	if err != nil {
		t.Fatalf("NewStore(file): %v", err)
	}
	if strings.HasPrefix(fileStore.FilePath(), "keyring:") {
		t.Fatalf("default backend should be file, got %q", fileStore.FilePath())
	}
}

func TestStoreKeyringStatus(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	kr := newFakeKR()
	s, err := NewStore(StoreOptions{Storage: "keyring", Keyring: kr})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Save(ProviderKey("demo"), Token{AccessToken: "a"}); err != nil {
		t.Fatal(err)
	}
	statuses, err := s.Status(KeyPrefixProvider)
	if err != nil {
		t.Fatal(err)
	}
	if len(statuses) != 1 || statuses[0].Key != ProviderKey("demo") || !statuses[0].HasToken {
		t.Fatalf("status = %#v", statuses)
	}
}

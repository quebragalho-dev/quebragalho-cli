package oauth

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/lockutil"
)

const refreshTestBaseURL = "https://gw.example.com/v1"

type rotatingTokenServer struct {
	*httptest.Server
	calls  atomic.Int32
	mu     sync.Mutex
	used   map[string]int
	before func()
}

func newRotatingTokenServer(t *testing.T, delay time.Duration) *rotatingTokenServer {
	t.Helper()
	ts := &rotatingTokenServer{used: map[string]int{}}
	ts.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ts.calls.Add(1)
		_ = r.ParseForm()
		refresh := r.PostForm.Get("refresh_token")
		ts.mu.Lock()
		ts.used[refresh]++
		reused := ts.used[refresh] > 1
		before := ts.before
		ts.mu.Unlock()
		time.Sleep(delay)
		if before != nil {
			before()
		}
		w.Header().Set("Content-Type", "application/json")
		if reused {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token":  "at-after-" + refresh,
			"refresh_token": refresh + "-next",
			"expires_in":    3600,
		})
	}))
	t.Cleanup(ts.Close)
	return ts
}

func (ts *rotatingTokenServer) uses(refresh string) int {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	return ts.used[refresh]
}

func sharedStoreManagers(t *testing.T, count int) (string, []*Manager) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "tok.json")
	managers := make([]*Manager, 0, count)
	for range count {
		store, err := NewStore(StoreOptions{FilePath: path})
		if err != nil {
			t.Fatalf("NewStore: %v", err)
		}
		m, err := NewManager(ManagerOptions{Store: store, Env: map[string]string{}})
		if err != nil {
			t.Fatalf("NewManager: %v", err)
		}
		managers = append(managers, m)
	}
	return path, managers
}

func expiredBoundToken(ts *rotatingTokenServer, baseURL string) Token {
	return Token{
		AccessToken:  "at-1",
		RefreshToken: "rt-1",
		ExpiresAt:    time.Now().Add(-time.Minute),
		Binding:      &Binding{BaseURL: baseURL, ClientID: "client-1", TokenEndpoint: ts.URL + "/token"},
	}
}

func TestRefreshSerializesManagersSharingAStore(t *testing.T) {
	ts := newRotatingTokenServer(t, 150*time.Millisecond)
	_, managers := sharedStoreManagers(t, 2)
	key := ProviderKey("chatgpt")
	if err := managers[0].store.Save(key, expiredBoundToken(ts, refreshTestBaseURL)); err != nil {
		t.Fatalf("seed: %v", err)
	}

	const callers = 8
	start := make(chan struct{})
	var wg sync.WaitGroup
	got := make([]string, callers)
	errs := make([]error, callers)
	for i := range callers {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			got[i], errs[i] = managers[i%len(managers)].GetFreshFor(context.Background(), key, refreshTestBaseURL)
		}(i)
	}
	close(start)
	wg.Wait()

	for i := range got {
		if errs[i] != nil {
			t.Fatalf("caller %d: %v", i, errs[i])
		}
		if got[i] != "at-after-rt-1" {
			t.Fatalf("caller %d got %q, want the single refreshed token", i, got[i])
		}
	}
	if uses := ts.uses("rt-1"); uses != 1 || ts.calls.Load() != 1 {
		t.Fatalf("refresh token sent %d times in %d calls, want exactly one refresh", uses, ts.calls.Load())
	}
	stored, _, err := managers[1].store.Load(key)
	if err != nil || stored.RefreshToken != "rt-1-next" || stored.Binding == nil || stored.Binding.BaseURL != refreshTestBaseURL {
		t.Fatalf("stored = %+v, %v; want the rotated grant with its binding", stored, err)
	}
}

func TestForcedRefreshAdoptsGrantRotatedByAnotherWriter(t *testing.T) {
	ts := newRotatingTokenServer(t, 0)
	_, managers := sharedStoreManagers(t, 1)
	m := managers[0]
	key := ProviderKey("chatgpt")
	stale := expiredBoundToken(ts, refreshTestBaseURL)
	rotated := stale
	rotated.AccessToken, rotated.RefreshToken, rotated.ExpiresAt = "at-rotated", "rt-rotated", time.Now().Add(time.Hour)
	if err := m.store.Save(key, rotated); err != nil {
		t.Fatalf("seed: %v", err)
	}
	access, err := m.refreshAndSave(context.Background(), key, stale)
	if err != nil || access != "at-rotated" {
		t.Fatalf("refreshAndSave = (%q, %v), want the grant another writer stored", access, err)
	}
	if ts.calls.Load() != 0 {
		t.Fatalf("token endpoint hit %d times, want no refresh with the stale grant", ts.calls.Load())
	}

	rebound := rotated
	rebound.Binding = &Binding{BaseURL: "https://other.example.com/v1", ClientID: "client-1", TokenEndpoint: ts.URL + "/token"}
	if err := m.store.Save(key, rebound); err != nil {
		t.Fatalf("seed rebound: %v", err)
	}
	if _, err := m.refreshAndSave(context.Background(), key, stale); !errors.Is(err, ErrBindingMismatch) {
		t.Fatalf("refreshAndSave err = %v, want ErrBindingMismatch for a token bound elsewhere", err)
	}
}

func TestRefreshNeverResurrectsOrOverwritesConcurrentWrites(t *testing.T) {
	cases := []struct {
		name       string
		write      func(t *testing.T, store *Store, key string, seed Token)
		wantErr    error
		wantAccess string
	}{
		{
			name: "logout during refresh",
			write: func(t *testing.T, store *Store, key string, _ Token) {
				if _, err := store.Delete(key); err != nil {
					t.Errorf("delete: %v", err)
				}
			},
			wantErr: ErrNoToken,
		},
		{
			name: "new login during refresh",
			write: func(t *testing.T, store *Store, key string, seed Token) {
				login := seed
				login.AccessToken, login.RefreshToken, login.ExpiresAt = "at-login", "rt-login", time.Now().Add(time.Hour)
				if err := store.Save(key, login); err != nil {
					t.Errorf("save: %v", err)
				}
			},
			wantAccess: "at-login",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ts := newRotatingTokenServer(t, 0)
			_, managers := sharedStoreManagers(t, 2)
			m, other := managers[0], managers[1]
			key := ProviderKey("gemini")
			seed := expiredBoundToken(ts, refreshTestBaseURL)
			if err := m.store.Save(key, seed); err != nil {
				t.Fatalf("seed: %v", err)
			}
			ts.before = func() { tc.write(t, other.store, key, seed) }

			access, err := m.GetFreshFor(context.Background(), key, refreshTestBaseURL)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("GetFreshFor err = %v, want %v", err, tc.wantErr)
				}
				if _, ok, _ := m.store.Load(key); ok {
					t.Fatal("refresh resurrected a token removed while it was in flight")
				}
				return
			}
			if err != nil || access != tc.wantAccess {
				t.Fatalf("GetFreshFor = (%q, %v), want %q", access, err, tc.wantAccess)
			}
			if stored, _, _ := m.store.Load(key); stored.AccessToken != tc.wantAccess {
				t.Fatalf("stored access = %q, want the concurrent login kept", stored.AccessToken)
			}
		})
	}
}

func TestRefreshWaitsForTheCrossProcessLock(t *testing.T) {
	ts := newRotatingTokenServer(t, 0)
	path, managers := sharedStoreManagers(t, 1)
	m := managers[0]
	key := ProviderKey("chatgpt")
	if err := m.store.Save(key, expiredBoundToken(ts, refreshTestBaseURL)); err != nil {
		t.Fatalf("seed: %v", err)
	}
	held, err := lockutil.TryAcquireFileLock(path + ".refresh.lockfile")
	if err != nil {
		t.Fatalf("external holder: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	_, err = m.Handle401(ctx, key)
	cancel()
	if err == nil || !strings.Contains(err.Error(), "timed out acquiring token lock") {
		t.Fatalf("Handle401 err = %v, want it to wait on the refresh lock held by another process", err)
	}
	if ts.calls.Load() != 0 {
		t.Fatal("refreshed while another process held the refresh lock")
	}
	if err := held.Release(); err != nil {
		t.Fatalf("release: %v", err)
	}
	if access, err := m.Handle401(context.Background(), key); err != nil || access != "at-after-rt-1" {
		t.Fatalf("Handle401 after release = (%q, %v)", access, err)
	}
}

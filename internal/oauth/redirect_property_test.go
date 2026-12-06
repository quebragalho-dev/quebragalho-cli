package oauth

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestPostTokenNeverFollowsCredentialRedirectProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(20261207))
	statuses := []int{http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect}
	for iteration := 0; iteration < 80; iteration++ {
		secret := "secret-" + randomOAuthToken(rng, 12+rng.Intn(20))
		var targetHits atomic.Int32
		target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			targetHits.Add(1)
			if err := r.ParseForm(); err == nil {
				for key, values := range r.PostForm {
					for _, value := range values {
						if strings.Contains(value, secret) {
							t.Errorf("redirect target received %s containing the credential", key)
						}
					}
				}
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"access_token":"issued","token_type":"Bearer","expires_in":60}`)
		}))
		status := statuses[rng.Intn(len(statuses))]
		redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, target.URL+"/"+randomOAuthToken(rng, 4), status)
		}))
		form := url.Values{}
		form.Set("grant_type", []string{"authorization_code", "refresh_token"}[rng.Intn(2)])
		form.Set([]string{"code", "code_verifier", "refresh_token", "client_secret"}[rng.Intn(4)], secret)
		_, err := PostToken(context.Background(), http.DefaultClient, redirector.URL, form, Token{}, func() time.Time { return time.Unix(1000, 0) })
		if !errors.Is(err, ErrUnsafeRedirect) {
			t.Errorf("iteration %d: PostToken() error = %v, want ErrUnsafeRedirect for status %d", iteration, err, status)
		}
		if hits := targetHits.Load(); hits != 0 {
			t.Errorf("iteration %d: redirect target hits = %d, want 0 for status %d", iteration, hits, status)
		}
		redirector.Close()
		target.Close()
		if t.Failed() {
			return
		}
	}
}

func randomOAuthToken(rng *rand.Rand, length int) string {
	alphabet := "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	out := make([]byte, length)
	for index := range out {
		out[index] = alphabet[rng.Intn(len(alphabet))]
	}
	return string(out)
}

package update

import (
	"fmt"
	"math/rand"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestRequireSecureURLAcceptsExactlyHTTPSOrLoopbackHTTPProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(20261205))
	for iteration := 0; iteration < 240; iteration++ {
		scheme := randomUpdateScheme(rng)
		host, loopback := randomUpdateHost(rng)
		raw := (&url.URL{
			Scheme:   scheme,
			Host:     host,
			Path:     fmt.Sprintf("/release/%d", iteration),
			RawQuery: fmt.Sprintf("asset=%d", rng.Intn(1000)),
		}).String()
		err := requireSecureURL(raw)
		allowed := strings.EqualFold(scheme, "https") || (strings.EqualFold(scheme, "http") && loopback)
		if allowed && err != nil {
			t.Fatalf("iteration %d: %q must be accepted, got %v", iteration, raw, err)
		}
		if !allowed && err == nil {
			t.Fatalf("iteration %d: %q must be refused", iteration, raw)
		}
	}
}

func TestCheckUpdateRedirectRejectsEveryHTTPSDowngradeProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(20261206))
	for iteration := 0; iteration < 160; iteration++ {
		scheme := randomUpdateScheme(rng)
		host, _ := randomUpdateHost(rng)
		target, err := url.Parse((&url.URL{Scheme: scheme, Host: host, Path: "/artifact"}).String())
		if err != nil {
			t.Fatal(err)
		}
		source, err := url.Parse("https://releases.example.test/start")
		if err != nil {
			t.Fatal(err)
		}
		err = checkUpdateRedirect(&http.Request{URL: target}, []*http.Request{{URL: source}})
		if strings.EqualFold(scheme, "https") && err != nil {
			t.Fatalf("iteration %d: https redirect target %q must be accepted, got %v", iteration, target, err)
		}
		if !strings.EqualFold(scheme, "https") && err == nil {
			t.Fatalf("iteration %d: downgrade redirect target %q must be refused", iteration, target)
		}
	}
}

func randomUpdateScheme(rng *rand.Rand) string {
	schemes := []string{"http", "https", "ftp", "file", "ws", "HTTP", "HTTPS"}
	return schemes[rng.Intn(len(schemes))]
}

func randomUpdateHost(rng *rand.Rand) (string, bool) {
	loopback := []string{"localhost", "127.0.0.1", "127.20.30.40", "[::1]"}
	public := []string{"example.test", "releases.example.com", "10.0.0.8", "192.168.1.20", "172.16.4.2", "8.8.8.8", "[2001:db8::10]"}
	port := rng.Intn(40000) + 1024
	if rng.Intn(2) == 0 {
		return fmt.Sprintf("%s:%d", loopback[rng.Intn(len(loopback))], port), true
	}
	return fmt.Sprintf("%s:%d", public[rng.Intn(len(public))], port), false
}

//go:build !plan9

package providerio

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func wrapDialErrno(op string, errno syscall.Errno) error {
	return &net.OpError{Op: op, Net: "tcp", Err: os.NewSyscallError("connectex", errno)}
}

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestSendWithRetryDoesNotReplayTransportErrors(t *testing.T) {
	var calls int32
	client := &http.Client{Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		atomic.AddInt32(&calls, 1)
		return nil, errors.New("connection reset by peer")
	})}

	resp, err := SendWithRetry(context.Background(), client, http.MethodPost, "http://example.invalid", []byte("{}"), nil, 3)
	if resp != nil {
		if cerr := resp.Body.Close(); cerr != nil {
			t.Errorf("close response body: %v", cerr)
		}
	}
	if err == nil {
		t.Fatal("expected a transport error to surface")
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("transport error replayed %d times — a non-idempotent POST must not be retried, want 1", got)
	}
}

func TestSendWithRetryReplaysProvablyPreSendErrors(t *testing.T) {
	shrinkBackoff(t)
	cases := map[string]error{
		"errno refused (dial)":      wrapDialErrno("dial", syscall.ECONNREFUSED),
		"errno network unreachable": wrapDialErrno("dial", syscall.ENETUNREACH),
		"errno host unreachable":    wrapDialErrno("dial", syscall.EHOSTUNREACH),
		"dial string fallback":      &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connect: connection refused")},
		"tls handshake timeout":     errors.New("net/http: TLS handshake timeout"),
		"dns timeout":               &net.DNSError{Err: "server misbehaving", Name: "nope.invalid", IsTimeout: true},
	}
	for name, transportErr := range cases {
		t.Run(name, func(t *testing.T) {
			var calls int32
			client := &http.Client{Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
				atomic.AddInt32(&calls, 1)
				return nil, transportErr
			})}
			resp, err := SendWithRetry(context.Background(), client, http.MethodPost, "http://example.invalid", []byte("{}"), nil, 6)
			if resp != nil {
				_ = resp.Body.Close()
			}
			if err == nil {
				t.Fatal("expected the transport error to surface after retries are exhausted")
			}
			if got := atomic.LoadInt32(&calls); got != preSendMaxAttempts {
				t.Fatalf("pre-send error tried %d times, want %d (preSendMaxAttempts)", got, preSendMaxAttempts)
			}
		})
	}
}

func TestSendWithRetryDoesNotReplayAmbiguousTransportErrors(t *testing.T) {
	for name, transportErr := range map[string]error{
		"generic i/o timeout":                   errors.New("dial tcp 1.2.3.4:443: i/o timeout"),
		"broken pipe":                           errors.New("write tcp: broken pipe"),
		"unexpected eof":                        io.ErrUnexpectedEOF,
		"host unreachable on read is post-send": wrapDialErrno("read", syscall.EHOSTUNREACH),
		"net unreachable on write is post-send": wrapDialErrno("write", syscall.ENETUNREACH),
		"dns nxdomain":                          &net.DNSError{Err: "no such host", Name: "nope.invalid", IsNotFound: true},
	} {
		t.Run(name, func(t *testing.T) {
			var calls int32
			client := &http.Client{Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
				atomic.AddInt32(&calls, 1)
				return nil, transportErr
			})}
			resp, err := SendWithRetry(context.Background(), client, http.MethodPost, "http://example.invalid", []byte("{}"), nil, 3)
			if resp != nil {
				_ = resp.Body.Close()
			}
			if err == nil {
				t.Fatal("expected the transport error to surface")
			}
			if got := atomic.LoadInt32(&calls); got != 1 {
				t.Fatalf("ambiguous transport error replayed %d times, want 1 (no retry)", got)
			}
		})
	}
}

func TestIsPreSendTransportErrorRealRefusedDial(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := ln.Addr().String()
	if cerr := ln.Close(); cerr != nil {
		t.Fatalf("close listener: %v", cerr)
	}
	conn, dialErr := (&net.Dialer{Timeout: 2 * time.Second}).Dial("tcp", addr)
	if dialErr == nil {
		_ = conn.Close()
		t.Skip("expected a refused dial but the port accepted a connection")
	}
	if !isPreSendTransportError(dialErr) {
		t.Fatalf("real refused dial not classified pre-send: %v", dialErr)
	}
}

func TestIsPreSendTransportError(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"dns timeout", &net.DNSError{Err: "server misbehaving", Name: "x.invalid", IsTimeout: true}, true},
		{"dns temporary", &net.DNSError{Err: "server misbehaving", Name: "x.invalid", IsTemporary: true}, true},
		{"dns nxdomain is permanent", &net.DNSError{Err: "no such host", Name: "x.invalid", IsNotFound: true}, false},
		{"tls handshake timeout", errors.New("net/http: TLS handshake timeout"), true},
		{"errno refused (dial)", wrapDialErrno("dial", syscall.ECONNREFUSED), true},
		{"errno network unreachable (dial)", wrapDialErrno("dial", syscall.ENETUNREACH), true},
		{"errno host unreachable (dial)", wrapDialErrno("dial", syscall.EHOSTUNREACH), true},
		{"dial operror string fallback", &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connect: connection refused")}, true},
		{"host unreachable on read is post-send", wrapDialErrno("read", syscall.EHOSTUNREACH), false},
		{"net unreachable on write is post-send", wrapDialErrno("write", syscall.ENETUNREACH), false},
		{"errno reset is post-send", wrapDialErrno("read", syscall.ECONNRESET), false},
		{"flattened refused, no opError", errors.New("dial tcp 127.0.0.1:1: connect: connection refused"), false},
		{"connection reset", errors.New("read tcp: connection reset by peer"), false},
		{"broken pipe", errors.New("write tcp: broken pipe"), false},
		{"unexpected eof", io.ErrUnexpectedEOF, false},
		{"eof", io.EOF, false},
		{"generic io timeout", errors.New("dial tcp: i/o timeout"), false},
		{"context deadline", context.DeadlineExceeded, false},
		{"exclusion wins over inclusion", &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused / i/o timeout")}, false},
		{"unrelated", errors.New("some other error"), false},
	}
	for _, c := range cases {
		if got := isPreSendTransportError(c.err); got != c.want {
			t.Errorf("%s: isPreSendTransportError(%v) = %v, want %v", c.name, c.err, got, c.want)
		}
	}
}

func TestShouldRetryStatus(t *testing.T) {
	cases := map[int]bool{
		http.StatusOK:                  false,
		http.StatusBadRequest:          false,
		http.StatusNotFound:            false,
		http.StatusUnauthorized:        false,
		http.StatusTooManyRequests:     true,
		http.StatusServiceUnavailable:  true,
		http.StatusInternalServerError: false,
		http.StatusBadGateway:          false,
		http.StatusGatewayTimeout:      false,
	}
	for code, want := range cases {
		if got := ShouldRetryStatus(code); got != want {
			t.Errorf("ShouldRetryStatus(%d) = %v, want %v", code, got, want)
		}
	}
}

func TestRetryAfterParsesHeader(t *testing.T) {
	mk := func(value string) *http.Response {
		resp := &http.Response{Header: http.Header{}}
		if value != "" {
			resp.Header.Set("Retry-After", value)
		}
		return resp
	}
	if got := RetryAfter(mk("3")); got != 3*time.Second {
		t.Errorf("RetryAfter(\"3\") = %v, want 3s", got)
	}
	if got := RetryAfter(mk("")); got != 0 {
		t.Errorf("RetryAfter(absent) = %v, want 0", got)
	}
	if got := RetryAfter(mk("0")); got != 0 {
		t.Errorf("RetryAfter(\"0\") = %v, want 0", got)
	}
	if got := RetryAfter(mk("not-a-number")); got != 0 {
		t.Errorf("RetryAfter(garbage) = %v, want 0", got)
	}
	if got := RetryAfter(nil); got != 0 {
		t.Errorf("RetryAfter(nil) = %v, want 0", got)
	}
}

func TestBackoffReturnsFalseOnCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if Backoff(ctx, 5, 0) {
		t.Fatal("Backoff should return false when the context is already cancelled")
	}
}

func TestBackoffWaitsThenReturnsTrue(t *testing.T) {
	if !Backoff(context.Background(), 1, time.Millisecond) {
		t.Fatal("Backoff should return true after waiting out a short delay")
	}
}

func shrinkBackoff(t *testing.T) {
	t.Helper()
	savedRetry, savedPreSend := retryBackoffBase, preSendBackoffBase
	retryBackoffBase = time.Millisecond
	preSendBackoffBase = time.Millisecond
	t.Cleanup(func() {
		retryBackoffBase = savedRetry
		preSendBackoffBase = savedPreSend
	})
}

func TestShrinkBackoffForTest(t *testing.T) {
	origRetry, origPreSend := retryBackoffBase, preSendBackoffBase
	restore := ShrinkBackoffForTest()
	if retryBackoffBase != time.Millisecond || preSendBackoffBase != time.Millisecond {
		t.Fatalf("ShrinkBackoffForTest did not set bases to 1ms: got retry=%v, preSend=%v",
			retryBackoffBase, preSendBackoffBase)
	}
	restore()
	if retryBackoffBase != origRetry || preSendBackoffBase != origPreSend {
		t.Fatalf("restore() failed: got retry=%v, preSend=%v; want %v, %v",
			retryBackoffBase, preSendBackoffBase, origRetry, origPreSend)
	}
}

func TestBackoffWaitSchedule(t *testing.T) {
	cases := []struct {
		attempt    int
		retryAfter time.Duration
		want       time.Duration
	}{
		{1, 0, 2 * time.Second},
		{2, 0, 4 * time.Second},
		{3, 0, 8 * time.Second},
		{4, 0, 16 * time.Second},
		{5, 0, 30 * time.Second},
		{50, 0, 30 * time.Second},
		{1, 7 * time.Second, 7 * time.Second},
		{1, 5 * time.Minute, 30 * time.Second},
	}
	for _, c := range cases {
		if got := backoffWait(c.attempt, c.retryAfter); got != c.want {
			t.Errorf("backoffWait(%d, %v) = %v, want %v", c.attempt, c.retryAfter, got, c.want)
		}
	}
}

func TestPreSendBackoffWaitSchedule(t *testing.T) {
	cases := []struct {
		attempt int
		want    time.Duration
	}{
		{1, 500 * time.Millisecond},
		{2, 1 * time.Second},
		{3, 2 * time.Second},
		{50, 16 * time.Second},
	}
	for _, c := range cases {
		if got := preSendBackoffWait(c.attempt); got != c.want {
			t.Errorf("preSendBackoffWait(%d) = %v, want %v", c.attempt, got, c.want)
		}
	}
}

func TestSendWithRetryRetriesThenSucceeds(t *testing.T) {
	shrinkBackoff(t)
	var hits int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&hits, 1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	resp, err := SendWithRetry(context.Background(), server.Client(), http.MethodPost, server.URL, []byte("{}"), nil, 3)
	if err != nil {
		t.Fatalf("SendWithRetry returned error: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200 after retry", resp.StatusCode)
	}
	if got := atomic.LoadInt32(&hits); got != 2 {
		t.Fatalf("server hit %d times, want 2 (one failure + one success)", got)
	}
}

func TestSendWithRetryReturnsNonRetryableImmediately(t *testing.T) {
	var hits int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer server.Close()

	resp, err := SendWithRetry(context.Background(), server.Client(), http.MethodPost, server.URL, []byte("{}"), nil, 3)
	if err != nil {
		t.Fatalf("SendWithRetry returned error: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", resp.StatusCode)
	}
	if got := atomic.LoadInt32(&hits); got != 1 {
		t.Fatalf("server hit %d times, want 1 (no retry on 400)", got)
	}
}

func TestSendWithRetryReturnsLastResponseAfterMaxAttempts(t *testing.T) {
	shrinkBackoff(t)
	var hits int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()

	resp, err := SendWithRetry(context.Background(), server.Client(), http.MethodPost, server.URL, []byte("{}"), nil, 2)
	if err != nil {
		t.Fatalf("SendWithRetry returned error: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503 (exhausted retries surface the response)", resp.StatusCode)
	}
	if got := atomic.LoadInt32(&hits); got != 2 {
		t.Fatalf("server hit %d times, want 2 (maxAttempts)", got)
	}
}

func TestSendWithRetryFollowsRedirects(t *testing.T) {
	var calls int32
	client := &http.Client{Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		if atomic.AddInt32(&calls, 1) == 1 {
			return &http.Response{
				StatusCode: http.StatusTemporaryRedirect,
				Header:     http.Header{"Location": {"https://redirect-target.invalid/v1"}},
				Body:       http.NoBody,
				Request:    r,
			}, nil
		}
		return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody, Request: r}, nil
	})}

	resp, err := SendWithRetry(context.Background(), client, http.MethodPost, "https://origin.invalid/v1", []byte("{}"), nil, 3)
	if err != nil {
		t.Fatalf("a redirected completion must succeed: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200 (the redirect should have been followed)", resp.StatusCode)
	}
	if got := atomic.LoadInt32(&calls); got != 2 {
		t.Fatalf("transport called %d times, want 2 (origin then redirect target)", got)
	}
}

func TestSendWithRetryDoesNotReplayAfterRedirect(t *testing.T) {
	shrinkBackoff(t)
	var calls int32
	client := &http.Client{Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		if atomic.AddInt32(&calls, 1) == 1 {
			return &http.Response{
				StatusCode: http.StatusTemporaryRedirect,
				Header:     http.Header{"Location": {"https://redirect-target.invalid/v1"}},
				Body:       http.NoBody,
				Request:    r,
			}, nil
		}
		return nil, wrapDialErrno("dial", syscall.ECONNREFUSED)
	})}

	resp, err := SendWithRetry(context.Background(), client, http.MethodPost, "https://origin.invalid/v1", []byte("{}"), nil, 6)
	if resp != nil {
		_ = resp.Body.Close()
	}
	if err == nil {
		t.Fatal("expected the redirect-hop dial failure to surface as an error")
	}
	if got := atomic.LoadInt32(&calls); got != 2 {
		t.Fatalf("redirected POST was replayed: transport called %d times, want 2", got)
	}
}

func TestSendWithRetryPreservesCallerRedirectPolicy(t *testing.T) {
	var policyCalls int32
	client := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error {
			atomic.AddInt32(&policyCalls, 1)
			return http.ErrUseLastResponse
		},
		Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusTemporaryRedirect,
				Header:     http.Header{"Location": {"https://redirect-target.invalid/v1"}},
				Body:       http.NoBody,
				Request:    r,
			}, nil
		}),
	}

	resp, err := SendWithRetry(context.Background(), client, http.MethodPost, "https://origin.invalid/v1", []byte("{}"), nil, 3)
	if err != nil {
		t.Fatalf("caller policy asked to stop at the 3xx, so it must surface: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusTemporaryRedirect {
		t.Fatalf("status = %d, want the 307 surfaced per the caller's policy", resp.StatusCode)
	}
	if got := atomic.LoadInt32(&policyCalls); got != 1 {
		t.Fatalf("caller CheckRedirect called %d times, want 1 (it must not be discarded)", got)
	}
}

func TestSendWithRetryPreSendBudgetSurvivesStatusRetries(t *testing.T) {
	shrinkBackoff(t)
	var calls int32
	client := &http.Client{Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		if atomic.AddInt32(&calls, 1) <= 2 {
			return &http.Response{StatusCode: http.StatusTooManyRequests, Body: http.NoBody, Request: r}, nil
		}
		return nil, wrapDialErrno("dial", syscall.ECONNREFUSED)
	})}

	resp, err := SendWithRetry(context.Background(), client, http.MethodPost, "https://x.invalid/v1", []byte("{}"), nil, 6)
	if resp != nil {
		_ = resp.Body.Close()
	}
	if err == nil {
		t.Fatal("expected the exhausted pre-send failure to surface as an error")
	}
	if got := atomic.LoadInt32(&calls); got != 2+preSendMaxAttempts {
		t.Fatalf("pre-send budget eaten by status retries: transport called %d times, want %d (2 status + %d pre-send)", got, 2+preSendMaxAttempts, preSendMaxAttempts)
	}
}

func TestSendWithRetryStatusBudgetSurvivesPreSendRetries(t *testing.T) {
	shrinkBackoff(t)
	const maxAttempts = 3
	var calls int32
	client := &http.Client{Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		if atomic.AddInt32(&calls, 1) <= 2 {
			return nil, wrapDialErrno("dial", syscall.ECONNREFUSED)
		}
		return &http.Response{StatusCode: http.StatusTooManyRequests, Body: http.NoBody, Request: r}, nil
	})}

	resp, err := SendWithRetry(context.Background(), client, http.MethodPost, "https://x.invalid/v1", []byte("{}"), nil, maxAttempts)
	if err != nil {
		t.Fatalf("exhausted status retries surface the response, not an error: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429", resp.StatusCode)
	}
	if got := atomic.LoadInt32(&calls); got != 2+maxAttempts {
		t.Fatalf("status budget eaten by pre-send retries: transport called %d times, want %d (2 pre-send + %d status)", got, 2+maxAttempts, maxAttempts)
	}
}

func TestSendWithRetryRetriesRedirectedRetryableStatus(t *testing.T) {
	var calls int32
	client := &http.Client{Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		switch atomic.AddInt32(&calls, 1) {
		case 1, 3:
			return &http.Response{
				StatusCode: http.StatusTemporaryRedirect,
				Header:     http.Header{"Location": {"https://redirect-target.invalid/v1"}},
				Body:       http.NoBody,
				Request:    r,
			}, nil
		case 2:
			return &http.Response{StatusCode: http.StatusTooManyRequests, Body: http.NoBody, Request: r}, nil
		default:
			return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody, Request: r}, nil
		}
	})}

	resp, err := SendWithRetry(context.Background(), client, http.MethodPost, "https://origin.invalid/v1", []byte("{}"), nil, 3)
	if err != nil {
		t.Fatalf("a rate-limited completion behind a redirect must still retry: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200 after the retry succeeded", resp.StatusCode)
	}
	if got := atomic.LoadInt32(&calls); got != 4 {
		t.Fatalf("transport called %d times, want 4 (redirect, 429, redirect, 200)", got)
	}
}

func TestPreSendClassifiesConnectTimeouts(t *testing.T) {
	timeoutErr := &timeoutError{}
	for name, testCase := range map[string]struct {
		err  error
		want bool
	}{
		"dial timeout": {
			err:  &net.OpError{Op: "dial", Net: "tcp", Err: timeoutErr},
			want: true,
		},
		"proxy connect timeout": {
			err:  &net.OpError{Op: "proxyconnect", Net: "tcp", Err: timeoutErr},
			want: true,
		},
		"read timeout stays post-send": {
			err:  &net.OpError{Op: "read", Net: "tcp", Err: timeoutErr},
			want: false,
		},
		"write timeout stays post-send": {
			err:  &net.OpError{Op: "write", Net: "tcp", Err: timeoutErr},
			want: false,
		},
	} {
		t.Run(name, func(t *testing.T) {
			if got := isPreSendTransportError(testCase.err); got != testCase.want {
				t.Fatalf("isPreSendTransportError(%v) = %v, want %v", testCase.err, got, testCase.want)
			}
		})
	}
}

func TestPreSendClassifiesProxyConnectRefusal(t *testing.T) {
	err := &net.OpError{Op: "proxyconnect", Net: "tcp", Err: syscall.ECONNREFUSED}
	if !isPreSendTransportError(err) {
		t.Fatal("a refused proxy CONNECT was not classified pre-send; no request bytes reached the model host")
	}
	post := &net.OpError{Op: "read", Net: "tcp", Err: syscall.ECONNREFUSED}
	if isPreSendTransportError(post) {
		t.Fatal("a read-phase error was classified pre-send")
	}
}

type timeoutError struct{}

func (timeoutError) Error() string   { return "i/o timeout" }
func (timeoutError) Timeout() bool   { return true }
func (timeoutError) Temporary() bool { return true }

func TestPreSendBudgetResetsAfterSuccessfulHop(t *testing.T) {
	refused := &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}
	var calls int32
	client := &http.Client{Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		switch atomic.AddInt32(&calls, 1) {
		case 1, 2:
			return nil, refused
		case 3:
			return &http.Response{StatusCode: http.StatusTooManyRequests, Body: http.NoBody, Request: r}, nil
		case 4:
			return nil, refused
		default:
			return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody, Request: r}, nil
		}
	})}

	resp, err := SendWithRetry(context.Background(), client, http.MethodPost, "https://origin.invalid/v1", []byte("{}"), nil, 3)
	if err != nil {
		t.Fatalf("interleaved connect and status failures returned %v; the pre-send budget did not reset after the hop that reached the server", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if got := atomic.LoadInt32(&calls); got != 5 {
		t.Fatalf("transport called %d times, want 5 (dial, dial, 429, dial, 200)", got)
	}
}

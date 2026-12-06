package remote

import (
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/daemon"
)

const (
	defaultMaxConnections   = 32
	defaultHandshakeTimeout = 10 * time.Second
	defaultAuthFailDelay    = 250 * time.Millisecond
	defaultMaxBundleBytes   = 256 << 20
)

type Bridge struct {
	server           *daemon.Server
	auth             Authenticator
	attest           Attestation
	minVersion       int
	handshakeTimeout time.Duration
	authFailDelay    time.Duration
	bundleDir        string
	maxBundleBytes   int64
	log              func(string)
	sem              chan struct{}

	mu       sync.Mutex
	listener net.Listener
}

type BridgeOptions struct {
	Server           *daemon.Server
	Authenticator    Authenticator
	Attestation      Attestation
	MinVersion       int
	MaxConnections   int
	HandshakeTimeout time.Duration
	AuthFailDelay    time.Duration
	BundleDir        string
	MaxBundleBytes   int64
	Log              func(string)
}

func NewBridge(opts BridgeOptions) (*Bridge, error) {
	if opts.Server == nil {
		return nil, errors.New("remote: a ponte exige um servidor do daemon")
	}
	if opts.Authenticator == nil {
		return nil, errors.New("remote: a ponte exige um autenticador")
	}
	minVersion := opts.MinVersion
	if minVersion <= 0 {
		minVersion = daemon.ProtoVersion
	}
	maxConns := opts.MaxConnections
	if maxConns <= 0 {
		maxConns = defaultMaxConnections
	}
	handshakeTimeout := opts.HandshakeTimeout
	if handshakeTimeout <= 0 {
		handshakeTimeout = defaultHandshakeTimeout
	}
	authFailDelay := opts.AuthFailDelay
	switch {
	case authFailDelay < 0:
		authFailDelay = 0
	case authFailDelay == 0:
		authFailDelay = defaultAuthFailDelay
	}
	attest := opts.Attestation
	if attest == nil {
		attest = noopAttestation{}
	}
	maxBundleBytes := opts.MaxBundleBytes
	if maxBundleBytes <= 0 {
		maxBundleBytes = defaultMaxBundleBytes
	}
	return &Bridge{
		server:           opts.Server,
		auth:             opts.Authenticator,
		attest:           attest,
		minVersion:       minVersion,
		handshakeTimeout: handshakeTimeout,
		authFailDelay:    authFailDelay,
		bundleDir:        strings.TrimSpace(opts.BundleDir),
		maxBundleBytes:   maxBundleBytes,
		log:              opts.Log,
		sem:              make(chan struct{}, maxConns),
	}, nil
}

func (b *Bridge) logf(format string, args ...any) {
	if b.log != nil {
		b.log(fmt.Sprintf(format, args...))
	}
}

func (b *Bridge) ListenAndServeTLS(addr string, tlsConfig *tls.Config) error {
	if tlsConfig == nil {
		return errors.New("remote: a config de TLS é obrigatória; recusando servir uma ponte remota sem criptografia")
	}
	listener, err := tls.Listen("tcp", addr, tlsConfig)
	if err != nil {
		return fmt.Errorf("remote: escutar %s: %w", addr, err)
	}
	b.mu.Lock()
	b.listener = listener
	b.mu.Unlock()
	return b.Serve(listener)
}

func (b *Bridge) Close() error {
	b.mu.Lock()
	listener := b.listener
	b.listener = nil
	b.mu.Unlock()
	if listener != nil {
		return listener.Close()
	}
	return nil
}

func (b *Bridge) Serve(listener net.Listener) error {
	for {
		conn, err := listener.Accept()
		if err != nil {
			return err
		}
		select {
		case b.sem <- struct{}{}:
		default:
			b.logf("remote: refused connection (at capacity)")
			_ = conn.Close()
			continue
		}
		go func() {
			defer func() { <-b.sem }()
			b.handle(conn)
		}()
	}
}

func (b *Bridge) handle(conn net.Conn) {
	_ = conn.SetDeadline(time.Now().Add(b.handshakeTimeout))
	req, err := readAuthRequest(conn)
	if err != nil {
		_ = conn.Close()
		return
	}
	if req.Version < b.minVersion {
		b.deny(conn, "unsupported protocol version")
		return
	}
	if err := b.auth.Authenticate(req.Token); err != nil {
		b.deny(conn, "unauthorized")
		return
	}
	if err := b.attest.Verify(req.Meta); err != nil {
		b.deny(conn, "attestation failed")
		return
	}
	mode := req.Mode
	if mode == "" {
		mode = ModeSession
	}
	switch mode {
	case ModeSession:
	case ModeBundle:
		if b.bundleDir == "" {
			b.deny(conn, "bundle transfer not enabled")
			return
		}
	default:
		b.deny(conn, "unsupported mode")
		return
	}
	if err := writeAuthResponse(conn, authResponse{OK: true, Version: daemon.ProtoVersion}); err != nil {
		_ = conn.Close()
		return
	}
	_ = conn.SetDeadline(time.Time{})
	switch mode {
	case ModeBundle:
		b.handleBundle(conn)
	default:
		b.server.ServeConn(conn)
	}
}

func (b *Bridge) deny(conn net.Conn, message string) {
	if b.authFailDelay > 0 {
		time.Sleep(b.authFailDelay)
	}
	_ = writeAuthResponse(conn, authResponse{OK: false, Message: message})
	_ = conn.Close()
}

func ServerTLSConfig(certFile, keyFile string) (*tls.Config, error) {
	certFile = strings.TrimSpace(certFile)
	keyFile = strings.TrimSpace(keyFile)
	if certFile == "" || keyFile == "" {
		return nil, errors.New("remote: é necessário um cert e uma chave TLS para serve-remote")
	}
	cert, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return nil, fmt.Errorf("remote: carregar par de chaves TLS: %w", err)
	}
	return &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}, nil
}

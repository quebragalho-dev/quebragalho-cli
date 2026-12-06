package remote

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/daemon"
)

const defaultDialTimeout = 15 * time.Second

type RemoteConfig struct {
	Address    string
	Token      string
	CACertFile string
	ServerName string
	Timeout    time.Duration
}

func DialRemote(cfg RemoteConfig) (*daemon.Client, error) {
	conn, err := dialAuthenticated(cfg, ModeSession)
	if err != nil {
		return nil, err
	}
	client, err := daemon.NewClientConn(conn)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	return client, nil
}

func dialAuthenticated(cfg RemoteConfig, mode string) (net.Conn, error) {
	address := strings.TrimSpace(cfg.Address)
	if address == "" {
		return nil, errors.New("remote: o endereço é obrigatório")
	}
	token := strings.TrimSpace(cfg.Token)
	if token == "" {
		return nil, errors.New("remote: é necessário um token não vazio")
	}
	tlsConfig, err := clientTLSConfig(cfg)
	if err != nil {
		return nil, err
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = defaultDialTimeout
	}
	dialCtx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	dialer := &tls.Dialer{NetDialer: &net.Dialer{}, Config: tlsConfig}
	conn, err := dialer.DialContext(dialCtx, "tcp", address)
	if err != nil {
		return nil, fmt.Errorf("remote: discar %s: %w", address, err)
	}
	_ = conn.SetDeadline(time.Now().Add(timeout))
	if err := writeAuthRequest(conn, authRequest{Token: token, Version: daemon.ProtoVersion, Mode: mode}); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("remote: enviar autenticação: %w", err)
	}
	resp, err := readAuthResponse(conn)
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("remote: handshake de autenticação: %w", err)
	}
	if !resp.OK {
		_ = conn.Close()
		return nil, fmt.Errorf("%w: %s", ErrUnauthorized, resp.Message)
	}
	_ = conn.SetDeadline(time.Time{})
	return conn, nil
}

func clientTLSConfig(cfg RemoteConfig) (*tls.Config, error) {
	tc := &tls.Config{MinVersion: tls.VersionTLS12}
	serverName := strings.TrimSpace(cfg.ServerName)
	if serverName == "" {
		if host, _, err := net.SplitHostPort(cfg.Address); err == nil {
			serverName = host
		}
	}
	tc.ServerName = serverName
	if ca := strings.TrimSpace(cfg.CACertFile); ca != "" {
		pem, err := os.ReadFile(ca)
		if err != nil {
			return nil, fmt.Errorf("remote: ler o cert da CA: %w", err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, errors.New("remote: o arquivo de cert da CA não continha certificados")
		}
		tc.RootCAs = pool
	}
	return tc, nil
}

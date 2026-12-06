package lsp

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"time"
)

const shutdownGrace = 2 * time.Second

type Server struct {
	cmd    *exec.Cmd
	client *Client
	stdin  io.WriteCloser
}

func StartServer(ctx context.Context, command []string, rootPath string) (*Server, error) {
	if len(command) == 0 {
		return nil, errors.New("empty language-server command")
	}
	cmd := exec.Command(command[0], command[1:]...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		return nil, err
	}

	server := &Server{cmd: cmd, client: NewClient(stdout, stdin), stdin: stdin}
	if err := performInitialize(ctx, server.client, rootPath); err != nil {
		_ = server.Shutdown(context.Background())
		return nil, err
	}
	return server, nil
}

func (s *Server) Client() *Client {
	return s.client
}

func (s *Server) Shutdown(ctx context.Context) error {
	_, _ = s.client.Call(ctx, "shutdown", nil)
	_ = s.client.Notify(ctx, "exit", nil)
	_ = s.client.Close()
	_ = s.stdin.Close()

	if s.cmd == nil || s.cmd.Process == nil {
		return nil
	}
	done := make(chan struct{})
	go func() {
		_ = s.cmd.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
		_ = s.cmd.Process.Kill()
		<-done
	case <-time.After(shutdownGrace):
		_ = s.cmd.Process.Kill()
		<-done
	}
	return nil
}

func performInitialize(ctx context.Context, client *Client, rootPath string) error {
	params := InitializeParams{
		ProcessID:    os.Getpid(),
		RootURI:      PathToURI(rootPath),
		Capabilities: clientCapabilities(),
	}
	if _, err := client.Call(ctx, "initialize", params); err != nil {
		return err
	}
	return client.Notify(ctx, "initialized", map[string]any{})
}

func clientCapabilities() map[string]any {
	return map[string]any{
		"textDocument": map[string]any{
			"synchronization": map[string]any{
				"didSave":             true,
				"willSave":            false,
				"dynamicRegistration": false,
			},
			"publishDiagnostics": map[string]any{
				"relatedInformation": true,
			},
		},
	}
}

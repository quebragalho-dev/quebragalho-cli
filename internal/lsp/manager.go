package lsp

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"sync"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/workspacetrust"
)

const diagnosticsDebounce = 300 * time.Millisecond

type serverStarter func(ctx context.Context, command []string, root string) (lspServer, error)

func defaultStarter(ctx context.Context, command []string, root string) (lspServer, error) {
	return StartServer(ctx, command, root)
}

var ErrWorkspaceUntrusted = errors.New("language servers are disabled until this workspace is trusted (run `qg trust`)")

var isWorkspaceTrusted = workspacetrust.IsTrusted

func trustGatedStarter(next serverStarter) serverStarter {
	return func(ctx context.Context, command []string, root string) (lspServer, error) {
		trusted, err := isWorkspaceTrusted(root)
		if err != nil || !trusted {
			return nil, ErrWorkspaceUntrusted
		}
		return next(ctx, command, root)
	}
}

type Manager struct {
	workspaceRoot string
	debounce      time.Duration
	starter       serverStarter

	mu       sync.Mutex
	sessions map[string]*session
}

func NewManager(workspaceRoot string) *Manager {
	return newManagerWithStarter(workspaceRoot, trustGatedStarter(defaultStarter))
}

func newManagerWithStarter(workspaceRoot string, starter serverStarter) *Manager {
	return &Manager{
		workspaceRoot: workspaceRoot,
		debounce:      diagnosticsDebounce,
		starter:       starter,
		sessions:      map[string]*session{},
	}
}

func (m *Manager) Check(ctx context.Context, path, text string) ([]Diagnostic, error) {
	command, ok := ServerFor(path)
	if !ok {
		return nil, nil
	}
	languageID, _ := LanguageID(path)
	abs := m.absPath(path)
	uri := PathToURI(abs)

	sess, err := m.sessionFor(ctx, command)
	if err != nil {
		if isServerUnavailable(err) || errors.Is(err, ErrWorkspaceUntrusted) {
			return nil, nil
		}
		return nil, err
	}
	baseline := sess.publishBaseline()
	if err := sess.sync(ctx, abs, languageID, text); err != nil {
		return nil, err
	}
	if !sess.waitForDiagnostics(ctx, uri, m.debounce, baseline) {
		return nil, nil
	}
	return sess.diagnosticsFor(uri), nil
}

func (m *Manager) DiagnosticsFor(path string) []Diagnostic {
	command, ok := ServerFor(path)
	if !ok {
		return nil
	}
	m.mu.Lock()
	sess := m.sessions[command[0]]
	m.mu.Unlock()
	if sess == nil {
		return nil
	}
	return sess.diagnosticsFor(PathToURI(m.absPath(path)))
}

func (m *Manager) HasErrors(path string) bool {
	return hasErrors(m.DiagnosticsFor(path))
}

func (m *Manager) Shutdown(ctx context.Context) error {
	m.mu.Lock()
	sessions := m.sessions
	m.sessions = map[string]*session{}
	m.mu.Unlock()
	var (
		wg     sync.WaitGroup
		errsMu sync.Mutex
		errs   []error
	)
	for _, sess := range sessions {
		wg.Add(1)
		go func(sess *session) {
			defer wg.Done()
			if err := sess.server.Shutdown(ctx); err != nil {
				errsMu.Lock()
				errs = append(errs, err)
				errsMu.Unlock()
			}
		}(sess)
	}
	wg.Wait()
	return errors.Join(errs...)
}

func (m *Manager) sessionFor(ctx context.Context, command []string) (*session, error) {
	key := command[0]
	m.mu.Lock()
	if sess, ok := m.sessions[key]; ok {
		if !sess.client.IsClosed() {
			m.mu.Unlock()
			return sess, nil
		}
		delete(m.sessions, key)
		m.mu.Unlock()
		_ = sess.server.Shutdown(context.Background())
	} else {
		m.mu.Unlock()
	}

	server, err := m.starter(ctx, command, m.workspaceRoot)
	if err != nil {
		return nil, err
	}
	sess := newSession(server)

	m.mu.Lock()
	if existing, ok := m.sessions[key]; ok && !existing.client.IsClosed() {
		m.mu.Unlock()
		_ = server.Shutdown(context.Background())
		return existing, nil
	}
	m.sessions[key] = sess
	m.mu.Unlock()
	return sess, nil
}

func isServerUnavailable(err error) bool {
	return errors.Is(err, exec.ErrNotFound)
}

func (m *Manager) absPath(path string) string {
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Join(m.workspaceRoot, path)
}

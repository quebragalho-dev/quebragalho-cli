package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type Server struct {
	opts      ServerOptions
	startedAt time.Time

	mu              sync.Mutex
	listener        net.Listener
	conns           map[net.Conn]struct{}
	lock            *fileLock
	runtimeRoot     *os.Root
	runtimeDir      string
	socketRoot      *os.Root
	socketName      string
	statusRoot      *os.Root
	statusName      string
	statusCommitted bool

	ctx    context.Context
	cancel context.CancelFunc

	wg           sync.WaitGroup
	shutdownOnce sync.Once
	done         chan struct{}
}

type ServerOptions struct {
	Paths                Paths
	Manager              *SessionManager
	Pool                 *Pool
	Version              int
	Now                  func() time.Time
	Log                  func(string)
	isAlive              func(int) bool
	beforeStatusReplace  func()
	replaceStatusFile    func(root *os.Root, src, dst string) error
	syncStatusParent     func(root *os.Root) error
	afterRuntimeRootOpen func()
	beforeSocketBind     func()
	afterSocketPreflight func()
}

func NewServer(opts ServerOptions) (*Server, error) {
	if opts.Manager == nil || opts.Pool == nil {
		return nil, errors.New("daemon: server requires a Pool and SessionManager")
	}
	if opts.Paths.Socket == "" || opts.Paths.Lock == "" || opts.Paths.Status == "" {
		return nil, errors.New("daemon: server requires socket, lock, and status paths")
	}
	if opts.Version <= 0 {
		opts.Version = ProtoVersion
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Server{
		opts:   opts,
		ctx:    ctx,
		cancel: cancel,
		done:   make(chan struct{}),
		conns:  map[net.Conn]struct{}{},
	}, nil
}

func (s *Server) logf(format string, args ...any) {
	if s.opts.Log != nil {
		s.opts.Log(fmt.Sprintf(format, args...))
	}
}

func (s *Server) Serve() error {
	if err := checkSocketPathLength(s.opts.Paths.Socket); err != nil {
		return err
	}
	defaultRoot, isDefault, err := openDefaultRuntimeRoot(s.opts.Paths)
	if err != nil {
		return err
	}
	if isDefault {
		s.runtimeRoot = defaultRoot
		s.runtimeDir = filepath.Dir(s.opts.Paths.Socket)
		s.statusRoot = defaultRoot
		s.statusName = filepath.Base(s.opts.Paths.Status)
		if s.opts.afterRuntimeRootOpen != nil {
			s.opts.afterRuntimeRootOpen()
		}
		if err := runtimeRootStillNamesPath(defaultRoot, s.runtimeDir); err != nil {
			s.closeRuntimeRoots()
			return err
		}
	} else {
		if err := secureCustomRuntimeParents(s.opts.Paths); err != nil {
			return err
		}
		statusRoot, err := openStatusRoot(s.opts.Paths.Status)
		if err != nil {
			return fmt.Errorf("daemon: open status directory: %w", err)
		}
		s.statusRoot = statusRoot
		s.statusName = filepath.Base(s.opts.Paths.Status)
	}
	var lock *fileLock
	if s.runtimeRoot != nil {
		lock, err = acquireLockRoot(s.runtimeRoot, filepath.Base(s.opts.Paths.Lock), s.opts.Paths.Lock, s.opts.isAlive)
	} else {
		lock, err = acquireLock(s.opts.Paths.Lock, s.opts.isAlive)
	}
	if err != nil {
		s.closeRuntimeRoots()
		return err
	}
	s.lock = lock
	defer s.cleanup()

	if s.runtimeRoot != nil {
		if err := s.runtimeRoot.Remove(filepath.Base(s.opts.Paths.Socket)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("daemon: remove stale control socket: %w", err)
		}
		if s.opts.beforeSocketBind != nil {
			s.opts.beforeSocketBind()
		}
		if err := runtimeRootStillNamesPath(s.runtimeRoot, s.runtimeDir); err != nil {
			return err
		}
		if s.opts.afterSocketPreflight != nil {
			s.opts.afterSocketPreflight()
		}
	} else {
		_ = os.Remove(s.opts.Paths.Socket)
	}

	listener, err := net.Listen("unix", s.opts.Paths.Socket)
	if err != nil {
		return fmt.Errorf("daemon: bind control socket: %w", err)
	}
	s.mu.Lock()
	s.listener = listener
	s.mu.Unlock()
	if s.runtimeRoot != nil {
		boundRoot, boundName, err := captureBoundSocketRoot(s.opts.Paths.Socket)
		if err != nil {
			_ = listener.Close()
			return fmt.Errorf("daemon: capture bound control socket: %w", err)
		}
		s.socketRoot = boundRoot
		s.socketName = boundName
		if err := runtimeRootStillNamesPath(s.runtimeRoot, s.runtimeDir); err != nil {
			return err
		}
		info, err := s.runtimeRoot.Lstat(filepath.Base(s.opts.Paths.Socket))
		if err != nil || info.Mode()&os.ModeSocket == 0 {
			return fmt.Errorf("daemon: bound control socket is outside the secured runtime directory")
		}
	}
	select {
	case <-s.done:
		_ = listener.Close()
		s.wg.Wait()
		return nil
	default:
	}
	if err := s.hardenSocket(); err != nil {
		return fmt.Errorf("daemon: harden control socket: %w", err)
	}
	s.startedAt = s.opts.Now()
	if err := s.writeStatusFile(); err != nil {
		return err
	}
	s.logf("daemon listening on %s (pid %d)", s.opts.Paths.Socket, os.Getpid())

	for {
		conn, err := listener.Accept()
		if err != nil {
			select {
			case <-s.done:
				s.wg.Wait()
				return nil
			default:
				s.logf("accept error: %v", err)
				return fmt.Errorf("daemon: accept: %w", err)
			}
		}
		s.trackConn(conn)
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			defer s.untrackConn(conn)
			s.handleConn(conn)
		}()
	}
}

func (s *Server) trackConn(c net.Conn) {
	s.mu.Lock()
	select {
	case <-s.done:
		s.mu.Unlock()
		_ = c.Close()
		return
	default:
	}
	s.conns[c] = struct{}{}
	s.mu.Unlock()
}

func (s *Server) untrackConn(c net.Conn) {
	s.mu.Lock()
	delete(s.conns, c)
	s.mu.Unlock()
}

func (s *Server) Shutdown() {
	s.shutdownOnce.Do(func() {
		close(s.done)
		s.cancel()
		s.mu.Lock()
		if s.listener != nil {
			_ = s.listener.Close()
		}
		for c := range s.conns {
			_ = c.Close()
		}
		s.mu.Unlock()
		s.opts.Pool.Drain()
	})
}

func (s *Server) cleanup() {
	if s.listener != nil {
		_ = s.listener.Close()
	}
	if s.socketRoot != nil {
		if err := s.socketRoot.Remove(s.socketName); err != nil && !errors.Is(err, os.ErrNotExist) {
			s.logf("daemon: remove control socket: %v", err)
		}
	} else if s.runtimeRoot != nil {
		if err := s.runtimeRoot.Remove(filepath.Base(s.opts.Paths.Socket)); err != nil && !errors.Is(err, os.ErrNotExist) {
			s.logf("daemon: remove control socket: %v", err)
		}
	} else {
		_ = os.Remove(s.opts.Paths.Socket)
	}
	if s.statusRoot != nil {
		if s.statusCommitted {
			if err := s.statusRoot.Remove(s.statusName); err != nil && !errors.Is(err, os.ErrNotExist) {
				s.logf("daemon: remove status file: %v", err)
			}
		}
	}
	if s.lock != nil {
		_ = s.lock.release()
	}
	s.closeRuntimeRoots()
}

func (s *Server) hardenSocket() error {
	if s.runtimeRoot != nil {
		return hardenSocketFileRoot(s.runtimeRoot, filepath.Base(s.opts.Paths.Socket))
	}
	return hardenSocketFile(s.opts.Paths.Socket)
}

func (s *Server) closeRuntimeRoots() {
	if s.socketRoot != nil {
		if err := s.socketRoot.Close(); err != nil {
			s.logf("daemon: close bound socket directory: %v", err)
		}
	}
	s.socketRoot = nil
	if s.statusRoot != nil && s.statusRoot != s.runtimeRoot {
		if err := s.statusRoot.Close(); err != nil {
			s.logf("daemon: close status directory: %v", err)
		}
	}
	s.statusRoot = nil
	if s.runtimeRoot != nil {
		if err := s.runtimeRoot.Close(); err != nil {
			s.logf("daemon: close runtime directory: %v", err)
		}
	}
	s.runtimeRoot = nil
}

func (s *Server) writeStatusFile() error {
	status := StatusFile{
		PID:       os.Getpid(),
		Socket:    s.opts.Paths.Socket,
		Version:   s.opts.Version,
		StartedAt: s.startedAt,
	}
	data, err := json.MarshalIndent(status, "", "  ")
	if err != nil {
		return err
	}
	root := s.statusRoot
	ownedRoot := false
	if root == nil {
		var err error
		root, err = openStatusRoot(s.opts.Paths.Status)
		if err != nil {
			return fmt.Errorf("daemon: write status file: %w", err)
		}
		ownedRoot = true
	}
	committed, err := writeStatusFileAtomicallyRoot(root, filepath.Base(s.opts.Paths.Status), data, 0o600, s.opts.beforeStatusReplace, s.opts.replaceStatusFile, s.opts.syncStatusParent)
	if ownedRoot {
		if closeErr := root.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("close status directory: %w", closeErr))
		}
	}
	if committed {
		s.statusCommitted = true
	}
	if err != nil {
		if committed {
			s.logf("daemon: status file publication committed with warning: %v", err)
			return nil
		}
		return fmt.Errorf("daemon: write status file: %w", err)
	}
	return nil
}

func (s *Server) ServeConn(conn net.Conn) {
	s.trackConn(conn)
	defer s.untrackConn(conn)
	s.handleConn(conn)
}

func (s *Server) handleConn(conn net.Conn) {
	defer conn.Close()

	_ = conn.SetDeadline(time.Now().Add(handshakeTimeout))

	hello, err := ReadControl(conn)
	if err != nil {
		return
	}
	if hello.Type != CtrlHello {
		_ = WriteControl(conn, Ctrl{Type: CtrlError, Message: "expected hello"})
		return
	}
	version, ok := NegotiateVersion(hello.Version)
	if !ok {
		_ = WriteControl(conn, Ctrl{Type: CtrlError, Message: "unsupported protocol version"})
		return
	}
	if err := WriteControl(conn, Ctrl{Type: CtrlHelloOK, Version: version}); err != nil {
		return
	}

	cmd, err := ReadControl(conn)
	if err != nil {
		return
	}
	_ = conn.SetDeadline(time.Time{})
	switch cmd.Type {
	case CtrlRun:
		s.handleRun(conn, cmd)
	case CtrlAttach:
		s.handleAttach(conn, cmd)
	case CtrlStatus:
		s.handleStatus(conn)
	case CtrlShutdown:
		_ = WriteControl(conn, Ctrl{Type: CtrlAck, Message: "shutting down"})
		s.Shutdown()
	default:
		_ = WriteControl(conn, Ctrl{Type: CtrlError, Message: fmt.Sprintf("unknown command %q", cmd.Type)})
	}
}

func (s *Server) handleRun(conn net.Conn, cmd Ctrl) {
	if cmd.Session == "" {
		_ = WriteControl(conn, Ctrl{Type: CtrlError, Message: "run requires a session id"})
		return
	}
	args := cmd.Args
	if cmd.Prompt != "" {
		args = append(args, "--prompt", cmd.Prompt)
	}
	sess, err := s.opts.Manager.Start(s.ctx, WorkerSpec{Session: cmd.Session, Cwd: cmd.Cwd, Args: args})
	if err != nil {
		_ = WriteControl(conn, Ctrl{Type: CtrlError, Message: err.Error()})
		return
	}
	_ = WriteControl(conn, Ctrl{Type: CtrlAck, Session: sess.ID()})
	buffered, live, cancel := sess.Subscribe()
	defer cancel()
	s.streamToClient(conn, sess, buffered, live)
}

func (s *Server) handleAttach(conn net.Conn, cmd Ctrl) {
	if cmd.Session == "" {
		_ = WriteControl(conn, Ctrl{Type: CtrlError, Message: "attach requires a session id"})
		return
	}
	buffered, live, cancel, err := s.opts.Manager.Attach(cmd.Session)
	if err != nil {
		_ = WriteControl(conn, Ctrl{Type: CtrlError, Message: err.Error()})
		return
	}
	defer cancel()
	sess, _ := s.opts.Manager.Get(cmd.Session)
	_ = WriteControl(conn, Ctrl{Type: CtrlAck, Session: cmd.Session})
	s.streamToClient(conn, sess, buffered, live)
}

func (s *Server) streamToClient(conn net.Conn, sess *Session, buffered []string, live <-chan string) {
	for _, line := range buffered {
		select {
		case <-s.done:
			_ = WriteControl(conn, Ctrl{Type: CtrlEnd, Message: "daemon shutting down"})
			return
		default:
		}
		if err := WriteControl(conn, Ctrl{Type: CtrlData, Line: line}); err != nil {
			return
		}
	}
	for {
		select {
		case line, ok := <-live:
			if !ok {
				s.finishStream(conn, sess)
				return
			}
			if err := WriteControl(conn, Ctrl{Type: CtrlData, Line: line}); err != nil {
				return
			}
		case <-s.done:
			_ = WriteControl(conn, Ctrl{Type: CtrlEnd, Message: "daemon shutting down"})
			return
		}
	}
}

func (s *Server) finishStream(conn net.Conn, sess *Session) {
	if sess != nil {
		if err := sess.Err(); err != nil {
			_ = WriteControl(conn, Ctrl{Type: CtrlError, Session: sess.ID(), Message: err.Error()})
			return
		}
	}
	_ = WriteControl(conn, Ctrl{Type: CtrlEnd})
}

func (s *Server) handleStatus(conn net.Conn) {
	report := StatusReport{
		PID:        os.Getpid(),
		Version:    s.opts.Version,
		Socket:     s.opts.Paths.Socket,
		StartedAt:  s.startedAt,
		PoolSize:   s.opts.Pool.Size(),
		Workers:    s.opts.Pool.WorkerStats(),
		Sessions:   s.opts.Manager.Statuses(),
		QueueDepth: s.opts.Pool.QueueDepth(),
	}
	_ = WriteControl(conn, Ctrl{Type: CtrlStatusResult, Status: &report})
}

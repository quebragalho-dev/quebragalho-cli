package swarm

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/fsutil"
	"github.com/quebragalho-dev/quebragalho-cli/internal/lockutil"
)

type Mailbox struct {
	BaseDir         string
	MaxMessageBytes int
	MaxMessages     int
	LockTimeout     time.Duration

	rename func(src, dst string) error
}

const (
	defaultMaxMessageBytes = 64 * 1024
	defaultMaxMessages     = 1000
	defaultLockTimeout     = 5 * time.Second
	inboxFileMode          = 0o600
	inboxDirMode           = 0o700
)

var ErrMailboxFull = errors.New("swarm: mailbox is full")

var ErrMessageTooLarge = errors.New("swarm: message exceeds size cap")

type Message struct {
	From    string `json:"from"`
	To      string `json:"to"`
	Subject string `json:"subject,omitempty"`
	Body    string `json:"body"`
	Type    string `json:"type"`
	Read    bool   `json:"read"`
	Time    string `json:"time,omitempty"`
}

func NewMailbox(baseDir string) (*Mailbox, error) {
	if strings.TrimSpace(baseDir) == "" {
		return nil, errors.New("swarm: mailbox base dir is required")
	}
	abs, err := filepath.Abs(baseDir)
	if err != nil {
		return nil, fmt.Errorf("swarm: resolve mailbox base dir: %w", err)
	}
	return &Mailbox{
		BaseDir:         abs,
		MaxMessageBytes: defaultMaxMessageBytes,
		MaxMessages:     defaultMaxMessages,
		LockTimeout:     defaultLockTimeout,
	}, nil
}

var nameUnsafe = regexp.MustCompile(`[^a-zA-Z0-9\-_]`)

func sanitizeName(name string) string {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		trimmed = "default"
	}
	cleaned := nameUnsafe.ReplaceAllString(trimmed, "-")
	if cleaned == "" {
		return "unknown"
	}
	return cleaned
}

func (m *Mailbox) maxMessageBytes() int {
	if m.MaxMessageBytes > 0 {
		return m.MaxMessageBytes
	}
	return defaultMaxMessageBytes
}

func (m *Mailbox) maxMessages() int {
	if m.MaxMessages > 0 {
		return m.MaxMessages
	}
	return defaultMaxMessages
}

func (m *Mailbox) lockTimeout() time.Duration {
	if m.LockTimeout > 0 {
		return m.LockTimeout
	}
	return defaultLockTimeout
}

func (m *Mailbox) inboxPath(team, agent string) (string, error) {
	dir := filepath.Join(m.BaseDir, sanitizeName(team), "inboxes")
	path := filepath.Join(dir, sanitizeName(agent)+".json")
	if within, err := pathWithin(m.BaseDir, path); err != nil || !within {
		return "", fmt.Errorf("swarm: inbox path escapes base dir (team=%q agent=%q)", team, agent)
	}
	return path, nil
}

func pathWithin(base, target string) (bool, error) {
	rel, err := filepath.Rel(base, target)
	if err != nil {
		return false, err
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return false, nil
	}
	return true, nil
}

func (m *Mailbox) ensureInboxDir(inboxPath string) error {
	dir := filepath.Dir(inboxPath)
	if err := os.MkdirAll(dir, inboxDirMode); err != nil {
		return fmt.Errorf("swarm: create inbox dir: %w", err)
	}
	realBase, err := filepath.EvalSymlinks(m.BaseDir)
	if err != nil {
		return fmt.Errorf("swarm: resolve base dir: %w", err)
	}
	realDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return fmt.Errorf("swarm: resolve inbox dir: %w", err)
	}
	if within, err := pathWithin(realBase, realDir); err != nil || !within {
		return fmt.Errorf("swarm: inbox dir escapes base dir via symlink")
	}
	_ = os.Chmod(dir, inboxDirMode)
	_ = os.Chmod(filepath.Dir(dir), inboxDirMode)
	return nil
}

func (m *Mailbox) Send(team, recipient string, msg Message) error {
	path, err := m.inboxPath(team, recipient)
	if err != nil {
		return err
	}
	if msg.Type == "" {
		msg.Type = "message"
	}
	if msg.To == "" {
		msg.To = sanitizeName(recipient)
	}
	if msg.Time == "" {
		msg.Time = time.Now().UTC().Format(time.RFC3339)
	}
	encoded, err := json.Marshal(msg)
	if err != nil {
		return fmt.Errorf("swarm: encode message: %w", err)
	}
	if len(encoded) > m.maxMessageBytes() {
		return fmt.Errorf("%w: %d > %d bytes", ErrMessageTooLarge, len(encoded), m.maxMessageBytes())
	}
	if err := m.ensureInboxDir(path); err != nil {
		return err
	}
	release, err := acquireLock(m.BaseDir, path+".lock", m.lockTimeout())
	if err != nil {
		return err
	}
	defer release()

	messages, err := m.readLocked(path)
	if err != nil {
		return err
	}
	if len(messages) >= m.maxMessages() {
		return fmt.Errorf("%w: %d messages", ErrMailboxFull, len(messages))
	}
	messages = append(messages, msg)
	return m.atomicWriteJSON(path, messages)
}

func (m *Mailbox) ReadAndConsume(team, recipient string) ([]Message, error) {
	path, err := m.inboxPath(team, recipient)
	if err != nil {
		return nil, err
	}
	if err := m.ensureInboxDir(path); err != nil {
		return nil, err
	}
	release, err := acquireLock(m.BaseDir, path+".lock", m.lockTimeout())
	if err != nil {
		return nil, err
	}
	defer release()

	messages, err := m.readLocked(path)
	if err != nil {
		return nil, err
	}
	if len(messages) == 0 {
		return messages, nil
	}
	snapshot := make([]Message, len(messages))
	copy(snapshot, messages)
	changed := false
	for i := range messages {
		if !messages[i].Read {
			messages[i].Read = true
			changed = true
		}
	}
	if changed {
		if err := m.atomicWriteJSON(path, messages); err != nil {
			return nil, err
		}
	}
	return snapshot, nil
}

func (m *Mailbox) readLocked(path string) ([]Message, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("swarm: read inbox: %w", err)
	}
	if len(raw) == 0 {
		return nil, nil
	}
	if maxFile := m.maxMessages() * m.maxMessageBytes() * 2; len(raw) > maxFile {
		return nil, fmt.Errorf("swarm: inbox file too large (%d bytes)", len(raw))
	}
	var messages []Message
	if err := json.Unmarshal(raw, &messages); err != nil {
		return nil, fmt.Errorf("swarm: malformed inbox %s: %w", filepath.Base(path), err)
	}
	for i := range messages {
		if messages[i].Type == "" {
			messages[i].Type = "message"
		}
	}
	return messages, nil
}

func (m *Mailbox) atomicWriteJSON(path string, data any) error {
	encoded, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return fmt.Errorf("swarm: encode inbox: %w", err)
	}
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".inbox-*.tmp")
	if err != nil {
		return fmt.Errorf("swarm: create temp inbox: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(inboxFileMode); err != nil {
		tmp.Close()
		return fmt.Errorf("swarm: chmod temp inbox: %w", err)
	}
	if _, err := tmp.Write(encoded); err != nil {
		tmp.Close()
		return fmt.Errorf("swarm: write temp inbox: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("swarm: close temp inbox: %w", err)
	}
	if err := m.renameWithRetry(tmpName, path); err != nil {
		return fmt.Errorf("swarm: commit inbox: %w", err)
	}
	return nil
}

func acquireLock(root, lockPath string, timeout time.Duration) (func(), error) {
	deadline := time.Now().Add(timeout)
	for {
		lock, err := lockutil.TryAcquireFileLockAt(root, lockPath)
		if err == nil {
			return func() { _ = lock.Release() }, nil
		}
		if !errors.Is(err, lockutil.ErrLockHeld) {
			return nil, fmt.Errorf("swarm: acquire lock: %w", err)
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("swarm: timed out acquiring lock %s", filepath.Base(lockPath))
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func (m *Mailbox) renameWithRetry(src, dst string) error {
	return fsutil.RenameWithRetry(src, dst, m.rename)
}

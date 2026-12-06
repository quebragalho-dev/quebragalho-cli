package cron

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/fsutil"
)

const (
	StatusActive = "active"
	StatusPaused = "paused"
)

var ErrJobNotFound = errors.New("cron job not found")

type Job struct {
	ID        string    `json:"id"`
	Expr      string    `json:"expr"`
	Prompt    string    `json:"prompt"`
	Cwd       string    `json:"cwd,omitempty"`
	Model     string    `json:"model,omitempty"`
	Status    string    `json:"status"`
	FireCount int       `json:"fireCount"`
	NextRunAt time.Time `json:"nextRunAt"`
	CreatedAt time.Time `json:"createdAt"`
}

type RunRecord struct {
	JobID        string    `json:"jobId"`
	At           time.Time `json:"at"`
	ExitCode     int       `json:"exitCode"`
	SessionTitle string    `json:"sessionTitle,omitempty"`
	Error        string    `json:"error,omitempty"`
}

type StoreOptions struct {
	RootDir string
	Now     func() time.Time
}

type Store struct {
	root string
	now  func() time.Time
}

func NewStore(opts StoreOptions) *Store {
	root := opts.RootDir
	if root == "" {
		root = DefaultRoot(envMap())
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	return &Store{root: root, now: now}
}

func DefaultRoot(env map[string]string) string {
	dataHome := strings.TrimSpace(env["XDG_DATA_HOME"])
	home := strings.TrimSpace(env["HOME"])
	if home == "" {
		if userHome, err := os.UserHomeDir(); err == nil {
			home = userHome
		}
	}
	base := dataHome
	if base == "" {
		base = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(base, "qg", "cron")
}

func envMap() map[string]string {
	return map[string]string{"XDG_DATA_HOME": os.Getenv("XDG_DATA_HOME"), "HOME": os.Getenv("HOME")}
}

func (s *Store) Add(job Job) (Job, error) {
	if job.Status == "" {
		job.Status = StatusActive
	}
	job.CreatedAt = s.now().UTC()
	id, unlock, err := s.reserveID()
	if err != nil {
		return Job{}, err
	}
	defer unlock()
	job.ID = id
	if err := s.writeReservedJob(job); err != nil {
		return Job{}, err
	}
	return job, nil
}

func (s *Store) reserveID() (string, func(), error) {
	if err := os.MkdirAll(s.root, 0o700); err != nil {
		return "", nil, fmt.Errorf("create cron store root: %w", err)
	}
	base := s.now().UTC().Format("20060102-150405")
	for n := 0; n < 100; n++ {
		id := base
		if n > 0 {
			id = fmt.Sprintf("%s-%d", base, n)
		}
		unlock, err := s.lockJob(id)
		if err != nil {
			return "", nil, err
		}
		mkErr := os.Mkdir(s.jobDir(id), 0o700)
		if mkErr == nil {
			return id, unlock, nil
		}
		unlock()
		if errors.Is(mkErr, os.ErrExist) {
			continue
		}
		return "", nil, fmt.Errorf("reserve cron job id %q: %w", id, mkErr)
	}
	return "", nil, errors.New("could not allocate a unique cron job id")
}

func (s *Store) jobDir(id string) string { return filepath.Join(s.root, id) }

func validID(id string) bool {
	return id != "" && id != "." && id != ".." && !strings.ContainsAny(id, `/\`) && filepath.Base(id) == id
}

func (s *Store) writeJob(job Job) error {
	dir := s.jobDir(job.ID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(job, "", "  ")
	if err != nil {
		return err
	}
	tmp := filepath.Join(dir, "metadata.json.tmp")
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := fsutil.RenameWithRetry(tmp, filepath.Join(dir, "metadata.json"), nil); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func (s *Store) writeReservedJob(job Job) error {
	if err := s.writeJob(job); err != nil {
		if cleanupErr := os.RemoveAll(s.jobDir(job.ID)); cleanupErr != nil {
			return errors.Join(err, fmt.Errorf("remove failed cron job reservation: %w", cleanupErr))
		}
		return err
	}
	return nil
}

func (s *Store) Get(id string) (Job, error) {
	if !validID(id) {
		return Job{}, fmt.Errorf("invalid cron job id %q", id)
	}
	data, err := os.ReadFile(filepath.Join(s.jobDir(id), "metadata.json"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Job{}, fmt.Errorf("cron job %q: %w", id, ErrJobNotFound)
		}
		return Job{}, fmt.Errorf("read cron job %q: %w", id, err)
	}
	var job Job
	if err := json.Unmarshal(data, &job); err != nil {
		return Job{}, fmt.Errorf("cron job %q is corrupt: %w", id, err)
	}
	return job, nil
}

func (s *Store) Update(job Job) error {
	if !validID(job.ID) {
		return fmt.Errorf("invalid cron job id %q", job.ID)
	}
	unlock, err := s.lockJob(job.ID)
	if err != nil {
		return err
	}
	defer unlock()
	if _, err := os.Stat(s.jobDir(job.ID)); err != nil {
		return fmt.Errorf("cron job %q not found", job.ID)
	}
	return s.writeJob(job)
}

func (s *Store) Mutate(id string, mutate func(current Job, readErr error) (Job, error)) (Job, error) {
	if !validID(id) {
		return Job{}, fmt.Errorf("invalid cron job id %q", id)
	}
	unlock, err := s.lockJob(id)
	if err != nil {
		return Job{}, err
	}
	defer unlock()
	current, readErr := s.Get(id)
	if errors.Is(readErr, ErrJobNotFound) {
		return Job{}, ErrJobNotFound
	}
	next, err := mutate(current, readErr)
	if err != nil {
		return Job{}, err
	}
	if err := s.writeJob(next); err != nil {
		return Job{}, err
	}
	return next, nil
}

func (s *Store) Remove(id string) error {
	if !validID(id) {
		return fmt.Errorf("invalid cron job id %q", id)
	}
	unlock, err := s.lockJob(id)
	if err != nil {
		return err
	}
	defer unlock()
	if _, err := os.Stat(s.jobDir(id)); err != nil {
		return fmt.Errorf("cron job %q not found", id)
	}
	return os.RemoveAll(s.jobDir(id))
}

func (s *Store) List() ([]Job, error) {
	entries, err := os.ReadDir(s.root)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var jobs []Job
	var corrupt []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if _, statErr := os.Stat(filepath.Join(s.jobDir(e.Name()), "metadata.json")); statErr != nil {
			continue
		}
		job, gerr := s.Get(e.Name())
		if gerr != nil {
			corrupt = append(corrupt, e.Name())
			continue
		}
		jobs = append(jobs, job)
	}
	if len(corrupt) > 0 {
		return jobs, fmt.Errorf("skipped %d unreadable cron job(s): %s", len(corrupt), strings.Join(corrupt, ", "))
	}
	return jobs, nil
}

func (s *Store) AppendRun(id string, rec RunRecord) error {
	if !validID(id) {
		return fmt.Errorf("invalid cron job id %q", id)
	}
	unlock, err := s.lockJob(id)
	if err != nil {
		return err
	}
	defer unlock()
	if _, err := os.Stat(filepath.Join(s.jobDir(id), "metadata.json")); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	dir := s.jobDir(id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(dir, "runs.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	line, err := json.Marshal(rec)
	if err != nil {
		_ = f.Close()
		return err
	}
	if _, err := f.Write(append(line, '\n')); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func (s *Store) Runs(id string) ([]RunRecord, error) {
	if !validID(id) {
		return nil, fmt.Errorf("invalid cron job id %q", id)
	}
	f, err := os.Open(filepath.Join(s.jobDir(id), "runs.jsonl"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var runs []RunRecord
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		var rec RunRecord
		if json.Unmarshal(scanner.Bytes(), &rec) == nil {
			runs = append(runs, rec)
		}
	}
	return runs, scanner.Err()
}

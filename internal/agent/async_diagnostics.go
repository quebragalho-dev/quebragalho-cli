package agent

import (
	"context"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

var asyncDiagnosticsDrainTimeout = 3 * time.Second

var asyncDiagnosticsFinalDrainTimeout = 10 * time.Second

const asyncDiagnosticsNudge = "Diagnostics after your recent edits (fix any errors you introduced):\n"

type asyncDiagnostics struct {
	check         func(context.Context, string) string
	workspaceRoot string

	mu      sync.Mutex
	queue   []string
	queued  map[string]bool
	results map[string]string
	working chan struct{}
}

func newAsyncDiagnostics(check func(context.Context, string) string, workspaceRoot string) *asyncDiagnostics {
	if check == nil {
		return nil
	}
	return &asyncDiagnostics{
		check:         check,
		workspaceRoot: workspaceRoot,
		queued:        map[string]bool{},
		results:       map[string]string{},
	}
}

func (diagnostics *asyncDiagnostics) enqueue(ctx context.Context, files []string) {
	if diagnostics == nil || len(files) == 0 {
		return
	}
	diagnostics.mu.Lock()
	defer diagnostics.mu.Unlock()
	for _, file := range files {
		path := diagnostics.absPath(file)
		if diagnostics.queued[path] {
			continue
		}
		diagnostics.queued[path] = true
		delete(diagnostics.results, path)
		diagnostics.queue = append(diagnostics.queue, path)
	}
	if diagnostics.working == nil && len(diagnostics.queue) > 0 {
		done := make(chan struct{})
		diagnostics.working = done
		go diagnostics.work(ctx, done)
	}
}

func (diagnostics *asyncDiagnostics) work(ctx context.Context, done chan struct{}) {
	defer close(done)
	for {
		diagnostics.mu.Lock()
		if len(diagnostics.queue) == 0 || ctx.Err() != nil {
			diagnostics.working = nil
			diagnostics.mu.Unlock()
			return
		}
		path := diagnostics.queue[0]
		diagnostics.queue = diagnostics.queue[1:]
		delete(diagnostics.queued, path)
		diagnostics.mu.Unlock()

		block := diagnostics.check(ctx, path)

		diagnostics.mu.Lock()
		if block != "" {
			diagnostics.results[path] = block
		} else {
			delete(diagnostics.results, path)
		}
		diagnostics.mu.Unlock()
	}
}

func (diagnostics *asyncDiagnostics) drain(ctx context.Context) string {
	return diagnostics.drainWithin(ctx, asyncDiagnosticsDrainTimeout)
}

func (diagnostics *asyncDiagnostics) drainFinal(ctx context.Context) string {
	return diagnostics.drainWithin(ctx, asyncDiagnosticsFinalDrainTimeout)
}

func (diagnostics *asyncDiagnostics) drainWithin(ctx context.Context, timeout time.Duration) string {
	if diagnostics == nil {
		return ""
	}
	diagnostics.mu.Lock()
	busy := diagnostics.working
	diagnostics.mu.Unlock()
	if busy != nil {
		timer := time.NewTimer(timeout)
		defer timer.Stop()
		select {
		case <-busy:
		case <-timer.C:
			return ""
		case <-ctx.Done():
			return ""
		}
	}
	diagnostics.mu.Lock()
	defer diagnostics.mu.Unlock()
	if len(diagnostics.results) == 0 {
		return ""
	}
	paths := make([]string, 0, len(diagnostics.results))
	for path := range diagnostics.results {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	blocks := make([]string, 0, len(paths))
	for _, path := range paths {
		blocks = append(blocks, diagnostics.results[path])
	}
	diagnostics.results = map[string]string{}
	return asyncDiagnosticsNudge + strings.Join(blocks, "\n")
}

func (diagnostics *asyncDiagnostics) absPath(path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(diagnostics.workspaceRoot, path)
}

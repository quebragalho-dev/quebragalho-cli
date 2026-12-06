//go:build darwin

package sandbox

import (
	"bufio"
	"context"
	"os/exec"
	"strings"
	"sync"
	"time"
)

const sandboxLogRingSize = 64

var sandboxLogNoise = []string{
	"mDNSResponder",
	"com.apple.diagnosticd",
	"com.apple.analyticsd",
}

const denialMonitorConnectTimeout = 300 * time.Millisecond

var denialMonitorTagGrace = 25 * time.Millisecond

type DenialMonitor struct {
	cmd    *exec.Cmd
	cancel context.CancelFunc
	done   chan struct{}
	tagCh  chan struct{}

	mu        sync.Mutex
	blocks    []string
	tagSeen   bool
	connected bool
}

func StartDenialMonitor(ctx context.Context, tag string) *DenialMonitor {
	if strings.TrimSpace(tag) == "" {
		monitor := &DenialMonitor{done: make(chan struct{}), tagCh: make(chan struct{})}
		close(monitor.done)
		return monitor
	}
	attributor := newDenialAttributor(tag)
	monitor := startMonitor(ctx, tag,
		`(eventMessage CONTAINS "`+tag+`-net" OR eventMessage CONTAINS "`+tag+` " OR eventMessage ENDSWITH "`+tag+`") OR (eventMessage CONTAINS "Sandbox:" AND eventMessage CONTAINS "deny")`,
		func(monitor *DenialMonitor, line string) {
			if isLogStreamHeader(line) {
				return
			}
			if containsTagToken(line, tag) {
				monitor.markTagSeen()
			}
			if msg, ok := attributor.observe(line); ok {
				monitor.record(msg)
			}
		})
	return monitor
}

func StartNetworkDenialMonitor(ctx context.Context, tag string) *DenialMonitor {
	if strings.TrimSpace(tag) == "" {
		monitor := &DenialMonitor{done: make(chan struct{}), tagCh: make(chan struct{})}
		close(monitor.done)
		return monitor
	}
	netTag := sandboxNetworkDenialTag(tag)
	monitor := startMonitor(ctx, tag,
		`eventMessage CONTAINS "`+netTag+`"`,
		func(monitor *DenialMonitor, line string) {
			if block, ok := narrowObserve(line, netTag); ok {
				monitor.markTagSeen()
				monitor.record(block)
			}
		})
	return monitor
}

func narrowObserve(line, netTag string) (string, bool) {
	if isLogStreamHeader(line) {
		return "", false
	}
	if netTag == "" || !containsTagToken(line, netTag) {
		return "", false
	}
	return "Sandbox: deny network (network access blocked by sandbox)", true
}

func isTagChar(c byte) bool {
	return c == '-' || c == '_' ||
		('0' <= c && c <= '9') ||
		('a' <= c && c <= 'z') ||
		('A' <= c && c <= 'Z')
}

func containsTagToken(line, tag string) bool {
	if tag == "" {
		return false
	}
	for start := 0; start+len(tag) <= len(line); {
		idx := strings.Index(line[start:], tag)
		if idx < 0 {
			return false
		}
		pos := start + idx
		end := pos + len(tag)
		if pos > 0 && isTagChar(line[pos-1]) {
			start = pos + 1
			continue
		}
		if end == len(line) {
			return true
		}
		if rest := line[end:]; strings.HasPrefix(rest, "-net") {
			if after := end + len("-net"); after == len(line) || !isTagChar(line[after]) {
				return true
			}
		} else if !isTagChar(line[end]) {
			return true
		}
		start = pos + 1
	}
	return false
}

func isLogStreamHeader(line string) bool {
	return strings.Contains(line, "Filtering the log data using")
}

func startMonitor(ctx context.Context, tag, predicate string, handle func(*DenialMonitor, string)) *DenialMonitor {
	monitor := &DenialMonitor{done: make(chan struct{}), tagCh: make(chan struct{})}
	streamCtx, cancel := context.WithCancel(ctx)
	monitor.cancel = cancel
	monitor.cmd = exec.CommandContext(streamCtx, "log", "stream", "--style", "compact",
		"--predicate", predicate)
	stdout, err := monitor.cmd.StdoutPipe()
	if err != nil {
		monitor.shutdown()
		return monitor
	}
	if err := monitor.cmd.Start(); err != nil {
		monitor.shutdown()
		return monitor
	}
	reader := bufio.NewReader(stdout)
	firstCh := make(chan firstLineResult, 1)
	go func() {
		line, err := reader.ReadString('\n')
		firstCh <- firstLineResult{line: line, err: err}
	}()
	select {
	case first := <-firstCh:
		if first.err != nil {
			monitor.shutdown()
			return monitor
		}
		monitor.connected = true
		handle(monitor, first.line)
		go monitor.scan(reader, handle)
		return monitor
	case <-time.After(denialMonitorConnectTimeout):
		monitor.shutdown()
		return monitor
	}
}

type firstLineResult struct {
	line string
	err  error
}

func (monitor *DenialMonitor) scan(reader *bufio.Reader, handle func(*DenialMonitor, string)) {
	defer close(monitor.done)
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		handle(monitor, scanner.Text())
	}
	_ = monitor.cmd.Wait()
}

func (monitor *DenialMonitor) shutdown() {
	if monitor.cancel != nil {
		monitor.cancel()
	}
	if monitor.cmd != nil && monitor.cmd.Process != nil {
		_ = monitor.cmd.Wait()
	}
	close(monitor.done)
}

func (monitor *DenialMonitor) record(msg string) {
	monitor.mu.Lock()
	defer monitor.mu.Unlock()
	for _, existing := range monitor.blocks {
		if existing == msg {
			return
		}
	}
	monitor.blocks = append(monitor.blocks, msg)
	if len(monitor.blocks) > sandboxLogRingSize {
		monitor.blocks = monitor.blocks[len(monitor.blocks)-sandboxLogRingSize:]
	}
}

func (monitor *DenialMonitor) Stop() []string {
	if monitor.cancel != nil {
		monitor.cancel()
	}
	<-monitor.done
	monitor.mu.Lock()
	defer monitor.mu.Unlock()
	return append([]string(nil), monitor.blocks...)
}

func (monitor *DenialMonitor) markTagSeen() {
	monitor.mu.Lock()
	defer monitor.mu.Unlock()
	if monitor.tagSeen {
		return
	}
	monitor.tagSeen = true
	if monitor.tagCh != nil {
		close(monitor.tagCh)
	}
}

func (monitor *DenialMonitor) AwaitTag() bool {
	monitor.mu.Lock()
	connected, seen := monitor.connected, monitor.tagSeen
	tagCh := monitor.tagCh
	monitor.mu.Unlock()
	if !connected || seen {
		return seen
	}
	select {
	case <-tagCh:
		return true
	case <-time.After(denialMonitorTagGrace):
		monitor.mu.Lock()
		defer monitor.mu.Unlock()
		return monitor.tagSeen
	}
}

type denialAttributor struct {
	tag     string
	pending string
}

func newDenialAttributor(tag string) *denialAttributor {
	return &denialAttributor{tag: tag}
}

func (a *denialAttributor) observe(line string) (string, bool) {
	if msg, ok := parseSandboxDenyLine(line, a.tag); ok {
		a.pending = ""
		return msg, true
	}
	if msg, ok := parseSandboxViolation(line); ok {
		a.pending = msg
		return "", false
	}
	if a.tag != "" && a.pending != "" && containsTagToken(line, a.tag) {
		msg := a.pending
		a.pending = ""
		return msg, true
	}
	return "", false
}

func parseSandboxViolation(line string) (string, bool) {
	daemon := sandboxDenyDaemon(line)
	if daemon == "" {
		return "", false
	}
	for _, noisy := range sandboxLogNoise {
		if daemon == noisy {
			return "", false
		}
	}
	if !strings.Contains(line, "Sandbox:") || !strings.Contains(line, "deny") {
		return "", false
	}
	message := line
	if idx := strings.Index(line, "Sandbox:"); idx >= 0 {
		message = line[idx:]
	}
	return strings.Join(strings.Fields(message), " "), true
}

func sandboxDenyDaemon(line string) string {
	idx := strings.Index(line, "Sandbox: ")
	if idx < 0 {
		return ""
	}
	rest := line[idx+len("Sandbox: "):]
	end := strings.Index(rest, "(")
	if end < 0 {
		return ""
	}
	return rest[:end]
}

func parseSandboxDenyLine(line string, tag string) (string, bool) {
	msg, ok := parseSandboxViolation(line)
	if !ok {
		return "", false
	}
	if tag != "" && !containsTagToken(line, tag) {
		return "", false
	}
	if tag != "" {
		msg = strings.ReplaceAll(msg, tag, "")
	}
	return strings.Join(strings.Fields(msg), " "), true
}

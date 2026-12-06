package tui

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/quebragalho-dev/quebragalho-cli/internal/sessions"
)

var statuslineShellCommand = func(ctx context.Context, command, stdin string, env []string) *exec.Cmd {
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(ctx, "cmd", "/C", command)
	} else {
		cmd = exec.CommandContext(ctx, "sh", "-c", command)
	}
	cmd.Stdin = strings.NewReader(stdin)
	cmd.Env = env
	return cmd
}

type statuslineCmdContext struct {
	Used   *int `json:"used"`
	Window *int `json:"window"`
	Pct    *int `json:"pct"`
}

type statuslineCmdPayload struct {
	SessionID string               `json:"session_id"`
	Cwd       string               `json:"cwd"`
	Model     string               `json:"model"`
	Provider  string               `json:"provider"`
	Effort    string               `json:"effort"`
	Context   statuslineCmdContext `json:"context"`
	Cache     statuslineCmdCache   `json:"cache"`
	CostBRL   *float64             `json:"cost_brl"`
	Branch    *string              `json:"branch"`
	Version   string               `json:"version"`
	Width     int                  `json:"width"`
}

type statuslineCmdCache struct {
	HitPct *float64 `json:"hit_pct"`
}

func (m model) statuslineStdin(width int) []byte {
	effort := strings.TrimSpace(string(m.reasoningEffort))
	if effort == "" {
		effort = "auto"
	}
	payload := statuslineCmdPayload{
		SessionID: strings.TrimSpace(m.activeSession.SessionID),
		Cwd:       strings.TrimSpace(m.cwd),
		Model:     strings.TrimSpace(m.modelName),
		Provider:  strings.TrimSpace(m.providerName),
		Effort:    effort,
		Version:   strings.TrimSpace(m.appVersion),
		Width:     width,
	}
	if branch := strings.TrimSpace(m.gitBranch); branch != "" {
		payload.Branch = &branch
	}
	if used, ok := m.contextMeterUse(); ok {
		payload.Context.Used = &used
		if window := m.apiContextWindow(); window > 0 {
			payload.Context.Window = &window
			pct := contextMeterFill(used, window)
			payload.Context.Pct = &pct
		}
	}
	if total, ok := m.sessionCostBRLRat(); ok {
		asFloat, _ := new(big.Rat).Quo(total, big.NewRat(1, 1)).Float64()
		payload.CostBRL = &asFloat
	}
	if data := m.cacheStatusData(); data.hasData {
		hitPct := float64(cacheHitPercent(data.hit))
		payload.Cache.HitPct = &hitPct
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return []byte(`{}`)
	}
	return encoded
}

func (m model) sessionCostBRLRat() (*big.Rat, bool) {
	total := new(big.Rat)
	found := false
	for _, event := range m.sessionEvents {
		if event.Type != sessions.EventUsage {
			continue
		}
		var call struct {
			Amount   string `json:"cost_exact"`
			Currency string `json:"cost_currency"`
		}
		if json.Unmarshal(event.Payload, &call) != nil || call.Currency != "BRL" {
			continue
		}
		amount, ok := new(big.Rat).SetString(strings.TrimSpace(call.Amount))
		if !ok || amount.Sign() < 0 {
			continue
		}
		total.Add(total, amount)
		found = true
	}
	if !found {
		return nil, false
	}
	return total, true
}

func statuslineChildEnv(columns, lines int) []string {
	return statuslineChildEnvFor(runtime.GOOS, os.Environ(), columns, lines)
}

func statuslineChildEnvFor(goos string, environ []string, columns, lines int) []string {
	keep := map[string]bool{
		"PATH": true, "HOME": true, "USER": true, "LOGNAME": true,
		"TERM": true, "LANG": true, "LC_ALL": true, "LC_CTYPE": true,
		"TZ": true, "NO_COLOR": true, "CLICOLOR": true,
	}
	if goos == "windows" {
		keep["SystemRoot"] = true
		keep["TEMP"] = true
		keep["TMP"] = true
	} else {
		keep["TMPDIR"] = true
		keep["SHELL"] = true
	}
	var env []string
	for _, kv := range environ {
		name := kv
		if i := strings.IndexByte(kv, '='); i >= 0 {
			name = kv[:i]
		}
		matched := keep[name]
		if !matched && goos == "windows" {
			for allowed := range keep {
				if strings.EqualFold(name, allowed) {
					matched = true
					break
				}
			}
		}
		if !matched {
			continue
		}
		env = append(env, kv)
	}
	if columns > 0 {
		env = append(env, "COLUMNS="+strconv.Itoa(columns))
	}
	if lines > 0 {
		env = append(env, "LINES="+strconv.Itoa(lines))
	}
	return env
}

func sanitizeStatuslineOutput(output string) []string {
	normalized := strings.ReplaceAll(output, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	raw := strings.Split(strings.TrimRight(normalized, "\n"), "\n")
	var lines []string
	for _, line := range raw {
		if len(lines) >= maxStatusLineRenderLines {
			break
		}
		lines = append(lines, fitStyledLine(stripNonSGREscapes(line), statuslineSanitizeWidth))
	}
	return lines
}

func stripNonSGREscapes(line string) string {
	var out strings.Builder
	rest := line
	for len(rest) > 0 {
		i := strings.IndexByte(rest, '\x1b')
		if i < 0 {
			out.WriteString(stripControls(rest, true))
			break
		}
		out.WriteString(stripControls(rest[:i], true))
		seq, advance := splitEscape(rest[i:])
		if isSGREscape(seq) {
			out.WriteString(seq)
		}
		rest = rest[i+advance:]
	}
	return out.String()
}

func splitEscape(s string) (string, int) {
	if len(s) < 2 || s[0] != '\x1b' {
		return "", 1
	}
	switch s[1] {
	case '[':
		for i := 2; i < len(s); i++ {
			if (s[i] >= '@' && s[i] <= 'Z') || (s[i] >= 'a' && s[i] <= 'z') {
				return s[:i+1], i + 1
			}
		}
		return s, len(s)
	case ']', 'P', 'X', '^', '_':
		for i := 2; i < len(s); i++ {
			if s[i] == '\a' {
				return s[:i+1], i + 1
			}
			if s[i] == '\x1b' && i+1 < len(s) && s[i+1] == '\\' {
				return s[:i+2], i + 2
			}
		}
		return s, len(s)
	case '(', ')', '#':
		if len(s) >= 3 {
			return s[:3], 3
		}
		return s, len(s)
	default:
		return s[:2], 2
	}
}

func isSGREscape(seq string) bool {
	if len(seq) < 3 || seq[0] != '\x1b' || seq[1] != '[' || seq[len(seq)-1] != 'm' {
		return false
	}
	for _, c := range seq[2 : len(seq)-1] {
		if (c < '0' || c > '9') && c != ';' {
			return false
		}
	}
	return true
}

func stripControls(s string, keepTab bool) string {
	var out strings.Builder
	for _, r := range s {
		if r == '\n' {
			continue
		}
		if r == '\t' && keepTab {
			out.WriteRune(r)
			continue
		}
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			continue
		}
		out.WriteRune(r)
	}
	return out.String()
}

type statuslineCmdMsg struct {
	seq     int
	lines   []string
	errNote string
}

func execStatuslineRun(ctx context.Context, command, stdin string, env []string, timeout time.Duration) statuslineCmdMsg {
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := statuslineShellCommand(runCtx, command, stdin, env)
	proc := statuslineHardenCmd(cmd)
	kept := &cappedStatuslineBuffer{cap: maxStatuslineCmdOutputBytes}
	cmd.Stdout = kept
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		return statuslineCmdMsg{errNote: "statusline: comando falhou (erro de execução)"}
	}
	proc.afterStart()
	defer proc.close()
	waitErr := cmd.Wait()
	text := strings.TrimRight(string(kept.bytes), "\n")
	switch {
	case runCtx.Err() == context.DeadlineExceeded:
		timeoutLabel := timeout.Truncate(time.Second)
		if timeoutLabel <= 0 {
			timeoutLabel = timeout
		}
		return statuslineCmdMsg{errNote: "statusline: comando estourou o tempo (" + timeoutLabel.String() + ")"}
	case waitErr != nil:
		proc.killOnFailure()
		if errors.Is(waitErr, exec.ErrWaitDelay) && text != "" {
			return statuslineCmdMsg{lines: sanitizeStatuslineOutput(text)}
		}
		return statuslineCmdMsg{errNote: "statusline: comando falhou (" + shortCmdError(waitErr) + ")"}
	default:
		return statuslineCmdMsg{lines: sanitizeStatuslineOutput(text)}
	}
}

var statuslineTreeKillGrace = 500 * time.Millisecond

const maxStatuslineCmdOutputBytes = 64 * 1024

type cappedStatuslineBuffer struct {
	bytes []byte
	cap   int
}

func (w *cappedStatuslineBuffer) Write(p []byte) (int, error) {
	if len(w.bytes) < w.cap {
		w.bytes = append(w.bytes, p[:min(len(p), w.cap-len(w.bytes))]...)
	}
	return len(p), nil
}

const statuslineSanitizeWidth = 1024

func shortCmdError(err error) string {
	if exit, ok := err.(*exec.ExitError); ok {
		return "saída " + strconv.Itoa(exit.ExitCode())
	}
	return "erro de execução"
}

func (m model) statuslineCommandActive() bool {
	return m.statuslineCfg.IsCustom() &&
		m.statuslineCfg.Command != nil &&
		strings.TrimSpace(m.statuslineCfg.Command.Command) != ""
}

type statuslineTickMsg struct{ gen int }

func statuslineTickCmdAfter(d time.Duration, gen int) tea.Cmd {
	return tea.Tick(d,
		func(time.Time) tea.Msg { return statuslineTickMsg{gen: gen} })
}

func statuslineInitCmd(gen int) tea.Cmd {
	return func() tea.Msg { return statuslineTickMsg{gen: gen} }
}

func (m model) pollStatuslineCommand(msg tea.Msg) (model, tea.Cmd) {
	if !m.statuslineCommandActive() {
		return m, nil
	}
	if inner, ok := msg.(agentResponseMsg); ok && inner.runID == m.runID {
		return m.startStatuslineRun(true)
	}
	return m, nil
}

func (m model) startStatuslineRun(force bool) (model, tea.Cmd) {
	cmd, err := m.statusTransition(StatusEvStart, statusArgs{force: force})
	if err != nil {
		return m, nil
	}
	return m, cmd
}

func (m model) cancelStatuslineRun() model {
	_, _ = m.statusTransition(StatusEvCancel, statusArgs{})
	return m
}

const statuslineExitWait = 2 * time.Second

func (m model) killStatuslineSync() {
	m = m.cancelStatuslineRun()
	done := m.statuslineCmdDone
	if done == nil {
		return
	}
	select {
	case <-done:
	case <-time.After(statuslineExitWait):
	}
}

func (m model) applyStatuslineCmdMsg(msg statuslineCmdMsg) (model, tea.Cmd) {
	cmd, err := m.statusTransition(StatusEvApply, statusArgs{seq: msg.seq, lines: msg.lines, errNote: msg.errNote})
	if err != nil {
		return m, nil
	}
	return m, cmd
}

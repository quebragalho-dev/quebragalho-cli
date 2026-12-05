package tui

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
)

// The /loop command repeats a prompt or slash command in one of two modes:
//
//   - Fixed interval — `/loop 5m <prompt>` re-fires on a wall-clock cadence.
//   - Self-paced     — bare `/loop <prompt>` runs a maintenance playbook: the model
//     does one increment of work each iteration and ends its reply with a control
//     line (`LOOP: DONE` / `LOOP: CONTINUE [interval]`) that stops the loop or picks
//     the next wake. With no control line it falls back to an adaptive cadence.
//
// Loops are foreground and session-scoped: a tick only fires while the session is
// idle between turns (it never interrupts a streaming turn), the loop lives with the
// session that created it, and switching sessions (/new, /resume) stops it. Safety
// rails cap iterations, age, consecutive failures, and no-progress repetition.
// Everything here is pure/loop-local; the turn-lifecycle wiring (ticker, launch,
// continuation) lives in model.go.

type loopMode int

const (
	loopModeFixed     loopMode = iota // re-fire every fixed interval
	loopModeSelfPaced                 // model chooses the next wake each iteration
)

const (
	loopMinInterval   = 30 * time.Second
	loopMaxInterval   = 24 * time.Hour
	loopMaxIterations = 500 // hard ceiling; the loop auto-stops after this many

	loopMaxAge = 24 * time.Hour

	loopSelfPaceMin     = 1 * time.Minute
	loopSelfPaceMax     = 1 * time.Hour
	loopSelfPaceDefault = 15 * time.Minute

	loopDoomThreshold = 5

	loopMaxFailures = 3

	loopPollInterval = 1 * time.Second
)

type loopState struct {
	id         string
	mode       loopMode
	prompt     string // the prompt or "/command" re-run each iteration
	interval   time.Duration
	iteration  int
	maxIter    int // 0 => loopMaxIterations
	createdAt  time.Time
	nextRunAt  time.Time
	lastResult string
	repeatRun  int
	failRun    int
	paused     bool
}

func (l *loopState) iterationCap() int {
	if l.maxIter > 0 {
		return l.maxIter
	}
	return loopMaxIterations
}

func (l *loopState) due(now time.Time) bool {
	return !l.paused && !l.nextRunAt.IsZero() && !now.Before(l.nextRunAt)
}

func (l *loopState) cadenceText() string {
	if l.mode == loopModeSelfPaced {
		return "ritmo próprio"
	}
	return "a cada " + formatLoopDuration(l.interval)
}

type loopAction int

const (
	loopActionUsage   loopAction = iota // show usage / list when empty
	loopActionStart                     // start a new loop
	loopActionStop                      // stop one by id
	loopActionStopAll                   // stop every loop
	loopActionList                      // list active loops
)

type loopCommand struct {
	action   loopAction
	targetID string
	mode     loopMode
	prompt   string
	interval time.Duration
	note     string
}

var loopIntervalRe = regexp.MustCompile(`^(\d+)(s|m|h|d)$`)

var loopControlRe = regexp.MustCompile(`(?im)^[^\S\r\n]*(?:[-*>•][^\S\r\n]*)?loop:[^\S\r\n]*(done|continue)\b(?:[^\S\r\n]+(\d+[smhd])\b)?.*$`)

func parseLoopCommand(args string) loopCommand {
	trimmed := strings.TrimSpace(args)
	if trimmed == "" {
		return loopCommand{action: loopActionUsage}
	}

	first := strings.ToLower(strings.Fields(trimmed)[0])
	switch first {
	case "list", "status", "ls":
		return loopCommand{action: loopActionList}
	case "stop", "cancel", "kill":
		rest := strings.TrimSpace(trimmed[len(strings.Fields(trimmed)[0]):])
		if rest == "" || strings.EqualFold(rest, "all") {
			if strings.EqualFold(rest, "all") {
				return loopCommand{action: loopActionStopAll}
			}
			return loopCommand{action: loopActionStop, targetID: ""}
		}
		return loopCommand{action: loopActionStop, targetID: strings.TrimSpace(rest)}
	}

	if fields := strings.Fields(trimmed); len(fields) >= 2 {
		if d, ok := parseLoopInterval(fields[0]); ok {
			prompt := strings.TrimSpace(trimmed[len(fields[0]):])
			cmd := loopCommand{action: loopActionStart, mode: loopModeFixed, prompt: prompt}
			cmd.interval, cmd.note = clampLoopInterval(d)
			return cmd
		}
	}

	if prompt, d, ok := splitTrailingEvery(trimmed); ok {
		cmd := loopCommand{action: loopActionStart, mode: loopModeFixed, prompt: prompt}
		cmd.interval, cmd.note = clampLoopInterval(d)
		return cmd
	}

	return loopCommand{action: loopActionStart, mode: loopModeSelfPaced, prompt: trimmed}
}

func splitTrailingEvery(input string) (string, time.Duration, bool) {
	fields := strings.Fields(input)
	if len(fields) < 3 {
		return "", 0, false
	}
	last := fields[len(fields)-1]
	prev := fields[len(fields)-2]
	if !strings.EqualFold(prev, "every") {
		return "", 0, false
	}
	d, ok := parseLoopInterval(last)
	if !ok {
		return "", 0, false
	}
	prompt := strings.TrimSpace(strings.Join(fields[:len(fields)-2], " "))
	if prompt == "" {
		return "", 0, false
	}
	return prompt, d, true
}

func parseLoopInterval(token string) (time.Duration, bool) {
	m := loopIntervalRe.FindStringSubmatch(strings.ToLower(strings.TrimSpace(token)))
	if m == nil {
		return 0, false
	}
	n, err := strconv.Atoi(m[1])
	if err != nil || n <= 0 {
		return 0, false
	}
	unit := map[string]time.Duration{
		"s": time.Second,
		"m": time.Minute,
		"h": time.Hour,
		"d": 24 * time.Hour,
	}[m[2]]
	return time.Duration(n) * unit, true
}

func clampLoopInterval(d time.Duration) (time.Duration, string) {
	switch {
	case d < loopMinInterval:
		return loopMinInterval, fmt.Sprintf("intervalo elevado para o mínimo de %s", formatLoopDuration(loopMinInterval))
	case d > loopMaxInterval:
		return loopMaxInterval, fmt.Sprintf("intervalo reduzido para o máximo de %s", formatLoopDuration(loopMaxInterval))
	default:
		return d, ""
	}
}

type loopTickMsg struct{ seq int }

func (m model) handleLoopCommand(args string) (model, tea.Cmd) {
	cmd := parseLoopCommand(args)
	switch cmd.action {
	case loopActionList:
		return m.appendLoopSystem(m.loopListText()), nil
	case loopActionUsage:
		if len(m.loops) > 0 {
			return m.appendLoopSystem(m.loopListText()), nil
		}
		return m.appendLoopSystem(loopUsageText()), nil
	case loopActionStop:
		return m.stopLoop(cmd.targetID)
	case loopActionStopAll:
		return m.stopAllLoops()
	case loopActionStart:
		return m.startLoop(cmd)
	}
	return m, nil
}

func (m model) startLoop(cmd loopCommand) (model, tea.Cmd) {
	if reason, ok := m.validateLoopTarget(cmd.prompt); !ok {
		return m.appendLoopSystem(reason), nil
	}
	if cmd.mode == loopModeSelfPaced && strings.HasPrefix(strings.TrimSpace(cmd.prompt), "/") {
		return m.appendLoopSystem("Um loop de /command precisa de intervalo — ex.: /loop 5m " + strings.Fields(cmd.prompt)[0] + ". O ritmo próprio (sem intervalo) é para uma meta livre."), nil
	}
	m.loopCounter++
	id := "L" + strconv.Itoa(m.loopCounter)
	loop := &loopState{
		id:        id,
		mode:      cmd.mode,
		prompt:    cmd.prompt,
		interval:  cmd.interval,
		createdAt: m.now(),
		nextRunAt: m.now(), // fire the first iteration on the next idle tick
	}
	m.loops = append(m.loops, loop)
	note := ""
	if cmd.note != "" {
		note = " (" + cmd.note + ")"
	}
	m = m.appendLoopSystem(fmt.Sprintf(
		"Loop %s iniciado — %s%s. Roda enquanto esta sessão está ociosa; pare com /loop stop %s.",
		id, loop.cadenceText(), note, id))
	return m.ensureLoopTick()
}

func (m model) stopLoop(id string) (model, tea.Cmd) {
	if len(m.loops) == 0 {
		return m.appendLoopSystem("Nenhum loop ativo."), nil
	}
	if id == "" {
		if len(m.loops) == 1 {
			return m.removeLoop(m.loops[0].id, "Loop "+m.loops[0].id+" parado.").ensureLoopTick()
		}
		return m.appendLoopSystem("Vários loops ativos — use /loop stop <id> ou /loop stop all.\n" + m.loopListText()), nil
	}
	if m.findLoop(id) == nil {
		return m.appendLoopSystem("Nenhum loop " + id + ". " + m.loopListText()), nil
	}
	return m.removeLoop(id, "Loop "+id+" parado.").ensureLoopTick()
}

func (m model) stopAllLoops() (model, tea.Cmd) {
	if len(m.loops) == 0 {
		return m.appendLoopSystem("Nenhum loop ativo."), nil
	}
	n := len(m.loops)
	m.loops = nil
	m.loopSeq++ // invalidate the pending poll tick
	m.loopTicking = false
	if n == 1 {
		return m.appendLoopSystem("Loop parado."), nil
	}
	return m.appendLoopSystem(fmt.Sprintf("Todos os %d loops parados.", n)), nil
}

func (m model) fireDueLoopIfIdle() (model, tea.Cmd) {
	if m.loopBusy() || len(m.loops) == 0 {
		return m, nil
	}
	now := m.now()
	var due *loopState
	for _, l := range m.loops {
		if l.due(now) && (due == nil || l.nextRunAt.Before(due.nextRunAt)) {
			due = l
		}
	}
	if due == nil {
		return m, nil
	}
	m.activeLoopID = due.id
	due.nextRunAt = time.Time{} // mark running
	return m.fireLoopPrompt(due.firePrompt())
}

func (l *loopState) firePrompt() string {
	if l.mode == loopModeSelfPaced && !strings.HasPrefix(strings.TrimSpace(l.prompt), "/") {
		return loopSelfPacePlaybook(l)
	}
	return l.prompt
}

func (m model) fireLoopPrompt(prompt string) (model, tea.Cmd) {
	if strings.HasPrefix(strings.TrimSpace(prompt), "/") {
		if next, teaCmd, ok := m.handleUserCommand(prompt, ""); ok {
			return next, teaCmd
		}
	}
	return m.launchSystemPrompt(prompt)
}

func (m model) advanceLoop(id, finalAnswer string, runErr error) model {
	l := m.findLoop(id)
	if l == nil {
		return m // stopped mid-run
	}
	l.iteration++
	if runErr != nil {
		l.failRun++
	} else {
		l.failRun = 0
	}
	res := strings.TrimSpace(finalAnswer)
	if res != "" && res == l.lastResult {
		l.repeatRun++
	} else {
		l.repeatRun = 0
	}
	l.lastResult = res

	done, wake := false, time.Duration(0)
	if l.mode == loopModeSelfPaced && runErr == nil {
		done, wake = parseLoopControl(finalAnswer)
	}

	switch {
	case done:
		if l.iteration == 1 {
			return m.removeLoop(id, fmt.Sprintf("Loop %s concluído — a tarefa foi dada como pronta após 1 iteração.", id))
		}
		return m.removeLoop(id, fmt.Sprintf("Loop %s concluído — a tarefa foi dada como pronta após %d iterações.", id, l.iteration))
	case l.failRun >= loopMaxFailures:
		if l.failRun == 1 {
			return m.removeLoop(id, fmt.Sprintf("Loop %s parado após 1 iteração com falha.", id))
		}
		return m.removeLoop(id, fmt.Sprintf("Loop %s parado após %d iterações com falha seguidas.", id, l.failRun))
	case l.iteration >= l.iterationCap():
		if l.iteration == 1 {
			return m.removeLoop(id, fmt.Sprintf("Loop %s parado no limite de 1 iteração.", id))
		}
		return m.removeLoop(id, fmt.Sprintf("Loop %s parado no limite de %d iterações.", id, l.iteration))
	case !l.createdAt.IsZero() && m.now().Sub(l.createdAt) >= loopMaxAge:
		return m.removeLoop(id, fmt.Sprintf("Loop %s expirado após %s.", id, formatLoopDuration(loopMaxAge)))
	case l.repeatRun >= loopDoomThreshold:
		if l.repeatRun == 1 {
			return m.removeLoop(id, fmt.Sprintf("Loop %s parado — 1 resultado idêntico em sequência (sem progresso).", id))
		}
		return m.removeLoop(id, fmt.Sprintf("Loop %s parado — %d resultados idênticos em sequência (sem progresso).", id, l.repeatRun))
	}

	if l.mode == loopModeSelfPaced {
		delay := wake
		if delay <= 0 {
			delay = adaptiveSelfPaceDelay(l.iteration)
		}
		l.nextRunAt = m.now().Add(clampSelfPaceDelay(delay))
	} else {
		l.nextRunAt = m.now().Add(l.interval)
	}
	return m
}

func parseLoopControl(answer string) (done bool, wake time.Duration) {
	norm := strings.ReplaceAll(answer, "\r\n", "\n")
	norm = strings.ReplaceAll(norm, "\r", "\n")
	matches := loopControlRe.FindAllStringSubmatch(norm, -1)
	if len(matches) == 0 {
		return false, 0
	}
	last := matches[len(matches)-1]
	if strings.EqualFold(last[1], "done") {
		return true, 0
	}
	if last[2] != "" {
		if d, ok := parseLoopInterval(last[2]); ok {
			return false, d
		}
	}
	return false, 0
}

func loopSelfPacePlaybook(l *loopState) string {
	var b strings.Builder
	b.WriteString("You are running in a self-paced maintenance loop (iteration ")
	b.WriteString(strconv.Itoa(l.iteration + 1))
	b.WriteString("). Do one concrete increment of work toward the goal below — actual work, not just a plan — then stop and report.\n\n")
	b.WriteString("Goal: ")
	b.WriteString(strings.TrimSpace(l.prompt))
	b.WriteString("\n\nEnd your reply with a control line — on its own line, starting with \"LOOP:\":\n")
	b.WriteString("  LOOP: DONE          — the goal is fully met; the loop stops.\n")
	b.WriteString("  LOOP: CONTINUE      — more to do; the loop wakes again automatically.\n")
	b.WriteString("  LOOP: CONTINUE 10m  — more to do; wake after the delay you name (e.g. 5m, 1h).\n")
	b.WriteString("A short note after the keyword is fine. Report DONE only when the goal is genuinely complete — the loop trusts that signal to stop.")
	return b.String()
}

func adaptiveSelfPaceDelay(iteration int) time.Duration {
	switch {
	case iteration < 2:
		return 2 * time.Minute
	case iteration < 5:
		return 5 * time.Minute
	case iteration < 10:
		return 15 * time.Minute
	default:
		return 30 * time.Minute
	}
}

func (m model) findLoop(id string) *loopState {
	for _, l := range m.loops {
		if l.id == id {
			return l
		}
	}
	return nil
}

func (m model) removeLoop(id, note string) model {
	kept := make([]*loopState, 0, len(m.loops))
	for _, l := range m.loops {
		if l.id != id {
			kept = append(kept, l)
		}
	}
	m.loops = kept
	m.loopSeq++ // invalidate the pending poll tick; a fresh one is scheduled if loops remain
	m.loopTicking = false
	if note != "" {
		m = m.appendLoopSystem(note)
	}
	return m
}

func (m model) ensureLoopTick() (model, tea.Cmd) {
	if m.loopTicking || len(m.loops) == 0 {
		return m, nil
	}
	m.loopTicking = true
	return m, m.scheduleLoopTick()
}

func (m model) scheduleLoopTick() tea.Cmd {
	seq := m.loopSeq
	return tea.Tick(loopPollInterval, func(time.Time) tea.Msg {
		return loopTickMsg{seq: seq}
	})
}

func (m model) loopBusy() bool {
	return m.pending || m.exiting || m.compactInFlight || m.hasQueuedMessage() || !m.noBlockingModal()
}

func (m model) appendLoopSystem(text string) model {
	m.transcript = reduceTranscript(m.transcript, transcriptAction{kind: actionAppendSystem, text: text})
	return m
}

func (m model) loopActive() bool { return len(m.loops) > 0 }

func (m model) loopFooterSummary() string {
	if len(m.loops) == 0 {
		return ""
	}
	var next time.Time
	for _, l := range m.loops {
		if l.nextRunAt.IsZero() || l.paused {
			continue
		}
		if next.IsZero() || l.nextRunAt.Before(next) {
			next = l.nextRunAt
		}
	}
	label := fmt.Sprintf("%d loop", len(m.loops))
	if len(m.loops) != 1 {
		label += "s"
	}
	if next.IsZero() {
		return label
	}
	return label + " · próximo " + next.Format("3:04pm")
}

func (m model) loopListText() string {
	if len(m.loops) == 0 {
		return "Nenhum loop ativo."
	}
	var b strings.Builder
	b.WriteString("Loops ativos:\n")
	now := m.now()
	for _, l := range m.loops {
		when := "em execução"
		if !l.nextRunAt.IsZero() {
			if d := l.nextRunAt.Sub(now); d > 0 {
				when = "próximo em " + formatLoopDuration(d.Round(time.Second))
			} else {
				when = "agora"
			}
		}
		fmt.Fprintf(&b, "  %s · %s · iteração %d · %s · %s\n",
			l.id, l.cadenceText(), l.iteration, when, truncateLoopPrompt(l.prompt))
	}
	b.WriteString("Pare com /loop stop <id> ou /loop stop all.")
	return b.String()
}

func loopUsageText() string {
	return "Repita uma mensagem ou comando:\n" +
		"  /loop 5m /babysit-prs   — roda um comando a cada 5 minutos\n" +
		"  /loop watch CI every 2m — forma de intervalo no fim\n" +
		"  /loop keep tidying docs — ritmo próprio (o modelo escolhe a própria cadência e para quando termina)\n" +
		"  /loop list              — mostra os loops ativos\n" +
		"  /loop stop [id|all]     — para um loop\n" +
		"Loops rodam enquanto esta sessão está ociosa e param quando você a fecha."
}

func (m model) validateLoopTarget(prompt string) (string, bool) {
	p := strings.TrimSpace(prompt)
	if p == "" {
		return "Nada para repetir — informe uma mensagem ou um /command.", false
	}
	if strings.HasPrefix(p, "/") {
		switch parseCommand(p).kind {
		case commandPrompt:
		case commandUnknown:
			name, _ := splitUserCommand(p)
			if _, ok := m.lookupUserCommand(name); !ok {
				return "Sem comando /" + name + " — um loop só roda uma mensagem ou um /command personalizado existente.", false
			}
		default:
			return "Um loop só roda uma mensagem ou um /command personalizado, não um embutido como " + strings.Fields(p)[0] + ".", false
		}
	}
	return "", true
}

func (m model) clearLoopsForSessionSwitch() (model, int) {
	n := len(m.loops)
	if n == 0 {
		return m, 0
	}
	m.loops = nil
	m.activeLoopID = ""
	m.loopTicking = false
	m.loopSeq++ // invalidate any pending poll tick
	return m, n
}

func truncateLoopPrompt(prompt string) string {
	const max = 48
	p := strings.TrimSpace(strings.ReplaceAll(prompt, "\n", " "))
	runes := []rune(p)
	if len(runes) <= max {
		return p
	}
	return strings.TrimSpace(string(runes[:max])) + "…"
}

func clampSelfPaceDelay(d time.Duration) time.Duration {
	switch {
	case d <= 0:
		return loopSelfPaceDefault
	case d < loopSelfPaceMin:
		return loopSelfPaceMin
	case d > loopSelfPaceMax:
		return loopSelfPaceMax
	default:
		return d
	}
}

func formatLoopDuration(d time.Duration) string {
	switch {
	case d%(24*time.Hour) == 0 && d >= 24*time.Hour:
		return strconv.Itoa(int(d/(24*time.Hour))) + "d"
	case d%time.Hour == 0 && d >= time.Hour:
		return strconv.Itoa(int(d/time.Hour)) + "h"
	case d%time.Minute == 0 && d >= time.Minute:
		return strconv.Itoa(int(d/time.Minute)) + "m"
	default:
		return strconv.Itoa(int(d/time.Second)) + "s"
	}
}

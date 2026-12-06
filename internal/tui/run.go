package tui

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/term"

	"github.com/quebragalho-dev/quebragalho-cli/internal/peermsg"
	"github.com/quebragalho-dev/quebragalho-cli/internal/termimage"
)

// Run starts the QG Bubble Tea shell and returns a process-style exit code.
func Run(ctx context.Context, options Options) int {
	// The interactive shell needs a real terminal on stdin: with piped or
	// redirected input Bubble Tea blocks forever waiting for events that never
	// arrive (e.g. `echo "" | qg`). Fail fast with guidance toward the headless
	// path instead of hanging. term.IsTerminal is a true TTY check (it rejects
	// pipes, regular files, and non-terminal char devices like /dev/null) and
	// fails closed — anything that is not a verified terminal blocks the shell.
	if !term.IsTerminal(os.Stdin.Fd()) {
		fmt.Fprintln(os.Stderr, "qg: the interactive shell needs a terminal (stdin is not a TTY). For non-interactive use, run: qg exec \"<prompt>\"")
		return 2
	}

	externalSink := options.RuntimeMessageSink
	var program *tea.Program
	forward := func(msg tea.Msg) {
		if externalSink != nil {
			externalSink(msg)
		}
		if program != nil {
			program.Send(msg)
		}
	}
	// Coalesce streamed assistant-text deltas to ~one frame each so a fast provider
	// can't drive a full Update→View per token; every other message flushes pending
	// text first, keeping order intact.
	options.RuntimeMessageSink = newTextCoalescer(forward).send
	options.AltScreen = useAltScreen(options)
	imageSupport := termimage.DetectImageSupport(os.Getenv)
	imageCache := terminalImageFrameCache(options)
	attachmentRenderers := make([]*termimage.ImageRenderer, attachmentPreviewMaxImages)
	outputRenderers := make([]*termimage.ImageRenderer, 0, len(attachmentRenderers)+mediaImageSlots)
	for index := range attachmentRenderers {
		attachmentRenderers[index] = termimage.NewImageRendererWithCache(imageSupport, imageCache)
		outputRenderers = append(outputRenderers, attachmentRenderers[index])
	}
	mediaRenderers := make([]*termimage.ImageRenderer, mediaImageSlots)
	for index := range mediaRenderers {
		mediaRenderers[index] = termimage.NewImageRendererWithCache(imageSupport, imageCache)
		outputRenderers = append(outputRenderers, mediaRenderers[index])
	}
	imageOutput := newImageOutput(os.Stdout, outputRenderers...)

	programOpts := []tea.ProgramOption{
		tea.WithContext(ctx),
		tea.WithInput(os.Stdin),
		tea.WithOutput(imageOutput),
		tea.WithFilter(programEventFilter(runtime.GOOS)),
	}
	// Honor the no-color.org spec ourselves: NO_COLOR set to ANY non-empty value
	// disables color. bubbletea/colorprofile only respects strconv.ParseBool-style
	// values, so NO_COLOR=yes / NO_COLOR=foo would otherwise leave the UI in full
	// color. Force the Ascii (no-color, bold-still-allowed) profile. (AUDIT-M3)
	if noColorRequested(os.Getenv) {
		programOpts = append(programOpts, tea.WithColorProfile(colorprofile.Ascii))
	}
	initialModel := newModel(ctx, options)
	// Adopt a CLI-pre-acquired presence lease for the resumed session (same
	// process, so re-acquiring would self-conflict).
	if options.ResumeSessionLock != nil && options.ResumeSessionLock.SessionID() != "" {
		initialModel.sessionLock = options.ResumeSessionLock
	}
	// Startup resume (qg --continue/--resume): hydrate before the first frame
	// so the screen opens with the full conversation and no model call.
	// IDs were validated by the CLI; a race (deleted between check and load)
	// fails closed here instead of opening an empty session.
	if strings.TrimSpace(options.ResumeSessionID) != "" {
		var notice string
		initialModel, notice = initialModel.handleResumeCommand(strings.TrimSpace(options.ResumeSessionID))
		if strings.TrimSpace(notice) != "" {
			fmt.Fprintln(os.Stderr, notice)
			return 1
		}
	} else if options.ShowResumePicker {
		initialModel, _ = initialModel.openSessionPicker()
	}
	// Apply the terminal-native system default at the real interactive entry point.
	// Constructing a model alone is also useful to tests and non-TUI helpers, and
	// should not mutate the package-level render palette for those callers.
	applyTheme(initialModel.themeMode, initialModel.hasDarkBg)
	initialModel.attachmentRenderers = attachmentRenderers
	initialModel.mediaRenderers = mediaRenderers
	if initialModel.wantsMouseCapture() {
		initialModel.mouseCapture = true
	}
	program = tea.NewProgram(initialModel, programOpts...)
	peerStarted := startPeerService(options.PeerService, forward)

	// A closed tab sends SIGHUP, which bubbletea does not handle: route it
	// through the same orderly shutdown as SIGTERM so the cleanup below
	// still kills the script.
	hupStop := make(chan struct{})
	go watchStatuslineHangup(program, hupStop)

	finalModel, runErr := program.Run()
	close(hupStop)
	// A statusline run still in flight must die with the program: SIGTERM,
	// the context cancel and InterruptMsg all skip quit(), and the async
	// cancel there could still lose to os.Exit, so the synchronous tree
	// kill lives here, on every exit path.
	if m, ok := finalModel.(model); ok {
		m.killStatuslineSync()
		discardExitImageTemps(m)
	}
	clearErr := imageOutput.clearImage()
	writeFarewell(os.Stdout, finalModel)
	var closeErr error
	if peerStarted {
		closeErr = options.PeerService.Close()
	}
	if runErr != nil {
		// Surface the failure: exiting 1 with qg diagnostics left users
		// guessing why the default chat surface died.
		fmt.Fprintln(os.Stderr, "qg: tui error:", runErr)
		return 1
	}
	if closeErr != nil {
		fmt.Fprintln(os.Stderr, "qg: peer messaging cleanup error:", closeErr)
		return 1
	}
	if clearErr != nil {
		fmt.Fprintln(os.Stderr, "qg: terminal image cleanup error:", clearErr)
		return 1
	}
	return 0
}

// startPeerService wires the peer callbacks and starts the endpoint,
// reporting a failed start through forward off the main goroutine: the
// program's message channel is unbuffered, and the event loop starts reading
// only after Run returns this call, so a synchronous send here would hang
// startup forever.
func startPeerService(service *peermsg.Service, forward func(tea.Msg)) bool {
	if service == nil {
		return false
	}
	service.SetStatusHandler(func(event peermsg.StatusEvent) {
		forward(peerStatusMsg{event: event})
	})
	service.SetHeldEvictionHandler(func(messageID string) {
		forward(peerApprovalExpiredMsg{messageID: messageID})
	})
	service.SetHeldReleaseHandler(func(message peermsg.InboundMessage) {
		forward(peerHeldReleasedMsg{message: message})
	})
	if err := service.Start(func(message peermsg.InboundMessage) bool {
		admit := make(chan bool, 1)
		forward(peerMessageMsg{message: message, admit: admit})
		select {
		case accepted := <-admit:
			return accepted
		case <-time.After(4 * time.Second):
			return false
		}
	}); err != nil {
		go forward(peerRuntimeErrorMsg{err: err})
		return false
	}
	return true
}

// writeFarewell prints the exit message the alt screen would otherwise swallow.
// On a normal quit with a live conversation it also shows how to resume,
// without touching non-interactive output (only the interactive Run calls it).
// A final snapshot lands first (flushed with a cap) so the printed id
// resumes exact. The presence lease is held until that flush completes — a
// farewell write that landed after a new qg process took the session could
// stamp this process's stale wire onto the shared log head.
func writeFarewell(w io.Writer, final tea.Model) {
	m, ok := final.(model)
	if !ok {
		return
	}
	if m.snapshotWriter != nil && m.sessionStore != nil && m.activeSession.SessionID != "" && len(m.continuation.messages) > 0 && m.continuation.sessionID == m.activeSession.SessionID {
		seq := m.activeSession.EventCount
		if meta, err := m.sessionStore.Get(m.activeSession.SessionID); err == nil && meta != nil {
			seq = meta.EventCount
		}
		if m.snapshotWriter.Queue(buildContinuationSnapshot(m.activeSession.SessionID, m.continuation.modelID, m.providerName, string(m.reasoningEffort), m.continuation.goalKey, seq, m.continuation.messages, m.continuation.loadedTools), m.continuation.runID) {
			m.snapshotWriter.Flush(2 * time.Second)
		}
	}
	// Now that every write of this process is on disk, drop the lease so a
	// new qg process can take the session.
	m.releaseSessionLock()
	if m.farewell != "" {
		fmt.Fprintln(w, m.farewell)
	}
	// Videos the quit could not cancel (already downloading, or state
	// unconfirmed within the timeout) may have been charged without a local
	// MP4: say so with the job ids, where the transcript cannot follow.
	if strings.TrimSpace(m.videoQuitNotice) != "" {
		fmt.Fprintln(w, m.videoQuitNotice)
	}
	if strings.TrimSpace(m.activeSession.SessionID) != "" && len(m.sessionEvents) > 0 {
		fmt.Fprintln(w, "Para continuar: qg --continue "+strings.TrimSpace(m.activeSession.SessionID))
	}
}

func terminalImageFrameCache(options Options) string {
	return terminalImageFrameCacheWith(options, os.UserConfigDir, os.UserCacheDir)
}

func terminalImageFrameCacheWith(options Options, userConfigDir, userCacheDir func() (string, error)) string {
	root := ""
	if configPath := strings.TrimSpace(options.UserConfigPath); filepath.IsAbs(configPath) {
		root = filepath.Dir(filepath.Clean(configPath))
	}
	if root == "" {
		configDir, err := userConfigDir()
		if err == nil && strings.TrimSpace(configDir) != "" {
			root = filepath.Join(configDir, "qg")
		}
	}
	if root == "" {
		cacheDir, err := userCacheDir()
		if err == nil && strings.TrimSpace(cacheDir) != "" {
			root = filepath.Join(cacheDir, "qg")
		}
	}
	if root == "" {
		return ""
	}
	return filepath.Join(root, "images", "frame-cache")
}

func useAltScreen(_ Options) bool {
	return true
}

// noColorRequested reports whether the no-color.org spec is in effect: NO_COLOR set
// to any non-empty value. Checked here rather than via the colorprofile dependency,
// whose strconv.ParseBool gate ignores common values like NO_COLOR=yes. (AUDIT-M3)
func noColorRequested(getenv func(string) string) bool {
	return getenv("NO_COLOR") != ""
}

// discardExitImageTemps deletes the clipboard temp files still staged when the
// program returns without going through quit(): SIGHUP, SIGTERM, a cancelled
// context and InterruptMsg all end there. An open /btw keeps the parent in
// btw.parent, and the side never owns the parent's staged temps, so both are
// released. Only temps qg created are removed: a user file has "" and is skipped.
func discardExitImageTemps(finalModel tea.Model) {
	m, ok := finalModel.(model)
	if !ok {
		return
	}
	m.discardPendingImageTemps()
	if m.btw.parent != nil {
		m.btw.parent.discardPendingImageTemps()
	}
}

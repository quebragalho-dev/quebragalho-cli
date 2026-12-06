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

func Run(ctx context.Context, options Options) int {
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
	if noColorRequested(os.Getenv) {
		programOpts = append(programOpts, tea.WithColorProfile(colorprofile.Ascii))
	}
	initialModel := newModel(ctx, options)
	if options.ResumeSessionLock != nil && options.ResumeSessionLock.SessionID() != "" {
		initialModel.sessionLock = options.ResumeSessionLock
	}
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
	applyTheme(initialModel.themeMode, initialModel.hasDarkBg)
	initialModel.attachmentRenderers = attachmentRenderers
	initialModel.mediaRenderers = mediaRenderers
	if initialModel.wantsMouseCapture() {
		initialModel.mouseCapture = true
	}
	program = tea.NewProgram(initialModel, programOpts...)
	peerStarted := startPeerService(options.PeerService, forward)

	hupStop := make(chan struct{})
	go watchStatuslineHangup(program, hupStop)

	finalModel, runErr := program.Run()
	close(hupStop)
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
	m.releaseSessionLock()
	if m.farewell != "" {
		fmt.Fprintln(w, m.farewell)
	}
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

func noColorRequested(getenv func(string) string) bool {
	return getenv("NO_COLOR") != ""
}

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

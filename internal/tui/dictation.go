package tui

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/quebragalho-dev/quebragalho-cli/internal/config"
	"github.com/quebragalho-dev/quebragalho-cli/internal/dictation"
)

type (
	Transcriber = dictation.Transcriber
	Recorder    = dictation.Recorder
)

type dictationPhase int

const (
	dictIdle dictationPhase = iota
	dictStarting
	dictRecording
	dictTranscribing
)

type dictationController struct {
	cfg          config.STTConfig
	build        func(cfg config.STTConfig, preferStreaming bool) (Transcriber, bool, error)
	keyAvailable func(provider string) bool
	saveKey      func(provider, key string) error
	phase        dictationPhase
	platform     dictation.Platform

	downloadRoot   string
	userConfigPath string
	downloading    bool
	downloadStatus string
	browseLoading  bool
	browseVariants []dictation.ModelVariant

	sessionID   int64
	streaming   bool
	recorder    Recorder
	transcriber Transcriber
	ctx         context.Context
	cancel      context.CancelFunc
	streamStop  func() error

	regionActive  bool
	regionStart   int
	regionEnd     int
	regionPrefix  string
	regionAnchor  string
	savedComposer dictComposerSnapshot

	waveBars []int
	waveTick int

	voiceModeEnabled            bool
	lang                        string
	lookPath                    func(string) (string, error)
	micCheck                    func(ctx context.Context) (dictation.MicCheck, error)
	warmMic                     func()
	voiceAfterSetup             bool
	downloadDone, downloadTotal int64
	downloadLabel               string
	eventTypesKnown             bool
	eventTypesSupported         bool
	spaceHeld                   bool
	voiceStopPending            bool
	hold                        voiceHold
}

type dictationStartedMsg struct {
	sessionID int64
	err       error
}

type dictationTranscribedMsg struct {
	sessionID int64
	text      string
	err       error
	submit    bool
	streaming bool
}

func newDictationController(opts Options) dictationController {
	platform := dictation.DetectPlatform()
	return dictationController{
		cfg:              opts.STT,
		build:            opts.BuildDictationTranscriber,
		keyAvailable:     opts.STTKeyStatus,
		saveKey:          opts.SaveSTTKey,
		platform:         platform,
		downloadRoot:     opts.STTDownloadRoot,
		userConfigPath:   opts.UserConfigPath,
		voiceModeEnabled: opts.STT.VoiceMode && opts.BuildDictationTranscriber != nil,
		lang:             dictation.LanguageFromLocale(dictation.DictationLanguage(opts.STT.Language)),
		lookPath:         exec.LookPath,
		micCheck: func(ctx context.Context) (dictation.MicCheck, error) {
			return dictation.CheckMicrophone(ctx, dictation.RecorderOptions{
				Platform:           platform,
				SampleRate:         dictation.DefaultSampleRate,
				WindowsAudioDevice: opts.STT.WindowsAudioDevice,
			}, time.Second)
		},
		warmMic: func() {
			dictation.WarmMicrophone(dictation.RecorderOptions{
				Platform:           platform,
				SampleRate:         dictation.DefaultSampleRate,
				WindowsAudioDevice: opts.STT.WindowsAudioDevice,
			})
		},
		sessionID: 1,
	}
}

func (d dictationController) available() bool { return d.build != nil }

func (d dictationController) currentModelLabel() string {
	cfg := d.cfg
	switch cfg.STTProvider() {
	case config.STTProviderLocal:
		if strings.TrimSpace(cfg.LocalModelPath) == "" {
			return "Local (sem modelo)"
		}
		// "Local" prefix mirrors the "Groq …"/"OpenAI …" cloud labels so the status
		// line always names the backend, not just the model.
		// Prefer a curated variant's friendly name when the path matches one.
		for _, v := range dictation.ModelVariants() {
			if v.DirName != "" && strings.Contains(cfg.LocalModelPath, v.DirName) {
				return "Local · " + v.Label
			}
		}
		return "Local · " + strings.TrimPrefix(filepath.Base(cfg.LocalModelPath), "sherpa-onnx-")
	case config.STTProviderGroq:
		return "Groq " + firstNonEmptyStr(cfg.Model, "whisper-large-v3-turbo")
	case config.STTProviderOpenAI:
		return "OpenAI " + firstNonEmptyStr(cfg.Model, "whisper-1")
	}
	return string(cfg.STTProvider())
}

func firstNonEmptyStr(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

func (d dictationController) active() bool { return d.phase != dictIdle }

func (m model) toggleDictation() (model, tea.Cmd) {
	if !m.dictation.available() {
		return m.appendSystemNotice("Ditado não configurado. Rode /stt-model para escolher um motor local ou um provedor de nuvem."), nil
	}
	if m.dictation.downloading {
		return m.appendDictationNotice("downloading", "Ainda configurando o motor de ditado — um momento."), nil
	}
	switch m.dictation.phase {
	case dictIdle:
		return m.startDictation()
	case dictRecording:
		return m.stopDictation()
	default:
		return m, nil
	}
}

func (m model) toggleVoiceMode() (model, tea.Cmd) {
	if !m.dictation.available() {
		return m.appendSystemNotice("Ditado não configurado. Rode /stt-model para escolher um motor local ou um provedor de nuvem."), nil
	}
	if !m.dictation.voiceModeEnabled {
		return m.enableVoiceSetup()
	}
	m.dictation.voiceModeEnabled = false
	saveErrText := m.persistVoiceMode()
	if saveErrText != "" {
		return m.appendSystemNotice("Modo de voz desligado." + saveErrText), nil
	}
	return m.showTransientNoticeInline("Modo de voz desligado.", transientNoticeInfo), nil
}

func (m model) enableVoiceSetup() (model, tea.Cmd) {
	if m.dictation.downloading {
		m.dictation.voiceAfterSetup = true
		return m.showTransientNoticeInline("O reconhecimento de fala ainda está baixando. O modo de voz liga sozinho quando terminar.", transientNoticeInfo), nil
	}
	if m.dictation.lookPath != nil {
		if err := dictation.CheckCaptureTool(m.dictation.platform, m.dictation.lookPath); err != nil {
			var setupErr *dictation.SetupError
			if errors.As(err, &setupErr) {
				return m.appendSystemNotice("Para usar o modo de voz, " + setupErr.Hint + ". Depois rode /voice de novo."), nil
			}
			return m.appendDictationNotice("setup:"+err.Error(), dictationErrorText(err)), nil
		}
	}
	if _, _, err := m.dictation.build(m.dictation.cfg, m.dictation.wantStreaming()); err != nil {
		if m.dictation.canOfferDownload(err) {
			return m.openVoiceFirstUsePanel()
		}
		return m.appendDictationNotice("setup:"+err.Error(), dictationErrorText(err)), nil
	}
	return m.enableVoiceMode("")
}

func (m model) enableVoiceMode(prefix string) (model, tea.Cmd) {
	m.dictation.voiceModeEnabled = true
	saveErrText := m.persistVoiceMode()
	text := prefix + "Modo de voz ligado — " + voiceCaptureUsage + ". " + m.dictation.voiceSummary() + " Rode /voice de novo para desligar." + saveErrText + m.dictation.voiceMismatchWarning()
	m = m.appendSystemNotice(text)
	if m.dictation.micCheck == nil || m.dictation.active() {
		return m, nil
	}
	check := m.dictation.micCheck
	return m, func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		res, err := check(ctx)
		return sttMicCheckedMsg{check: res, err: err}
	}
}

func (d dictationController) voiceSummary() string {
	if d.lang == "" {
		return "Modelo: " + d.currentModelLabel() + "."
	}
	return "Idioma: " + voiceLanguageName(d.lang) + " · Modelo: " + d.currentModelLabel() + "."
}

func (d dictationController) voiceMismatchWarning() string {
	if d.cfg.STTProvider() != config.STTProviderLocal || d.lang == "" {
		return ""
	}
	base := filepath.Base(strings.TrimSpace(d.cfg.LocalModelPath))
	if base == "" {
		return ""
	}
	for _, v := range dictation.ModelVariants() {
		if v.DirName != "" && v.DirName == base {
			if dictation.LanguageRank(v, d.lang) == 2 {
				return " Este modelo não entende " + voiceLanguageName(d.lang) + "; para trocar, rode /stt-model."
			}
			return ""
		}
	}
	return ""
}

func voiceLanguageName(lang string) string {
	switch lang {
	case "pt":
		return "português"
	case "en":
		return "inglês"
	case "es":
		return "espanhol"
	case "fr":
		return "francês"
	case "de":
		return "alemão"
	case "it":
		return "italiano"
	case "ja":
		return "japonês"
	case "zh":
		return "chinês"
	case "ko":
		return "coreano"
	case "ru":
		return "russo"
	default:
		return lang
	}
}

func (m model) persistVoiceMode() string {
	path := strings.TrimSpace(m.dictation.userConfigPath)
	if path == "" {
		return ""
	}
	if _, err := config.SetSTTVoiceMode(path, m.dictation.voiceModeEnabled); err != nil {
		return " Não foi possível salvar na configuração: " + err.Error()
	}
	return ""
}

func (m model) startDictation() (model, tea.Cmd) {
	spaceHeld := m.dictation.spaceHeld
	voiceStop := m.dictation.voiceStopPending
	return m.startDictationWithVoice(spaceHeld, voiceStop)
}

func (m model) startDictationWithVoice(spaceHeld, voiceStop bool) (model, tea.Cmd) {
	transcriber, streaming, err := m.dictation.build(m.dictation.cfg, m.dictation.wantStreaming())
	if err != nil {
		if m.dictation.canOfferDownload(err) {
			return m.appendDictationNotice("download-offer",
				"Ainda sem modelo de ditado local. Rode /stt-model para escolher e baixar um — ou configure stt.localModelPath você mesmo, ou escolha um provedor de nuvem."), nil
		}
		return m.appendDictationNotice("setup:"+err.Error(), dictationErrorText(err)), nil
	}

	rec := dictation.NewRecorder(dictation.RecorderOptions{
		Platform:           m.dictation.platform,
		SampleRate:         dictation.RequiredSampleRate(transcriber),
		MaxDuration:        m.dictation.maxDuration(),
		SilenceAutoStop:    m.dictation.silenceAutoStop(spaceHeld),
		WindowsAudioDevice: m.dictation.cfg.WindowsAudioDevice,
	})

	base := m.ctx
	if base == nil {
		base = context.Background()
	}
	ctx, cancel := context.WithCancel(base)

	if err := m.dictation.transition(DictEvStart, dictArgs{
		recorder:      rec,
		transcriber:   transcriber,
		ctx:           ctx,
		cancel:        cancel,
		streaming:     streaming,
		spaceHeld:     spaceHeld,
		voiceStop:     voiceStop,
		savedComposer: m.snapshotComposerForDictation(),
	}); err != nil {
		cancel()
		return m, nil
	}

	if streaming {
		return m.startStreamingDictation()
	}
	return m, startBatchRecordingCmd(m.dictation.sessionID, rec)
}

func (m model) stopDictation() (model, tea.Cmd) {
	if err := m.dictation.transition(DictEvStop, dictArgs{}); err != nil {
		return m, nil
	}
	if m.dictation.streaming {
		if m.dictation.streamStop != nil {
			_ = m.dictation.streamStop()
		}
		return m, nil // final text arrives via the streaming command already running
	}
	return m, transcribeBatchCmd(m.dictation.sessionID, m.dictation.ctx, m.dictation.recorder, m.dictation.transcriber, m.dictation.cfg.AutoSubmitEnabled())
}

func (m model) transcribeAfterDeferredStop() (model, tea.Cmd) {
	if m.dictation.streaming {
		if m.dictation.streamStop != nil {
			_ = m.dictation.streamStop()
		}
		return m, nil
	}
	return m, transcribeBatchCmd(m.dictation.sessionID, m.dictation.ctx, m.dictation.recorder, m.dictation.transcriber, m.dictation.cfg.AutoSubmitEnabled())
}

type dictComposerSnapshot struct {
	valid         bool
	state         composerState
	active        bool
	pastePreviews []composerPastePreview
}

func (m model) currentTime() time.Time {
	if m.now != nil {
		return m.now()
	}
	return time.Now()
}

func (m model) snapshotComposerForDictation() dictComposerSnapshot {
	var previews []composerPastePreview
	if len(m.composerPastePreviews) > 0 {
		previews = append([]composerPastePreview(nil), m.composerPastePreviews...)
	}
	return dictComposerSnapshot{
		valid:         true,
		state:         m.currentComposerState(),
		active:        m.composerActive,
		pastePreviews: previews,
	}
}

func (m model) restoreComposerBeforeDictation() model {
	snap := m.dictation.savedComposer
	if !snap.valid {
		return m.discardDictationRegion()
	}
	m.dictation.regionActive = false
	m.composerSelection = composerSelectionState{}
	if !snap.active {
		m.composer = composerState{}
		m.composerActive = false
		m.composerPastePreviews = nil
		m.input.SetValue(snap.state.text)
		m.input.SetCursor(snap.state.cursor)
		return m
	}
	m.setComposerState(snap.state)
	if len(snap.pastePreviews) > 0 {
		m.composerPastePreviews = append([]composerPastePreview(nil), snap.pastePreviews...)
	} else {
		m.composerPastePreviews = nil
	}
	return m
}

func (m model) cancelDictation() (model, tea.Cmd) {
	wasSpaceHeld := m.dictation.spaceHeld
	if m.dictation.cancel != nil {
		m.dictation.cancel()
	}
	if m.dictation.streaming && m.dictation.streamStop != nil {
		_ = m.dictation.streamStop()
	} else if m.dictation.recorder != nil && m.dictation.phase != dictTranscribing {
		go func(r Recorder) { _, _ = r.Stop() }(m.dictation.recorder)
	}
	m = m.restoreComposerBeforeDictation()
	_ = m.dictation.transition(DictEvCancel, dictArgs{})
	if wasSpaceHeld {
		m.dictation.hold.endRun()
		m.dictation.hold.lastAt = m.currentTime()
		m.dictation.hold.spent = true
	}
	return m.showTransientNoticeInline("Ditado cancelado.", transientNoticeInfo), nil
}

func (d dictationController) wantStreaming() bool {
	return d.cfg.StreamingEnabled() && d.platform.StreamingSupported()
}

func (d dictationController) maxDuration() time.Duration {
	if d.cfg.MaxDurationSeconds > 0 {
		return time.Duration(d.cfg.MaxDurationSeconds) * time.Second
	}
	return dictation.DefaultMaxDuration
}

func (d dictationController) silenceAutoStop(hold bool) bool {
	return d.cfg.SilenceAutoStopEnabled() && !hold
}

func startBatchRecordingCmd(sessionID int64, rec Recorder) tea.Cmd {
	return func() tea.Msg {
		return dictationStartedMsg{sessionID: sessionID, err: rec.Start()}
	}
}

func transcribeBatchCmd(sessionID int64, ctx context.Context, rec Recorder, transcriber Transcriber, submit bool) tea.Cmd {
	if ctx == nil {
		ctx = context.Background()
	}
	return func() tea.Msg {
		audio, err := rec.Stop()
		if err != nil {
			return dictationTranscribedMsg{sessionID: sessionID, err: err}
		}
		text, err := transcriber.Transcribe(ctx, audio)
		return dictationTranscribedMsg{sessionID: sessionID, text: text, err: err, submit: submit}
	}
}

func (m model) handleDictationStarted(msg dictationStartedMsg) (model, tea.Cmd) {
	if msg.err != nil {
		if err := m.dictation.transition(DictEvStartedErr, dictArgs{sessionID: msg.sessionID}); err != nil {
			return m, nil
		}
		m = m.discardDictationRegion()
		text := dictationErrorText(msg.err)
		return m.appendDictationNotice("dicterr:"+text, text), nil
	}
	if err := m.dictation.transition(DictEvStartedOK, dictArgs{sessionID: msg.sessionID}); err != nil {
		return m, nil
	}
	if m.dictation.phase == dictTranscribing {
		return m.transcribeAfterDeferredStop()
	}
	return m, recTickCmd()
}

func (m model) handleDictationTranscribed(msg dictationTranscribedMsg) (tea.Model, tea.Cmd) {
	streaming := m.dictation.streaming || msg.streaming
	streamStop := m.dictation.streamStop
	cancel := m.dictation.cancel
	regionActive := m.dictation.regionActive
	regionStart := m.dictation.regionStart
	regionEnd := m.dictation.regionEnd
	regionPrefix := m.dictation.regionPrefix
	regionAnchor := m.dictation.regionAnchor
	if err := m.dictation.transition(DictEvTranscribed, dictArgs{sessionID: msg.sessionID}); err != nil {
		return m, nil
	}
	if msg.err == nil && streaming {
		if trimmed := strings.TrimSpace(msg.text); trimmed != "" {
			if regionActive {
				m.dictation.regionActive = true
				m.dictation.regionStart = regionStart
				m.dictation.regionEnd = regionEnd
				m.dictation.regionPrefix = regionPrefix
				m.dictation.regionAnchor = regionAnchor
				m.applyStreamingText(trimmed)
			} else {
				m = m.insertDictatedText(trimmed)
			}
		}
	}
	m = m.commitDictationRegion()
	if streaming {
		if streamStop != nil {
			_ = streamStop()
		}
		if cancel != nil {
			cancel()
		}
	}

	if errors.Is(msg.err, context.Canceled) {
		return m, nil
	}

	if msg.err != nil {
		if next, handled := m.maybeOfferKeyOnAuthError(msg.err); handled {
			return next, nil
		}
		if strings.TrimSpace(msg.text) != "" && !streaming {
			m = m.insertDictatedText(msg.text)
			return m.appendSystemNotice("Ditado interrompido; a transcrição parcial foi mantida. " + dictationErrorText(msg.err)), nil
		}
		text := dictationErrorText(msg.err)
		return m.appendDictationNotice("dicterr:"+text, text), nil
	}
	if strings.TrimSpace(msg.text) == "" {
		if streaming {
			return m, nil // streaming already rendered live; nothing to add
		}
		return m.showTransientNoticeInline("Nenhuma fala detectada.", transientNoticeInfo), nil
	}
	if !streaming {
		m = m.insertDictatedText(msg.text)
	}
	if msg.submit {
		return m.handleSubmit()
	}
	return m, nil
}

func (m model) insertDictatedText(text string) model {
	text = strings.TrimSpace(text)
	if text == "" {
		return m
	}
	state := m.currentComposerState()
	if needsLeadingSpace(state) {
		text = " " + text
	}
	m.setComposerState(insertComposerText(state, text))
	return m
}

func needsLeadingSpace(state composerState) bool {
	runes := []rune(state.text)
	if state.cursor <= 0 || state.cursor > len(runes) {
		return false
	}
	prev := runes[state.cursor-1]
	return prev != ' ' && prev != '\n' && prev != '\t'
}

func (m model) dictationStatusChip() string {
	switch m.dictation.phase {
	case dictStarting, dictRecording:
		wave := qgTheme.amber.Render("● " + renderWaveBars(m.dictation.waveBars) + " REC")
		return wave + qgTheme.muted.Render(" · "+m.voiceCaptureStatus()+", Esc para cancelar")
	case dictTranscribing:
		return qgTheme.accent.Render("●") + " " + qgTheme.muted.Render("transcrevendo…")
	}
	return ""
}

const (
	waveBarCount    = 14
	recTickInterval = 90 * time.Millisecond
)

var waveRunes = []rune(" ▁▂▃▄▅▆▇█")

func renderWaveBars(bars []int) string {
	if len(bars) == 0 {
		return strings.Repeat(" ", waveBarCount)
	}
	out := make([]rune, len(bars))
	for i, h := range bars {
		if h < 0 {
			h = 0
		}
		if h > 8 {
			h = 8
		}
		out[i] = waveRunes[h]
	}
	return string(out)
}

func (d *dictationController) pushLevel(height int) {
	nb := make([]int, waveBarCount)
	if len(d.waveBars) == waveBarCount {
		copy(nb, d.waveBars[1:])
	}
	nb[waveBarCount-1] = height
	d.waveBars = nb
}

func levelHeight(level float64) int {
	h := int(level*8 + 0.5)
	if h < 0 {
		h = 0
	}
	if h > 8 {
		h = 8
	}
	return h
}

type sttLevelMsg struct{ level float64 }

func (m model) handleDictationLevel(msg sttLevelMsg) model {
	if m.dictation.active() {
		m.dictation.pushLevel(levelHeight(msg.level))
	}
	return m
}

type recTickMsg struct{}

func recTickCmd() tea.Cmd {
	return tea.Tick(recTickInterval, func(time.Time) tea.Msg { return recTickMsg{} })
}

func syntheticWaveLevel(tick int) int {
	t := float64(tick)
	amp := 0.5 +
		0.24*math.Sin(t*0.33) +
		0.15*math.Sin(t*0.12+1.7) +
		0.12*math.Sin(t*0.71+0.4) +
		0.08*math.Sin(t*1.30+2.2) // faster wiggle so it never flatlines
	h := uint32(tick)*2654435761 + 1013904223
	amp += (float64(h>>16&0xffff)/0xffff - 0.5) * 0.18
	if gate := math.Sin(t*0.09 + 0.6); gate < -0.5 {
		amp *= 0.55
	}
	switch {
	case amp < 0:
		amp = 0
	case amp > 1:
		amp = 1
	}
	return levelHeight(amp)
}

func (m model) handleRecTick() (model, tea.Cmd) {
	if m.dictation.phase == dictRecording || m.dictation.phase == dictStarting {
		m.dictation.waveTick++
		m.dictation.pushLevel(syntheticWaveLevel(m.dictation.waveTick))
		return m, recTickCmd()
	}
	return m, nil
}

func (m model) voiceModeIndicator() string {
	if !m.dictation.voiceModeEnabled {
		return ""
	}
	return qgTheme.accent.Render("🎙 voz") + qgTheme.muted.Render(" · "+m.voiceCaptureStatus()+" · "+m.dictation.currentModelLabel())
}

func dictationErrorText(err error) string {
	var setupErr *dictation.SetupError
	if errors.As(err, &setupErr) {
		return "Ditado indisponível: " + setupErr.Error()
	}
	return fmt.Sprintf("Falha no ditado: %v", err)
}

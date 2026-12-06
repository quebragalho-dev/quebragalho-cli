package tui

import (
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/quebragalho-dev/quebragalho-cli/internal/dictation"
)

func (m model) handleKeyboardEnhancements(msg tea.KeyboardEnhancementsMsg) model {
	m.dictation.eventTypesKnown = true
	m.dictation.eventTypesSupported = msg.SupportsEventTypes()
	m.keyboardDisambiguation = msg.SupportsKeyDisambiguation()
	return m
}

func voiceCaptureKey(msg tea.KeyMsg) bool {
	mod := msg.Key().Mod &^ (tea.ModCapsLock | tea.ModNumLock)
	return keyIs(msg, tea.KeySpace) && mod == tea.ModCtrl
}

func voiceHoldKey(msg tea.KeyMsg) bool {
	mod := msg.Key().Mod &^ (tea.ModCapsLock | tea.ModNumLock)
	return keyIs(msg, tea.KeySpace) && mod == 0
}

func voiceHoldPreservesLatchKey(msg tea.KeyMsg, spent bool) bool {
	if voiceHoldKey(msg) {
		return true
	}
	if !spent {
		return false
	}
	return voiceCaptureKey(msg) || keyIs(msg, tea.KeyLeftCtrl) || keyIs(msg, tea.KeyRightCtrl)
}

func voiceCaptureReleaseKey(msg tea.KeyMsg) bool {
	return keyIs(msg, tea.KeySpace) || keyIs(msg, tea.KeyLeftCtrl) || keyIs(msg, tea.KeyRightCtrl)
}

func (m model) voiceCaptureStatus() string {
	switch m.dictation.phase {
	case dictStarting, dictRecording:
		if m.dictation.spaceHeld {
			return "solte para parar"
		}
		return "pressione Ctrl+Space para parar"
	case dictTranscribing:
		return "transcrevendo…"
	default:
		if m.voiceHoldWarming() {
			return "continue segurando…"
		}
		return "segure Espaço para ditar"
	}
}

func (m model) handleVoiceCapturePress(msg tea.KeyMsg) (model, tea.Cmd) {
	if m.dictation.spaceHeld && (m.dictation.phase == dictStarting || m.dictation.phase == dictRecording) {
		m.dictation.hold.lastAt = m.currentTime()
		return m, nil
	}
	if m.dictation.hold.spent {
		now := m.currentTime()
		if now.Sub(m.dictation.hold.lastAt) <= voiceHoldRepeatGap {
			m.dictation.hold.lastAt = now
			return m, nil
		}
		m.dictation.hold.spent = false
	}
	if !m.dictation.eventTypesSupported {
		return m.toggleDictation()
	}
	if msg.Key().IsRepeat {
		return m, nil
	}
	if m.dictation.phase == dictIdle {
		return m.startDictationWithVoice(true, false)
	}
	return m, nil // already recording; the release will stop it
}

func (m model) handleVoiceCaptureRelease() (model, tea.Cmd) {
	if !m.dictation.spaceHeld {
		return m, nil
	}
	switch m.dictation.phase {
	case dictRecording:
		return m.stopDictation()
	case dictStarting:
		_ = m.dictation.transition(DictEvVoiceDefer, dictArgs{})
		return m, nil
	}
	return m, nil
}

type sttMicCheckedMsg struct {
	check dictation.MicCheck
	err   error
}

func (m model) handleSTTMicChecked(msg sttMicCheckedMsg) model {
	if !m.dictation.voiceModeEnabled || m.dictation.active() {
		return m
	}
	if msg.err != nil {
		return m.appendSystemNotice("Não foi possível testar o microfone: " + dictationErrorText(msg.err))
	}
	if msg.check.Silent {
		return m.appendSystemNotice(m.micSilentText())
	}
	return m.showTransientNoticeInline("Microfone funcionando. Segure Espaço e fale.", transientNoticeSuccess)
}

func (m model) micSilentText() string {
	const lead = "O microfone não está entregando som. "
	switch m.dictation.platform {
	case dictation.PlatformDarwin:
		return lead + "Em Ajustes do Sistema > Privacidade e Segurança > Microfone, permita o seu terminal e rode /voice de novo. Se o macOS acabou de pedir a permissão, aceite e rode /voice de novo."
	case dictation.PlatformWindows:
		return lead + "Em Configurações > Privacidade e segurança > Microfone, ligue \"Permitir que aplicativos da área de trabalho acessem o microfone\" e rode /voice de novo."
	default:
		return lead + "Confira o microfone padrão do sistema e rode /voice de novo."
	}
}

const voiceHoldThreshold = 2 * time.Second

const voiceHoldFirstGap = 1200 * time.Millisecond

const voiceHoldRepeatGap = 500 * time.Millisecond

const voiceHoldRapidGap = 300 * time.Millisecond

const voiceHoldPasteGuard = 200 * time.Millisecond

const voiceHoldReleaseFloor = 300 * time.Millisecond

const voiceHoldReleaseCeiling = 1500 * time.Millisecond

const voiceHoldTickInterval = 100 * time.Millisecond

type voiceHold struct {
	startedAt  time.Time     // first Space of the run; zero when there is no run
	lastAt     time.Time     // latest Space press, of the run or of the recording it started
	count      int           // presses in the run
	typed      int           // presses of the run that reached the composer
	maxGap     time.Duration // widest pause between two auto-repeats of the current run; a recording keeps the value of the run that started it, and a new run starts from zero
	repeatFrom time.Time     // second press of the run: where its auto-repeat pauses start
	flagged    bool          // a press of the run carried IsRepeat: the terminal says the key is held
	spent      bool          // this hold already activated: its remaining auto-repeats are swallowed until the key goes up
	warmed     bool          // the run already asked for the microphone to be opened ahead of the recording
}

func (h *voiceHold) endRun() {
	h.startedAt = time.Time{}
	h.count = 0
	h.typed = 0
	h.repeatFrom = time.Time{}
	h.flagged = false
	h.warmed = false
}

func (h *voiceHold) keyUp() {
	h.endRun()
	h.spent = false
}

func (h voiceHold) autoRepeat() bool {
	if h.flagged {
		return true
	}
	pauses := h.count - 2
	return pauses > 0 && h.lastAt.Sub(h.repeatFrom) <= time.Duration(pauses)*voiceHoldRapidGap
}

func (h voiceHold) releaseTimeout() time.Duration {
	return min(max(3*h.maxGap, voiceHoldReleaseFloor), voiceHoldReleaseCeiling)
}

func (m model) handleVoiceHoldSpace(msg tea.KeyMsg, now time.Time) (model, tea.Cmd, bool) {
	hold := m.dictation.hold
	phase := m.dictation.phase
	if m.dictation.spaceHeld && (phase == dictStarting || phase == dictRecording) {
		m.dictation.hold.lastAt = now
		return m, nil, true
	}
	if hold.spent {
		if now.Sub(hold.lastAt) <= voiceHoldRepeatGap {
			m.dictation.hold.lastAt = now
			return m, nil, true
		}
		m.dictation.hold.spent = false
	}
	if phase != dictIdle {
		m.dictation.hold.endRun()
		return m, nil, false
	}
	limit := voiceHoldRepeatGap
	if hold.count == 1 {
		limit = voiceHoldFirstGap
	}
	if hold.count == 0 || now.Sub(hold.lastAt) > limit {
		m.dictation.hold.startedAt = now
		m.dictation.hold.lastAt = now
		m.dictation.hold.count = 1
		m.dictation.hold.typed = 1
		m.dictation.hold.maxGap = 0
		return m, nil, false
	}
	pause := now.Sub(hold.lastAt)
	m.dictation.hold.count++
	m.dictation.hold.lastAt = now
	if m.dictation.hold.count == 2 {
		m.dictation.hold.repeatFrom = now
	}
	if msg.Key().IsRepeat {
		m.dictation.hold.flagged = true
	}
	if m.dictation.hold.count > 2 && pause > m.dictation.hold.maxGap {
		m.dictation.hold.maxGap = pause
	}
	if now.Sub(m.dictation.hold.startedAt) >= voiceHoldThreshold && m.dictation.hold.autoRepeat() {
		return m.activateVoiceHold(m.dictation.hold, now)
	}
	if msg.Key().IsRepeat || (m.dictation.hold.count >= 3 && pause <= voiceHoldRapidGap && now.Sub(m.dictation.hold.startedAt) >= voiceHoldPasteGuard) {
		if !m.dictation.hold.warmed && m.dictation.warmMic != nil {
			m.dictation.hold.warmed = true
			go m.dictation.warmMic()
		}
		return m, nil, true
	}
	m.dictation.hold.typed++
	return m, nil, false
}

func (m model) activateVoiceHold(hold voiceHold, now time.Time) (model, tea.Cmd, bool) {
	state := m.currentComposerState()
	runes := []rune(state.text)
	remove := 0
	for i := state.cursor - 1; i >= 0 && remove < hold.typed; i-- {
		if runes[i] != ' ' {
			break
		}
		remove++
	}
	if remove > 0 {
		nextState, nextPreviews := deleteComposerRangeWithPastePreviews(state, m.composerPastePreviews, state.cursor-remove, state.cursor)
		m.setComposerState(nextState)
		m.composerPastePreviews = nextPreviews
	}
	m.dictation.hold.endRun()
	m.dictation.hold.lastAt = now
	m.dictation.hold.spent = true
	if m.dictation.downloading {
		return m.appendDictationNotice("downloading", "Ainda configurando o motor de ditado — um momento."), nil, true
	}
	next, vcmd := m.startDictationWithVoice(true, false)
	if !next.dictation.active() {
		return next, vcmd, true
	}
	return next, tea.Batch(vcmd, voiceHoldTickCmd(next.dictation.sessionID)), true
}

type voiceHoldTickMsg struct{ sessionID int64 }

func voiceHoldTickCmd(sessionID int64) tea.Cmd {
	return tea.Tick(voiceHoldTickInterval, func(time.Time) tea.Msg {
		return voiceHoldTickMsg{sessionID: sessionID}
	})
}

func (m model) handleVoiceHoldTick(msg voiceHoldTickMsg) (model, tea.Cmd) {
	if msg.sessionID != m.dictation.sessionID || !m.dictation.spaceHeld {
		return m, nil
	}
	if m.now().Sub(m.dictation.hold.lastAt) > m.dictation.hold.releaseTimeout() {
		m.dictation.hold.keyUp()
		return m.handleVoiceCaptureRelease()
	}
	return m, voiceHoldTickCmd(m.dictation.sessionID)
}

func (m model) voiceHoldWarming() bool {
	if m.dictation.phase != dictIdle || m.dictation.hold.count < 3 {
		return false
	}
	return m.now().Sub(m.dictation.hold.lastAt) <= m.dictation.hold.releaseTimeout()
}

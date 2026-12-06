package tui

import (
	"fmt"
	"strings"
	"sync"

	tea "charm.land/bubbletea/v2"

	"github.com/quebragalho-dev/quebragalho-cli/internal/agent"
	"github.com/quebragalho-dev/quebragalho-cli/internal/mediajobs"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgaccount"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
	"github.com/quebragalho-dev/quebragalho-cli/internal/sessions"
)

type videoJobEventMsg struct {
	event mediajobs.Event
}

type videoNoteBox struct {
	mu    sync.Mutex
	notes []string
}

func newVideoNoteBox() *videoNoteBox {
	return &videoNoteBox{}
}

func (b *videoNoteBox) push(note string) {
	if b == nil || strings.TrimSpace(note) == "" {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.notes = append(b.notes, strings.TrimSpace(note))
}

func (b *videoNoteBox) drain() []string {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.notes) == 0 {
		return nil
	}
	out := b.notes
	b.notes = nil
	return out
}

func (m model) activeVideoJobs() []mediajobs.Snapshot {
	if m.videoJobs == nil {
		return nil
	}
	return m.videoJobs.Active()
}

func (m model) videoJobsActive() bool {
	return len(m.activeVideoJobs()) > 0
}

func (m model) videoJobsLine(width int) string {
	active := m.activeVideoJobs()
	if len(active) == 0 {
		return ""
	}
	var line string
	if len(active) == 1 {
		name := active[0].Display
		if strings.TrimSpace(name) == "" {
			name = active[0].Model
		}
		line = fmt.Sprintf("◐ Vídeo %d%% · %s · /video acompanha e cancela", active[0].Progress, name)
		if active[0].Status == "downloading" {
			line = fmt.Sprintf("◐ Baixando vídeo · %s · /video acompanha", name)
		}
	} else {
		peak := 0
		for _, job := range active {
			if job.Progress > peak {
				peak = job.Progress
			}
		}
		line = fmt.Sprintf("◐ %d vídeos gerando · %d%% · /video acompanha e cancela", len(active), peak)
	}
	return fitStyledLine(line, width)
}

func (m model) handleVideoJobEvent(event mediajobs.Event) (model, tea.Cmd) {
	switch event.Kind {
	case mediajobs.EventProgress, mediajobs.EventCreated:
		if event.Kind == mediajobs.EventCreated {
			m.transcript = appendTranscriptRow(m.transcript, transcriptRow{
				kind: rowSystem,
				text: fmt.Sprintf("Gerando vídeo com %s (job %s). Acompanhe com /video.", videoEventModel(event), event.JobID),
			})
			m = m.persistVideoMilestone(fmt.Sprintf("Gerando vídeo com %s (job %s).", videoEventModel(event), event.JobID))
		}
		return m, nil
	case mediajobs.EventCompleted:
		caption := videoCompletionCaption(event)
		m.transcript = appendTranscriptRow(m.transcript, transcriptRow{kind: rowSystem, text: caption})
		m = m.persistVideoMilestone(caption)
		m.videoNotes.push(fmt.Sprintf("O vídeo terminou e foi salvo em %s (job %s). Mostre o caminho ao usuário.", event.Path, event.JobID))
		return m, nil
	case mediajobs.EventFailed:
		text := fmt.Sprintf("Vídeo falhou (job %s): %s", event.JobID, strings.TrimSpace(event.Message))
		m.transcript = appendTranscriptRow(m.transcript, transcriptRow{kind: rowError, text: text})
		m = m.persistVideoMilestone(text)
		m.videoNotes.push(fmt.Sprintf("O vídeo (job %s) falhou: %s Avise o usuário.", event.JobID, strings.TrimSpace(event.Message)))
		return m, nil
	case mediajobs.EventCancelled:
		text := fmt.Sprintf("Vídeo cancelado (job %s); a reserva foi devolvida.", event.JobID)
		m.transcript = appendTranscriptRow(m.transcript, transcriptRow{kind: rowSystem, text: text})
		m = m.persistVideoMilestone(text)
		return m, nil
	default:
		return m, nil
	}
}

func (m model) persistVideoMilestone(text string) model {
	if strings.TrimSpace(text) == "" {
		return m
	}
	next, err := m.appendSessionEvent(sessions.EventMessage, map[string]any{"role": "system", "content": text})
	if err != nil {
		m.transcript = reduceTranscript(m.transcript, transcriptAction{kind: actionAppendError, text: "erro ao gravar a sessão: " + err.Error()})
		return m
	}
	return next
}

func videoCancelReportText(report mediajobs.CancelReport) string {
	var parts []string
	if len(report.Cancelled) > 0 {
		parts = append(parts, fmt.Sprintf("%d vídeo(s) cancelado(s); a reserva foi devolvida.", len(report.Cancelled)))
	}
	if len(report.Downloading) > 0 {
		parts = append(parts, fmt.Sprintf("%d já pronto(s) e baixando (cobrado(s), chegam em instantes, não dá para cancelar): %s.", len(report.Downloading), strings.Join(report.Downloading, ", ")))
	}
	for _, failure := range report.Failed {
		parts = append(parts, fmt.Sprintf("Falha ao cancelar %s: %s.", failure.JobID, strings.TrimSpace(failure.Err.Error())))
	}
	if len(parts) == 0 {
		return "Nenhum vídeo a cancelar."
	}
	return strings.Join(parts, " ")
}

func videoQuitWarning(report mediajobs.CancelReport) string {
	var parts []string
	if len(report.Downloading) > 0 {
		parts = append(parts, fmt.Sprintf("Vídeo(s) já cobrado(s) sem download concluído (saída durante o salvamento): %s. Confira qg-media/ ou gere de novo.", strings.Join(report.Downloading, ", ")))
	}
	for _, failure := range report.Failed {
		parts = append(parts, fmt.Sprintf("Falha ao cancelar %s na saída: %s.", failure.JobID, strings.TrimSpace(failure.Err.Error())))
	}
	return strings.Join(parts, " ")
}

func videoCompletionCaption(event mediajobs.Event) string {
	var caption strings.Builder
	caption.WriteString("Vídeo salvo em ")
	caption.WriteString(strings.ReplaceAll(strings.TrimSpace(event.Path), "\n", " "))
	if model := strings.TrimSpace(firstNonEmpty(event.Display, event.Model)); model != "" {
		caption.WriteString(" · modelo ")
		caption.WriteString(strings.ReplaceAll(model, "\n", " "))
	}
	if cost := strings.TrimSpace(event.CostBRL); cost != "" {
		if formatted, err := qgaccount.FormatBRL(cost); err == nil {
			caption.WriteString(" · custo ")
			caption.WriteString(formatted)
		}
	}
	return caption.String()
}

func videoEventModel(event mediajobs.Event) string {
	if strings.TrimSpace(event.Display) != "" {
		return strings.TrimSpace(event.Display)
	}
	if strings.TrimSpace(event.Model) != "" {
		return strings.TrimSpace(event.Model)
	}
	return "o modelo de vídeo"
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func (m model) drainVideoNotesForWire() []qgruntime.Message {
	var out []qgruntime.Message
	for _, note := range m.videoNotes.drain() {
		out = append(out, qgruntime.Message{Role: qgruntime.MessageRoleUser, Content: note})
	}
	return out
}

func wireVideoNotesIntoOptions(m *model, options *agent.Options) {
	if m == nil || m.videoNotes == nil || options == nil {
		return
	}
	notes := m.drainVideoNotesForWire()
	if len(notes) > 0 {
		options.ExtraUserMessages = append(notes, options.ExtraUserMessages...)
	}
	if m.videoJobs != nil {
		box := m.videoNotes
		options.SystemInterleave = func() []qgruntime.Message {
			var out []qgruntime.Message
			for _, note := range box.drain() {
				out = append(out, qgruntime.Message{Role: qgruntime.MessageRoleUser, Content: note})
			}
			return out
		}
	}
}

package tui

import (
	"context"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/quebragalho-dev/quebragalho-cli/internal/updatenotice"
)

type updateCheckMsg struct {
	state updatenotice.State
}

type updateCheckTickMsg struct{}

func (m model) updateCheckEnabled() bool {
	return m.updateNotice != nil && updatenotice.Enabled(*m.updateNotice)
}

func (m model) updateCheckInitCmd() tea.Cmd {
	if !m.updateCheckEnabled() {
		return nil
	}
	return m.updateCheckCmd()
}

func (m model) updateCheckCmd() tea.Cmd {
	cfg := *m.updateNotice
	stateFile := m.updateNoticeState
	ctx := m.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	return func() tea.Msg {
		return updateCheckMsg{state: refreshUpdateNotice(ctx, cfg, stateFile)}
	}
}

func refreshUpdateNotice(ctx context.Context, cfg updatenotice.Config, stateFile string) updatenotice.State {
	state := updatenotice.Load(stateFile)
	if !updatenotice.Due(cfg, state) {
		return state
	}
	refreshed := updatenotice.Refresh(ctx, cfg, updatenotice.State{})
	_ = updatenotice.RecordCheck(stateFile, refreshed)
	return updatenotice.Load(stateFile)
}

func scheduleUpdateCheck() tea.Cmd {
	return tea.Tick(updatenotice.CheckInterval, func(time.Time) tea.Msg {
		return updateCheckTickMsg{}
	})
}

const updateNoticeMinPath = 12

func (m model) updateNoticeForms() []string {
	version := strings.TrimSpace(m.updateAvailable)
	if version == "" {
		return nil
	}
	return []string{
		qgTheme.amber.Render("nova versão "+version) + qgTheme.muted.Render(" · reinicie para instalar"),
		qgTheme.amber.Render("nova "+version) + qgTheme.muted.Render(" · reinicie"),
		qgTheme.amber.Render("nova " + version),
	}
}

func (m model) updateNoticeSegment(remaining int) string {
	for _, form := range m.updateNoticeForms() {
		if lipgloss.Width(form) <= remaining {
			return form
		}
	}
	return ""
}

func statusPathSegment(shown string, take int) string {
	return qgTheme.line.Render(" │ ") + qgTheme.faint.Render(truncateDisplayWidth(shown, take))
}

func (m model) joinStatusWithNotice(left, right string, forms []string, width, reserveAvail int, forceFull bool) (string, bool) {
	avail := reserveAvail
	styledRight := ""
	sep := ""
	if right != "" {
		styledRight = right
		sep = "  "
	}
	sepWidth := lipgloss.Width(sep)
	if path := strings.TrimSpace(m.cwd); path != "" {
		shown := shortenPath(path)
		natural := lipgloss.Width(shown)
		floor := minInt(natural, updateNoticeMinPath)
		if forceFull {
			return joinHeaderLine(left+statusPathSegment(shown, natural), styledRight+sep+forms[0], width), true
		}
		if take := minInt(natural, avail-3-sepWidth-lipgloss.Width(forms[0])); take >= floor {
			return joinHeaderLine(left+statusPathSegment(shown, take), styledRight+sep+forms[0], width), true
		}
		for _, form := range forms[1:] {
			if floor+sepWidth+lipgloss.Width(form) <= avail-3 {
				return joinHeaderLine(left+statusPathSegment(shown, floor), styledRight+sep+form, width), true
			}
		}
	}
	if strings.TrimSpace(m.cwd) == "" {
		if form := m.updateNoticeSegment(avail - sepWidth); form != "" {
			if styledRight != "" {
				styledRight += sep
			}
			return joinHeaderLine(left, styledRight+form, width), true
		}
	}
	return "", false
}

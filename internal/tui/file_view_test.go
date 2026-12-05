package tui

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/quebragalho-dev/quebragalho-cli/internal/agent"
	"github.com/quebragalho-dev/quebragalho-cli/internal/sessions"
	"github.com/quebragalho-dev/quebragalho-cli/internal/tools"
)

func activateFileViewForTest(m model, path string, mode int) model {
	m.fileView = fileViewState{active: true, path: path, mode: mode, parentScrollOffset: m.chatScrollOffset}
	m.chatScrollOffset = 0
	return m.clearHover()
}

func TestFileViewExitRestoresScroll(t *testing.T) {
	m := filesPanelTestModel()
	m.chatScrollOffset = 12
	m = activateFileViewForTest(m, "web/app.js", fileViewDiff)

	m.chatScrollOffset = 5 // scrolled within the file body
	m = m.exitFileView()
	if m.fileView.active || m.chatScrollOffset != 12 {
		t.Fatalf("exit should restore the chat scroll: active=%v offset=%d", m.fileView.active, m.chatScrollOffset)
	}
}

func TestFileViewEscAndModeKeys(t *testing.T) {
	m := filesPanelTestModel()
	m = activateFileViewForTest(m, "web/app.js", fileViewDiff)

	updated, _ := m.Update(tea.KeyPressMsg{Code: 'f', Text: "f"})
	m = updated.(model)
	if m.fileView.mode != fileViewFull {
		t.Fatal("f should switch to full mode")
	}
	updated, _ = m.Update(tea.KeyPressMsg{Code: 'd', Text: "d"})
	m = updated.(model)
	if m.fileView.mode != fileViewDiff {
		t.Fatal("d should switch back to diff mode")
	}

	m.input.SetValue("say")
	updated, _ = m.Update(tea.KeyPressMsg{Code: 'f', Text: "f"})
	m = updated.(model)
	if m.fileView.mode != fileViewDiff {
		t.Fatal("f while typing must not hijack the composer")
	}
	m.input.SetValue("")

	updated, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	m = updated.(model)
	if m.fileView.active {
		t.Fatal("Esc should exit the file view")
	}
}

func TestFileViewDiffBody(t *testing.T) {
	m := filesPanelTestModel()
	m = activateFileViewForTest(m, "internal/tui/sidebar.go", fileViewDiff)
	body := plainRender(t, m.renderFileViewDiff(78))
	if !strings.Contains(body, "edit 1 of 2") || !strings.Contains(body, "edit 2 of 2") {
		t.Fatalf("expected chronological edit labels:\n%s", body)
	}
	if !strings.Contains(body, "added one") || !strings.Contains(body, "three") {
		t.Errorf("expected both diffs' content:\n%s", body)
	}

	m.fileView.path = "never/touched.go"
	if got := plainRender(t, m.renderFileViewDiff(78)); !strings.Contains(got, "No recorded edits") {
		t.Errorf("untouched file should show the placeholder, got:\n%s", got)
	}
}

func TestFileViewFullBody(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "app.js"), []byte("let a = 1\nlet untouched = 0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := filesPanelTestModel()
	m.cwd = dir
	m.transcript = append(m.transcript, transcriptRow{
		kind: rowToolResult, tool: "write_file", id: "w9", status: tools.StatusOK,
		detail:       "+let a = 1",
		changedFiles: []string{"app.js"},
	})
	m = activateFileViewForTest(m, "app.js", fileViewDiff)
	m = m.setFileViewMode(fileViewFull)

	body := m.renderFileViewFull(78)
	plain := plainRender(t, body)
	if !strings.Contains(plain, "1 ") || !strings.Contains(plain, "let untouched = 0") {
		t.Fatalf("full view should show numbered file content:\n%s", plain)
	}
	lines := strings.Split(plain, "\n")
	if len(lines) != 2 {
		t.Fatalf("one rendered line per file line, got %d:\n%s", len(lines), plain)
	}
	if !strings.Contains(lines[0], "▎") {
		t.Errorf("session-added line should carry the gutter marker: %q", lines[0])
	}
	if strings.Contains(lines[1], "▎") {
		t.Errorf("untouched line must not carry the marker: %q", lines[1])
	}

	m.fileView.path = "gone.js"
	if got := plainRender(t, m.renderFileViewFull(78)); !strings.Contains(got, "Não foi possível ler o arquivo") {
		t.Errorf("missing file should degrade to an error line, got:\n%s", got)
	}
}

func TestFileViewNavBarKeepsEscVisibleAtNarrowWidths(t *testing.T) {
	m := filesPanelTestModel()
	m = activateFileViewForTest(m, "internal/tui/sidebar.go", fileViewDiff)
	for _, width := range []int{50, 80, 120} {
		nav := plainRender(t, m.fileViewNavBar(width))
		if !strings.Contains(nav, "esc voltar") {
			t.Fatalf("nav bar at width %d must keep Esc visible, got %q", width, nav)
		}
	}
}

func TestFileViewSwapsTranscriptBody(t *testing.T) {
	m := filesPanelTestModel()
	m = activateFileViewForTest(m, "internal/tui/sidebar.go", fileViewDiff)

	items := m.transcriptBodyItems(m.chatColumnWidth(), "", false)
	if len(items) != 1 {
		t.Fatalf("file view should swap the body to a single block item, got %d items", len(items))
	}
	nav := plainRender(t, m.pinnedTitleBar(m.chatColumnWidth()))
	if !strings.Contains(nav, "sidebar.go") || !strings.Contains(nav, "esc voltar") {
		t.Fatalf("nav bar should show the path and key hints: %q", nav)
	}
	if lines := len(viewLines(m.fileViewNavBar(m.chatColumnWidth()))); lines != 1 {
		t.Fatalf("nav bar must be exactly one line (title-bar geometry), got %d", lines)
	}

	if view := plainRender(t, m.transcriptView()); !strings.Contains(view, "esc voltar") {
		t.Fatal("transcript view should carry the file nav bar")
	}
}

func TestSidebarAgentClickIsIgnoredWithoutRail(t *testing.T) {
	store := sessions.NewStore(sessions.StoreOptions{RootDir: t.TempDir()})
	if _, err := store.Create(sessions.CreateInput{SessionID: "sess-1"}); err != nil {
		t.Fatal(err)
	}
	m := filesPanelTestModel()
	m.sessionStore = store
	m.swarmSessionMap = map[string]string{"subagent-1": "sess-1"}
	m.transcript = append(m.transcript,
		transcriptRow{kind: rowToolCall, tool: "swarm_spawn", detail: "build it", runID: 1},
		transcriptRow{kind: rowToolResult, tool: "swarm_spawn", detail: "Spawned subagent as task subagent-1 on team default.", runID: 1},
	)
	m.activeRunID = 1
	m = activateFileViewForTest(m, "web/app.js", fileViewDiff)

	if len(m.sidebarAgentLines(40)) == 0 {
		t.Fatal("expected an agent row for the rail-coordinate regression")
	}
	click := testMouseClick(tea.MouseLeft, m.chatColumnWidth()+3, 1)
	updated, _, handled := m.handleTranscriptSelectionMouse(click)
	if handled {
		t.Fatal("invisible rail coordinates must not handle clicks")
	}
	if !updated.fileView.active {
		t.Fatal("an ignored rail click must leave the active file view alone")
	}
	if updated.subchat.active {
		t.Fatal("an ignored rail click must not enter a subchat")
	}
}

func TestChangedFilesRehydration(t *testing.T) {
	events := []sessions.Event{{
		Type:    sessions.EventToolResult,
		Payload: json.RawMessage(`{"toolCallId":"t1","name":"edit_file","status":"ok","output":"+x","changedFiles":["pkg/a.go","pkg/b.go"],"changeSummaries":[{"path":"node_modules/","kind":"created","aggregated":true}]}`),
	}}
	rows := transcriptRowsFromSessionEvents(events)
	if len(rows) != 1 {
		t.Fatalf("expected 1 row, got %d", len(rows))
	}
	got := rows[0].changedFiles
	if len(got) != 2 || got[0] != "pkg/a.go" || got[1] != "pkg/b.go" {
		t.Fatalf("changedFiles not rehydrated: %v", got)
	}
	if summaries := rows[0].changeSummaries; len(summaries) != 1 || summaries[0].Path != "node_modules/" || !summaries[0].Aggregated {
		t.Fatalf("changeSummaries not rehydrated: %#v", summaries)
	}
}

func TestResumedFileEditUsesPersistedDisplayPreview(t *testing.T) {
	preview := "--- a/calculator.go\n+++ b/calculator.go\n@@ -4,1 +4,1 @@\n-oldValue := 1\n+newValue := 2"
	events := []sessions.Event{{
		Type:    sessions.EventToolResult,
		Payload: json.RawMessage(`{"toolCallId":"edit-1","name":"edit_file","status":"ok","output":"Successfully edited calculator.go (replaced 1 occurrence).","displayPreview":` + strconv.Quote(preview) + `}`),
	}}

	rows := transcriptRowsFromSessionEvents(events)
	if len(rows) != 1 {
		t.Fatalf("expected one restored row, got %d", len(rows))
	}
	if rows[0].detail != preview {
		t.Fatalf("resume should restore the saved diff preview, got %q", rows[0].detail)
	}
	card := renderToolResultCard(rows[0], 80, rowContext{}, cardRenderOptions{})
	if plain := plainRender(t, card); !strings.Contains(plain, "newValue := 2") {
		t.Fatalf("resumed edit should render its diff preview, got %q", plain)
	}
}

func TestFileViewFullBodyTruncatesLongFile(t *testing.T) {
	dir := t.TempDir()
	var b strings.Builder
	for i := 0; i < fileViewMaxLines+50; i++ {
		fmt.Fprintf(&b, "line %d\n", i)
	}
	if err := os.WriteFile(filepath.Join(dir, "big.txt"), []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	m := filesPanelTestModel()
	m.cwd = dir
	m.gitTouched = []gitSweepFile{{path: "big.txt"}}
	m = activateFileViewForTest(m, "big.txt", fileViewFull)

	plain := plainRender(t, m.renderFileViewFull(80))
	lines := strings.Split(plain, "\n")
	if len(lines) != fileViewMaxLines+1 { // capped content + the trailer line
		t.Fatalf("rendered %d lines, want %d content lines + 1 trailer", len(lines), fileViewMaxLines)
	}
	if !strings.Contains(lines[len(lines)-1], "truncated") {
		t.Fatalf("expected the truncation trailer, got %q", lines[len(lines)-1])
	}
}

func TestDetailedTranscriptClosesFileView(t *testing.T) {
	m := filesPanelTestModel()
	m.altScreen = true
	m = activateFileViewForTest(m, "web/app.js", fileViewDiff)

	if !m.fileView.active {
		t.Fatal("sanity check: the file view should be active")
	}

	updated, _ := m.Update(testKeyCtrl('o'))
	m = updated.(model)

	if m.fileView.active {
		t.Fatal("detailed transcript should close the file drill-in")
	}
	if !m.transcriptDetailed {
		t.Fatal("Ctrl+O should enter detailed mode")
	}

	items := m.transcriptBodyItems(m.chatColumnWidth(), "", true)
	if len(items) <= 1 {
		t.Fatalf("detailed transcript should show multiple body items, got %d", len(items))
	}
}

func TestDetailedTranscriptStaysClosedOnSecondToggle(t *testing.T) {
	m := filesPanelTestModel()
	m.altScreen = true
	m = activateFileViewForTest(m, "web/app.js", fileViewDiff)

	updated, _ := m.Update(testKeyCtrl('o'))
	m = updated.(model)

	updated, _ = m.Update(testKeyCtrl('o'))
	m = updated.(model)

	if m.fileView.active {
		t.Fatal("exiting detailed mode must not re-open the file drill-in")
	}
	if m.transcriptDetailed {
		t.Fatal("second Ctrl+O should exit detailed mode")
	}
}

func TestFileViewKeysDeferToBlockingModal(t *testing.T) {
	m := filesPanelTestModel()
	m = activateFileViewForTest(m, "web/app.js", fileViewDiff)
	m.pendingPermission = &pendingPermissionPrompt{
		request: agent.PermissionRequest{ToolName: "write_file"},
		decide:  func(agent.PermissionDecision) {},
	}

	updated, _ := m.Update(tea.KeyPressMsg{Code: 'f', Text: "f"})
	m = updated.(model)
	if m.fileView.mode != fileViewDiff {
		t.Fatal("f with a permission prompt up must not switch file-view modes")
	}
	updated, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	m = updated.(model)
	if !m.fileView.active {
		t.Fatal("Esc with a permission prompt up must not exit the file view")
	}
}

package tui

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/quebragalho-dev/quebragalho-cli/internal/tools"
)

func sizedTestModel(width int) model {
	m := newModel(context.Background(), Options{})
	updated, _ := m.Update(tea.WindowSizeMsg{Width: width, Height: 30})
	updated, _ = updated.(model).Update(flushedMsg{})
	return updated.(model)
}

func sizedAltScreenTestModel(width int) model {
	m := newModel(context.Background(), Options{AltScreen: true, Cwd: "/work/qg"})
	updated, _ := m.Update(tea.WindowSizeMsg{Width: width, Height: 30})
	return updated.(model)
}

func altScreenExploreCacheModel(t *testing.T) model {
	t.Helper()
	m := sizedAltScreenTestModel(100)
	m.transcript = appendRow(m.transcript, rowUser, "explore o código")
	for index := 0; index < 70; index++ {
		id := fmt.Sprintf("explore-%02d", index)
		m.transcript = appendTranscriptRow(m.transcript, transcriptRow{kind: rowToolCall, id: id, tool: "read_file", detail: fmt.Sprintf("file-%02d.go", index)})
		m.transcript = appendTranscriptRow(m.transcript, transcriptRow{kind: rowToolResult, id: id, tool: "read_file", status: tools.StatusOK, detail: "contents"})
	}
	m, _ = m.settleTranscript()
	if m.altScreenSettledFrontier == m.flushed {
		t.Fatalf("precondition: safe frontier reached flushed frontier %d", m.flushed)
	}
	if len(m.altScreenSettledItems) == 0 {
		t.Fatal("precondition: settled cache is empty")
	}
	return m
}

func altScreenSpecialistSummaryModel(t *testing.T) model {
	t.Helper()
	m := sizedAltScreenTestModel(100)
	started := time.Unix(1_790_000_000, 0)
	m.specialists.start("alpha", "inspect the implementation", "child-alpha", started)
	info := specialistInfo{name: "alpha", description: "inspect the implementation", childSessionID: "child-alpha", status: specialistRunning, startedAt: started}
	m.transcript = appendTranscriptRow(m.transcript, transcriptRow{kind: rowSpecialist, specialistInfo: &info})
	m.transcript = appendRow(m.transcript, rowSystem, "after specialists")
	m, _ = m.settleTranscript()
	m.altScreenSettledWidth = 0
	m, _ = m.settleTranscript()
	if len(m.altScreenSettledItems) == 0 {
		t.Fatal("precondition: settled cache is empty")
	}
	return m
}

func TestAltScreenDetailedIdleDoesNotRebuildSettledCache(t *testing.T) {
	m := altScreenExploreCacheModel(t)
	m.transcriptDetailed = true
	m, _ = m.settleTranscript()
	detailed := m.altScreenSettledDetailed
	if detailed == nil {
		t.Fatal("precondition: detailed snapshot is nil")
	}
	first := &m.altScreenSettledItems[0]
	m, _ = m.settleTranscript()
	if m.altScreenSettledDetailed != detailed || &m.altScreenSettledItems[0] != first {
		t.Fatal("idle detailed settle rebuilt the settled cache")
	}
}

func TestAltScreenDetailedIdleReusesDetailedItems(t *testing.T) {
	m := altScreenExploreCacheModel(t)
	m.transcriptDetailed = true
	width := m.chatColumnWidth()
	first := m.transcriptBodyItems(width, "", true)
	second := m.transcriptBodyItems(width, "", true)
	if len(first) == 0 || len(second) == 0 {
		t.Fatal("precondition: detailed items are empty")
	}
	if &first[0] != &second[0] {
		t.Fatal("idle detailed view rebuilt its items instead of reusing the snapshot")
	}
}

func TestAltScreenSpecialistProgressDoesNotRebuildSettledCache(t *testing.T) {
	m := altScreenSpecialistSummaryModel(t)
	first := &m.altScreenSettledItems[0]
	m.specialists.incrementToolCount("child-alpha")
	m.specialists.setCurrentTool("child-alpha", "read_file", "internal/handler.go")
	m, _ = m.settleTranscript()
	if &m.altScreenSettledItems[0] != first {
		t.Fatal("specialist progress rebuilt the settled cache")
	}
}

func TestAltScreenDetailedSnapshotKeysTranscriptVersion(t *testing.T) {
	m := altScreenExploreCacheModel(t)
	m.transcriptDetailed = true
	width := m.chatColumnWidth()
	first := m.transcriptBodyItems(width, "", true)
	m.transcript = appendRow(m.transcript, rowAssistant, "done")
	m, _ = m.settleTranscript()
	second := m.transcriptBodyItems(width, "", true)
	if len(first) == 0 || len(second) == 0 {
		t.Fatal("precondition: detailed items are empty")
	}
	if &first[0] == &second[0] {
		t.Fatal("detailed snapshot reused items after the transcript version changed")
	}
}

func TestAltScreenSettledCacheRefreshesSpecialistSummary(t *testing.T) {
	m := altScreenSpecialistSummaryModel(t)
	before := stripANSI(m.transcriptView())
	if !strings.Contains(before, "1 running · 0 done") {
		t.Fatalf("precondition: running summary missing from frame:\n%s", before)
	}
	m.specialists.complete("child-alpha", specialistCompleted, 0, "", time.Unix(1_790_000_010, 0))
	m, _ = m.settleTranscript()
	after := stripANSI(m.transcriptView())
	if !strings.Contains(after, "0 running · 1 done") {
		t.Fatalf("settled specialist summary did not refresh:\n%s", after)
	}
}

func TestAltScreenSettledCacheRebuildsAfterThemeChange(t *testing.T) {
	applyTheme(themeDark, true)
	defer applyTheme(themeDark, true)
	m := altScreenSpecialistSummaryModel(t)
	summaryLine := func(view string) string {
		for _, line := range strings.Split(view, "\n") {
			if strings.Contains(line, "specialists") {
				return line
			}
		}
		return ""
	}
	before := summaryLine(m.transcriptView())
	if before == "" {
		t.Fatal("precondition: specialist summary missing")
	}
	m.themeMode = themeMode("dracula")
	applyTheme(m.themeMode, true)
	m, _ = m.settleTranscript()
	after := summaryLine(m.transcriptView())
	if before == after {
		t.Fatal("settled specialist summary kept the previous theme after a theme change")
	}
	if stripANSI(before) != stripANSI(after) {
		t.Fatal("theme refresh changed the specialist summary text")
	}
}

func TestAltScreenLiveToolCallUsesFlushBoundarySpacing(t *testing.T) {
	for _, cached := range []bool{false, true} {
		t.Run(fmt.Sprintf("cached=%v", cached), func(t *testing.T) {
			m := sizedAltScreenTestModel(80)
			m.transcript = appendRow(m.transcript, rowUser, "pergunta")
			m, _ = m.settleTranscript()
			if cached {
				m.altScreenSettledWidth = 0
				m, _ = m.settleTranscript()
			}
			m.pending = true
			m.activeRunID = 1
			m.transcript = appendTranscriptRow(m.transcript, transcriptRow{kind: rowToolCall, id: "call-1", tool: "read_file", detail: "handler.go", runID: 1})
			m, _ = m.settleTranscript()
			callIndex := len(m.transcript) - 1
			items := m.buildTranscriptBodyItems(m.chatColumnWidth(), "", false)
			for index, item := range items {
				if item.rowIndex != callIndex {
					continue
				}
				if index > 0 && items[index-1].kind == transcriptBodyItemSeparator {
					t.Fatalf("live tool call gained a blank line at the flush boundary")
				}
				return
			}
			t.Fatalf("live tool call row %d not rendered", callIndex)
		})
	}
}

func TestSettledRowsAdvanceFrontierAndLeaveLiveView(t *testing.T) {
	m := sizedTestModel(80)
	m.transcript = appendRow(m.transcript, rowUser, "hello there")
	m.transcript = appendRow(m.transcript, rowSystem, "noted")

	next, cmd := m.settleTranscript()
	if next.flushed != len(next.transcript) {
		t.Fatalf("expected frontier at %d, got %d", len(next.transcript), next.flushed)
	}
	if cmd == nil {
		t.Fatal("expected a scrollback print command for the settled rows")
	}
	view := viewString(next.View())
	if strings.Contains(view, "hello there") || strings.Contains(view, "noted") {
		t.Fatalf("flushed rows must not re-render in the live view, got %q", view)
	}
}

func TestSafeAltScreenSettledFrontierDoesNotSplitToolDependencies(t *testing.T) {
	rows := []transcriptRow{
		{kind: rowWelcome},
		{kind: rowUser, text: "inspect"},
		{kind: rowToolCall, id: "call_1", tool: "read_file", detail: "handler.go"},
		{kind: rowToolResult, id: "call_1", tool: "read_file", status: tools.StatusOK, detail: "contents"},
		{kind: rowSystem, text: "after"},
	}
	if got := safeAltScreenSettledFrontier(rows, 3); got != 2 {
		t.Fatalf("frontier inside a call/result dependency = %d, want 2", got)
	}
}

func TestSafeAltScreenSettledFrontierDoesNotSplitPermissionDecisions(t *testing.T) {
	rows := []transcriptRow{
		{kind: rowWelcome},
		{kind: rowUser, text: "inspect"},
		{kind: rowToolCall, id: "call_1", tool: "exec_command", detail: "go test ./..."},
		{kind: rowPermission, id: "call_1", tool: "exec_command"},
		{kind: rowPermission, id: "call_1", tool: "exec_command"},
		{kind: rowToolResult, id: "call_1", tool: "exec_command", status: tools.StatusOK, detail: "ok"},
		{kind: rowSystem, text: "after"},
	}
	for _, frontier := range []int{3, 4, 5} {
		if got := safeAltScreenSettledFrontier(rows, frontier); got != 2 {
			t.Fatalf("frontier %d inside a permission/decision dependency moved to %d, want 2", frontier, got)
		}
	}
}

func TestSafeAltScreenSettledFrontierBacksUpExploreGroupDependencies(t *testing.T) {
	rows := []transcriptRow{
		{kind: rowWelcome},
		{kind: rowUser, text: "inspect"},
		{kind: rowToolCall, id: "call_1", tool: "read_file", detail: "handler.go"},
		{kind: rowToolResult, id: "call_1", tool: "read_file", status: tools.StatusOK, detail: "contents"},
		{kind: rowToolCall, id: "call_2", tool: "grep", detail: "handler", arg: "handler"},
		{kind: rowToolResult, id: "call_2", tool: "grep", status: tools.StatusOK, detail: "matches"},
		{kind: rowSystem, text: "after"},
	}
	if got := safeAltScreenSettledFrontier(rows, 4); got != 2 {
		t.Fatalf("frontier inside an explore group = %d, want 2", got)
	}
}

func TestAltScreenAdvancesFrontierAndCachesSettledRows(t *testing.T) {
	m := newModel(context.Background(), Options{AltScreen: true})
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 30})
	m = updated.(model)
	m.transcript = appendRow(m.transcript, rowUser, "hello there")
	m.transcript = appendRow(m.transcript, rowSystem, "noted")

	next, cmd := m.settleTranscript()
	if cmd != nil {
		t.Fatal("alt-screen mode should not print rows into native scrollback")
	}
	if next.flushed != len(next.transcript) {
		t.Fatalf("alt-screen mode should advance the frontier to %d, got %d", len(next.transcript), next.flushed)
	}
	view := viewString(next.View())
	if !strings.Contains(view, "hello there") || !strings.Contains(view, "noted") {
		t.Fatalf("cached settled rows should remain in the managed alt-screen view, got %q", view)
	}
}

func TestAltScreenSettledCacheRebuildsAfterRowToggle(t *testing.T) {
	m := newModel(context.Background(), Options{AltScreen: true})
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 30})
	m = updated.(model)
	m.transcript = appendTranscriptRow(m.transcript, transcriptRow{kind: rowReasoning, text: "private thought"})
	m, _ = m.settleTranscript()

	m = m.toggleTranscriptRow(len(m.transcript) - 1)
	m, _ = m.settleTranscript()
	if !m.transcript[len(m.transcript)-1].expanded {
		t.Fatal("expected reasoning row to be expanded")
	}
	if m.altScreenSettledWidth == 0 || len(m.altScreenSettledItems) == 0 {
		t.Fatal("expected invalidated settled cache to be rebuilt")
	}
}

func TestAltScreenSettledCacheRebuildsAfterDoctorStatusUpdate(t *testing.T) {
	m := newModel(context.Background(), Options{AltScreen: true})
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 30})
	m = updated.(model)
	m = m.setDoctorStatusRow("frame 0")
	m, _ = m.settleTranscript()
	if m.altScreenSettledWidth == 0 {
		t.Fatal("precondition: settled cache should be populated")
	}

	m = m.setDoctorStatusRow("frame 1")
	if m.altScreenSettledWidth != 0 {
		t.Fatal("expected in-place doctor status update to invalidate the settled cache")
	}
	m, _ = m.settleTranscript()
	view := viewString(m.View())
	if !strings.Contains(view, "frame 1") {
		t.Fatalf("expected updated doctor status text in view, got %q", view)
	}
	if strings.Contains(view, "frame 0") {
		t.Fatalf("stale doctor status text must not remain in view, got %q", view)
	}
}

func TestAltScreenSettledCacheInvalidatesWithFileSelection(t *testing.T) {
	m := filesPanelTestModel()
	m.altScreen = true
	m.width = 80
	m.height = 30
	m, _ = m.settleTranscript()
	if m.altScreenSettledWidth == 0 {
		t.Fatal("precondition: settled cache should be populated")
	}

	m.setSelectedFile("internal/tui/sidebar.go")
	if m.altScreenSettledWidth != 0 {
		t.Fatal("selecting a file touched by a settled row must invalidate the cache")
	}
	m, _ = m.settleTranscript()
	_ = viewString(m.View())

	updated, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	m = updated.(model)
	if m.selectedFile != "" {
		t.Fatalf("Esc should clear the selected file, got %q", m.selectedFile)
	}
	if m.altScreenSettledWidth == 0 || m.altScreenSettledFrontier != m.flushed {
		t.Fatal("clearing a selected file should rebuild the invalidated cache")
	}
	_ = viewString(m.View())
}

func TestAltScreenSettledCacheInvalidatesForOlderFileCard(t *testing.T) {
	const path = "internal/tui/sidebar.go"
	m := model{
		transcript: []transcriptRow{
			{kind: rowToolResult, changedFiles: []string{path}},
			{kind: rowToolResult, changedFiles: []string{path}},
		},
		flushed:               1,
		altScreenSettledWidth: 80,
	}

	m.setSelectedFile(path)
	if m.altScreenSettledWidth != 0 {
		t.Fatal("selecting a file with an older settled card must invalidate the cache")
	}

	m.altScreenSettledWidth = 80
	m.setSelectedFile("")
	if m.altScreenSettledWidth != 0 {
		t.Fatal("clearing a file with an older settled card must invalidate the cache")
	}
}

func TestAltScreenRepeatedStatusCollapseRewindsSettledFrontier(t *testing.T) {
	m := newModel(context.Background(), Options{AltScreen: true})
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 30})
	m = updated.(model)
	m.pending = true
	m.activeRunID = 7
	m.transcript = appendTranscriptRow(m.transcript,
		transcriptRow{kind: rowToolCall, id: "old", tool: "swarm_status", runID: 7},
	)
	m.transcript = appendTranscriptRow(m.transcript,
		transcriptRow{kind: rowToolResult, id: "old", tool: "swarm_status", status: tools.StatusOK, detail: "1 running", runID: 7},
	)
	m.transcript = appendTranscriptRow(m.transcript,
		transcriptRow{kind: rowToolCall, id: "new", tool: "swarm_status", runID: 7},
	)
	m, _ = m.settleTranscript()
	if m.flushed != len(m.transcript)-1 {
		t.Fatalf("precondition: frontier=%d, want %d", m.flushed, len(m.transcript)-1)
	}

	updated, _ = m.Update(agentRowMsg{
		runID: 7,
		row: transcriptRow{
			kind: rowToolResult, id: "new", tool: "swarm_status", status: tools.StatusError, detail: "1 running", runID: 7,
		},
	})
	m = updated.(model)
	if len(m.transcript) != 3 {
		t.Fatalf("repeated status should collapse to welcome plus the new call/result pair, got %d rows", len(m.transcript))
	}
	if m.flushed != len(m.transcript) {
		t.Fatalf("collapsed replacement should settle through %d rows, got frontier %d", len(m.transcript), m.flushed)
	}
	if m.altScreenSettledWidth == 0 || m.altScreenSettledFrontier != m.flushed {
		t.Fatal("collapsed replacement should rebuild the invalidated settled cache")
	}
	cachedView := viewString(m.View())
	rebuilt := m
	rebuilt.altScreenSettledWidth = 0
	rebuilt, _ = rebuilt.settleTranscript()
	if rebuiltView := viewString(rebuilt.View()); rebuiltView != cachedView {
		t.Fatal("collapsed replacement cache is stale compared with a forced rebuild")
	}
}

func TestRunningToolCallBlocksFrontierUntilResult(t *testing.T) {
	m := sizedTestModel(80)
	m.pending = true
	m.activeRunID = 3
	m.transcript = appendTranscriptRow(m.transcript, transcriptRow{
		kind: rowToolCall, id: "call_1", text: "tool call: read_file", tool: "read_file", runID: 3,
	})

	next, _ := m.settleTranscript()
	if next.flushed != 1 { // welcome row settles; the live call must block
		t.Fatalf("running tool call should block the frontier at 1, got %d", next.flushed)
	}

	next.transcript = appendTranscriptRow(next.transcript, transcriptRow{
		kind: rowToolResult, id: "call_1", text: "tool result: read_file ok", tool: "read_file",
		status: tools.StatusOK, detail: "data", runID: 3,
	})
	settled, cmd := next.settleTranscript()
	if settled.flushed != len(settled.transcript) {
		t.Fatalf("resolved call should settle through, frontier=%d rows=%d", settled.flushed, len(settled.transcript))
	}
	if cmd == nil {
		t.Fatal("expected the result card to flush to scrollback")
	}
}

func TestOrphanToolCallSettlesAfterRunEnds(t *testing.T) {
	m := sizedTestModel(80)
	m.pending = false // run is over; the unresolved call is an orphan
	m.transcript = appendTranscriptRow(m.transcript, transcriptRow{
		kind: rowToolCall, id: "call_9", text: "tool call: bash", tool: "bash", runID: 2,
	})
	next, _ := m.settleTranscript()
	if next.flushed != len(next.transcript) {
		t.Fatalf("orphan call should settle once its run is over, frontier=%d", next.flushed)
	}
}

func TestClearResetsFlushFrontier(t *testing.T) {
	m := sizedTestModel(80)
	m.transcript = appendRow(m.transcript, rowUser, "first")
	m, _ = m.settleTranscript()
	if m.flushed == 0 {
		t.Fatal("precondition: something flushed")
	}

	m.input.SetValue("/clear")
	updated, _ := m.Update(testKey(tea.KeyEnter))
	next := updated.(model)
	if len(next.transcript) != 2 || next.transcript[0].kind != rowWelcome {
		t.Fatalf("expected /clear to reset transcript to welcome + note, got %#v", next.transcript)
	}
	if !transcriptContains(next.transcript, "Nova sessão iniciada") {
		t.Fatalf("expected /clear to start a fresh session like /new, got %#v", next.transcript)
	}
	if next.flushed != len(next.transcript) {
		t.Fatalf("expected frontier reset to match cleared transcript (%d rows), got %d", len(next.transcript), next.flushed)
	}
}

func TestEscCancellationLeavesVisibleMarker(t *testing.T) {
	m := sizedTestModel(80)
	m.pending = true
	m.activeRunID = 5
	m.runCancel = func() {}
	m.streamingText = []byte("half an answer")

	updated, _ := m.Update(testKey(tea.KeyEsc))
	next := updated.(model)
	updated, _ = next.Update(testKey(tea.KeyEsc))
	next = updated.(model)
	if !transcriptContains(next.transcript, "Run cancelled.") {
		t.Fatalf("expected visible cancellation marker, got %#v", next.transcript)
	}
	if !transcriptContains(next.transcript, "half an answer") {
		t.Fatalf("expected the partial streamed answer to be preserved, got %#v", next.transcript)
	}
	if len(next.streamingText) != 0 {
		t.Fatal("streaming text should be cleared after cancel")
	}
}

func TestRepeatedProviderToolIDsKeepDistinctRows(t *testing.T) {
	rows := initialTranscript()
	rows = appendTranscriptRow(rows, transcriptRow{kind: rowToolCall, id: "gemini_tool_0", runID: 1, tool: "grep"})
	rows = appendTranscriptRow(rows, transcriptRow{kind: rowToolCall, id: "gemini_tool_0", runID: 2, tool: "grep"})
	if countTranscriptRows(rows, rowToolCall) != 2 {
		t.Fatalf("run-scoped dedup should keep both calls, got %#v", rows)
	}
	if got := effectiveToolRowID("gemini_tool_0", 2); got != "gemini_tool_0#2" {
		t.Fatalf("effectiveToolRowID = %q", got)
	}
	if got := effectiveToolRowID("gemini_tool_0", 1); got != "gemini_tool_0" {
		t.Fatalf("first occurrence should keep the raw id, got %q", got)
	}
}

func TestComposerHistoryRecall(t *testing.T) {
	m := sizedTestModel(80)
	for _, prompt := range []string{"first input", "second input"} {
		m.input.SetValue(prompt)
		updated, _ := m.Update(testKey(tea.KeyEnter))
		m = updated.(model)
	}

	updated, _ := m.Update(testKey(tea.KeyUp))
	m = updated.(model)
	if got := m.input.Value(); got != "second input" {
		t.Fatalf("first ↑ should recall the newest input, got %q", got)
	}
	updated, _ = m.Update(testKey(tea.KeyUp))
	m = updated.(model)
	if got := m.input.Value(); got != "first input" {
		t.Fatalf("second ↑ should recall the older input, got %q", got)
	}
	updated, _ = m.Update(testKey(tea.KeyDown))
	m = updated.(model)
	if got := m.input.Value(); got != "second input" {
		t.Fatalf("↓ should walk back toward the newest input, got %q", got)
	}
}

func TestCutRunesNeverSplitsUTF8(t *testing.T) {
	text := "héllo wörld — ünïcode"
	for limit := 0; limit <= len(text); limit++ {
		cut := cutRunes(text, limit)
		if !strings.HasPrefix(text, cut) {
			t.Fatalf("cutRunes(%d) = %q is not a prefix", limit, cut)
		}
		for _, r := range cut {
			if r == '�' {
				t.Fatalf("cutRunes(%d) produced invalid UTF-8: %q", limit, cut)
			}
		}
	}
}

func TestWrapPlainTextPreservesIndentation(t *testing.T) {
	lines := wrapPlainText("plain\n    indented code line", 40)
	found := false
	for _, line := range lines {
		if strings.HasPrefix(line, "    indented") {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected indentation preserved, got %#v", lines)
	}
}

func TestLooksLikeDiffIgnoresPlainSeparators(t *testing.T) {
	if looksLikeDiff("build output\n--- summary ---\nall good") {
		t.Fatal("a '---' separator line must not trigger the diff renderer")
	}
	if !looksLikeDiff("--- a/f.go\n+++ b/f.go\n+new line") {
		t.Fatal("real unified diff headers must trigger the diff renderer")
	}
	if !looksLikeDiff("context\n@@ -1,2 +1,3 @@\n+x") {
		t.Fatal("a hunk header must trigger the diff renderer")
	}
}

func TestTruncateStyledLineClosesOpenHyperlink(t *testing.T) {
	line := hyperlink("file:///tmp/a.go", "averyveryverylongclickablepathsegment")
	cut := truncateStyledLine(line, 10)
	if !strings.Contains(cut, "\x1b]8;;\x1b\\") {
		t.Fatalf("truncated line must close its hyperlink, got %q", cut)
	}
}

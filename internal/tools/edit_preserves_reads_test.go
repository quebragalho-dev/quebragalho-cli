package tools

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func editTrackerFixture(t *testing.T, lines []string) (string, *FileTracker, Tool) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "index.go")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")), 0o644); err != nil {
		t.Fatal(err)
	}
	tracker := NewFileTracker()
	content, _ := os.ReadFile(path)
	info, _ := os.Stat(path)
	tracker.Record(path, content, info)
	return path, tracker, NewScopedEditFileTool(root, nil)
}

func numberedLines(total int, special map[int]string) []string {
	lines := make([]string, 0, total)
	for i := 1; i <= total; i++ {
		if text, ok := special[i]; ok {
			lines = append(lines, text)
			continue
		}
		lines = append(lines, "filler")
	}
	return lines
}

func runTrackedEdit(t *testing.T, tool Tool, tracker *FileTracker, path, oldString, newString string) Result {
	t.Helper()
	return tool.(optionsAwareTool).RunWithOptions(context.Background(), map[string]any{
		"path": path, "old_string": oldString, "new_string": newString,
	}, RunOptions{FileTracker: tracker})
}

func TestASuccessfulEditKeepsTheReadsItDidNotDisturb(t *testing.T) {
	path, tracker, tool := editTrackerFixture(t, numberedLines(371, map[int]string{
		92:  "cmp := keyCmp(k, n.split)",
		200: "prio: l.prio, split: l.split,",
	}))
	tracker.RecordSeenRange(path, 40, 45, 371)
	tracker.RecordSeenRange(path, 85, 260, 371)
	tracker.RecordSeenRange(path, 260, 371, 371)

	if !tracker.SeenRange(path, 200, 200) {
		t.Fatal("setup: line 200 sits inside the 85-260 read and must start out seen")
	}

	first := runTrackedEdit(t, tool, tracker, path, "cmp := keyCmp(k, n.split)", "cmp := keyCmp(k, n.pivot)")
	if strings.Contains(first.Output, "Error") {
		t.Fatalf("the first edit failed, so the test never reaches its subject: %s", first.Output)
	}

	if !tracker.SeenRange(path, 200, 200) {
		t.Error("line 200 was read, the edit at line 92 did not touch it, and the file still has 371 lines — but it is no longer considered seen")
	}
	second := runTrackedEdit(t, tool, tracker, path, "prio: l.prio, split: l.split,", "prio: l.prio, pivot: l.pivot,")
	if strings.Contains(second.Output, "not been read exactly in this session") {
		t.Fatalf("a second edit into an already-read region was refused as unseen: %s", second.Output)
	}
	if strings.Contains(second.Output, "Error") {
		t.Fatalf("the second edit failed: %s", second.Output)
	}
}

func TestReadsAfterAnEditAreShiftedByTheLineDelta(t *testing.T) {
	path, tracker, tool := editTrackerFixture(t, numberedLines(100, map[int]string{
		10: "short",
		80: "target line",
	}))
	tracker.RecordSeenRange(path, 5, 20, 100)
	tracker.RecordSeenRange(path, 70, 90, 100)

	res := runTrackedEdit(t, tool, tracker, path, "short", "one\ntwo\nthree")
	if strings.Contains(res.Output, "Error") {
		t.Fatalf("setup edit failed: %s", res.Output)
	}

	content, _ := os.ReadFile(path)
	moved := strings.Count(strings.SplitN(string(content), "target line", 2)[0], "\n") + 1
	if moved != 82 {
		t.Fatalf("fixture moved the target to line %d, expected 82", moved)
	}
	if !tracker.SeenRange(path, moved, moved) {
		t.Errorf("the read at lines 70-90 was not shifted with the content: line %d reads as unseen", moved)
	}
	second := runTrackedEdit(t, tool, tracker, path, "target line", "target changed")
	if strings.Contains(second.Output, "Error") {
		t.Fatalf("editing a line that was read and merely moved was refused: %s", second.Output)
	}
}

func TestAnUnreadRegionIsStillRefusedAfterAnEdit(t *testing.T) {
	path, tracker, tool := editTrackerFixture(t, numberedLines(300, map[int]string{
		50:  "seen line",
		250: "never read line",
	}))
	tracker.RecordSeenRange(path, 40, 60, 300)

	if res := runTrackedEdit(t, tool, tracker, path, "seen line", "seen line edited"); strings.Contains(res.Output, "Error") {
		t.Fatalf("setup edit failed: %s", res.Output)
	}
	res := runTrackedEdit(t, tool, tracker, path, "never read line", "sneaky")
	if !strings.Contains(res.Output, "not been read exactly in this session") {
		t.Fatalf("an edit into a region that was NEVER read was allowed: %s", res.Output)
	}
}

func TestARangeTheEditSpansIsSplitAroundIt(t *testing.T) {
	path, tracker, tool := editTrackerFixture(t, numberedLines(100, map[int]string{
		20: "alpha",
		21: "beta",
		22: "gamma",
	}))
	tracker.RecordSeenRange(path, 15, 30, 100)

	if res := runTrackedEdit(t, tool, tracker, path, "alpha\nbeta\ngamma", "merged"); strings.Contains(res.Output, "Error") {
		t.Fatalf("setup edit failed: %s", res.Output)
	}

	if !tracker.SeenRange(path, 15, 19) {
		t.Error("lines 15-19 sit before the edit and did not move, but were forgotten")
	}
	if !tracker.SeenRange(path, 21, 28) {
		t.Error("lines 23-30 were read and merely moved to 21-28, but were forgotten")
	}
	if tracker.SeenRange(path, 15, 30) {
		t.Error("the whole original range still reads as seen, so the model is credited with content the edit replaced")
	}
}

func TestAnExternalChangeStillDropsEveryRead(t *testing.T) {
	path, tracker, _ := editTrackerFixture(t, numberedLines(100, map[int]string{50: "hello"}))
	tracker.RecordSeenRange(path, 40, 60, 100)
	if !tracker.SeenRange(path, 50, 50) {
		t.Fatal("setup: line 50 should be seen")
	}

	changed := strings.Repeat("different\n", 100)
	if err := os.WriteFile(path, []byte(changed), 0o644); err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(path)
	tracker.Record(path, []byte(changed), info)

	if tracker.SeenRange(path, 50, 50) {
		t.Error("an external rewrite left the old read ranges in place")
	}
}

func TestAWhollyReadFileStaysWhollyRead(t *testing.T) {
	path, tracker, tool := editTrackerFixture(t, numberedLines(40, map[int]string{5: "one"}))
	tracker.RecordSeenRange(path, 1, 40, 40)
	if !tracker.SeenWhole(path) {
		t.Fatal("setup: the file should read as wholly seen")
	}

	if res := runTrackedEdit(t, tool, tracker, path, "one", "one\ntwo"); strings.Contains(res.Output, "Error") {
		t.Fatalf("edit failed: %s", res.Output)
	}
	if !tracker.SeenWhole(path) {
		t.Error("a wholly-read file stopped being wholly read after an edit")
	}
}

func TestChangedSpanHelpers(t *testing.T) {
	t.Run("a single line replaced in place", func(t *testing.T) {
		first, last, delta := changedLineSpan("a\nb\nc", "a\nB\nc")
		if first != 2 || last != 2 || delta != 0 {
			t.Fatalf("got (%d,%d,%d), want (2,2,0)", first, last, delta)
		}
	})
	t.Run("one line becomes three", func(t *testing.T) {
		first, last, delta := changedLineSpan("a\nb\nc", "a\nx\ny\nz\nc")
		if first != 2 || last != 2 || delta != 2 {
			t.Fatalf("got (%d,%d,%d), want (2,2,2)", first, last, delta)
		}
	})
	t.Run("lines removed", func(t *testing.T) {
		first, last, delta := changedLineSpan("a\nb\nc\nd", "a\nd")
		if first != 2 || last != 3 || delta != -2 {
			t.Fatalf("got (%d,%d,%d), want (2,3,-2)", first, last, delta)
		}
	})
	t.Run("bytes", func(t *testing.T) {
		first, last, delta := changedByteSpan([]byte("abcdef"), []byte("abXYef"))
		if first != 2 || last != 4 || delta != 0 {
			t.Fatalf("got (%d,%d,%d), want (2,4,0)", first, last, delta)
		}
	})
}

func TestAFileReadWholeInPiecesStaysWholeAfterAnEdit(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "chunked.go")
	content := "l1\nl2\nl3\nl4\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	tracker := NewFileTracker()
	info, _ := os.Stat(path)
	tracker.Record(path, []byte(content), info)
	tracker.RecordSeenRange(path, 1, 2, 4)
	tracker.RecordSeenRange(path, 3, 4, 4)
	if !tracker.SeenWhole(path) {
		t.Fatal("two chunked reads did not add up to seen-whole")
	}

	updated := "l1\nl2X\nl3\nl4\n"
	if err := os.WriteFile(path, []byte(updated), 0o600); err != nil {
		t.Fatal(err)
	}
	newInfo, _ := os.Stat(path)
	tracker.RecordEdit(path, []byte(content), []byte(updated), newInfo)

	if !tracker.SeenWhole(path) {
		t.Error("a file read whole in two chunks stopped being seen whole after one edit")
	}
}

func TestCountLinesMatchesWhatAReaderWouldSay(t *testing.T) {
	for _, testCase := range []struct {
		content string
		want    int
	}{
		{"a\nb\nc\n", 3}, // the common case: trailing newline opens no line
		{"a\nb\nc", 3},
		{"\n", 1},
		{"", 0},
	} {
		if got := countLines([]byte(testCase.content)); got != testCase.want {
			t.Errorf("countLines(%q) = %d, want %d", testCase.content, got, testCase.want)
		}
	}
}

package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/agent"
	"github.com/quebragalho-dev/quebragalho-cli/internal/mediajobs"
	"github.com/quebragalho-dev/quebragalho-cli/internal/sessions"
)

func videoJobsTestModel(t *testing.T, tracker *mediajobs.Tracker) model {
	t.Helper()
	store := testSessionStore(t)
	session, err := store.Create(sessions.CreateInput{Title: "video"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	m := newModel(context.Background(), Options{MediaCatalog: videoTestCatalog(), VideoJobs: tracker, SessionStore: store})
	m.activeSession.SessionID = session.SessionID
	return m
}

func sessionContents(t *testing.T, store *sessions.Store, sessionID string) string {
	t.Helper()
	events, err := store.ReadEvents(sessionID)
	if err != nil {
		t.Fatalf("ReadEvents: %v", err)
	}
	var b strings.Builder
	for _, event := range events {
		b.WriteString(string(event.Type))
		b.WriteString("\n")
		b.WriteString(string(event.Payload))
		b.WriteString("\n")
	}
	return b.String()
}

func TestVideoJobsLineShowsProgress(t *testing.T) {
	gateway := newVideoFakeGateway()
	tracker := mediajobs.New(gateway, t.TempDir())
	tracker.SetNotify(func(mediajobs.Event) {})
	defer tracker.Close()
	m := videoJobsTestModel(t, tracker)
	if got := m.videoJobsLine(80); got != "" {
		t.Fatalf("footer without jobs = %q, want empty", got)
	}
	if err := tracker.TrackVideo("job-1", "veo-3", "Veo 3", "ondas", 5, "768p", "1.60"); err != nil {
		t.Fatalf("TrackVideo: %v", err)
	}
	got := m.videoJobsLine(80)
	for _, want := range []string{"◐", "Veo 3", "/video"} {
		if !strings.Contains(got, want) {
			t.Fatalf("footer = %q, missing %q", got, want)
		}
	}
}

func TestVideoCompletionMilestoneCaptionAndNote(t *testing.T) {
	tracker := mediajobs.New(newVideoFakeGateway(), t.TempDir())
	tracker.SetNotify(func(mediajobs.Event) {})
	defer tracker.Close()
	m := videoJobsTestModel(t, tracker)
	completed := mediajobs.Event{
		JobID:    "job-9",
		Kind:     mediajobs.EventCompleted,
		Progress: 100,
		Path:     "qg-media/20261204-120301-ondas.mp4",
		Model:    "veo-3",
		Display:  "Veo 3",
		CostBRL:  "1.60",
	}
	updated, _ := m.handleVideoJobEvent(completed)
	next := updated
	want := "Vídeo salvo em qg-media/20261204-120301-ondas.mp4 · modelo Veo 3 · custo R$ 1,60"
	found := false
	for i := len(next.transcript) - 1; i >= 0; i-- {
		if strings.Contains(next.transcript[i].text, want) {
			found = true
		}
	}
	if !found {
		t.Fatalf("transcript lacks caption %q in %#v", want, next.transcript)
	}
	logged := sessionContents(t, next.sessionStore, next.activeSession.SessionID)
	if !strings.Contains(logged, "Vídeo salvo em qg-media/20261204-120301-ondas.mp4") {
		t.Fatalf("session log lacks milestone, got:\n%s", logged)
	}
	notes := next.videoNotes.drain()
	if len(notes) != 1 || !strings.Contains(notes[0], "qg-media/20261204-120301-ondas.mp4") || strings.Contains(notes[0], "veo-3") {
		t.Fatalf("agent notes = %#v, want one path-only note without model name", notes)
	}
	if strings.Contains(notes[0], "Veo 3") {
		t.Fatalf("agent note names the model: %q", notes[0])
	}
}

func TestVideoFailureMilestone(t *testing.T) {
	m := videoJobsTestModel(t, nil)
	failed := mediajobs.Event{JobID: "job-x", Kind: mediajobs.EventFailed, Message: "gateway 402"}
	updated, _ := m.handleVideoJobEvent(failed)
	next := updated
	got := ""
	for i := len(next.transcript) - 1; i >= 0; i-- {
		if next.transcript[i].kind == rowError {
			got = next.transcript[i].text
		}
	}
	if !strings.Contains(got, "job-x") || !strings.Contains(got, "gateway 402") {
		t.Fatalf("failure row = %q", got)
	}
	if logged := sessionContents(t, next.sessionStore, next.activeSession.SessionID); !strings.Contains(logged, "job-x") {
		t.Fatalf("session log lacks failure, got:\n%s", logged)
	}
	if notes := next.videoNotes.drain(); len(notes) != 1 {
		t.Fatalf("failed job should queue one agent note, got %#v", notes)
	}
}

func TestVideoCancelledMilestoneQueuesNoAgentNote(t *testing.T) {
	m := videoJobsTestModel(t, nil)
	updated, _ := m.handleVideoJobEvent(mediajobs.Event{JobID: "job-c", Kind: mediajobs.EventCancelled})
	next := updated
	found := false
	for _, row := range next.transcript {
		if strings.Contains(row.text, "reserva foi devolvida") {
			found = true
		}
	}
	if !found {
		t.Fatal("cancelled milestone missing reservation note")
	}
	if notes := next.videoNotes.drain(); len(notes) != 0 {
		t.Fatalf("user-cancelled job must not page the agent, got %#v", notes)
	}
}

func TestWireVideoNotesIntoOptions(t *testing.T) {
	tracker := mediajobs.New(newVideoFakeGateway(), t.TempDir())
	tracker.SetNotify(func(mediajobs.Event) {})
	defer tracker.Close()
	m := videoJobsTestModel(t, tracker)
	m.videoNotes.push("O vídeo terminou e foi salvo em qg-media/x.mp4 (job a).")
	var options agent.Options
	wireVideoNotesIntoOptions(&m, &options)
	if len(options.ExtraUserMessages) != 1 || !strings.Contains(options.ExtraUserMessages[0].Content, "qg-media/x.mp4") {
		t.Fatalf("ExtraUserMessages = %#v", options.ExtraUserMessages)
	}
	if options.SystemInterleave == nil {
		t.Fatal("SystemInterleave must be set when a tracker exists")
	}
	m.videoNotes.push("O vídeo (job b) falhou: gateway 402. Avise o usuário.")
	if drained := options.SystemInterleave(); len(drained) != 1 || !strings.Contains(drained[0].Content, "job b") {
		t.Fatalf("SystemInterleave drained %#v", drained)
	}
	if drained := options.SystemInterleave(); len(drained) != 0 {
		t.Fatalf("SystemInterleave must drain exactly once, got %#v", drained)
	}
}

func waitForVideo(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timeout waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestExitWarnsAboutDownloadingChargedVideo(t *testing.T) {
	gateway := newVideoFakeGateway()
	gateway.status = "completed"
	gateway.waitDownload = make(chan struct{})
	tracker := mediajobs.New(gateway, t.TempDir())
	tracker.SetNotify(func(mediajobs.Event) {})
	defer tracker.Close()
	if err := tracker.TrackVideo("job-dl", "veo-3", "Veo 3", "ondas", 5, "768p", "1.60"); err != nil {
		t.Fatalf("TrackVideo: %v", err)
	}
	waitForVideo(t, "download to start", tracker.Downloading)
	if got := (&model{videoJobs: tracker}).videoJobsLine(80); !strings.Contains(got, "Baixando") {
		t.Fatalf("footer during download = %q, want Baixando", got)
	}
	m := videoJobsTestModel(t, tracker)
	updated, _ := m.dispatchCommand(parseCommand("/exit"))
	next := updated.(model)
	if next.exiting {
		t.Fatal("first /exit with downloading video must not quit")
	}
	got := ""
	for _, row := range next.transcript {
		got += row.text + "\n"
	}
	if !strings.Contains(got, "já cobrado") || !strings.Contains(got, "/exit de novo") {
		t.Fatalf("exit warning = %q, want charged-video loss", got)
	}
	close(gateway.waitDownload)
	waitForVideo(t, "download to land", func() bool { return len(tracker.Active()) == 0 })
	updated, _ = next.dispatchCommand(parseCommand("/exit"))
	if !updated.(model).exiting {
		t.Fatal("second /exit after landing must proceed to quit")
	}
}

func TestExitConfirmsWithActiveVideo(t *testing.T) {
	gateway := newVideoFakeGateway()
	tracker := mediajobs.New(gateway, t.TempDir())
	tracker.SetNotify(func(mediajobs.Event) {})
	defer tracker.Close()
	if err := tracker.TrackVideo("job-1", "veo-3", "Veo 3", "ondas", 5, "768p", "1.60"); err != nil {
		t.Fatalf("TrackVideo: %v", err)
	}
	m := videoJobsTestModel(t, tracker)
	updated, _ := m.dispatchCommand(parseCommand("/exit"))
	next := updated.(model)
	if next.exiting {
		t.Fatal("first /exit with active video must not quit")
	}
	got := ""
	for _, row := range next.transcript {
		got += row.text + "\n"
	}
	if !strings.Contains(got, "devolve a reserva") || !strings.Contains(got, "/exit de novo") {
		t.Fatalf("exit warning = %q", got)
	}
	updated, _ = next.dispatchCommand(parseCommand("/exit"))
	if !updated.(model).exiting {
		t.Fatal("second /exit must proceed to quit")
	}
}

func TestExitWithoutVideoSkipsVideoConfirm(t *testing.T) {
	m := videoJobsTestModel(t, nil)
	updated, _ := m.dispatchCommand(parseCommand("/exit"))
	next := updated.(model)
	if !next.exiting {
		t.Fatal("without video jobs /exit proceeds as before")
	}
	for _, row := range next.transcript {
		if strings.Contains(row.text, "devolve a reserva") {
			t.Fatalf("no video warning expected, got %q", row.text)
		}
	}
}

func TestQuitCancelsActiveVideos(t *testing.T) {
	gateway := newVideoFakeGateway()
	tracker := mediajobs.New(gateway, t.TempDir())
	tracker.SetNotify(func(mediajobs.Event) {})
	defer tracker.Close()
	if err := tracker.TrackVideo("job-1", "veo-3", "Veo 3", "ondas", 5, "768p", "1.60"); err != nil {
		t.Fatalf("TrackVideo: %v", err)
	}
	m := videoJobsTestModel(t, tracker)
	updated, _ := m.quit()
	_ = updated
	if got := gateway.cancelledIDs(); len(got) != 1 || got[0] != "job-1" {
		t.Fatalf("quit cancels = %#v, want DELETE for job-1", got)
	}
	if len(tracker.Active()) != 0 {
		t.Fatal("no actives after quit")
	}
}

func TestVideoCompletionCaptionOmitsBadCost(t *testing.T) {
	event := mediajobs.Event{JobID: "j", Kind: mediajobs.EventCompleted, Path: "qg-media/a.mp4", Model: "veo-3", Display: "Veo 3", CostBRL: "xx"}
	if got := videoCompletionCaption(event); got != "Vídeo salvo em qg-media/a.mp4 · modelo Veo 3" {
		t.Fatalf("caption = %q", got)
	}
}

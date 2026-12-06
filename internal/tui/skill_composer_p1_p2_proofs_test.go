package tui

import (
	"context"
	"strings"
	"testing"

	"github.com/quebragalho-dev/quebragalho-cli/internal/agent"
	"github.com/quebragalho-dev/quebragalho-cli/internal/skills"
)

func TestSondaPickerNonSlashableSkillStillExpands(t *testing.T) {
	m := newSkillTestModel(t, skills.Skill{Name: "has space", Content: "SPACE-SKILL-BODY."})

	got, _ := m.invokeSkillByName("has space")

	if !transcriptContains(got.transcript, "SPACE-SKILL-BODY.") {
		t.Fatalf("picker must expand the non-slashable skill body, got %#v", got.transcript)
	}
	if !transcriptContains(got.transcript, "ask for them first") {
		t.Fatalf("picker expansion must carry the bare-invocation note, got %#v", got.transcript)
	}
}

func TestSondaRetryUserCommandRedispatchesRaw(t *testing.T) {
	root := t.TempDir()
	writeUserCommand(t, root, "greet.md", "Say hello to $1.")
	m := newModel(context.Background(), Options{Cwd: root})

	next := acceptTypeEnter(t, m, "/greet MARKUC")
	if !transcriptContains(next.transcript, "Say hello to MARKUC.") {
		t.Fatalf("setup: user command should run, got %#v", next.transcript)
	}
	if next.lastPrompt != "/greet MARKUC" {
		t.Fatalf("lastPrompt must hold the RAW line, got %q", next.lastPrompt)
	}
	for i, cmd := range next.userCommands {
		if cmd.Name == "greet" {
			next.userCommands[i].Template = "NEWBODY hello to $1."
		}
	}
	updated, _ := next.dispatchCommand(parseCommand("/retry"))
	retried := updated.(model)
	if !transcriptContains(retried.transcript, "NEWBODY hello to MARKUC.") {
		t.Fatalf("/retry must re-dispatch the raw line through handleUserCommand, got %#v", retried.transcript)
	}
	if transcriptContains(retried.transcript, "REVIEW-BODY") {
		t.Fatalf("user-command args must stay literal across /retry, got %#v", retried.transcript)
	}
}

func TestSondaQueuedMultiSkillDrainReexpandsAll(t *testing.T) {
	installed := []skills.Skill{
		{Name: "alpha", Content: "ALPHA-BODY."},
		{Name: "beta", Content: "BETA-BODY."},
	}
	infos := []agent.SkillInfo{{Name: "alpha"}, {Name: "beta"}}
	m := newModel(context.Background(), Options{
		Cwd:          t.TempDir(),
		LoadSkills:   func() []skills.Skill { return installed },
		AgentOptions: agent.Options{Skills: infos},
	})
	m.pending = true

	next := acceptTypeEnter(t, m, "check /alpha and /beta MARKDRAIN")
	if len(next.queuedMessages) != 1 {
		t.Fatalf("message should queue, got %v", next.queuedMessages)
	}
	drained := next
	drained.pending = false
	out, _ := drained.launchQueuedMessageIfReady()

	joined := transcriptText(out.transcript)
	ia := strings.Index(joined, "ALPHA-BODY.")
	ib := strings.Index(joined, "BETA-BODY.")
	if ia < 0 || ib < 0 || ia > ib {
		t.Fatalf("drained message must re-expand both skills in order, got %#v", out.transcript)
	}
	if !strings.Contains(joined, "MARKDRAIN") {
		t.Fatalf("user text must survive the drain, got %#v", out.transcript)
	}
	if strings.Contains(joined, "/alpha") || strings.Contains(joined, "/beta") {
		t.Fatalf("skill tokens must be stripped on drain, got %#v", out.transcript)
	}
}

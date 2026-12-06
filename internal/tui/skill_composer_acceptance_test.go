package tui

import (
	"context"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/quebragalho-dev/quebragalho-cli/internal/agent"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
	"github.com/quebragalho-dev/quebragalho-cli/internal/skills"
)

func acceptSkillModel(t *testing.T, installed ...skills.Skill) model {
	t.Helper()
	infos := make([]agent.SkillInfo, 0, len(installed))
	for _, s := range installed {
		infos = append(infos, agent.SkillInfo{Name: s.Name, Description: s.Description})
	}
	return newModel(context.Background(), Options{
		Cwd:          t.TempDir(),
		LoadSkills:   func() []skills.Skill { return installed },
		AgentOptions: agent.Options{Skills: infos},
	})
}

func acceptTypeEnter(t *testing.T, m model, text string) model {
	t.Helper()
	for _, r := range text {
		updated, _ := m.Update(testKeyText(string(r)))
		m = updated.(model)
	}
	updated, _ := m.Update(testKey(tea.KeyEnter))
	return updated.(model)
}

func acceptNoLaunch(m model, marker string) bool {
	return strings.TrimSpace(m.lastPrompt) == ""
}

func TestAcceptSkill_EnterOnSkillSuggestionInsertsWithoutSending(t *testing.T) {
	m := acceptSkillModel(t, skills.Skill{
		Name: "reviewer", Description: "reviews", Content: "BODY-SENTINEL review instructions.",
	})

	updated := m
	for _, r := range "/rev" {
		u, _ := updated.Update(testKeyText(string(r)))
		updated = u.(model)
	}
	if !updated.suggestionsActive() {
		t.Fatalf("palette should be open for /rev, got suggestions=%#v", updated.suggestions)
	}
	found := false
	for i, s := range updated.suggestions {
		if s.Name == "/reviewer" {
			updated.suggestionIdx = i
			found = true
		}
	}
	if !found {
		t.Fatalf("skill /reviewer should be suggested, got %#v", updated.suggestions)
	}
	u, _ := updated.Update(testKey(tea.KeyEnter))
	next := u.(model)

	if got := next.composerValue(); got != "/reviewer " {
		t.Fatalf("Enter on a skill suggestion must insert \"/reviewer \" into the composer, got %q", got)
	}
	if transcriptContains(next.transcript, "BODY-SENTINEL") {
		t.Fatalf("Enter on a skill suggestion must NOT send; skill body reached the transcript: %#v", next.transcript)
	}
}

func TestAcceptSkill_SecondSkillTokenInsertableMidText(t *testing.T) {
	m := acceptSkillModel(t, skills.Skill{
		Name: "reviewer", Content: "BODY-SENTINEL review instructions.",
	})

	updated := m
	for _, r := range "check this /rev" {
		u, _ := updated.Update(testKeyText(string(r)))
		updated = u.(model)
	}
	if !updated.suggestionsActive() {
		t.Fatalf("palette should open on a trailing /token mid-text (spec: skills em qualquer posição), got suggestions=%#v palette=%v",
			updated.suggestions, updated.commandPaletteOpen)
	}
	found := false
	for i, s := range updated.suggestions {
		if s.Name == "/reviewer" {
			updated.suggestionIdx = i
			found = true
		}
	}
	if !found {
		t.Fatalf("skill /reviewer should be suggested mid-text, got %#v", updated.suggestions)
	}
	u, _ := updated.Update(testKey(tea.KeyEnter))
	next := u.(model)

	got := next.composerValue()
	if !strings.Contains(got, "check this ") || !strings.Contains(got, "/reviewer ") {
		t.Fatalf("mid-text insertion must keep prior text and add the skill token, got %q", got)
	}
	if transcriptContains(next.transcript, "BODY-SENTINEL") {
		t.Fatalf("insertion must not send, got %#v", next.transcript)
	}
}

func TestAcceptSkill_EnterWithoutMenuStillSubmits(t *testing.T) {
	m := acceptSkillModel(t)

	next := acceptTypeEnter(t, m, "plain prompt MARKNOPALETTE")

	if acceptNoLaunch(next, "MARKNOPALETTE") {
		t.Fatalf("Enter without an open menu must submit the prompt, got %#v", next.transcript)
	}
}

func TestAcceptSkill_BuiltinEnterBehaviorUnchanged(t *testing.T) {
	m := acceptSkillModel(t, skills.Skill{Name: "reviewer", Content: "x"})
	m.transcript = reduceTranscript(m.transcript, transcriptAction{kind: actionAppendSystem, text: "SEED-ROW"})

	updated := m
	for _, r := range "/clea" {
		u, _ := updated.Update(testKeyText(string(r)))
		updated = u.(model)
	}
	found := false
	for i, s := range updated.suggestions {
		if s.Name == "/clear" {
			updated.suggestionIdx = i
			found = true
		}
	}
	if !found {
		t.Fatalf("/clear should be suggested, got %#v", updated.suggestions)
	}
	u, _ := updated.Update(testKey(tea.KeyEnter))
	next := u.(model)

	if transcriptContains(next.transcript, "SEED-ROW") {
		t.Fatalf("Enter on builtin /clear must still execute it (spec: continua como hoje), got %#v", next.transcript)
	}
}

func TestAcceptSkill_SubmitExpandsAllSkillsInOrderWithDedup(t *testing.T) {
	m := acceptSkillModel(t,
		skills.Skill{Name: "alpha", Content: "ALPHA-BODY."},
		skills.Skill{Name: "beta", Content: "BETA-BODY."},
	)

	next := acceptTypeEnter(t, m, "please /alpha review and /beta then /alpha again MARKORDER")

	joined := transcriptText(next.transcript)
	ia := strings.Index(joined, "ALPHA-BODY.")
	ib := strings.Index(joined, "BETA-BODY.")
	if ia < 0 || ib < 0 {
		t.Fatalf("both skill bodies must reach the provider prompt, got transcript %#v", next.transcript)
	}
	if ia > ib {
		t.Fatalf("order must follow appearance (/alpha before /beta), got ...%q...", joined)
	}
	if strings.Count(joined, "ALPHA-BODY.") != 1 {
		t.Fatalf("duplicate /alpha must expand once (1st occurrence), got %d copies", strings.Count(joined, "ALPHA-BODY."))
	}
	if !strings.Contains(joined, "MARKORDER") {
		t.Fatalf("user text must survive, got %#v", next.transcript)
	}
	if strings.Contains(joined, "/alpha") || strings.Contains(joined, "/beta") {
		t.Fatalf("skill tokens must be stripped from the sent text, got %#v", next.transcript)
	}
}

func TestAcceptSkill_SkillTokensSeparatedByNewline(t *testing.T) {
	m := acceptSkillModel(t,
		skills.Skill{Name: "alpha", Content: "ALPHA-BODY."},
		skills.Skill{Name: "beta", Content: "BETA-BODY."},
	)
	m.setComposerState(composerState{text: "/alpha\n/beta do it MARKNL", cursor: len([]rune("/alpha\n/beta do it MARKNL"))})
	m.resetComposerFromInput()

	updated, _ := m.Update(testKey(tea.KeyEnter))
	next := updated.(model)

	joined := transcriptText(next.transcript)
	if !strings.Contains(joined, "ALPHA-BODY.") || !strings.Contains(joined, "BETA-BODY.") {
		t.Fatalf("newline-separated skill tokens must both expand, got %#v", next.transcript)
	}
	if !strings.Contains(joined, "MARKNL") {
		t.Fatalf("user text must survive, got %#v", next.transcript)
	}
}

func TestAcceptSkill_OnlySkillTokensCarryBareInvocationNote(t *testing.T) {
	m := acceptSkillModel(t, skills.Skill{Name: "reviewer", Content: "REVIEW-BODY."})

	mid := acceptTypeEnter(t, m, "/reviewer")
	if transcriptContains(mid.transcript, "REVIEW-BODY.") {
		t.Fatalf("Enter on an exact skill match must insert, not send (spec bullet 1), got %#v", mid.transcript)
	}
	if got := mid.composerValue(); got != "/reviewer " {
		t.Fatalf("1st Enter must leave \"/reviewer \" in the composer, got %q", got)
	}

	updated, _ := mid.Update(testKey(tea.KeyEnter))
	next := updated.(model)

	if !transcriptContains(next.transcript, "REVIEW-BODY.") {
		t.Fatalf("skill body must be sent on the 2nd Enter, got %#v", next.transcript)
	}
	if !transcriptContains(next.transcript, "ask for them first") {
		t.Fatalf("empty text after stripping tokens must carry the bare-invocation note, got %#v", next.transcript)
	}
}

func TestAcceptSkill_UnknownLeadingSlashStillWarns(t *testing.T) {
	m := acceptSkillModel(t, skills.Skill{Name: "reviewer", Content: "REVIEW-BODY."})

	next := acceptTypeEnter(t, m, "/definitelynotaskill do things MARKUNK")

	if !transcriptContains(next.transcript, "unknown command") {
		t.Fatalf("unknown leading token must warn, got %#v", next.transcript)
	}
	if !acceptNoLaunch(next, "MARKUNK") {
		t.Fatalf("unknown leading token must not send, got %#v", next.transcript)
	}
}

func TestAcceptSkill_UnknownMidTokenIsLiteralNoWarning(t *testing.T) {
	m := acceptSkillModel(t, skills.Skill{Name: "reviewer", Content: "REVIEW-BODY."})

	next := acceptTypeEnter(t, m, "check /nosuch thing MARKMID")

	if transcriptContains(next.transcript, "unknown command") {
		t.Fatalf("mid-text unknown token must NOT warn, got %#v", next.transcript)
	}
	joined := transcriptText(next.transcript)
	if !strings.Contains(joined, "/nosuch") || !strings.Contains(joined, "MARKMID") {
		t.Fatalf("mid-text unknown token must be sent literally, got %#v", next.transcript)
	}
}

func TestAcceptSkill_PathLikeSlashIsNotAToken(t *testing.T) {
	m := acceptSkillModel(t, skills.Skill{Name: "docs", Content: "DOCS-BODY."})

	next := acceptTypeEnter(t, m, "read /docs/SKILL.md please MARKPATH")

	if transcriptContains(next.transcript, "unknown command") {
		t.Fatalf("path-like token must not warn, got %#v", next.transcript)
	}
	if transcriptContains(next.transcript, "DOCS-BODY.") {
		t.Fatalf("path-like token must not expand the /docs skill, got %#v", next.transcript)
	}
	if !transcriptContains(next.transcript, "MARKPATH") {
		t.Fatalf("message must still send, got %#v", next.transcript)
	}
}

func TestAcceptSkill_BuiltinFirstTokenWins(t *testing.T) {
	m := acceptSkillModel(t, skills.Skill{Name: "reviewer", Content: "REVIEW-BODY."})
	m.transcript = reduceTranscript(m.transcript, transcriptAction{kind: actionAppendSystem, text: "SEED-ROW"})

	mid := acceptTypeEnter(t, m, "/clear /reviewer")
	if transcriptContains(mid.transcript, "REVIEW-BODY.") {
		t.Fatalf("builtin first token must win; skill must not expand, got %#v", mid.transcript)
	}
	updated, _ := mid.Update(testKey(tea.KeyEnter))
	next := updated.(model)

	if transcriptContains(next.transcript, "REVIEW-BODY.") {
		t.Fatalf("builtin first token must win; skill must not expand, got %#v", next.transcript)
	}
	if transcriptContains(next.transcript, "SEED-ROW") {
		t.Fatalf("/clear should have run, got %#v", next.transcript)
	}
}

func TestAcceptSkill_UserCommandArgsDoNotExpandSkills(t *testing.T) {
	root := t.TempDir()
	writeUserCommand(t, root, "greet.md", "Say hello to $1.")
	m := newModel(context.Background(), Options{
		Cwd:        root,
		LoadSkills: func() []skills.Skill { return []skills.Skill{{Name: "reviewer", Content: "REVIEW-BODY."}} },
	})

	mid := acceptTypeEnter(t, m, "/greet /reviewer")
	if transcriptContains(mid.transcript, "REVIEW-BODY.") {
		t.Fatalf("skill tokens inside user-command args must NOT expand, got %#v", mid.transcript)
	}
	updated, _ := mid.Update(testKey(tea.KeyEnter))
	next := updated.(model)

	if transcriptContains(next.transcript, "REVIEW-BODY.") {
		t.Fatalf("skill tokens inside user-command args must NOT expand, got %#v", next.transcript)
	}
	if !transcriptContains(next.transcript, "Say hello to /reviewer.") {
		t.Fatalf("user command must receive the raw args, got %#v", next.transcript)
	}
}

func TestAcceptSkill_SkillThenSpecialistMention(t *testing.T) {
	m := acceptSkillModel(t, skills.Skill{Name: "reviewer", Content: "REVIEW-BODY."})
	m.agentOptions.Specialists = []agent.SpecialistInfo{
		{Name: "explorer", WhenToUse: "explores"},
	}

	next := acceptTypeEnter(t, m, "/reviewer @explorer MARKSPEC map the parser")

	joined := transcriptText(next.transcript)
	if !strings.Contains(joined, "REVIEW-BODY.") {
		t.Fatalf("skill must expand, got %#v", next.transcript)
	}
	if !strings.Contains(joined, "Task tool") || !strings.Contains(joined, "explorer") {
		t.Fatalf("@specialist must expand over the post-skill text (Task delegation directive), got %#v", next.transcript)
	}
	if !strings.Contains(joined, "MARKSPEC") {
		t.Fatalf("user task must survive both expansions, got %#v", next.transcript)
	}
}

func TestAcceptSkill_SkillMessageKeepsAttachments(t *testing.T) {
	m := acceptSkillModel(t, skills.Skill{Name: "reviewer", Content: "REVIEW-BODY."})
	m.pendingImages = []qgruntime.ImageBlock{previewImageBlock(t)}

	next := acceptTypeEnter(t, m, "/reviewer MARKATTACH look at this")

	if !transcriptContains(next.transcript, "REVIEW-BODY.") {
		t.Fatalf("skill must expand, got %#v", next.transcript)
	}
	if len(next.lastImages) != 1 {
		t.Fatalf("attachment must ride the expanded prompt (como hoje), lastImages=%v", next.lastImages)
	}
}

func TestAcceptSkill_SkillMessageQueuesRawDuringTurn(t *testing.T) {
	m := acceptSkillModel(t, skills.Skill{Name: "reviewer", Content: "REVIEW-BODY."})
	m.pending = true

	next := acceptTypeEnter(t, m, "/reviewer MARKQUEUE check this")

	if len(next.queuedMessages) != 1 {
		t.Fatalf("skill message during a turn must queue exactly once, got %v", next.queuedMessages)
	}
	if !strings.Contains(next.queuedMessages[0], "/reviewer") {
		t.Fatalf("queue must hold the RAW text (re-expanded on drain), got %q", next.queuedMessages[0])
	}
	if strings.Contains(next.queuedMessages[0], "REVIEW-BODY.") {
		t.Fatalf("queue must not hold the pre-expanded body, got %q", next.queuedMessages[0])
	}
	if next.interleave != nil && len(next.interleave.snapshot()) > 0 {
		t.Fatalf("skill message must never interleave, got %v", next.interleave.snapshot())
	}
}

func TestAcceptSkill_CtrlEnterOnSkillMessageDoesNotInterleave(t *testing.T) {
	m := acceptSkillModel(t, skills.Skill{Name: "reviewer", Content: "REVIEW-BODY."})
	m.pending = true
	m.input.SetValue("/reviewer MARKCTRL go")

	updated, _ := m.handleInterleaveEnter(testKey(tea.KeyEnter))
	next := updated.(model)

	if next.interleave != nil && len(next.interleave.snapshot()) > 0 {
		t.Fatalf("skill message must not interleave via Ctrl+Enter, got %v", next.interleave.snapshot())
	}
	if len(next.queuedMessages) != 1 || !strings.Contains(next.queuedMessages[0], "/reviewer") {
		t.Fatalf("skill message must land raw on the FIFO, got %v", next.queuedMessages)
	}
}

func TestAcceptSkill_RetryReexpandsFromRawText(t *testing.T) {
	body := "REVIEW-BODY-V1."
	installed := []skills.Skill{{Name: "reviewer", Content: body}}
	m := acceptSkillModel(t, installed...)

	next := acceptTypeEnter(t, m, "/reviewer MARKRETRY")
	if !transcriptContains(next.transcript, "REVIEW-BODY-V1.") {
		t.Fatalf("setup: skill should have run, got %#v", next.transcript)
	}

	installed[0].Content = "REVIEW-BODY-V2."
	next.loadSkills = func() []skills.Skill { return installed }

	updated, _ := next.dispatchCommand(parseCommand("/retry"))
	retried := updated.(model)

	joined := transcriptText(retried.transcript)
	if !strings.Contains(joined, "REVIEW-BODY-V2.") {
		t.Fatalf("/retry must re-expand from the raw text (V2 body), got %#v", retried.transcript)
	}
	if strings.Contains(joined, "MARKRETRY") && strings.Contains(joined, "V1") && !strings.Contains(joined, "V2") {
		t.Fatalf("/retry resent the stale expanded prompt, got %#v", retried.transcript)
	}
}

func TestAcceptSkill_ArrowUpRecallsRawSkillText(t *testing.T) {
	m := acceptSkillModel(t, skills.Skill{Name: "reviewer", Content: "REVIEW-BODY."})

	next := acceptTypeEnter(t, m, "/reviewer MARKUP check this")
	if !transcriptContains(next.transcript, "REVIEW-BODY.") {
		t.Fatalf("setup: skill should have run, got %#v", next.transcript)
	}

	recalled := next.recallHistory(-1)
	got := recalled.composerValue()
	if !strings.Contains(got, "/reviewer") || !strings.Contains(got, "MARKUP") {
		t.Fatalf("↑ must recall the raw typed text, got %q", got)
	}
	if strings.Contains(got, "REVIEW-BODY.") {
		t.Fatalf("↑ must never recall the expanded skill body, got %q", got)
	}
}

func TestAcceptSkill_KnownSkillTokensHighlightedInComposer(t *testing.T) {
	m := acceptSkillModel(t, skills.Skill{Name: "reviewer", Content: "REVIEW-BODY."})
	m.input.SetValue("/reviewer MARKHI there")
	m.input.CursorEnd()
	m.resetComposerFromInput()

	rendered := stripToANSIContainingLines(m, "/reviewer")
	if len(rendered) == 0 {
		t.Fatalf("composer render must style the known skill token with the command color, none found")
	}
	if got := m.input.Position(); got != len([]rune("/reviewer MARKHI there")) {
		t.Fatalf("highlighting must not move the cursor, got %d", got)
	}
}

func stripToANSIContainingLines(m model, token string) []string {
	view := m.View().Content
	var out []string
	for _, line := range strings.Split(view, "\n") {
		if strings.Contains(line, token) && strings.Contains(line, "\x1b[") {
			out = append(out, line)
		}
	}
	return out
}

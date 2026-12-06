package tui

import (
	"context"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/quebragalho-dev/quebragalho-cli/internal/agent"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
	"github.com/quebragalho-dev/quebragalho-cli/internal/skills"
	"github.com/quebragalho-dev/quebragalho-cli/internal/tools"
	"github.com/quebragalho-dev/quebragalho-cli/internal/usercommands"
)

func TestMediaGateSkillBodyDoesNotCountAsHuman(t *testing.T) {
	m := newSkillTestModel(t, skills.Skill{Name: "gen", Content: "use o GPT Image 2.6 e gere"})
	next, _, handled := m.handleSkillCommand("/gen um cavalo")
	if !handled {
		t.Fatal("skill não tratada")
	}
	if next.lastHumanPrompt != "/gen um cavalo" {
		t.Fatalf("lastHumanPrompt = %q, want a linha crua digitada", next.lastHumanPrompt)
	}
	if strings.Contains(next.lastHumanPrompt, "GPT Image") {
		t.Fatalf("corpo da skill vazou para o HumanPrompt: %q", next.lastHumanPrompt)
	}
}

func TestMediaGateUserCommandTemplateDoesNotCountAsHuman(t *testing.T) {
	m := newSkillTestModel(t)
	m.userCommands = []usercommands.Command{{
		Name:     "capa",
		Template: "use o GPT Image 2.6 e gere $1",
	}}
	next, _ := m.dispatchCommand(parseCommand("/capa um cavalo"))
	nm, ok := next.(model)
	if !ok {
		t.Fatal("dispatch não devolveu model")
	}
	if nm.lastHumanPrompt != "/capa um cavalo" {
		t.Fatalf("lastHumanPrompt = %q, want a linha crua digitada", nm.lastHumanPrompt)
	}
	if strings.Contains(nm.lastHumanPrompt, "GPT Image") {
		t.Fatalf("template do comando vazou para o HumanPrompt: %q", nm.lastHumanPrompt)
	}
}

func TestMediaGatePinnedWireCountsAsNothing(t *testing.T) {
	m := newSkillTestModel(t)
	next, _ := m.launchPinnedWire("use o GPT Image 2.6 e gere um cavalo")
	if next.lastHumanPrompt != "" {
		t.Fatalf("lastHumanPrompt = %q, want vazio para wire pré-expandido", next.lastHumanPrompt)
	}
}

func TestMediaGateInitCommandCountsAsNothing(t *testing.T) {
	m := newSkillTestModel(t)
	next, _ := m.handleInitCommand()
	nm, ok := next.(model)
	if !ok {
		t.Fatal("handleInitCommand não devolveu model")
	}
	if nm.lastHumanPrompt != "" {
		t.Fatalf("lastHumanPrompt = %q, want vazio para prompt montado pelo /init", nm.lastHumanPrompt)
	}
}

func TestMediaGateRetryAfterSystemTurnStaysEmpty(t *testing.T) {
	m := newSkillTestModel(t)
	first, _ := m.handleInitCommand()
	fm, ok := first.(model)
	if !ok {
		t.Fatal("handleInitCommand não devolveu model")
	}
	if fm.lastHumanPrompt != "" {
		t.Fatalf("lastHumanPrompt após /init = %q, want vazio", fm.lastHumanPrompt)
	}
	if fm.runCancel != nil {
		fm.runCancel()
	}
	fm.runCancel = nil
	fm.pending = false
	fm.activeRunID = 0
	second, _ := fm.dispatchCommand(parseCommand("/retry"))
	sm, ok := second.(model)
	if !ok {
		t.Fatal("/retry não devolveu model")
	}
	if sm.lastHumanPrompt != "" {
		t.Fatalf("lastHumanPrompt após /retry = %q, want vazio (turno do sistema)", sm.lastHumanPrompt)
	}
}

func TestMediaGatePlainPromptCountsVerbatim(t *testing.T) {
	m := newSkillTestModel(t)
	next, _ := m.launchPrompt("use o GPT Image 2.6 e gere um cavalo")
	if next.lastHumanPrompt != "use o GPT Image 2.6 e gere um cavalo" {
		t.Fatalf("lastHumanPrompt = %q, want o texto digitado", next.lastHumanPrompt)
	}
}

func TestMediaGateHumanPromptReachesAgentRun(t *testing.T) {
	provider := &fakeProvider{events: []qgruntime.StreamEvent{
		{Type: qgruntime.StreamEventText, Content: "ok"},
		{Type: qgruntime.StreamEventDone},
	}}
	m := newModel(context.Background(), Options{
		Cwd:          t.TempDir(),
		ProviderName: "openai",
		ModelName:    "gpt-4.1",
		Provider:     provider,
		Registry:     tools.NewRegistry(),
		SessionStore: testSessionStore(t),
	})
	var got agent.Options
	m.captureRunOptions = func(options agent.Options) { got = options }
	m.input.SetValue("use o GPT Image 2.6 e gere um cavalo")
	updated, cmd := m.Update(testKey(tea.KeyEnter))
	next := updated.(model)
	if !next.pending {
		t.Fatal("Enter deveria lançar a run")
	}
	_ = execCmd(cmd)
	if got.HumanPrompt != "use o GPT Image 2.6 e gere um cavalo" {
		t.Fatalf("agent.Options.HumanPrompt = %q, want o texto digitado", got.HumanPrompt)
	}
}

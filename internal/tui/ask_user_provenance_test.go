package tui

import (
	"context"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/quebragalho-dev/quebragalho-cli/internal/agent"
)

type askProvenance struct {
	called  bool
	answers []string
	human   bool
}

func (p *askProvenance) callback(values []string, human bool) {
	p.called = true
	p.answers = values
	p.human = human
}

func newProvenanceModel(t *testing.T, request agent.AskUserRequest) (model, *askProvenance) {
	t.Helper()
	m := newModel(context.Background(), Options{})
	m.pending = true
	m.activeRunID = 7
	m.width = 96
	p := &askProvenance{}
	updated, _ := m.Update(askUserRequestMsg{runID: 7, request: request, answer: p.callback})
	return updated.(model), p
}

func TestAskUserProvenanceEnterPickerIsHuman(t *testing.T) {
	next, p := newProvenanceModel(t, askUserSingle([]string{"Postgres", "SQLite", "MySQL"}, "SQLite"))
	updated, _ := next.Update(testKey(tea.KeyEnter))
	next = updated.(model)
	if next.pendingAskUser != nil {
		t.Fatal("single picker should submit on Enter")
	}
	if !p.called {
		t.Fatal("answer callback never fired")
	}
	if !p.human {
		t.Fatal("Enter on a picker is a human submit, want human=true")
	}
	if len(p.answers) != 1 || p.answers[0] != "SQLite" {
		t.Fatalf("answers = %#v, want [SQLite]", p.answers)
	}
}

func TestAskUserProvenanceEnterTypedIsHuman(t *testing.T) {
	next, p := newProvenanceModel(t, askUserSingle([]string{"Postgres", "SQLite", "MySQL"}, "SQLite"))
	for i := 0; i < 2; i++ {
		updated, _ := next.Update(testKey(tea.KeyDown))
		next = updated.(model)
	}
	updated, _ := next.Update(testKey(tea.KeyEnter))
	next = updated.(model)
	if !next.pendingAskUser.states[0].typing {
		t.Fatal("expected free-text mode on 'type your own'")
	}
	next.input.SetValue("CockroachDB")
	updated, _ = next.Update(testKey(tea.KeyEnter))
	_ = updated.(model)
	if !p.called {
		t.Fatal("answer callback never fired")
	}
	if !p.human {
		t.Fatal("committed typed text is a human submit, want human=true")
	}
	if len(p.answers) != 1 || p.answers[0] != "CockroachDB" {
		t.Fatalf("answers = %#v, want [CockroachDB]", p.answers)
	}
}

func TestAskUserProvenanceEscWithAnswerIsHuman(t *testing.T) {
	next, p := newProvenanceModel(t, askUserTwoQuestions())
	updated, _ := next.Update(testKey(tea.KeyEnter))
	next = updated.(model)
	updated, _ = next.Update(testKey(tea.KeyEsc))
	_ = updated.(model)
	if !p.called {
		t.Fatal("answer callback never fired")
	}
	if !p.human {
		t.Fatal("Esc after answering is a human submit, want human=true")
	}
	if len(p.answers) != 2 || p.answers[0] != "React" || p.answers[1] != "" {
		t.Fatalf("answers = %#v, want partial [React \"\"]", p.answers)
	}
}

func TestAskUserProvenanceStaleRunIsNotHuman(t *testing.T) {
	m := newModel(context.Background(), Options{})
	m.pending = true
	m.activeRunID = 7
	m.width = 96
	p := &askProvenance{}
	updated, _ := m.Update(askUserRequestMsg{runID: 999, request: testAskUserRequest(), answer: p.callback})
	_ = updated.(model)
	if !p.called {
		t.Fatal("stale prompt must still resolve the callback")
	}
	if p.answers != nil {
		t.Fatalf("answers = %#v, want nil", p.answers)
	}
	if p.human {
		t.Fatal("stale-run auto-resolve is not a human submit, want human=false")
	}
}

func TestAskUserProvenanceEmptyQuestionsIsNotHuman(t *testing.T) {
	req := agent.AskUserRequest{ToolCallID: "call_empty"}
	m := newModel(context.Background(), Options{})
	m.pending = true
	m.activeRunID = 7
	m.width = 96
	p := &askProvenance{}
	updated, _ := m.Update(askUserRequestMsg{runID: 7, request: req, answer: p.callback})
	_ = updated.(model)
	if !p.called {
		t.Fatal("empty questionnaire must still resolve the callback")
	}
	if p.answers == nil || len(p.answers) != 0 {
		t.Fatalf("answers = %#v, want empty non-nil slice", p.answers)
	}
	if p.human {
		t.Fatal("empty-questionnaire auto-resolve is not a human submit, want human=false")
	}
}

func TestAskUserProvenanceSettleEndIsNotHuman(t *testing.T) {
	m := newModel(context.Background(), Options{})
	areq := agent.AskUserRequest{Questions: []agent.AskUserQuestion{{Question: "q"}}}
	p := &askProvenance{}
	if err := m.promptTransition(PromptEvOpenAskUser, promptArgs{askReq: &areq, askAnswer: p.callback}); err != nil {
		t.Fatal(err)
	}
	if err := m.promptTransition(PromptEvSettleEnd, promptArgs{}); err != nil {
		t.Fatal(err)
	}
	if !p.called {
		t.Fatal("settle must resolve the live prompt")
	}
	if p.answers != nil {
		t.Fatalf("answers = %#v, want nil", p.answers)
	}
	if p.human {
		t.Fatal("settle auto-resolve is not a human submit, want human=false")
	}
}

func TestAskUserProvenanceReplaceIsNotHuman(t *testing.T) {
	m := newModel(context.Background(), Options{})
	areq := agent.AskUserRequest{Questions: []agent.AskUserQuestion{{Question: "q"}}}
	p := &askProvenance{}
	if err := m.promptTransition(PromptEvOpenAskUser, promptArgs{askReq: &areq, askAnswer: p.callback}); err != nil {
		t.Fatal(err)
	}
	breq := agent.AskUserRequest{Questions: []agent.AskUserQuestion{{Question: "q2"}}}
	noop := func([]string, bool) {}
	if err := m.promptTransition(PromptEvReplaceAskUser, promptArgs{askReq: &breq, askAnswer: noop}); err != nil {
		t.Fatal(err)
	}
	if !p.called {
		t.Fatal("replace must resolve the displaced prompt")
	}
	if p.answers != nil {
		t.Fatalf("answers = %#v, want nil", p.answers)
	}
	if p.human {
		t.Fatal("replace auto-resolve is not a human submit, want human=false")
	}
}

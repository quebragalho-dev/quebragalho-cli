package tui

import (
	"context"
	"testing"

	"github.com/quebragalho-dev/quebragalho-cli/internal/agent"
)

func TestPromptReplaceResolvesSupersededPrompt(t *testing.T) {
	m := permissionModel(t)
	m.input.SetValue("rascunho salvo")

	firstCh := make(chan agent.PermissionDecision, 1)
	updated, _ := m.Update(permissionRequestMsg{
		runID: 7,
		request: agent.PermissionRequest{
			ToolCallID: "old-tool",
			ToolName:   "bash",
			Action:     agent.PermissionActionPrompt,
			AvailableDecisions: []agent.PermissionDecisionAction{
				agent.PermissionDecisionAllow,
				agent.PermissionDecisionDeny,
				agent.PermissionDecisionCancel,
			},
		},
		decide: func(d agent.PermissionDecision) { firstCh <- d },
	})
	m = updated.(model)

	chosen, _ := m.choosePermissionOption(permissionDecisionCancel)
	m = chosen.(model)
	m.input.SetValue("feedback parcial")

	secondCh := make(chan agent.PermissionDecision, 1)
	updated, _ = m.Update(permissionRequestMsg{
		runID: 7,
		request: agent.PermissionRequest{
			ToolCallID: "new-tool",
			ToolName:   "write_file",
			Action:     agent.PermissionActionPrompt,
		},
		decide: func(d agent.PermissionDecision) { secondCh <- d },
	})
	m = updated.(model)

	select {
	case got := <-firstCh:
		if got.Action != agent.PermissionDecisionDeny {
			t.Fatalf("superseded permission action = %q, want %q", got.Action, agent.PermissionDecisionDeny)
		}
		if got.Reason == "" {
			t.Fatal("superseded permission decision must carry an explicit reason")
		}
	default:
		t.Fatal("first permission request was left unresolved when replaced by a second")
	}
	select {
	case d := <-secondCh:
		t.Fatalf("second permission request must stay pending for the user, got %#v", d)
	default:
	}
	if m.pendingPermission == nil || m.pendingPermission.request.ToolCallID != "new-tool" {
		t.Fatalf("live permission = %#v, want new-tool", m.pendingPermission)
	}
	if m.input.Value() != "rascunho salvo" {
		t.Fatalf("composer draft after replace = %q, want %q", m.input.Value(), "rascunho salvo")
	}

	oldAnswers := 0
	m2 := permissionModel(t)
	areq := agent.AskUserRequest{Questions: []agent.AskUserQuestion{{Question: "q1"}}}
	updated, _ = m2.Update(askUserRequestMsg{runID: 7, request: areq, answer: func(_ []string, _ bool) { oldAnswers++ }})
	m2 = updated.(model)

	breq := agent.AskUserRequest{Questions: []agent.AskUserQuestion{{Question: "q2"}}}
	updated, _ = m2.Update(askUserRequestMsg{runID: 7, request: breq, answer: func(_ []string, _ bool) {}})
	m2 = updated.(model)
	if oldAnswers != 1 {
		t.Fatalf("superseded ask_user answer calls = %d, want 1", oldAnswers)
	}
	if m2.pendingAskUser == nil || m2.pendingAskUser.request.Questions[0].Question != "q2" {
		t.Fatalf("live ask_user = %#v, want q2", m2.pendingAskUser)
	}
}

func TestPromptCancelRunVsSettleEndAnswerParity(t *testing.T) {
	answers := -1
	m := newModel(context.Background(), Options{})
	areq := agent.AskUserRequest{Questions: []agent.AskUserQuestion{{Question: "q"}}}
	if err := m.promptTransition(PromptEvOpenAskUser, promptArgs{askReq: &areq, askAnswer: func(a []string, _ bool) { answers = len(a) }}); err != nil {
		t.Fatal(err)
	}
	if err := m.promptTransition(PromptEvCancelRun, promptArgs{}); err != nil {
		t.Fatal(err)
	}
	if m.pendingAskUser != nil {
		t.Fatal("cancelRun must clear ask")
	}
	if answers != -1 {
		t.Fatalf("cancelRun must not answer (got len %d)", answers)
	}

	answers2 := -2
	m2 := newModel(context.Background(), Options{})
	if err := m2.promptTransition(PromptEvOpenAskUser, promptArgs{askReq: &areq, askAnswer: func(a []string, _ bool) { answers2 = len(a) }}); err != nil {
		t.Fatal(err)
	}
	if err := m2.promptTransition(PromptEvSettleEnd, promptArgs{}); err != nil {
		t.Fatal(err)
	}
	if answers2 != 0 {
		t.Fatalf("settleEnd must answer nil (len 0), got %d", answers2)
	}

	answers3 := -1
	m3 := newModel(context.Background(), Options{})
	m3.pending = true
	m3.activeRunID = 9
	m3.runCancel = func() {}
	m3.pendingAskUser = &pendingAskUserPrompt{request: areq, answer: func(a []string, _ bool) { answers3 = len(a) }}
	m3.cancelRun()
	if answers3 != -1 {
		t.Fatalf("model cancelRun must not answer ask, got %d", answers3)
	}
}

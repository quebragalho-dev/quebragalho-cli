package tui

import (
	"context"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/quebragalho-dev/quebragalho-cli/internal/agent"
	"github.com/quebragalho-dev/quebragalho-cli/internal/sessions"
	"github.com/quebragalho-dev/quebragalho-cli/internal/tools"
)

func TestMediaCaptionFromMeta(t *testing.T) {
	full := map[string]string{
		tools.MediaPathMetaKey:    "qg-media/20261204-120000-gpt-image.png",
		tools.MediaModelMetaKey:   "GPT Image 2.6",
		tools.MediaCostBRLMetaKey: "0.42",
	}
	caption, ok := mediaCaptionFromMeta(full)
	if !ok {
		t.Fatal("mediaCaptionFromMeta = false, want caption for full meta")
	}
	for _, want := range []string{
		"Imagem salva em qg-media/20261204-120000-gpt-image.png",
		"modelo GPT Image 2.6",
		"R$ 0,42",
	} {
		if !strings.Contains(caption, want) {
			t.Fatalf("caption = %q, missing %q", caption, want)
		}
	}
	if strings.Contains(caption, "US$") {
		t.Fatalf("caption must show only reais, got %q", caption)
	}
	if strings.Contains(caption, "\n") {
		t.Fatalf("caption must be a single line, got %q", caption)
	}

	withoutCost, ok := mediaCaptionFromMeta(map[string]string{
		tools.MediaPathMetaKey:  "qg-media/a.png",
		tools.MediaModelMetaKey: "Nano Banana",
	})
	if !ok || !strings.Contains(withoutCost, "Imagem salva em qg-media/a.png") || !strings.Contains(withoutCost, "modelo Nano Banana") {
		t.Fatalf("caption without cost = %q, %v; want path and model only", withoutCost, ok)
	}
	if strings.Contains(withoutCost, "custo") {
		t.Fatalf("caption without cost must omit the cost part, got %q", withoutCost)
	}

	foreign, ok := mediaCaptionFromMeta(map[string]string{
		tools.MediaPathMetaKey: "qg-media/b.png",
		"media_cost_usd":       "0.08",
	})
	if !ok || strings.Contains(foreign, "US$") || strings.Contains(foreign, "custo") {
		t.Fatalf("caption with foreign cost key = %q, %v; want no cost part", foreign, ok)
	}

	broken, ok := mediaCaptionFromMeta(map[string]string{
		tools.MediaPathMetaKey:    "qg-media/c.png",
		tools.MediaCostBRLMetaKey: "not-a-decimal",
	})
	if !ok || strings.Contains(broken, "custo") {
		t.Fatalf("caption with invalid BRL = %q, %v; want cost omitted", broken, ok)
	}

	for name, meta := range map[string]map[string]string{
		"empty":        {},
		"nil":          nil,
		"without path": {tools.MediaModelMetaKey: "GPT Image 2.6", tools.MediaCostBRLMetaKey: "0.42"},
		"blank path":   {tools.MediaPathMetaKey: "  "},
	} {
		if caption, ok := mediaCaptionFromMeta(meta); ok || caption != "" {
			t.Fatalf("%s meta: caption = %q, %v; want no caption", name, caption, ok)
		}
	}
}

func TestWithMediaCaption(t *testing.T) {
	meta := map[string]string{
		tools.MediaPathMetaKey:    "qg-media/20261204-120000-gpt-image.png",
		tools.MediaModelMetaKey:   "GPT Image 2.6",
		tools.MediaCostBRLMetaKey: "0.42",
	}
	detail := withMediaCaption(tools.GenerateImageToolName, "Saved qg-media/20261204-120000-gpt-image.png.", meta)
	if !strings.HasPrefix(detail, "Imagem salva em qg-media/20261204-120000-gpt-image.png") {
		t.Fatalf("detail = %q, want Portuguese caption first", detail)
	}
	if !strings.Contains(detail, "Saved qg-media/20261204-120000-gpt-image.png.") {
		t.Fatalf("detail = %q, want original tool output preserved after the caption", detail)
	}

	if again := withMediaCaption(tools.GenerateImageToolName, detail, meta); again != detail {
		t.Fatalf("withMediaCaption is not idempotent:\nfirst:  %q\nsecond: %q", detail, again)
	}

	for _, other := range []string{"view_image", "bash", "read_file", ""} {
		if got := withMediaCaption(other, "Viewing qg-media/a.png.", map[string]string{tools.MediaPathMetaKey: "qg-media/a.png"}); got != "Viewing qg-media/a.png." {
			t.Fatalf("tool %q: detail changed to %q, want untouched", other, got)
		}
	}

	plain := withMediaCaption(tools.GenerateImageToolName, "list output", map[string]string{"other": "1"})
	if plain != "list output" {
		t.Fatalf("non-media detail changed to %q", plain)
	}
	if only := withMediaCaption(tools.GenerateImageToolName, "", meta); !strings.HasPrefix(only, "Imagem salva em ") || strings.Contains(only, "\n") {
		t.Fatalf("empty detail should become just the caption, got %q", only)
	}
}

func TestGenerateImageResultRowShowsMediaCaption(t *testing.T) {
	result := agent.ToolResult{
		ToolCallID: "call_media",
		Name:       "generate_image",
		Status:     tools.StatusOK,
		Output:     "Saved qg-media/20261204-120000-gpt-image.png (GPT Image 2.6).",
		Meta: map[string]string{
			tools.MediaPathMetaKey:    "qg-media/20261204-120000-gpt-image.png",
			tools.MediaModelMetaKey:   "GPT Image 2.6",
			tools.MediaCostBRLMetaKey: "0.42",
		},
	}
	detail := withMediaCaption(result.Name, toolResultDetail(result), result.Meta)
	want := "Imagem salva em qg-media/20261204-120000-gpt-image.png · modelo GPT Image 2.6 · custo R$ 0,42"
	if !strings.HasPrefix(detail, want) {
		t.Fatalf("result card detail = %q, want caption prefix %q", detail, want)
	}
}

func TestGenerateImageResumeShowsMediaCaption(t *testing.T) {
	store := testSessionStore(t)
	session, err := store.Create(sessions.CreateInput{Title: "Resume media", Cwd: "repo", ModelID: "gpt-4.1", Provider: "openai"})
	if err != nil {
		t.Fatalf("Create returned error: %v", err)
	}
	appendTestEvent(t, store, session.SessionID, sessions.EventToolResult, map[string]any{
		"toolCallId": "call_media",
		"name":       "generate_image",
		"status":     "ok",
		"output":     "Saved qg-media/20261204-120000-gpt-image.png (GPT Image 2.6).",
		"meta": map[string]any{
			tools.MediaPathMetaKey:    "qg-media/20261204-120000-gpt-image.png",
			tools.MediaModelMetaKey:   "GPT Image 2.6",
			tools.MediaCostBRLMetaKey: "0.42",
		},
	})

	m := newModel(context.Background(), Options{SessionStore: store})
	m.input.SetValue("/resume " + session.SessionID)
	updated, cmd := m.Update(testKey(tea.KeyEnter))
	if cmd != nil {
		t.Fatal("expected /resume to hydrate synchronously")
	}
	next := updated.(model)
	row, ok := findTranscriptRow(next.transcript, rowToolResult)
	if !ok {
		t.Fatalf("expected resumed tool result row, got %#v", next.transcript)
	}
	want := "Imagem salva em qg-media/20261204-120000-gpt-image.png · modelo GPT Image 2.6 · custo R$ 0,42"
	if !strings.HasPrefix(row.detail, want) {
		t.Fatalf("resumed detail = %q, want caption prefix %q", row.detail, want)
	}
	if row.meta[tools.MediaPathMetaKey] != "qg-media/20261204-120000-gpt-image.png" {
		t.Fatalf("resumed meta lost media_path: %#v", row.meta)
	}
}

func TestMediaPermissionCardShowsFullReasonAndAllowDenyOnly(t *testing.T) {
	request := agent.PermissionRequest{
		ToolCallID: "call_media",
		ToolName:   "generate_image",
		Action:     agent.PermissionActionPrompt,
		Reason: "Gerar imagem com GPT Image 2.6 (1K).\n" +
			"Custo estimado: US$ 0,08 (R$ 0,42).\n" +
			"Saldo pago disponível: R$ 12,30.",
		AvailableDecisions: []agent.PermissionDecisionAction{
			agent.PermissionDecisionAllow,
			agent.PermissionDecisionDeny,
		},
	}
	options := permissionOptions(request)
	if len(options) != 2 || options[0].choice != permissionDecisionAllow || options[1].choice != permissionDecisionDeny {
		t.Fatalf("media options = %#v, want only permitir uma vez then negar", options)
	}
	card, _ := renderFocusedPermissionPrompt(request, 0, false, "", 80)
	got := plainRender(t, card)
	for _, want := range []string{
		"Gerar imagem com GPT Image 2.6 (1K).",
		"Custo estimado: US$ 0,08 (R$ 0,42).",
		"Saldo pago disponível: R$ 12,30.",
		"Sim, prosseguir",
		"Não, continuar sem executar",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("permission card = %q, missing %q", got, want)
		}
	}
	if strings.Contains(got, "nesta sessão") || strings.Contains(got, "sempre") {
		t.Fatalf("media permission card must not offer session/always approval: %q", got)
	}
}

func TestMediaPermissionPendingRowKeepsReasonInModal(t *testing.T) {
	m := pendingPermissionModel(t, func(agent.PermissionDecision) {})
	updated, _ := m.Update(permissionRequestMsg{
		runID: m.activeRunID,
		request: agent.PermissionRequest{
			ToolCallID: "call_media",
			ToolName:   "generate_image",
			Action:     agent.PermissionActionPrompt,
			Reason:     "Gerar imagem com GPT Image 2.6 (1K).\nCusto estimado: R$ 0,42.",
			AvailableDecisions: []agent.PermissionDecisionAction{
				agent.PermissionDecisionAllow,
				agent.PermissionDecisionDeny,
			},
		},
		decide: func(agent.PermissionDecision) {},
	})
	next := updated.(model)
	if next.pendingPermission == nil {
		t.Fatal("expected pending media permission prompt")
	}
	if got := next.pendingPermission.request.Reason; !strings.Contains(got, "Custo estimado") {
		t.Fatalf("modal lost the price reason: %q", got)
	}
	row, ok := findTranscriptRow(next.transcript, rowPermission)
	if !ok {
		t.Fatal("expected pending permission transcript row")
	}
	if strings.TrimSpace(row.detail) != "" {
		t.Fatalf("pending row detail = %q, want empty while the modal owns the reason", row.detail)
	}
	card, _ := renderFocusedPermissionPrompt(next.pendingPermission.request, 0, false, "", 80)
	if got := plainRender(t, card); !strings.Contains(got, "Custo estimado: R$ 0,42.") {
		t.Fatalf("modal card = %q, missing full price reason", got)
	}
}

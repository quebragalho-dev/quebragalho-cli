package tui

import (
	"context"
	"encoding/json"
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/agent"
	"github.com/quebragalho-dev/quebragalho-cli/internal/qgruntime"
	"github.com/quebragalho-dev/quebragalho-cli/internal/sessions"
	"github.com/quebragalho-dev/quebragalho-cli/internal/usage"
)

func TestCacheStatusSegmentEmpty(t *testing.T) {
	seg, width := cacheStatusSegment(cacheStatusData{})
	if stripANSI(seg) != "cache —" {
		t.Fatalf("segmento vazio = %q, want %q", stripANSI(seg), "cache —")
	}
	if width != 7 {
		t.Fatalf("largura = %d, want 7", width)
	}
}

func TestCacheStatusSegmentBands(t *testing.T) {
	for _, tc := range []struct {
		hit  float64
		want string
		band string
	}{
		{0.97, "cache 97%", "green"},
		{0.95, "cache 95%", "green"},
		{0.9496, "cache 95%", "green"},
		{0.94, "cache 94%", "amber"},
		{0.80, "cache 80%", "amber"},
		{0.7996, "cache 80%", "amber"},
		{0.79, "cache 79%", "orange"},
		{0.00, "cache 0%", "orange"},
	} {
		seg, _ := cacheStatusSegment(cacheStatusData{hasData: true, hit: tc.hit})
		if stripANSI(seg) != tc.want {
			t.Fatalf("hit %.2f: segmento = %q, want %q", tc.hit, stripANSI(seg), tc.want)
		}
		if band := cacheHitBand(tc.hit); band != tc.band {
			t.Fatalf("hit %.2f: banda = %q, want %q", tc.hit, band, tc.band)
		}
	}
}

func TestCacheStatusSegmentDropReason(t *testing.T) {
	seg, _ := cacheStatusSegment(cacheStatusData{hasData: true, hit: 0.61, showDrop: true, reason: "pausa longa"})
	if stripANSI(seg) != "cache 61% · pausa longa" {
		t.Fatalf("segmento = %q, want motivo de queda", stripANSI(seg))
	}
	seg, _ = cacheStatusSegment(cacheStatusData{hasData: true, hit: 0.61})
	if stripANSI(seg) != "cache 61%" {
		t.Fatalf("sem queda o motivo nao aparece: %q", stripANSI(seg))
	}
}

func TestFormatCacheBRL(t *testing.T) {
	for _, tc := range []struct {
		amount string
		want   string
	}{
		{"12.40", "R$ 12,40"},
		{"15.80", "R$ 15,80"},
		{"0.006", "R$ 0,006"},
		{"0.0001", "< R$ 0,01"},
		{"0", "R$ 0,00"},
	} {
		amount, ok := new(big.Rat).SetString(tc.amount)
		if !ok {
			t.Fatal("bad fixture")
		}
		if got := formatCacheBRL(amount); got != tc.want {
			t.Fatalf("formatCacheBRL(%s) = %q, want %q", tc.amount, got, tc.want)
		}
	}
}

func TestDecideCacheDropReason(t *testing.T) {
	full := cacheDropInputs{prevModel: "a", curModel: "a", prevTools: "t1", curTools: "t1", prevSystem: "s1", curSystem: "s1"}
	for _, tc := range []struct {
		name string
		in   cacheDropInputs
		want string
	}{
		{"troca de modelo", cacheDropInputs{prevModel: "a", curModel: "b", prevTools: "t1", curTools: "t1", prevSystem: "s1", curSystem: "s1"}, "troca de modelo"},
		{"compactacao antes da pausa", cacheDropInputs{prevModel: "a", curModel: "a", compacted: true, gapLong: true, prevTools: "t1", curTools: "t1", prevSystem: "s1", curSystem: "s1"}, "conversa compactada"},
		{"ferramentas mudaram", cacheDropInputs{prevModel: "a", curModel: "a", prevTools: "t1", curTools: "t2", prevSystem: "s1", curSystem: "s1"}, "ferramentas mudaram"},
		{"ferramentas e system mudaram vira prefixo", cacheDropInputs{prevModel: "a", curModel: "a", prevTools: "t1", curTools: "t2", prevSystem: "s1", curSystem: "s2"}, "prefixo mudou"},
		{"pausa longa", cacheDropInputs{prevModel: "a", curModel: "a", gapLong: true, prevTools: "t1", curTools: "t1", prevSystem: "s1", curSystem: "s1"}, "pausa longa"},
		{"prefixo mudou", cacheDropInputs{prevModel: "a", curModel: "a", prevTools: "t1", curTools: "t1", prevSystem: "s1", curSystem: "s2"}, "prefixo mudou"},
		{"prefixo desconhecido nao acusa bug", cacheDropInputs{prevModel: "a", curModel: "a", prevTools: "", curTools: "t2", prevSystem: "", curSystem: "s2"}, "motivo desconhecido"},
		{"sem causa conhecida", full, "motivo desconhecido"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := decideCacheDropReason(tc.in); got != tc.want {
				t.Fatalf("motivo = %q, want %q", got, tc.want)
			}
		})
	}
}

func recordCacheTestUsage(m model, input, cached int, modelID string) model {
	receipt := transcriptRow{kind: rowSystem, tool: "model-usage", meta: map[string]string{"model": modelID}}
	updated, _ := m.recordUsageEvent(modelID, qgruntime.Usage{InputTokens: input, CachedInputTokens: cached, OutputTokens: 10}, receipt)
	return updated
}

func recordCacheTestUsageParts(m model, input, cached int, modelID, tools, system string) model {
	receipt := transcriptRow{kind: rowSystem, tool: "model-usage", meta: map[string]string{"model": modelID, "cache_prefix_tools": tools, "cache_prefix_system": system}}
	updated, _ := m.recordUsageEvent(modelID, qgruntime.Usage{InputTokens: input, CachedInputTokens: cached, OutputTokens: 10}, receipt)
	return updated
}

func TestCacheStatusDataFromTracker(t *testing.T) {
	m := newModel(context.Background(), Options{})
	m = recordCacheTestUsageParts(m, 1000, 970, "kimi-k3.1-pro", "t1", "s1")
	m = recordCacheTestUsageParts(m, 1000, 200, "kimi-k3.1-pro", "t1", "s2")
	data := m.cacheStatusData()
	if !data.hasData {
		t.Fatal("com registros o segmento tem dados")
	}
	if data.hit < 0.58 || data.hit > 0.59 {
		t.Fatalf("hit = %.3f, want ~0.585", data.hit)
	}
	if !data.showDrop || data.reason != "prefixo mudou" {
		t.Fatalf("queda = show %v motivo %q, want prefixo mudou", data.showDrop, data.reason)
	}
}

func TestCacheQuedasCapFive(t *testing.T) {
	m := newModel(context.Background(), Options{})
	m = recordCacheTestUsage(m, 1000, 970, "kimi-k3.1-pro")
	for i := 0; i < 10; i++ {
		m = recordCacheTestUsage(m, 1000, 100, "kimi-k3.1-pro")
	}
	if len(m.cacheDrops) != 5 {
		t.Fatalf("quedas guardadas = %d, want 5", len(m.cacheDrops))
	}
}

func stripANSI(s string) string {
	var b strings.Builder
	in := false
	for i := 0; i < len(s); i++ {
		if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '[' {
			in = true
			i++
			continue
		}
		if in {
			if (s[i] >= 'a' && s[i] <= 'z') || (s[i] >= 'A' && s[i] <= 'Z') {
				in = false
			}
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func TestFormatCacheLastCall(t *testing.T) {
	got := formatCacheLastCall(cacheNormalizedForTest(181000, 176000, 2100), "6/1000", "BRL")
	want := "Entrada: 181k · cache lido: 176k (97%) · saída: 2,1k · R$ 0,006"
	if got != want {
		t.Fatalf("ultima chamada = %q, want %q", got, want)
	}
	got = formatCacheLastCall(cacheNormalizedForTest(100, 0, 50), "", "")
	want = "Entrada: 100 · cache lido: 0 (0%) · saída: 50 · custo não informado"
	if got != want {
		t.Fatalf("sem custo o marcador aparece: %q, want %q", got, want)
	}
}

func TestCacheSessionLines(t *testing.T) {
	m := newModel(context.Background(), Options{})
	m = recordCacheTestUsage(m, 1000, 1000, "kimi-k3.1-pro")
	m = recordCacheTestUsage(m, 1000, 940, "kimi-k3.1-pro")
	lines := m.cacheSessionLines()
	joined := strings.Join(lines, "\n")
	for _, want := range []string{"Cache desta sessão", "97%", "meta 95%", "1,9k de 2k tokens de entrada vieram do cache"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("bloco nao contem %q:\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "Economia estimada") {
		t.Fatalf("sem preco de cache no catalogo a economia e omitida:\n%s", joined)
	}
	if strings.Contains(joined, "Quedas nesta sessão") {
		t.Fatalf("sem quedas a secao nao aparece:\n%s", joined)
	}
}

func TestCacheSessionLinesDrops(t *testing.T) {
	m := newModel(context.Background(), Options{})
	m = recordCacheTestUsageParts(m, 1000, 1000, "kimi-k3.1-pro", "t1", "s1")
	m = recordCacheTestUsageParts(m, 1000, 100, "kimi-k3.1-pro", "t1", "s2")
	joined := strings.Join(m.cacheSessionLines(), "\n")
	for _, want := range []string{"Quedas nesta sessão", "10%", "prefixo mudou"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("bloco de quedas nao contem %q:\n%s", want, joined)
		}
	}
}

func TestCacheSessionLinesEmpty(t *testing.T) {
	m := newModel(context.Background(), Options{})
	if lines := m.cacheSessionLines(); len(lines) != 0 {
		t.Fatalf("sem registros o bloco e omitido, got %q", lines)
	}
}

func cacheNormalizedForTest(input, cached, output int) usage.Normalized {
	return usage.Normalized{InputTokens: input, CachedInputTokens: cached, OutputTokens: output}
}

func TestCacheToolsChangedMotive(t *testing.T) {
	m := newModel(context.Background(), Options{})
	m = recordCacheTestUsageParts(m, 1000, 990, "kimi-k3.1-pro", "t1", "s1")
	m = recordCacheTestUsageParts(m, 1000, 100, "kimi-k3.1-pro", "t2", "s1")
	data := m.cacheStatusData()
	if !data.showDrop || data.reason != "ferramentas mudaram" {
		t.Fatalf("carga de tool deve dizer `ferramentas mudaram`; show=%v motivo=%q", data.showDrop, data.reason)
	}
}

func TestCacheZeroInputNeverDrops(t *testing.T) {
	m := newModel(context.Background(), Options{})
	m = recordCacheTestUsageParts(m, 1000, 990, "kimi-k3.1-pro", "t1", "s1")
	m = recordCacheTestUsage(m, 0, 0, "kimi-k3.1-pro")
	data := m.cacheStatusData()
	if data.showDrop {
		t.Fatalf("chamada com entrada zero nao vira queda; veio %q", data.reason)
	}
	if len(m.cacheDrops) != 0 {
		t.Fatalf("quedas com entrada zero = %d, want 0", len(m.cacheDrops))
	}
}

func TestCacheSummarizerUsageStaysOutOfStats(t *testing.T) {
	m := newModel(context.Background(), Options{})
	m = recordCacheTestUsageParts(m, 40000, 39000, "kimi-k3.1-pro", "t1", "s1")
	summarizer := qgruntime.Usage{ModelID: "zz-summary", InputTokens: 30000, OutputTokens: 500, Summarizer: true}
	receipt := transcriptRow{kind: rowSystem, tool: "model-usage", meta: map[string]string{"model": "zz-summary"}}
	updated, _ := m.recordUsageEvent("zz-summary", summarizer, receipt)
	m = updated
	m = recordCacheTestUsageParts(m, 9000, 300, "kimi-k3.1-pro", "t1", "s1")
	if len(m.cacheCalls) != 2 {
		t.Fatalf("chamadas do sumarizador nao entram no hit; calls = %d, want 2", len(m.cacheCalls))
	}
	data := m.cacheStatusData()
	if !data.hasData || data.hit < 0.78 || data.hit > 0.82 {
		t.Fatalf("hit deve ignorar o sumarizador (~80%%); veio %.3f", data.hit)
	}
	if m.lastCacheModel != "kimi-k3.1-pro" {
		t.Fatalf("sumarizador nao pode trocar o ultimo modelo; veio %q", m.lastCacheModel)
	}
	if len(m.cacheDrops) != 1 || m.cacheDrops[0].reason != "motivo desconhecido" {
		t.Fatalf("queda esperada: 1x desconhecido (sem causa); veio %+v", m.cacheDrops)
	}
}

func TestCacheCompactionFlagMotive(t *testing.T) {
	m := newModel(context.Background(), Options{})
	m = recordCacheTestUsageParts(m, 40000, 39000, "kimi-k3.1-pro", "t1", "s1")
	receipt := transcriptRow{kind: rowSystem, tool: "model-usage", meta: map[string]string{"model": "kimi-k3.1-pro", "cache_prefix_tools": "t1", "cache_prefix_system": "s1", "cache_compacted": "1"}}
	updated, _ := m.recordUsageEvent("kimi-k3.1-pro", qgruntime.Usage{InputTokens: 9000, CachedInputTokens: 300, OutputTokens: 10}, receipt)
	m = updated
	data := m.cacheStatusData()
	if !data.showDrop || data.reason != "conversa compactada" {
		t.Fatalf("flag de compactacao deve motivar a queda; show=%v motivo=%q", data.showDrop, data.reason)
	}
}

func TestCacheResumeTrailingSummarizerKeepsMainModel(t *testing.T) {
	m := acceptCacheTUIModel(t, "0.16995")
	mainAt := acceptT0
	events := []sessions.Event{
		{Type: sessions.EventUsage, CreatedAt: mainAt.Format(time.RFC3339), Payload: json.RawMessage(`{"promptTokens":40000,"completionTokens":100,"cachedInputTokens":39000,"model":"kimi-k3.1-pro"}`)},
		{Type: sessions.EventUsage, CreatedAt: mainAt.Add(time.Minute).Format(time.RFC3339), Payload: json.RawMessage(`{"promptTokens":30000,"completionTokens":300,"model":"kimi-k3","summarizer":true}`)},
	}
	m = m.seedUsageFromSessionEvents(events)
	if len(m.cacheCalls) != 1 {
		t.Fatalf("o sumarizador retomado nao entra no hit; calls = %d, want 1", len(m.cacheCalls))
	}
	if m.lastCacheModel != "kimi-k3.1-pro" {
		t.Fatalf("o sumarizador retomado nao pode trocar o ultimo modelo; veio %q", m.lastCacheModel)
	}
	if !m.lastCacheAt.Equal(mainAt) {
		t.Fatalf("o ultimo instante deve ser o da chamada principal; veio %v", m.lastCacheAt)
	}
	panel := acceptSGR.ReplaceAllString(acceptOpenUsage(t, m), "")
	if !strings.Contains(panel, "39k de 40k") {
		t.Fatalf("o bloco retomado deve contar so a chamada principal:\n%s", panel)
	}
}

func TestCachePanelRoundsHalfUp(t *testing.T) {
	m := acceptCacheTUIModel(t, "0.16995")
	m = acceptCacheCall(m, acceptT0, acceptCacheModelID, 10_000, 9_450, 10)
	panel := acceptSGR.ReplaceAllString(acceptOpenUsage(t, m), "")
	if !strings.Contains(panel, "95% · meta 95%") {
		t.Fatalf("o painel deve arredondar 94,5%% para 95%%:\n%s", panel)
	}
}

func TestCacheDropListRoundsHalfUp(t *testing.T) {
	m := acceptCacheTUIModel(t, "0.16995")
	m = acceptCacheCall(m, acceptT0, acceptCacheModelID, 1000, 1000, 10)
	m = acceptCacheCall(m, acceptT0.Add(time.Minute), acceptCacheModelID, 200, 157, 10)
	panel := acceptSGR.ReplaceAllString(acceptOpenUsage(t, m), "")
	if !strings.Contains(panel, "79%") {
		t.Fatalf("a queda de 78,5%% deve aparecer como 79%%:\n%s", panel)
	}
	if strings.Contains(panel, "78%") {
		t.Fatalf("a queda de 78,5%% nao pode truncar para 78%%:\n%s", panel)
	}
}

func TestDecideCacheDropReasonUsesMessageChainEvidence(t *testing.T) {
	base := cacheDropInputs{prevModel: "a", curModel: "a", prevTools: "t1", curTools: "t1", prevSystem: "s1", curSystem: "s1"}
	changed := base
	changed.prefixState = "changed"
	changed.prefixPart = "message"
	changed.prefixIndex = 2
	changed.prefixField = "tool_calls"
	if got := decideCacheDropReason(changed); got != "prefixo mudou na mensagem 2 (campo tool_calls)" {
		t.Fatalf("motivo com quebra de mensagem = %q", got)
	}
	appendOnly := base
	appendOnly.prefixState = "appended"
	if got := decideCacheDropReason(appendOnly); got != "o prefixo não mudou: perda do fornecedor" {
		t.Fatalf("motivo append-only = %q", got)
	}
	unchanged := base
	unchanged.prefixState = "unchanged"
	if got := decideCacheDropReason(unchanged); got != "o prefixo não mudou: perda do fornecedor" {
		t.Fatalf("motivo unchanged = %q", got)
	}
}

func TestCacheResumeLoadsPrefixSnapshotWithoutContent(t *testing.T) {
	m := acceptCacheTUIModel(t, "0.16995")
	store := sessions.NewStore(sessions.StoreOptions{RootDir: t.TempDir()})
	if _, err := store.Create(sessions.CreateInput{SessionID: "cache_resume", Title: "cache", Cwd: "/repo", ModelID: "m", Provider: "p"}); err != nil {
		t.Fatal(err)
	}
	m.sessionStore = store
	m.activeSession.SessionID = "cache_resume"
	sidecar := `{"version":1,"systemHash":"sys","toolsHash":"tools","chainHash":"chain","messages":[{"hash":"h1","chainHash":"c1","role":"user","size":11,"fields":{"content":"f1"}}]}`
	if err := store.WriteCachePrefixSnapshot("cache_resume", []byte(sidecar)); err != nil {
		t.Fatal(err)
	}
	payload := json.RawMessage(`{"promptTokens":1000,"completionTokens":10,"cachedInputTokens":900,"model":"kimi-k3.1-pro","cache_prefix":{"version":1,"systemHash":"sys","toolsHash":"tools","chainHash":"chain","messageCount":1}}`)
	m = m.seedUsageFromSessionEvents([]sessions.Event{{Type: sessions.EventUsage, CreatedAt: acceptT0.Format(time.RFC3339), Payload: payload}})
	if !m.hasLastCachePrefix || m.lastCachePrefix.ChainHash != "chain" || len(m.lastCachePrefix.Messages) != 1 {
		t.Fatalf("snapshot retomado ausente: %#v", m.lastCachePrefix)
	}
	if strings.Contains(string(payload), `"messages"`) {
		t.Fatal("evento de usage não pode duplicar entradas de mensagens")
	}
}

func TestCacheReceiptSnapshotMetadataContainsNoContent(t *testing.T) {
	m := newModel(context.Background(), Options{})
	m = recordCacheTestUsageParts(m, 1000, 990, "kimi-k3.1-pro", "t1", "s1")
	receipt := transcriptRow{kind: rowSystem, tool: "model-usage", meta: map[string]string{
		"model":               "kimi-k3.1-pro",
		"cache_prefix_state":  "changed",
		"cache_prefix_part":   "message",
		"cache_prefix_index":  "1",
		"cache_prefix_role":   "user",
		"cache_prefix_field":  "content",
		"cache_prefix_system": "s1",
		"cache_prefix_tools":  "t1",
	}}
	updated, _ := m.recordUsageEvent("kimi-k3.1-pro", qgruntime.Usage{InputTokens: 1000, CachedInputTokens: 100, OutputTokens: 10}, receipt)
	if len(updated.cacheDrops) != 1 || updated.cacheDrops[0].reason != "prefixo mudou na mensagem 1 (campo content)" {
		t.Fatalf("queda com evidência = %#v", updated.cacheDrops)
	}
	for key, value := range receipt.meta {
		if strings.Contains(value, "first task") || strings.Contains(key, "first task") {
			t.Fatalf("metadata vazou conteúdo: %#v", receipt.meta)
		}
	}
}

func TestCacheUsageSnapshotDiffProducesProviderLossOrMessageEvidence(t *testing.T) {
	m := newModel(context.Background(), Options{})
	messages := []qgruntime.Message{
		{Role: qgruntime.MessageRoleSystem, Content: "system stable"},
		{Role: qgruntime.MessageRoleUser, Content: "first task"},
	}
	snap1 := agent.BuildCachePrefixSnapshot(messages, nil, "sys", "tools")
	record := func(input, cached int, snapshot agent.CachePrefixSnapshot) {
		receipt := transcriptRow{kind: rowSystem, tool: "model-usage", meta: map[string]string{
			"model":               "kimi-k3.1-pro",
			"cache_prefix_tools":  "tools",
			"cache_prefix_system": "sys",
		}, cachePrefixSnapshot: snapshot, hasCachePrefixSnapshot: true}
		updated, _ := m.recordUsageEvent("kimi-k3.1-pro", qgruntime.Usage{InputTokens: input, CachedInputTokens: cached, OutputTokens: 10}, receipt)
		m = updated
	}
	record(1000, 990, snap1)
	appendedMessages := append(append([]qgruntime.Message(nil), messages...), qgruntime.Message{Role: qgruntime.MessageRoleAssistant, Content: "answer"})
	record(1000, 100, agent.BuildCachePrefixSnapshot(appendedMessages, nil, "sys", "tools"))
	if len(m.cacheDrops) != 1 || m.cacheDrops[0].reason != "o prefixo não mudou: perda do fornecedor" {
		t.Fatalf("append-only drop = %#v", m.cacheDrops)
	}
	mutated := append([]qgruntime.Message(nil), messages...)
	mutated[1].Content = "mutated task"
	record(1000, 100, agent.BuildCachePrefixSnapshot(mutated, nil, "sys", "tools"))
	if len(m.cacheDrops) != 2 || m.cacheDrops[1].reason != "prefixo mudou na mensagem 1 (campo content)" {
		t.Fatalf("mutated drop = %#v", m.cacheDrops)
	}
}

func TestCachePrefixDetailOverridesGenericSystemAndToolsReason(t *testing.T) {
	in := cacheDropInputs{
		prevModel: "a", curModel: "a",
		prevTools: "t1", curTools: "t2", prevSystem: "s1", curSystem: "s2",
		prefixState: "changed", prefixPart: "tools", prefixIndex: -1, prefixField: "definition",
	}
	if got := decideCacheDropReason(in); got != "prefixo mudou nas ferramentas (campo definition)" {
		t.Fatalf("detalhe de tools = %q", got)
	}
	in.prefixPart, in.prefixField = "system", "content"
	if got := decideCacheDropReason(in); got != "prefixo mudou no sistema (campo content)" {
		t.Fatalf("detalhe de system = %q", got)
	}
	in.gapLong = true
	if got := decideCacheDropReason(in); got != "pausa longa" {
		t.Fatalf("pausa continua tendo precedência: %q", got)
	}
}

func TestCacheIdenticalPrefixHighHitProducesNoDrop(t *testing.T) {
	m := newModel(context.Background(), Options{})
	messages := []qgruntime.Message{{Role: qgruntime.MessageRoleSystem, Content: "system"}, {Role: qgruntime.MessageRoleUser, Content: "task"}}
	snapshot := agent.BuildCachePrefixSnapshot(messages, nil, "sys", "tools")
	for i := 0; i < 2; i++ {
		receipt := transcriptRow{kind: rowSystem, tool: "model-usage", meta: map[string]string{"model": "kimi-k3.1-pro", "cache_prefix_tools": "tools", "cache_prefix_system": "sys"}, cachePrefixSnapshot: snapshot, hasCachePrefixSnapshot: true}
		updated, _ := m.recordUsageEvent("kimi-k3.1-pro", qgruntime.Usage{InputTokens: 1000, CachedInputTokens: 990, OutputTokens: 10}, receipt)
		m = updated
	}
	if len(m.cacheDrops) != 0 {
		t.Fatalf("prefixo igual com hit alto não pode gerar alerta: %#v", m.cacheDrops)
	}
}

func TestCachePrefixSnapshotDoesNotLeakIntoNewSession(t *testing.T) {
	m := newModel(context.Background(), Options{})
	m.lastCachePrefix = agent.CachePrefixSnapshot{Version: 1, ChainHash: "chain"}
	m.hasLastCachePrefix = true
	next := m.startNewSession()
	if next.hasLastCachePrefix || next.lastCachePrefix.ChainHash != "" {
		t.Fatalf("snapshot vazou para outra sessão: %#v", next.lastCachePrefix)
	}
}

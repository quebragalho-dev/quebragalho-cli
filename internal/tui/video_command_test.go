package tui

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"

	"github.com/quebragalho-dev/quebragalho-cli/internal/agent"
	"github.com/quebragalho-dev/quebragalho-cli/internal/mediajobs"
)

type videoFakeGateway struct {
	mu           sync.Mutex
	cancelled    []string
	waitDownload chan struct{}
	status       string
	statusByID   map[string]string
	errByID      map[string]error
}

func newVideoFakeGateway() *videoFakeGateway {
	return &videoFakeGateway{}
}

func (g *videoFakeGateway) VideoStatus(_ context.Context, id string) (string, int, error) {
	if err, ok := g.errByID[id]; ok {
		return "", 0, err
	}
	if status, ok := g.statusByID[id]; ok {
		return status, 10, nil
	}
	status := g.status
	if status == "" {
		status = "running"
	}
	return status, 10, nil
}

func (g *videoFakeGateway) DownloadVideo(ctx context.Context, _ string, w io.Writer) (int64, error) {
	if g.waitDownload != nil {
		select {
		case <-g.waitDownload:
		case <-ctx.Done():
			return 0, ctx.Err()
		}
	}
	n, err := w.Write([]byte("mp4"))
	return int64(n), err
}

func (g *videoFakeGateway) CancelVideo(_ context.Context, id string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.cancelled = append(g.cancelled, id)
	return nil
}

func (g *videoFakeGateway) cancelledIDs() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.cancelled...)
}

func videoTestCatalog() *agent.MediaCatalog {
	catalog := agent.NewMediaCatalog()
	catalog.Publish([]agent.MediaModel{
		{ID: "nano-banana-pro", DisplayNames: []string{"Nano Banana Pro"}, Kind: agent.MediaKindImage, Price1KBRL: "0.42"},
		{ID: "veo-3", DisplayNames: []string{"Veo 3"}, Kind: agent.MediaKindVideo, PricePerSecondBRL: "0.32"},
		{ID: "sora-2", DisplayNames: []string{"Sora 2"}, Kind: agent.MediaKindVideo, PricePerSecondBRL: ""},
	})
	return catalog
}

func videoTestModel(t *testing.T, tracker *mediajobs.Tracker) model {
	t.Helper()
	return newModel(context.Background(), Options{MediaCatalog: videoTestCatalog(), VideoJobs: tracker})
}

func lastVideoSystemText(m model) string {
	for i := len(m.transcript) - 1; i >= 0; i-- {
		row := m.transcript[i]
		if row.kind == rowSystem || row.kind == rowError {
			return row.text
		}
	}
	return ""
}

func TestParseVideoCommand(t *testing.T) {
	got := parseCommand("/video")
	if got.kind != commandVideo || got.text != "" {
		t.Fatalf("/video: got kind=%v text=%q", got.kind, got.text)
	}
	got = parseCommand("/video veo-3 ondas")
	if got.kind != commandVideo || got.text != "veo-3 ondas" {
		t.Fatalf("/video args: got kind=%v text=%q", got.kind, got.text)
	}
	if def, ok := resolveCommand("/video"); !ok || def.kind != commandVideo {
		t.Fatalf("resolveCommand(/video) = %#v, %v", def, ok)
	}
}

func TestVideoBareListsModelsPricesAndJobs(t *testing.T) {
	gateway := newVideoFakeGateway()
	tracker := mediajobs.New(gateway, t.TempDir())
	tracker.SetNotify(func(mediajobs.Event) {})
	defer tracker.Close()
	if err := tracker.TrackVideo("job-1", "veo-3", "Veo 3", "ondas", 5, "768p", "1.60"); err != nil {
		t.Fatalf("TrackVideo: %v", err)
	}
	m := videoTestModel(t, tracker)
	updated, _ := m.dispatchCommand(parseCommand("/video"))
	next := updated.(model)
	got := lastVideoSystemText(next)
	for _, want := range []string{
		"Veo 3 (veo-3)",
		"R$ 0,32",
		"por segundo",
		"Sora 2 (sora-2)",
		"preço não publicado",
		"job-1",
		"Em andamento",
		"/video <modelo> <descrição>",
		"aprovação",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("list = %q, missing %q", got, want)
		}
	}
	if strings.Contains(got, "Nano Banana Pro") {
		t.Fatalf("list = %q, image model must not appear in /video", got)
	}
}

func TestVideoWithoutCatalogIsUnavailable(t *testing.T) {
	m := newModel(context.Background(), Options{})
	updated, _ := m.dispatchCommand(parseCommand("/video veo-3 ondas"))
	next := updated.(model)
	got := lastVideoSystemText(next)
	for _, want := range []string{"indisponível", "conta do QG", "/video"} {
		if !strings.Contains(got, want) {
			t.Fatalf("unavailable = %q, missing %q", got, want)
		}
	}
}

func TestVideoCatalogWithoutVideoModels(t *testing.T) {
	catalog := agent.NewMediaCatalog()
	catalog.Publish([]agent.MediaModel{
		{ID: "gpt-image-2.6", DisplayNames: []string{"GPT Image 2.6"}, Kind: agent.MediaKindImage, Price1KBRL: "0.42"},
	})
	m := newModel(context.Background(), Options{MediaCatalog: catalog})
	updated, _ := m.dispatchCommand(parseCommand("/video"))
	next := updated.(model)
	got := lastVideoSystemText(next)
	if !strings.Contains(got, "indisponível") {
		t.Fatalf("video-less catalog = %q, want unavailable", got)
	}
}

func TestVideoUnknownModelListsOptions(t *testing.T) {
	m := videoTestModel(t, nil)
	updated, _ := m.dispatchCommand(parseCommand("/video modelo-que-nao-existe ondas"))
	next := updated.(model)
	got := lastVideoSystemText(next)
	for _, want := range []string{"desconhecido", "Veo 3 (veo-3)", "Sora 2 (sora-2)", "/video"} {
		if !strings.Contains(got, want) {
			t.Fatalf("unknown = %q, missing %q", got, want)
		}
	}
	if strings.Contains(got, "Nano Banana Pro") {
		t.Fatalf("unknown options = %q, image model must not be offered", got)
	}
}

func TestVideoModelWithoutDescriptionShowsUsage(t *testing.T) {
	m := videoTestModel(t, nil)
	updated, _ := m.dispatchCommand(parseCommand("/video veo-3"))
	next := updated.(model)
	got := lastVideoSystemText(next)
	if !strings.Contains(got, "Descreva o vídeo") || !strings.Contains(got, "/video") {
		t.Fatalf("usage = %q", got)
	}
}

func TestVideoModelWithoutPriceRefusesBeforeSpending(t *testing.T) {
	m := videoTestModel(t, nil)
	updated, _ := m.dispatchCommand(parseCommand("/video sora-2 ondas"))
	next := updated.(model)
	got := lastVideoSystemText(next)
	if !strings.Contains(got, "não tem preço por segundo publicado") {
		t.Fatalf("no-price = %q, want refusal naming the missing price", got)
	}
}

func TestVideoKnownModelSubmitsHumanTurnNamingTheModel(t *testing.T) {
	m := videoTestModel(t, nil)
	updated, _ := m.dispatchCommand(parseCommand("/video veo-3 ondas quebrando"))
	next := updated.(model)
	var userRow *transcriptRow
	for i := range next.transcript {
		if next.transcript[i].kind == rowUser {
			userRow = &next.transcript[i]
		}
	}
	if userRow == nil {
		t.Fatalf("expected a user turn in %#v", next.transcript)
	}
	for _, want := range []string{"Veo 3", "veo-3", "ondas quebrando", "vídeo"} {
		if !strings.Contains(userRow.text, want) {
			t.Fatalf("turn = %q, missing %q", userRow.text, want)
		}
	}
}

func TestVideoRefusesWhileRunInProgress(t *testing.T) {
	m := videoTestModel(t, nil)
	m.pending = true
	updated, _ := m.dispatchCommand(parseCommand("/video veo-3 ondas"))
	next := updated.(model)
	got := lastVideoSystemText(next)
	if !strings.Contains(got, "em andamento") {
		t.Fatalf("busy = %q, want ask to cancel first", got)
	}
	for i := range next.transcript {
		if next.transcript[i].kind == rowUser {
			t.Fatal("must not submit a turn while a run is in progress")
		}
	}
}

func TestVideoCancelNone(t *testing.T) {
	m := videoTestModel(t, nil)
	updated, _ := m.dispatchCommand(parseCommand("/video cancelar"))
	next := updated.(model)
	if got := lastVideoSystemText(next); !strings.Contains(got, "Nenhum vídeo em andamento") {
		t.Fatalf("cancel none = %q", got)
	}
}

func TestVideoCancelOne(t *testing.T) {
	gateway := newVideoFakeGateway()
	tracker := mediajobs.New(gateway, t.TempDir())
	tracker.SetNotify(func(mediajobs.Event) {})
	defer tracker.Close()
	if err := tracker.TrackVideo("job-1", "veo-3", "Veo 3", "ondas", 5, "768p", "1.60"); err != nil {
		t.Fatalf("TrackVideo: %v", err)
	}
	m := videoTestModel(t, tracker)
	updated, _ := m.dispatchCommand(parseCommand("/video cancelar"))
	next := updated.(model)
	got := lastVideoSystemText(next)
	if !strings.Contains(got, "cancelado") || !strings.Contains(got, "reserva") {
		t.Fatalf("cancel one = %q", got)
	}
	if len(tracker.Active()) != 0 {
		t.Fatal("job must leave Active after cancel")
	}
	if len(gateway.cancelledIDs()) != 1 || gateway.cancelledIDs()[0] != "job-1" {
		t.Fatalf("gateway cancels = %#v, want DELETE for job-1", gateway.cancelledIDs())
	}
}

func TestVideoCancelManyRequiresTudo(t *testing.T) {
	gateway := newVideoFakeGateway()
	tracker := mediajobs.New(gateway, t.TempDir())
	tracker.SetNotify(func(mediajobs.Event) {})
	defer tracker.Close()
	for _, id := range []string{"a", "b"} {
		if err := tracker.TrackVideo(id, "veo-3", "Veo 3", "x", 5, "768p", "1.60"); err != nil {
			t.Fatalf("TrackVideo %s: %v", id, err)
		}
	}
	m := videoTestModel(t, tracker)
	updated, _ := m.dispatchCommand(parseCommand("/video cancelar"))
	if got := lastVideoSystemText(updated.(model)); !strings.Contains(got, "cancelar tudo") {
		t.Fatalf("cancel many = %q, want tudo confirmation", got)
	}
	if len(tracker.Active()) != 2 {
		t.Fatal("warning must not cancel anything")
	}
	updated, _ = m.dispatchCommand(parseCommand("/video cancelar tudo"))
	if got := lastVideoSystemText(updated.(model)); !strings.Contains(got, "2 vídeo(s) cancelado(s)") {
		t.Fatalf("cancel tudo = %q", got)
	}
	if len(tracker.Active()) != 0 {
		t.Fatal("all jobs must leave Active after cancelar tudo")
	}
}

func TestVideoCancelUnknownID(t *testing.T) {
	gateway := newVideoFakeGateway()
	tracker := mediajobs.New(gateway, t.TempDir())
	tracker.SetNotify(func(mediajobs.Event) {})
	defer tracker.Close()
	if err := tracker.TrackVideo("job-1", "veo-3", "Veo 3", "ondas", 5, "768p", "1.60"); err != nil {
		t.Fatalf("TrackVideo: %v", err)
	}
	m := videoTestModel(t, tracker)
	updated, _ := m.dispatchCommand(parseCommand("/video cancelar nope"))
	next := updated.(model)
	if got := lastVideoSystemText(next); !strings.Contains(got, "desconhecido") {
		t.Fatalf("cancel unknown = %q", got)
	}
	if len(tracker.Active()) != 1 {
		t.Fatal("unknown id must not cancel the running job")
	}
}

func TestVideoCancelTudoMixedReport(t *testing.T) {
	gateway := newVideoFakeGateway()
	gateway.waitDownload = make(chan struct{})
	gateway.statusByID = map[string]string{"b": "completed"}
	gateway.errByID = map[string]error{"c": errors.New("gateway 500")}
	tracker := mediajobs.New(gateway, t.TempDir())
	tracker.SetNotify(func(mediajobs.Event) {})
	defer tracker.Close()
	defer func() {
		select {
		case <-gateway.waitDownload:
		default:
			close(gateway.waitDownload)
		}
	}()
	for _, id := range []string{"a", "b", "c"} {
		if err := tracker.TrackVideo(id, "veo-3", "Veo 3", "x", 5, "768p", "1.60"); err != nil {
			t.Fatalf("TrackVideo %s: %v", id, err)
		}
	}
	waitForVideo(t, "b downloading", tracker.Downloading)
	m := videoTestModel(t, tracker)
	updated, _ := m.dispatchCommand(parseCommand("/video cancelar tudo"))
	got := lastVideoSystemText(updated.(model))
	for _, want := range []string{
		"1 vídeo(s) cancelado(s); a reserva foi devolvida",
		"1 já pronto(s) e baixando",
		"cobrado(s)",
		"b",
		"Falha ao cancelar c",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("cancel tudo = %q, missing %q", got, want)
		}
	}
	if got := gateway.cancelledIDs(); len(got) != 1 || got[0] != "a" {
		t.Fatalf("gateway cancels = %#v, want DELETE only for a", got)
	}
}

func TestVideoCancelDownloadingSingleSaysAlreadyReady(t *testing.T) {
	gateway := newVideoFakeGateway()
	gateway.waitDownload = make(chan struct{})
	gateway.statusByID = map[string]string{"job-dl": "completed"}
	tracker := mediajobs.New(gateway, t.TempDir())
	tracker.SetNotify(func(mediajobs.Event) {})
	defer tracker.Close()
	defer func() {
		select {
		case <-gateway.waitDownload:
		default:
			close(gateway.waitDownload)
		}
	}()
	if err := tracker.TrackVideo("job-dl", "veo-3", "Veo 3", "ondas", 5, "768p", "1.60"); err != nil {
		t.Fatalf("TrackVideo: %v", err)
	}
	waitForVideo(t, "download to start", tracker.Downloading)
	m := videoTestModel(t, tracker)
	updated, _ := m.dispatchCommand(parseCommand("/video cancelar job-dl"))
	if got := lastVideoSystemText(updated.(model)); !strings.Contains(got, "já está pronto e está sendo baixado") {
		t.Fatalf("cancel downloading = %q", got)
	}
}

func TestVideoQuitFarewellNamesChargedJobs(t *testing.T) {
	m := videoJobsTestModel(t, nil)
	m.videoQuitNotice = "Vídeo(s) já cobrado(s) sem download concluído (saída durante o salvamento): job-9. Confira qg-media/ ou gere de novo."
	var out strings.Builder
	writeFarewell(&out, m)
	if got := out.String(); !strings.Contains(got, "job-9") || !strings.Contains(got, "já cobrado") {
		t.Fatalf("farewell = %q", got)
	}
}

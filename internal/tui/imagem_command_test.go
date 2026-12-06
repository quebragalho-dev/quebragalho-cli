package tui

import (
	"context"
	"strings"
	"testing"

	"github.com/quebragalho-dev/quebragalho-cli/internal/agent"
)

func imagemTestCatalog() *agent.MediaCatalog {
	catalog := agent.NewMediaCatalog()
	catalog.Publish([]agent.MediaModel{
		{ID: "gpt-image-2.6", DisplayNames: []string{"GPT Image 2.6"}, Price1KBRL: "0.42"},
		{ID: "nano-banana-2", DisplayNames: []string{"Nano Banana 2"}, Price1KBRL: ""},
	})
	return catalog
}

func imagemTestModel(t *testing.T, catalog *agent.MediaCatalog) model {
	t.Helper()
	return newModel(context.Background(), Options{MediaCatalog: catalog})
}

func lastSystemText(m model) string {
	for i := len(m.transcript) - 1; i >= 0; i-- {
		row := m.transcript[i]
		if row.kind == rowSystem || row.kind == rowError {
			return row.text
		}
	}
	return ""
}

func TestParseImagemCommand(t *testing.T) {
	got := parseCommand("/imagem")
	if got.kind != commandImagem || got.text != "" {
		t.Fatalf("/imagem: got kind=%v text=%q", got.kind, got.text)
	}
	got = parseCommand("/imagem gpt-image-2.6 um farol")
	if got.kind != commandImagem || got.text != "gpt-image-2.6 um farol" {
		t.Fatalf("/imagem args: got kind=%v text=%q", got.kind, got.text)
	}
	if def, ok := resolveCommand("/imagem"); !ok || def.kind != commandImagem {
		t.Fatalf("resolveCommand(/imagem) = %#v, %v", def, ok)
	}
}

func TestMatchImagemModelPrefixFamily(t *testing.T) {
	catalog := agent.NewMediaCatalog()
	catalog.Publish([]agent.MediaModel{
		{ID: "gpt-image-2", DisplayNames: []string{"GPT Image 2"}, Price1KBRL: "0.30"},
		{ID: "gpt-image-2.5", DisplayNames: []string{"GPT Image 2.5"}, Price1KBRL: "0.35"},
		{ID: "gpt-image-2.6", DisplayNames: []string{"GPT Image 2.6"}, Price1KBRL: "0.42"},
	})
	models := catalog.Models()
	cases := []struct {
		input string
		want  string
		desc  string
	}{
		{"gpt-image-2 um farol", "gpt-image-2", "um farol"},
		{"GPT Image 2 um farol", "gpt-image-2", "um farol"},
		{"gpt image 2.6 um farol", "gpt-image-2.6", "um farol"},
		{"gpt-image-2.5 um farol", "gpt-image-2.5", "um farol"},
		{"GPT IMAGE 2.6 UM FAROL", "gpt-image-2.6", "UM FAROL"},
	}
	for _, tc := range cases {
		entry, desc, ok := matchImagemModel(models, tc.input)
		if !ok || entry.ID != tc.want || desc != tc.desc {
			t.Fatalf("%q: got id=%q desc=%q ok=%v, want id=%q desc=%q", tc.input, entry.ID, desc, ok, tc.want, tc.desc)
		}
	}
	for _, input := range []string{"gpt-image-2.55 um farol", "gpt-image-2x um farol", "gpt-image-20 um farol"} {
		if entry, desc, ok := matchImagemModel(models, input); ok {
			t.Fatalf("%q: unexpectedly matched id=%q desc=%q, want no match", input, entry.ID, desc)
		}
	}
}

func TestMatchImagemModel(t *testing.T) {
	models := imagemTestCatalog().Models()
	entry, desc, ok := matchImagemModel(models, "gpt-image-2.6 um farol ao entardecer")
	if !ok || entry.ID != "gpt-image-2.6" || desc != "um farol ao entardecer" {
		t.Fatalf("id match = %#v %q %v", entry, desc, ok)
	}
	entry, desc, ok = matchImagemModel(models, "GPT Image 2.6 um farol")
	if !ok || entry.ID != "gpt-image-2.6" || desc != "um farol" {
		t.Fatalf("display match = %#v %q %v", entry, desc, ok)
	}
	if _, _, ok = matchImagemModel(models, "GPT-IMAGE-2.6 um farol"); !ok {
		t.Fatal("case-insensitive id should match")
	}
	entry, desc, ok = matchImagemModel(models, "nano-banana-2")
	if !ok || entry.ID != "nano-banana-2" || desc != "" {
		t.Fatalf("bare model = %#v %q %v", entry, desc, ok)
	}
	if _, _, ok = matchImagemModel(models, "modelo-que-nao-existe um farol"); ok {
		t.Fatal("unknown model must not match")
	}
}

func TestImagemBareListsModelsAndPrices(t *testing.T) {
	m := imagemTestModel(t, imagemTestCatalog())
	updated, _ := m.dispatchCommand(parseCommand("/imagem"))
	next := updated.(model)
	got := lastSystemText(next)
	for _, want := range []string{
		"GPT Image 2.6 (gpt-image-2.6)",
		"R$ 0,42",
		"Nano Banana 2 (nano-banana-2)",
		"preço não publicado",
		"/imagem <modelo> <descrição>",
		"aprovação",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("list = %q, missing %q", got, want)
		}
	}
}

func TestImagemWithoutCatalogIsUnavailableInPortuguese(t *testing.T) {
	m := imagemTestModel(t, nil)
	updated, _ := m.dispatchCommand(parseCommand("/imagem gpt-image-2.6 um farol"))
	next := updated.(model)
	got := lastSystemText(next)
	for _, want := range []string{"indisponível", "conta do QG", "catálogo", "/imagem"} {
		if !strings.Contains(got, want) {
			t.Fatalf("unavailable = %q, missing %q", got, want)
		}
	}
}

func TestImagemUnknownModelListsOptions(t *testing.T) {
	m := imagemTestModel(t, imagemTestCatalog())
	updated, _ := m.dispatchCommand(parseCommand("/imagem modelo-que-nao-existe um farol"))
	next := updated.(model)
	got := lastSystemText(next)
	for _, want := range []string{
		"desconhecido",
		"GPT Image 2.6 (gpt-image-2.6)",
		"Nano Banana 2 (nano-banana-2)",
		"/imagem",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("unknown = %q, missing %q", got, want)
		}
	}
}

func TestImagemModelWithoutDescriptionShowsUsage(t *testing.T) {
	m := imagemTestModel(t, imagemTestCatalog())
	updated, _ := m.dispatchCommand(parseCommand("/imagem gpt-image-2.6"))
	next := updated.(model)
	got := lastSystemText(next)
	if !strings.Contains(got, "Descreva a imagem") || !strings.Contains(got, "/imagem") {
		t.Fatalf("usage = %q", got)
	}
}

func TestImagemModelWithoutPriceRefusesBeforeSpending(t *testing.T) {
	m := imagemTestModel(t, imagemTestCatalog())
	updated, _ := m.dispatchCommand(parseCommand("/imagem nano-banana-2 um farol"))
	next := updated.(model)
	got := lastSystemText(next)
	if !strings.Contains(got, "não tem preço publicado") {
		t.Fatalf("no-price = %q, want refusal naming the missing price", got)
	}
}

func TestImagemKnownModelSubmitsHumanTurnNamingTheModel(t *testing.T) {
	m := imagemTestModel(t, imagemTestCatalog())
	updated, _ := m.dispatchCommand(parseCommand("/imagem gpt-image-2.6 um farol ao entardecer"))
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
	for _, want := range []string{"GPT Image 2.6", "gpt-image-2.6", "um farol ao entardecer"} {
		if !strings.Contains(userRow.text, want) {
			t.Fatalf("turn = %q, missing %q", userRow.text, want)
		}
	}
}

func TestImagemRefusesWhileRunInProgress(t *testing.T) {
	m := imagemTestModel(t, imagemTestCatalog())
	m.pending = true
	updated, _ := m.dispatchCommand(parseCommand("/imagem gpt-image-2.6 um farol"))
	next := updated.(model)
	got := lastSystemText(next)
	if !strings.Contains(got, "em andamento") {
		t.Fatalf("busy = %q, want ask to cancel first", got)
	}
	for i := range next.transcript {
		if next.transcript[i].kind == rowUser {
			t.Fatal("must not submit a turn while a run is in progress")
		}
	}
}

package imageinput

import (
	"errors"
	"strings"
	"testing"
)

func TestClipboardToolMissingMessageIsSingleSentence(t *testing.T) {
	got := ErrClipboardToolMissing.Error()
	want := "Para colar imagens no Linux, instale wl-clipboard (Wayland) ou xclip (X11)."
	if got != want {
		t.Fatalf("mensagem = %q, want %q", got, want)
	}
	if strings.Count(got, "instale") != 1 {
		t.Fatalf("mensagem com instrução repetida: %q", got)
	}
}

func TestClipboardToolMissingIsDistinctFromTimeout(t *testing.T) {
	if IsClipboardTimeout(ErrClipboardToolMissing) {
		t.Fatal("ferramenta ausente não é erro de prazo")
	}
	if !errors.Is(ErrClipboardToolMissing, ErrClipboardToolMissing) {
		t.Fatal("ErrClipboardToolMissing deveria casar consigo mesmo")
	}
}

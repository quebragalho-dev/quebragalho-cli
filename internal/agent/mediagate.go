package agent

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/quebragalho-dev/quebragalho-cli/internal/tools"
)

func mediaModelTokens(s string) []string {
	lowered := strings.ToLower(s)
	var b strings.Builder
	b.Grow(len(lowered))
	for _, r := range lowered {
		b.WriteRune(stripMediaAccent(r))
	}
	spaced := strings.ReplaceAll(b.String(), "-", " ")
	raw := strings.Fields(spaced)
	out := raw[:0]
	for _, tok := range raw {
		if trimmed := strings.Trim(tok, ".,;:!?\"'()[]{}«»“”‘’—–…/\\|@#$%^&*+=<>~`"); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func stripMediaAccent(r rune) rune {
	switch r {
	case 'à', 'á', 'â', 'ã', 'ä', 'å', 'ā', 'ă', 'ą', 'ǎ', 'ȁ', 'ȃ':
		return 'a'
	case 'è', 'é', 'ê', 'ë', 'ē', 'ĕ', 'ė', 'ę', 'ě', 'ȅ', 'ȇ':
		return 'e'
	case 'ì', 'í', 'î', 'ï', 'ĩ', 'ī', 'ĭ', 'į', 'ǐ', 'ȉ', 'ȋ':
		return 'i'
	case 'ò', 'ó', 'ô', 'õ', 'ö', 'ō', 'ŏ', 'ő', 'ǒ', 'ȍ', 'ȏ':
		return 'o'
	case 'ù', 'ú', 'û', 'ü', 'ũ', 'ū', 'ŭ', 'ů', 'ű', 'ǔ', 'ȕ', 'ȗ':
		return 'u'
	case 'ý', 'ÿ', 'ŷ':
		return 'y'
	case 'ñ', 'ń', 'ņ', 'ň':
		return 'n'
	case 'ç', 'ć', 'ĉ', 'ċ', 'č':
		return 'c'
	case 'ś', 'ŝ', 'ş', 'š':
		return 's'
	case 'ź', 'ż', 'ž':
		return 'z'
	case 'ď', 'đ':
		return 'd'
	case 'ğ', 'ĝ', 'ġ', 'ģ':
		return 'g'
	case 'ĥ', 'ħ':
		return 'h'
	case 'ĵ':
		return 'j'
	case 'ķ':
		return 'k'
	case 'ĺ', 'ļ', 'ľ', 'ŀ', 'ł':
		return 'l'
	case 'ŕ', 'ŗ', 'ř':
		return 'r'
	case 'ţ', 'ť', 'ŧ':
		return 't'
	case 'ŵ':
		return 'w'
	case 'æ':
		return 'a'
	case 'œ', 'ø', 'ǿ':
		return 'o'
	case 'ß':
		return 's'
	case 'þ':
		return 't'
	case 'ð':
		return 'd'
	}
	return r
}

var mediaNegations = map[string]bool{
	"nao": true, "nem": true, "nunca": true, "jamais": true, "jamas": true, "evite": true, "sem": true,
	"exceto": true, "except": true, "menos": true, "salvo": true,
	"don't": true, "not": true, "without": true, "never": true, "avoid": true,
}

var mediaAnythingBut = regexp.MustCompile(`(?i)\b(anything|everything)\s+but\b`)

func splitMediaSentences(s string) []string {
	var sentences []string
	start := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c != '.' && c != '!' && c != '?' && c != ';' {
			continue
		}
		if i+1 < len(s) && s[i+1] != ' ' && s[i+1] != '\t' && s[i+1] != '\n' && s[i+1] != '\r' {
			continue
		}
		sentences = append(sentences, s[start:i+1])
		start = i + 1
	}
	sentences = append(sentences, s[start:])
	return sentences
}

func isMediaWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r)
}

func normalizeMediaWord(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range strings.ToLower(s) {
		b.WriteRune(stripMediaAccent(r))
	}
	return b.String()
}

func splitOnMediaWord(s, word string) []string {
	var parts []string
	start, i := 0, 0
	for i < len(s) {
		r, size := utf8.DecodeRuneInString(s[i:])
		if !isMediaWordRune(r) {
			i += size
			continue
		}
		j := i
		for j < len(s) {
			r2, sz := utf8.DecodeRuneInString(s[j:])
			if !isMediaWordRune(r2) {
				break
			}
			j += sz
		}
		if normalizeMediaWord(s[i:j]) == word {
			parts = append(parts, s[start:i])
			start = j
		}
		i = j
	}
	parts = append(parts, s[start:])
	return parts
}

func splitMediaClauses(s string) []string {
	s = mediaAnythingBut.ReplaceAllString(s, "$1 except")
	var clauses []string
	for _, sentence := range splitMediaSentences(s) {
		for _, comma := range strings.Split(sentence, ",") {
			for _, mas := range splitOnMediaWord(comma, "mas") {
				clauses = append(clauses, splitOnMediaWord(mas, "but")...)
			}
		}
	}
	return clauses
}

func mediaClauseTokens(humanText string) [][]string {
	raw := splitMediaClauses(humanText)
	clauses := make([][]string, 0, len(raw))
	for _, clause := range raw {
		if tokens := mediaModelTokens(clause); len(tokens) > 0 {
			clauses = append(clauses, tokens)
		}
	}
	return clauses
}

func mediaVariantHasAffirmativeOccurrence(candidate []string, clauses [][]string) bool {
	if len(candidate) == 0 {
		return false
	}
	for _, text := range clauses {
		if len(text) < len(candidate) {
			continue
		}
		for i := 0; i+len(candidate) <= len(text); i++ {
			match := true
			for j := range candidate {
				if text[i+j] != candidate[j] {
					match = false
					break
				}
			}
			if match && !mediaNegatedBefore(text, i) {
				return true
			}
		}
	}
	return false
}

func mediaNegatedBefore(text []string, i int) bool {
	for k := i - 1; k >= 0; k-- {
		tok := text[k]
		if tok == "sem" && k+1 < len(text) && (text[k+1] == "duvida" || text[k+1] == "falta") {
			continue
		}
		if mediaNegations[tok] {
			return true
		}
	}
	return false
}

func mediaTokenSlicesEqual(a, b []string) bool {
	if len(a) != len(b) || len(a) == 0 {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func checkExplicitModelGate(args map[string]any, modelArg, kind string, catalog []MediaModel, humanText string) (string, bool) {
	if strings.TrimSpace(modelArg) == "" {
		return "", false
	}
	raw, ok := args[modelArg].(string)
	if !ok || strings.TrimSpace(raw) == "" {
		return "", false
	}
	argTokens := mediaModelTokens(raw)
	if len(argTokens) == 0 {
		return "", false
	}
	textClauses := mediaClauseTokens(humanText)
	for _, entry := range catalog {
		if kind != "" && entry.Kind != kind {
			continue
		}
		variants := make([][]string, 0, len(entry.DisplayNames)+1)
		variants = append(variants, mediaModelTokens(entry.ID))
		for _, name := range entry.DisplayNames {
			variants = append(variants, mediaModelTokens(name))
		}
		for _, variant := range variants {
			if len(variant) == 0 {
				continue
			}
			if mediaTokenSlicesEqual(argTokens, variant) && mediaVariantHasAffirmativeOccurrence(variant, textClauses) {
				return entry.ID, true
			}
		}
	}
	return "", false
}

func mediaCatalogOptions(catalog []MediaModel, kind string) string {
	names := make([]string, 0, len(catalog))
	for _, entry := range catalog {
		if kind != "" && entry.Kind != kind {
			continue
		}
		if len(entry.DisplayNames) > 0 {
			names = append(names, entry.DisplayNames[0])
		} else if strings.TrimSpace(entry.ID) != "" {
			names = append(names, entry.ID)
		}
	}
	return strings.Join(names, ", ")
}

func firstMediaOption(catalog []MediaModel, kind string) string {
	for _, entry := range catalog {
		if kind != "" && entry.Kind != kind {
			continue
		}
		if len(entry.DisplayNames) > 0 {
			return entry.DisplayNames[0]
		} else if strings.TrimSpace(entry.ID) != "" {
			return entry.ID
		}
	}
	return ""
}

func explicitModelRefusal(toolName, kind string, catalog []MediaModel) string {
	options := mediaCatalogOptions(catalog, kind)
	example := "use o GPT Image 2.6 e gere ..."
	if first := firstMediaOption(catalog, kind); first != "" {
		example = "use o " + first + " e gere ..."
	}
	closing := ""
	if options != "" {
		switch kind {
		case MediaKindVideo:
			closing = " Cite as opções de modelos de vídeo: " + options + ". Ou peça direto com /video."
		case MediaKindImage:
			closing = " Cite as opções de modelos de imagem: " + options + ". Ou peça direto com /imagem."
		default:
			closing = " Cite as opções de modelos de imagem e vídeo: " + options + ". Ou peça direto com /imagem."
		}
	}
	return fmt.Sprintf("A ferramenta %q gera mídia pelo gateway e só roda com pedido explícito: o modelo precisa estar nomeado na mensagem do humano neste turno (por exemplo, %q). Sem o modelo nomeado, nenhum modelo de mídia é chamado e nada é gasto: descreva a imagem em SVG ou código.%s", toolName, example, closing)
}

func spendingApprovalReasonMissingError(toolName string) error {
	return fmt.Errorf("a ferramenta %q não informou o preço e o saldo para aprovação; sem preço e saldo a aprovação não pode ser pedida", toolName)
}

func isBalanceSpendingDecisionTarget(options Options, toolName string) bool {
	if options.Registry == nil || strings.TrimSpace(toolName) == "" {
		return false
	}
	tool, ok := options.Registry.Get(toolName)
	return ok && tools.IsBalanceSpendingTool(tool)
}

func balanceApprovalRefusal(toolName, model string) string {
	modelBit := ""
	if strings.TrimSpace(model) != "" {
		modelBit = fmt.Sprintf(" (modelo %q)", model)
	}
	return fmt.Sprintf("A ferramenta %q gasta saldo de mídia%s e exige aprovação humana com o preço antes de gerar. Rode no TUI para ver o preço e aprovar; `qg exec` e outros modos sem tela recusam esse gasto.", toolName, modelBit)
}

func appendHumanPrompt(humanPrompt, text string) string {
	if strings.TrimSpace(text) == "" {
		return humanPrompt
	}
	if strings.TrimSpace(humanPrompt) == "" {
		return text
	}
	return humanPrompt + "\n" + text
}

type spendingReasoner interface {
	SpendingApprovalReason(ctx context.Context, args map[string]any) (string, error)
}

func mediaModelArgOf(tool tools.Tool) string {
	if t, ok := tool.(tools.ExplicitModelTool); ok {
		return t.ExplicitModelArg()
	}
	return ""
}

func mediaModelKindOf(tool tools.Tool) string {
	if t, ok := tool.(tools.MediaKindTool); ok {
		return t.MediaKind()
	}
	return ""
}

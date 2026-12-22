package controlplane

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
)

// O que o dono lê é o que o agente recebe: nada que não apareça, numa linha só.
func TestTextoDaSugestao(t *testing.T) {
	for name, c := range map[string]struct{ text, want string }{
		"simples":               {"roda os testes", "roda os testes"},
		"pontas e repetidos":    {"  roda \t os  testes \n", "roda os testes"},
		"quebras":               {"um\ndois\r\ntrês\n\nquatro", "um dois três quatro"},
		"espaço sem quebra":     {"um\u00a0dois\u3000três", "um dois três"},
		"começo com barra":      {"/clear", "/clear"},
		"começo com exclamação": {"!rm -rf .", "!rm -rf ."},
		"nome de tecla":         {"Enter", "Enter"},
		"fim com ponto e vírgula": {
			`a; b\;`, `a; b\;`,
		},
		"árabe":              {"شغّل الاختبارات", "شغّل الاختبارات"},
		"acento separado":    {"cafe\u0301", "cafe\u0301"},
		"emoji colorido":     {"pronto ❤\ufe0f 🎉", "pronto ❤\ufe0f 🎉"},
		"símbolos coloridos": {"☀\ufe0f ↔\ufe0f ©\ufe0f ‼\ufe0f", "☀\ufe0f ↔\ufe0f ©\ufe0f ‼\ufe0f"},
		"2.000 caracteres":   {strings.Repeat("é", 2000), strings.Repeat("é", 2000)},
		"vazio":              {"", ""},
		"só espaços":         {" \n\t\u00a0", ""},
		"2.001 caracteres":   {strings.Repeat("a", 2001), ""},
		"mais de 8 KiB":      {strings.Repeat("😀", 2000) + "", strings.Repeat("😀", 2000)},
		"escape":             {"a\x1b[201~b", ""},
		"nulo":               {"a\x00b", ""},
		"apagar":             {"a\x7fb", ""},
		"tabulação vertical": {"a\vb", ""},
		"próxima linha":      {"a\u0085b", ""},
		"separador de linha": {"a\u2028b", ""},
		"de parágrafo":       {"a\u2029b", ""},
		"direção":            {"a\u202eb", ""},
		"isolamento":         {"a\u2066b", ""},
		"largura zero":       {"a\u200bb", ""},
		"junção":             {"👨\u200d👩", ""},
		"hífen invisível":    {"a\u00adb", ""},
		"BOM":                {"\ufeffa", ""},
		"marca de letra":     {"a\U000e0061b", ""},
		"variação":           {"a\ufe01b", ""},
		"variação extra":     {"a\U000e0100b", ""},
		"junta grafemas":     {"a\u034fb", ""},
		"hangul inicial":     {"a\u115fb", ""},
		"hangul medial":      {"a\u1160b", ""},
		"hangul vazio":       {"a\u3164b", ""},
		"hangul estreito":    {"a\uffa0b", ""},
		"braile vazio":       {"a\u2800b", ""},
		"uso privado":        {"a\ue000b", ""},
		"não atribuído":      {"a\u0378b", ""},
		"não é caractere":    {"a\uffffb", ""},
		"UTF-8 inválido":     {"a\xffb", ""},
		"cor sem emoji":      {"rm\ufe0f x", ""},
		"cor repetida":       {"❤\ufe0f\ufe0f", ""},
		"cor no começo":      {"\ufe0fa", ""},
		"cor num espaço":     {"❤ \ufe0f", ""},
		"khmer aq":           {"a\u17b4b", ""},
		"khmer aa":           {"a\u17b5b", ""},
		"khitan":             {"a\U00016fe4b", ""},
		"nota vazia":         {"a\U0001d159b", ""},
		"cor na nota vazia":  {"\U0001d159\ufe0f", ""},
		"credencial":         {"usa glpat-abcdefghijkl", ""},
	} {
		line, digest, err := SuggestionLine("Bia", c.text)
		if c.want == "" {
			if !errors.Is(err, ErrInvalidInput) || line != "" || digest != "" {
				t.Errorf("%s: %q %v", name, line, err)
			}
			continue
		}
		sum := sha256.Sum256([]byte(line))
		if err != nil || line != "Sugestão de Bia: "+c.want || digest != hex.EncodeToString(sum[:]) {
			t.Errorf("%s: %q %v", name, line, err)
		}
	}
	if _, _, err := SuggestionLine(strings.Repeat("😀", 60), strings.Repeat("😀", 2000)); !errors.Is(err, ErrInvalidInput) {
		t.Errorf("linha de mais de 8 KiB: %v", err)
	}
}

func TestNomeDeQuemSugere(t *testing.T) {
	for name, want := range map[string]string{
		"Bia": "Bia", "": "colega", " \n ": "colega", "\u200b\u202e": "colega",
		"Bia\r\n/clear": "Bia /clear", "B\x1b[31mia": "B[31mia", "Bia\u202e": "Bia", "B\u3164ia": "Bia", "a\xffb": "ab",
		strings.Repeat("é", 80): strings.Repeat("é", 60), strings.Repeat("a", 59) + " bc": strings.Repeat("a", 59),
	} {
		if line, _, err := SuggestionLine(name, "x"); err != nil || line != "Sugestão de "+want+": x" {
			t.Errorf("%q: %q %v", name, line, err)
		}
	}
}

// Sugerir pede o nível no convite; aceitar é só do dono.
func TestQuemSugere(t *testing.T) {
	for name, want := range map[string]struct{ byTeam, byName bool }{
		"membro": {true, true}, "de fora": {true, true}, "maintainer": {true, true},
		"admin": {false, true}, "auditor": {}, "papel desconhecido": {}, "ninguém": {},
	} {
		user := people[name]
		share := SessionShare{OwnerID: "eva", UserID: user.ID, Level: ShareSuggest}
		if got := Can(user, SuggestInput, share.Resource()); got != want.byTeam {
			t.Errorf("%s, pelo time: %v", name, got)
		}
		share.ByName = true
		if got := Can(user, SuggestInput, share.Resource()); got != want.byName || got != Can(user, WatchSession, share.Resource()) {
			t.Errorf("%s, pelo nome: %v", name, got)
		}
		if Can(user, ShareSession, share.Resource()) {
			t.Errorf("%s aceita sugestões na sessão de outra pessoa", name)
		}
		if Can(people["dona"], SuggestInput, share.Resource()) && user.ID != people["dona"].ID {
			t.Errorf("outra pessoa sugere com o convite de %s", name)
		}
		share.Level = ShareWatch
		if Can(user, SuggestInput, share.Resource()) {
			t.Errorf("%s sugere só podendo ver", name)
		}
	}
}

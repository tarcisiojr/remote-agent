// Package cilog limpa o log de um job do CI antes de ele ir a um agente. O log é texto de
// quem escreveu o código, as dependências e os testes: pode ter credenciais, sequências
// de terminal e ordens escritas para enganar quem lê.
package cilog

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

var (
	// escapes são as sequências de terminal: CSI, OSC, as outras de texto e as curtas.
	escapes = regexp.MustCompile(`\x1b\[[0-?]*[ -/]*[@-~]|\x1b\][^\x07\x1b\n]*(?:\x07|\x1b\\)?|\x1b[PX^_][^\x1b\n]*(?:\x1b\\)?|\x1b[ -/]*[0-~]?|\x{9b}[0-?]*[ -/]*[@-~]`)
	// stamps são a hora com que o GitHub e o GitLab começam cada linha, e as marcas de
	// seção do GitLab.
	stamps   = regexp.MustCompile(`(?m)^\d{4}-\d\d-\d\dT[\d:.]+Z ?(?:\d\d[OE][ +]?)?`)
	sections = regexp.MustCompile(`section_(?:start|end):\d+:[\w.-]+(?:\[[^\]\n]*\])?\r?`)
)

// Clean devolve o fim do log, até limit bytes, sem sequências de terminal, caracteres que
// não se veem nem o que parece credencial. cut diz que raw já é só o fim de um log maior.
func Clean(raw []byte, limit int, cut bool) string {
	text := strings.ToValidUTF8(string(raw), "")
	if cut { // a primeira linha pode ter perdido o começo, e com ele o que a denuncia
		_, text, _ = strings.Cut(text, "\n")
	}
	text = strings.ReplaceAll(escapes.ReplaceAllString(text, ""), "\r\n", "\n")
	text = sections.ReplaceAllString(text, "")
	text = strings.ReplaceAll(text, "\r", "\n") // uma barra de progresso reescreve a linha
	text = strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && (unicode.IsControl(r) || !unicode.IsGraphic(r) || unicode.Is(unicode.Variation_Selector, r)) {
			return -1
		}
		return r
	}, text)
	text = stamps.ReplaceAllString(text, "")
	text = strings.TrimSpace(HideSecrets(text))
	if len(text) <= limit {
		return text
	}
	text = text[len(text)-limit:]
	if _, rest, ok := strings.Cut(text, "\n"); ok {
		text = rest
	}
	return strings.ToValidUTF8(text, "")
}

// varies é o que muda entre duas execuções da mesma falha: números, horas e hashes.
var varies = regexp.MustCompile(`\b(?:0x)?[0-9a-fA-F]*\d[0-9a-fA-F]*\b|\d+`)

// signLines é quantas linhas do fim entram na impressão.
const signLines = 40

// ends são onde a falha acaba: depois do último erro do GitHub e da limpeza do GitLab, o log
// é do servidor de CI, e as linhas da falha poderiam ficar de fora.
var (
	lastError = regexp.MustCompile(`(?m)^##\[error\].*$`)
	cleaning  = regexp.MustCompile(`(?m)^Cleaning up project directory`)
)

// Sign é a impressão de uma falha: a mesma para dois logs já limpos que só diferem no que
// muda a cada execução. Vazia, não há log para comparar.
func Sign(job, clean string) string {
	if all := lastError.FindAllStringIndex(clean, -1); len(all) > 0 {
		clean = clean[:all[len(all)-1][1]]
	} else if all := cleaning.FindAllStringIndex(clean, -1); len(all) > 0 {
		clean = clean[:all[len(all)-1][0]]
	}
	if clean = strings.TrimSpace(clean); clean == "" {
		return ""
	}
	lines := strings.Split(clean, "\n")
	lines = lines[max(0, len(lines)-signLines):]
	for i, line := range lines {
		lines[i] = strings.Join(strings.Fields(varies.ReplaceAllString(line, "#")), " ")
	}
	return digest(job + "\n" + strings.Join(lines, "\n"))
}

// Join é a impressão de uma falha de vários jobs, em qualquer ordem. Se falta a de um deles,
// não se sabe qual é a falha, e ela é vazia.
func Join(signs []string) string {
	if len(signs) == 0 || slices.Contains(signs, "") {
		return ""
	}
	return digest(strings.Join(slices.Sorted(slices.Values(signs)), "\n"))
}

func digest(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

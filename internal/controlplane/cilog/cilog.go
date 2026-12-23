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

	"remote-agents/internal/logging"
)

var (
	// escapes são as sequências de terminal: CSI, OSC, as outras de texto e as curtas.
	escapes = regexp.MustCompile(`\x1b\[[0-?]*[ -/]*[@-~]|\x1b\][^\x07\x1b\n]*(?:\x07|\x1b\\)?|\x1b[PX^_][^\x1b\n]*(?:\x1b\\)?|\x1b[ -/]*[0-~]?|\x{9b}[0-?]*[ -/]*[@-~]`)
	// stamps são a hora com que o GitHub e o GitLab começam cada linha, e as marcas de
	// seção do GitLab.
	stamps   = regexp.MustCompile(`(?m)^\d{4}-\d\d-\d\dT[\d:.]+Z ?(?:\d\d[OE][ +]?)?`)
	sections = regexp.MustCompile(`section_(?:start|end):\d+:[\w.-]+(?:\[[^\]\n]*\])?\r?`)
)

// secrets completam logging.Redact: aqui o texto é de fora e longo, e esconder demais
// custa menos do que mostrar uma credencial.
var secrets = []struct {
	pattern *regexp.Regexp
	safe    string
}{
	{regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY[A-Z ]*-----.*?(?:-----END [A-Z0-9 ]*PRIVATE KEY[A-Z ]*-----|\z)`), "***"},
	{regexp.MustCompile(`\beyJ[\w-]{8,}\.[\w-]{8,}(?:\.[\w-]*)?`), "***"},
	{regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`), "***"},
	{regexp.MustCompile(`\b(?:gl[a-z]{2,6}-|xox[a-z]-|npm_|pypi-|AIza|sk-|sk_live_|rk_live_|dop_v1_|hv[sb]\.|SG\.)[\w.-]{10,}`), "***"},
	{regexp.MustCompile(`(?i)\b((?:proxy-)?authorization["']?\s*[:=]\s*["']?)[^\r\n]+`), "$1***"},
	{regexp.MustCompile(`(?i)([\w.-]*(?:password|passwd|senha|secret|token|api[_-]?key|access[_-]?key|private[_-]?key|credential)[\w.-]*["']?\s*[=:]\s*)(?:"[^"\n]+"|'[^'\n]+'|[^\s"',;]+)`), "$1***"},
}

// keyEnd é o fim de uma chave cujo começo ficou fora do trecho.
var keyEnd = regexp.MustCompile(`-----END [A-Z0-9 ]*PRIVATE KEY[A-Z ]*-----`)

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
	for _, s := range secrets {
		text = s.pattern.ReplaceAllString(text, s.safe)
	}
	if at := keyEnd.FindStringIndex(text); at != nil {
		text = "***" + text[at[1]:]
	}
	text = strings.TrimSpace(logging.Redact(text))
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

// Sign é a impressão de uma falha: a mesma para dois logs já limpos que só diferem no que
// muda a cada execução.
func Sign(job, clean string) string {
	lines := strings.Split(clean, "\n")
	lines = lines[max(0, len(lines)-signLines):]
	for i, line := range lines {
		lines[i] = strings.Join(strings.Fields(varies.ReplaceAllString(line, "#")), " ")
	}
	return digest(job + "\n" + strings.Join(lines, "\n"))
}

// Join é a impressão de uma falha de vários jobs, em qualquer ordem.
func Join(signs []string) string {
	return digest(strings.Join(slices.Sorted(slices.Values(signs)), "\n"))
}

func digest(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

package authorship

import (
	"html"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// Este arquivo tira do texto do agente o que esconderia o rodapé que vem depois
// dele (um comentário HTML ou um bloco que não fecha) ou se passaria por ele. É
// um filtro do que se conhece, não uma garantia: letras parecidas de outro
// alfabeto, por exemplo, passam.

// zeroWidth, depois de "<", faz a tag aparecer como texto. Não aparece na página.
const zeroWidth = "\u200b"

var (
	// harmless são o que segue como HTML: não muda nada fora de si, e o
	// <details> que ficar aberto é fechado no fim.
	harmless = regexp.MustCompile(`^<(?:br ?/?|/?details|details open|/?summary|(?:https?://|mailto:)[^\s<>` + "`" + `]*)>`)
	markup   = regexp.MustCompile(`<[A-Za-z/!?]`)
	fence    = regexp.MustCompile("^( {0,3})(`{3,}|~{3,})(.*)$")
	// image não guarda nada dentro de si, desde que as aspas fechem.
	image = regexp.MustCompile(`^<(?:img|hr)(?:\s+[A-Za-z-]+(?:="[^"<>` + "`" + `]*")?)*\s*/?>`)
	// generic é um tipo de código escrito sem crases, como List<String>.
	generic  = regexp.MustCompile(`^<[A-Za-z]\w*[\w.,?\[\] <]*>`)
	word     = regexp.MustCompile(`\w+`)
	listItem = regexp.MustCompile(`^ {0,3}(?:[-*+]|\d{1,9}[.)]|\[\^)`)
	open     = regexp.MustCompile(`<details(?: open)?>`)
	imitated = regexp.MustCompile(`(?i)^agente ?:.*(assistido|aut[oô]nomo)`)
	backtick = regexp.MustCompile("`+")
)

// elements são os nomes que o navegador conhece. Os outros, como o String de
// List<String>, não mudam o que vem depois.
var elements = strings.Fields(`a abbr acronym address applet area article aside audio b base basefont bdi bdo
	bgsound big blink blockquote body br button canvas caption center cite code col colgroup command content data
	datalist dd del details dfn dialog dir div dl dt element em embed fencedframe fieldset figcaption figure font
	footer form frame frameset h1 h2 h3 h4 h5 h6 head header hgroup hr html i iframe image img input ins isindex
	kbd keygen label legend li link listing main map mark marquee math menu menuitem meta meter multicol nav nextid
	nobr noembed noframes noscript object ol optgroup option output p param picture plaintext portal pre progress q
	rb rp rt rtc ruby s samp script search section select selectedcontent shadow slot small source spacer span
	strike strong style sub summary sup svg table tbody td template textarea tfoot th thead time title tr track tt
	u ul var video wbr xmp`)

// hiding são os atributos que, mesmo sem valor, escondem um elemento qualquer.
var hiding = []string{"hidden", "popover", "inert"}

// safe diz se o "<" que começa o texto pode ficar como está.
func safe(tag string) bool {
	if harmless.MatchString(tag) || image.MatchString(tag) {
		return true
	}
	words := word.FindAllString(generic.FindString(tag), -1)
	return len(words) > 0 && !slices.ContainsFunc(words, func(w string) bool {
		w = strings.ToLower(w)
		return slices.Contains(elements, w) || slices.Contains(hiding, w)
	})
}

// guard devolve o texto sem o que atrapalharia o rodapé. Blocos de código bem
// formados ficam como estão.
func guard(text string) string {
	// No Markdown, um "\r" sozinho também quebra a linha.
	lines := strings.Split(strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(text), "\n")
	var out []string
	pending := 0 // <details> abertos
	for i := 0; i < len(lines); {
		if end := codeBlock(lines[i:]); end > 0 {
			// Colada a um HTML, a cerca seria texto: a linha vazia a separa dele.
			if n := len(out); n > 0 && strings.TrimSpace(out[n-1]) != "" && slices.ContainsFunc(lastBlock(out), func(l string) bool { return strings.Contains(l, "<") }) {
				out = append(out, "")
			}
			for _, line := range lines[i : i+end] {
				// Numa lista, a cerca recuada pode estar fechando outra, e não abrindo.
				if strings.HasPrefix(lines[i], " ") {
					line = neutral(line, false)
				}
				out = append(out, line)
			}
			i += end
			continue
		}
		if strings.TrimSpace(lines[i]) == "" {
			out = append(out, lines[i])
			i++
			continue
		}
		end := i + 1
		for end < len(lines) && strings.TrimSpace(lines[end]) != "" && codeBlock(lines[end:]) == 0 {
			end++
		}
		if indentedCode(lines[:i], lines[i:end]) {
			out = append(out, lines[i:end]...)
			i = end
			continue
		}
		for _, line := range paragraph(lines[i:end]) {
			// No começo da linha, a tag nunca é código; no meio, pode ser.
			if strings.HasPrefix(line, "</details>") {
				pending = max(0, pending-1)
			}
			pending += len(open.FindAllString(line, -1))
			out = append(out, line)
		}
		i = end
	}
	// O recuo da primeira linha fica: sem ele, um código viraria HTML.
	for len(out) > 0 && strings.TrimSpace(out[0]) == "" {
		out = out[1:]
	}
	text = strings.TrimRight(strings.Join(out, "\n"), " \t\n")
	if pending > 0 {
		text += "\n\n" + strings.Repeat("</details>", pending)
	}
	return text
}

// lastBlock são as linhas desde a última vazia.
func lastBlock(lines []string) []string {
	start := len(lines)
	for start > 0 && strings.TrimSpace(lines[start-1]) != "" {
		start--
	}
	return lines[start:]
}

// codeBlock diz quantas linhas tem o bloco de código que começa na primeira; 0
// se ali não começa um ou se ele não fecha. Um recuado pode estar numa lista,
// que acaba na primeira linha menos recuada: aí ele também não conta.
func codeBlock(lines []string) int {
	m := fence.FindStringSubmatch(lines[0])
	if m == nil || m[2][0] == '`' && strings.Contains(m[3], "`") {
		return 0
	}
	indent, mark := m[1], m[2]
	for i, line := range lines[1:] {
		if strings.TrimSpace(line) != "" && !strings.HasPrefix(line, indent) {
			return 0
		}
		if c := fence.FindStringSubmatch(line); c != nil && c[2][0] == mark[0] && len(c[2]) >= len(mark) && strings.TrimSpace(c[3]) == "" {
			return i + 2
		}
	}
	return 0
}

// indentedCode diz se as linhas seguidas são código por recuo. Numa lista ou numa
// nota de rodapé, o mesmo recuo é texto comum.
func indentedCode(before, lines []string) bool {
	for _, line := range lines {
		if !strings.HasPrefix(line, "    ") && !strings.HasPrefix(line, "\t") {
			return false
		}
	}
	if len(before) > 0 && strings.TrimSpace(before[len(before)-1]) != "" {
		return false // continua o parágrafo
	}
	for i := len(before) - 1; i >= 0; i-- {
		if line := before[i]; strings.TrimSpace(line) != "" && !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "\t") {
			return !slices.ContainsFunc(lastBlock(before[:i+1]), listItem.MatchString)
		}
	}
	return !slices.ContainsFunc(before, listItem.MatchString)
}

// paragraph trata linhas seguidas, fora de um bloco de código.
func paragraph(lines []string) []string {
	keepCode := simpleCode(lines)
	var out []string
	for _, line := range lines {
		if imitation(line) {
			continue
		}
		if fence.MatchString(line) { // uma cerca que não fecha
			line = zeroWidth + strings.TrimLeft(line, " ")
		}
		out = append(out, neutral(line, keepCode))
	}
	return out
}

// imitation reconhece uma linha com a cara do rodapé, sob qualquer formatação.
func imitation(line string) bool {
	var plain strings.Builder
	for _, r := range html.UnescapeString(line) {
		if unicode.IsLetter(r) || r == ':' || r == ' ' {
			plain.WriteRune(r)
		}
	}
	return imitated.MatchString(strings.Join(strings.Fields(plain.String()), " "))
}

// simpleCode diz se os trechos `assim` do parágrafo podem ser lidos linha a
// linha sem errar onde começam: sem HTML nem crase escapada, e todos fechados
// na mesma linha.
func simpleCode(lines []string) bool {
	for _, line := range lines {
		rest := line
		for _, span := range spans(line) {
			if strings.Contains(line[span[0]:span[1]], "|") { // numa tabela, a célula acaba ali
				return false
			}
			rest = strings.Replace(rest, line[span[0]:span[1]], "", 1)
		}
		if strings.Contains(rest, "`") || strings.Contains(line, "\\`") {
			return false
		}
		for _, at := range markup.FindAllStringIndex(rest, -1) {
			if safe(rest[at[0]:]) {
				return false
			}
		}
	}
	return true
}

// spans acha os trechos de código da linha: crases fechadas por outras tantas.
func spans(line string) [][2]int {
	var out [][2]int
	runs := backtick.FindAllStringIndex(line, -1)
	for i := 0; i < len(runs); i++ {
		for j := i + 1; j < len(runs); j++ {
			if runs[j][1]-runs[j][0] == runs[i][1]-runs[i][0] {
				out = append(out, [2]int{runs[i][0], runs[j][1]})
				i = j
				break
			}
		}
	}
	return out
}

// neutral deixa como texto o HTML da linha que poderia afetar o que vem depois.
func neutral(line string, keepCode bool) string {
	var code [][2]int
	if keepCode {
		code = spans(line)
	}
	var out strings.Builder
	last := 0
	for _, at := range markup.FindAllStringIndex(line, -1) {
		inCode := slices.ContainsFunc(code, func(s [2]int) bool { return at[0] > s[0] && at[0] < s[1] })
		if inCode || safe(line[at[0]:]) {
			continue
		}
		out.WriteString(line[last:at[0]+1] + zeroWidth)
		last = at[0] + 1
	}
	return out.String() + line[last:]
}

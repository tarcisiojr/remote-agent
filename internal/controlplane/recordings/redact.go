package recordings

import (
	"encoding/base64"
	"encoding/json"
	"net/url"
	"slices"
	"strings"
	"unicode"

	cp "remote-agents/internal/controlplane"
)

// Este arquivo apaga os segredos antes de gravar. Compara só as letras que se veem, sem
// espaços, cores nem quebras de linha: acha o valor que chegou em dois pedaços, com uma cor
// no meio ou quebrado pela largura da tela. O que pode ser o começo de um valor espera na
// memória, sem ir para o banco, e sai com a hora em que chegou.

const (
	// maxPattern é o maior trecho procurado inteiro. Um valor maior é procurado em partes.
	maxPattern = 1024
	// minPattern é o menor: um trecho mais curto apagaria palavras comuns.
	minPattern = 4
	// minLine é a menor linha procurada sozinha, num valor de várias.
	minLine = 16
	// maxBetween é quanto se espera, entre as letras, por uma que continue o valor.
	maxBetween = 4096
	// maxKeyLetters é até onde vai uma chave privada que não disse onde acaba.
	maxKeyLetters = 16 << 10
	// hiddenLetter toma o lugar de cada letra apagada: a tela não se desalinha.
	hiddenLetter = '*'
)

// tokenStarts são os começos dos tokens de serviços conhecidos. O começo fica, e o resto se
// apaga.
var tokenStarts = []string{
	cp.APITokenPrefix, cp.DirectoryTokenPrefix, "whsec_", "ghp_", "gho_", "ghu_", "ghs_", "ghr_", "github_pat_", "glpat-", "glrt-", "gldt-", "glptt-", "gloas-",
	"xoxa-", "xoxb-", "xoxe-", "xoxp-", "xoxr-", "xoxs-", "xapp-", "sk-ant-", "sk-proj-", "sk_live_", "rk_live_", "npm_", "pypi-", "AKIA", "ASIA", "AIza", "eyJ",
	"dop_v1_", "hvs.", "hvb.", "ya29.",
}

// keyStart é onde começa o conteúdo de uma chave privada, sem os espaços.
const keyStart = "PRIVATEKEY-----"

// hiding é o que se apaga além dos valores conhecidos, até algo que o encerre.
type hiding uint8

const (
	nothing hiding = iota
	// restOfToken vai até o que não é de um token.
	restOfToken
	// restOfWord vai até o espaço ou o fim da linha: o valor de uma atribuição.
	restOfWord
	// restOfKey vai até o traço que fecha a chave.
	restOfKey
)

// node é um passo do autômato que procura todos os valores de uma vez (Aho-Corasick).
type node struct {
	next map[rune]*node
	fail *node
	// depth é quantas letras levam até aqui, e found, o tamanho do maior valor que acaba
	// aqui.
	depth, found int
	// then é o que apagar depois do valor que acaba aqui, em vez dele.
	then hiding
}

// held é um token à espera, com o que se decidiu dele.
type held struct {
	token
	hide bool
	// starts diz que antes desta letra não havia outra de uma palavra ou token.
	starts bool
}

// redactor apaga os segredos do que passa por ele.
type redactor struct {
	emit   func(token)
	values map[string]bool
	root   *node

	at      *node
	queue   []held
	letters int // quantas da fila são letras
	hiding  hiding
	hidden  int    // quantas letras restOfKey já apagou
	word    []rune // o nome que pode vir antes de um "="
	last    rune   // a última letra; zero depois de um espaço ou de o cursor andar
}

func newRedactor(emit func(token)) *redactor {
	r := &redactor{emit: emit, values: map[string]bool{}}
	r.build()
	return r
}

// learn passa a apagar também estes valores. Os que já se conhecem ficam: a pessoa pode
// trocar um segredo que a sandbox ainda mostra.
func (r *redactor) learn(values []string) {
	before := len(r.values)
	for _, value := range values {
		for _, form := range forms(value) {
			r.values[form] = true
		}
	}
	if len(r.values) == before {
		return
	}
	r.build()
	// O que espera pode ser o começo de um dos valores novos.
	waiting := r.queue
	r.queue, r.letters, r.at = nil, 0, r.root
	for _, h := range waiting {
		r.push(h)
	}
}

// forms são os jeitos em que o valor costuma aparecer, já sem o que não é letra.
func forms(value string) []string {
	quoted, _ := json.Marshal(value) // um texto sempre vira JSON
	texts := []string{value, strings.Trim(string(quoted), `"`), url.QueryEscape(value), url.PathEscape(value),
		base64.StdEncoding.EncodeToString([]byte(value)), base64.URLEncoding.EncodeToString([]byte(value))}
	if lines := strings.Split(value, "\n"); len(lines) > 1 {
		for _, line := range lines {
			if len(strings.TrimSpace(line)) >= minLine {
				texts = append(texts, line)
			}
		}
	}
	var out []string
	for _, text := range texts {
		letters := []rune(strings.Map(func(r rune) rune {
			if unicode.IsSpace(r) || unicode.IsControl(r) {
				return -1
			}
			return r
		}, strings.ToValidUTF8(text, "")))
		for part := range slices.Chunk(letters, maxPattern) {
			if len(part) >= minPattern {
				out = append(out, string(part))
			}
		}
	}
	return out
}

func (r *redactor) build() {
	r.root = &node{next: map[rune]*node{}}
	add := func(text string, then hiding) {
		n := r.root
		for _, c := range text {
			if n.next[c] == nil {
				n.next[c] = &node{next: map[rune]*node{}, depth: n.depth + 1}
			}
			n = n.next[c]
		}
		if then == nothing {
			n.found = n.depth
		} else {
			n.then = then
		}
	}
	for value := range r.values {
		add(value, nothing)
	}
	for _, start := range tokenStarts {
		add(start, restOfToken)
	}
	add(keyStart, restOfKey)
	for level := []*node{r.root}; len(level) > 0; {
		var below []*node
		for _, n := range level {
			for c, child := range n.next {
				child.fail = r.root
				if n != r.root {
					child.fail = step(r.root, n.fail, c)
				}
				child.found = max(child.found, child.fail.found)
				if child.then == nothing {
					child.then = child.fail.then
				}
				below = append(below, child)
			}
		}
		level = below
	}
	r.at = r.root
}

// step é para onde a letra leva.
func step(root, n *node, c rune) *node {
	for {
		if to := n.next[c]; to != nil {
			return to
		}
		if n == root {
			return root
		}
		n = n.fail
	}
}

func wordLetter(c rune) bool {
	return c == '_' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9'
}

func tokenLetter(c rune) bool { return wordLetter(c) || strings.ContainsRune("-./+=", c) }

// write recebe o próximo token.
func (r *redactor) write(t token) {
	h := held{token: t}
	if t.kind != letter {
		if t.kind != style {
			r.last, r.word = 0, r.word[:0]
			if r.hiding != restOfKey {
				r.hiding = nothing
			}
		}
		r.push(h)
		return
	}
	h.starts = !wordLetter(r.last)
	switch r.hiding {
	case restOfToken:
		h.hide = tokenLetter(t.r)
	case restOfWord:
		h.hide = true
	case restOfKey:
		r.hidden++
		h.hide = t.r != '-' && r.hidden <= maxKeyLetters
	}
	if !h.hide {
		r.hiding = nothing
	}
	r.last = t.r
	switch {
	case wordLetter(t.r):
		if r.word = append(r.word, t.r); len(r.word) > 64 {
			r.word = r.word[1:]
		}
	case t.r == '=' && r.hiding == nothing && cp.SecretName(string(r.word)):
		r.hiding, r.word = restOfWord, r.word[:0]
	default:
		r.word = r.word[:0]
	}
	r.push(h)
}

// push põe o token na fila, procura os valores e solta o que não pode mais ser de nenhum.
func (r *redactor) push(h held) {
	r.queue = append(r.queue, h)
	if h.kind == letter {
		r.letters++
		r.at = step(r.root, r.at, h.r)
		r.hideLast(r.at.found)
		if then := r.at.then; then != nothing && r.hiding == nothing && (then == restOfKey || r.startsAt(r.at)) {
			r.hiding, r.hidden = then, 0
		}
	}
	if len(r.queue)-r.letters > maxBetween {
		r.giveUp()
		return
	}
	r.release(r.at.depth)
}

// startsAt diz se o começo de token que acaba de casar está no começo de uma palavra:
// "sk-ant-" dentro de outra não é um token.
func (r *redactor) startsAt(n *node) bool {
	for n.fail != nil && n.fail.then != nothing { // o nó pode só terminar com o começo de token
		n = n.fail
	}
	left := n.depth
	for i := len(r.queue) - 1; i >= 0; i-- {
		if r.queue[i].kind == letter {
			if left--; left == 0 {
				return r.queue[i].starts
			}
		}
	}
	return false
}

// hideLast apaga as últimas n letras da fila.
func (r *redactor) hideLast(n int) {
	for i := len(r.queue) - 1; i >= 0 && n > 0; i-- {
		if r.queue[i].kind == letter {
			r.queue[i].hide = true
			n--
		}
	}
}

// release solta o começo da fila até sobrarem keep letras.
func (r *redactor) release(keep int) {
	i := 0
	for ; i < len(r.queue) && (r.letters > keep || r.queue[i].kind != letter); i++ {
		h := r.queue[i]
		if h.kind == letter {
			r.letters--
			if h.hide {
				h.r = hiddenLetter
			}
		}
		r.emit(h.token)
	}
	r.queue = r.queue[:copy(r.queue, r.queue[i:])]
}

// giveUp solta tudo o que espera. O que já parecia o começo de um valor sai apagado: é
// melhor perder uma palavra do que gravar parte de um segredo.
func (r *redactor) giveUp() {
	if r.letters >= minPattern {
		r.hideLast(r.letters)
	}
	r.release(0)
	r.at = r.root
}

// reset solta o que espera, porque a tela vai recomeçar ou a gravação acabou.
func (r *redactor) reset() {
	r.giveUp()
	r.hiding, r.hidden, r.last, r.word = nothing, 0, 0, r.word[:0]
}

package recordings

import (
	"strings"

	cp "remote-agents/internal/controlplane"
)

// Este arquivo apaga os segredos antes de gravar. Compara só as letras que se veem, sem
// espaços, cores nem quebras de linha: acha o valor que chegou em dois pedaços, com uma cor
// no meio ou quebrado pela largura da tela. O que pode ser o começo de um valor espera na
// memória, sem ir para o banco, e sai com a hora em que chegou.

const (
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
	// restOfToken vai até o que não é de um token. Uma quebra de linha não o encerra: ver
	// line.go.
	restOfToken
	// restOfWord vai até o espaço ou o fim da linha: o valor de uma atribuição.
	restOfWord
	// restOfKey vai até o traço que fecha a chave.
	restOfKey
)

// held é um token à espera, com o que se decidiu dele.
type held struct {
	token
	hide bool
	// starts diz que antes desta letra não havia outra de uma palavra ou token.
	starts bool
}

// redactor apaga os segredos do que passa por ele.
type redactor struct {
	emit  func(token)
	index *index

	at uint32 // onde o autômato está
	// recent são as últimas letras. after conta as que vieram depois de um trecho de um valor
	// que continua: até outra janela, elas ainda podem ser dele. Negativo, não há um.
	recent  roll
	after   int
	queue   []held
	letters int // quantas da fila são letras

	hiding hiding
	hidden int // quantas letras restOfKey já apagou
	line   line
	word   []rune // o nome que pode vir antes de um "="
	last   rune   // a última letra; zero depois de um espaço ou de o cursor andar
}

func newRedactor(emit func(token)) *redactor {
	return &redactor{emit: emit, index: noValues, after: -1}
}

// use troca o que se procura.
func (r *redactor) use(x *index) {
	if r.index == x {
		return
	}
	r.index = x
	// O que espera pode ser o começo de um dos valores novos.
	waiting := r.queue
	r.queue, r.letters, r.at, r.recent = nil, 0, 0, roll{}
	if r.after >= 0 {
		r.after = 0
	}
	for _, h := range waiting {
		r.push(h)
	}
}

func wordLetter(c rune) bool {
	return c == '_' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9'
}

func tokenLetter(c rune) bool { return wordLetter(c) || strings.ContainsRune("-./+=", c) }

// write recebe o próximo token.
func (r *redactor) write(t token) {
	h := held{token: t}
	switch t.kind {
	case letter:
		r.letter(&h)
	case space:
		r.last, r.word = 0, r.word[:0]
		// Depois de uma quebra, é o recuo da linha: o que se apagava pode continuar.
		if r.hiding != restOfKey && !r.line.broken {
			r.hiding = nothing
		}
		r.line.space(t.r)
	case move, resize:
		r.last = 0
		if !r.line.full() {
			r.word = r.word[:0]
		}
		if r.line.move(t) && r.hiding != restOfKey {
			r.hiding = nothing
		}
	}
	r.push(h)
}

func (r *redactor) letter(h *held) {
	c := h.r
	h.starts = !wordLetter(r.last)
	broken, whole := r.line.letter()
	switch r.hiding {
	case restOfToken:
		h.hide = tokenLetter(c)
	case restOfWord:
		h.hide = !broken || whole || tokenLetter(c)
	case restOfKey:
		r.hidden++
		h.hide = c != '-' && r.hidden <= maxKeyLetters
	}
	if !h.hide {
		r.hiding = nothing
	}
	r.last = c
	switch {
	case wordLetter(c):
		if r.word = append(r.word, c); len(r.word) > 64 {
			r.word = r.word[1:]
		}
	case c == '=' && r.hiding == nothing && cp.SecretName(string(r.word)):
		r.hide(restOfWord)
		r.word = r.word[:0]
	default:
		r.word = r.word[:0]
	}
}

// hide passa a apagar o que vem.
func (r *redactor) hide(what hiding) {
	r.hiding, r.hidden = what, 0
	r.line.begin()
}

// push põe o token na fila, procura os valores e solta o que não pode mais ser de nenhum.
func (r *redactor) push(h held) {
	r.queue = append(r.queue, h)
	if h.kind == letter {
		r.letters++
		r.at = r.index.step(r.at, h.r)
		n := r.index.nodes[r.at]
		r.hideLast(int(n.found))
		r.recent.add(h.r)
		if r.after >= 0 {
			r.after++
		}
		hit, more := r.index.block(r.recent.print)
		if hit {
			r.hideLast(window)
		}
		switch {
		case more || n.more:
			r.after = 0
		case r.after >= window:
			r.after = -1
		}
		if n.then != nothing && r.hiding == nothing && (n.then == restOfKey || r.startsAt(r.at)) {
			r.hide(n.then)
		}
	}
	if len(r.queue)-r.letters > maxBetween {
		r.giveUp()
		return
	}
	r.release(r.waiting())
}

// waiting é quantas das últimas letras ainda podem ser de um valor.
func (r *redactor) waiting() int { return max(int(r.index.nodes[r.at].depth), r.after) }

// startsAt diz se o começo de token que acaba de casar está no começo de uma palavra:
// "sk-ant-" dentro de outra não é um token.
func (r *redactor) startsAt(at uint32) bool {
	n := r.index.nodes[at]
	for r.index.nodes[n.fail].then != nothing { // o nó pode só terminar com o começo de token
		n = r.index.nodes[n.fail]
	}
	left := int(n.depth)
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
	r.at, r.after = 0, -1
}

// reset solta o que espera, porque a tela vai recomeçar ou a gravação acabou.
func (r *redactor) reset() {
	r.giveUp()
	r.hiding, r.hidden, r.last, r.word, r.line = nothing, 0, 0, r.word[:0], line{width: r.line.width}
}

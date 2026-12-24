package recordings

import (
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Este arquivo lê a saída como um terminal e deixa passar só o que desenha: texto, cor,
// movimento do cursor e apagar. A sandbox é hostil, e a gravação baixada se abre num
// terminal de verdade: título, link, área de transferência, consulta e mouse não entram.

// kind é o que um token faz na tela.
type kind uint8

const (
	letter kind = iota // uma letra que se vê
	space              // espaço ou tabulação
	style              // cor, apagar e o que mais não anda com o cursor
	move               // quebra de linha e cursor
	resize             // a tela mudou de tamanho: text é "COLUNASxLINHAS"
)

// token é um pedaço da saída, com o instante em que chegou.
type token struct {
	kind kind
	r    rune   // com letter e space
	text string // com os outros
	at   time.Duration
}

// Limites de uma sequência. Nenhum programa comum chega a eles.
const (
	maxSequence = 128
	maxNumber   = 9999
)

// parser separa a saída em tokens. Guarda o que ficou no meio entre dois pedaços.
type parser struct {
	state   func(p *parser, b byte)
	seq     []byte // a sequência, sem o ESC [
	partial []byte // uma letra de vários bytes, incompleta
	at      time.Duration
	emit    func(token)
}

func newParser(emit func(token)) *parser { return &parser{state: ground, emit: emit} }

// write lê um pedaço que chegou em at.
func (p *parser) write(data []byte, at time.Duration) {
	p.at = at
	for _, b := range data {
		p.state(p, b)
	}
}

// reset esquece o que ficou no meio: a conexão mudou, e a tela vem inteira de novo.
func (p *parser) reset() { p.state, p.seq, p.partial = ground, nil, nil }

const esc = 0x1b

func ground(p *parser, b byte) {
	if len(p.partial) > 0 || b >= utf8.RuneSelf {
		p.multibyte(b)
		return
	}
	switch {
	case b == esc:
		p.state = escape
	case b == ' ' || b == '\t':
		p.emit(token{kind: space, r: rune(b), at: p.at})
	case b == '\n' || b == '\r' || b == '\b':
		p.emit(token{kind: move, text: string(rune(b)), at: p.at})
	case b == 0x0e || b == 0x0f: // troca o conjunto de letras, das molduras
		p.emit(token{kind: style, text: string(rune(b)), at: p.at})
	case b > ' ' && b < 0x7f:
		p.emit(token{kind: letter, r: rune(b), at: p.at})
	}
}

// multibyte junta os bytes de uma letra. O que não é UTF-8 some.
func (p *parser) multibyte(b byte) {
	if len(p.partial) > 0 && utf8.RuneStart(b) { // a de antes ficou incompleta
		p.partial = p.partial[:0]
		if b < utf8.RuneSelf {
			ground(p, b)
			return
		}
	}
	p.partial = append(p.partial, b)
	if !utf8.FullRune(p.partial) {
		return
	}
	r, size := utf8.DecodeRune(p.partial)
	p.partial = p.partial[:0]
	if r == utf8.RuneError && size <= 1 {
		return
	}
	switch {
	case unicode.IsSpace(r) && r != 0x85:
		p.emit(token{kind: space, r: ' ', at: p.at})
	case r == 0x200d || unicode.IsGraphic(r) && !unicode.Is(unicode.Cf, r): // o que junta emojis fica
		p.emit(token{kind: letter, r: r, at: p.at})
	}
}

func escape(p *parser, b byte) {
	p.state = ground
	switch b {
	case esc:
		p.state = escape
	case '[':
		p.seq, p.state = p.seq[:0], control
	case ']', 'P', 'X', '^', '_': // título, link, área de transferência e o que é do programa
		p.state = hidden
	case '(', ')':
		p.seq, p.state = append(p.seq[:0], b), charset
	case '7', '8', 'M', 'D', 'E', 'c':
		p.emit(token{kind: move, text: "\x1b" + string(rune(b)), at: p.at})
	case ' ', '#', '%', '*', '+', '-', '.', '/':
		p.state = ignoreOne
	}
}

func ignoreOne(p *parser, _ byte) { p.state = ground }

func charset(p *parser, b byte) {
	p.state = ground
	if b == '0' || b == 'B' {
		p.emit(token{kind: style, text: "\x1b" + string(rune(p.seq[0])) + string(rune(b)), at: p.at})
	}
}

// hidden joga fora até o fim da sequência: BEL, ou ESC, que também começa a próxima.
func hidden(p *parser, b byte) {
	switch b {
	case 0x07, 0x18, 0x1a:
		p.state = ground
	case esc:
		p.state = endOfHidden
	}
}

func endOfHidden(p *parser, b byte) {
	if b == '\\' {
		p.state = ground
		return
	}
	escape(p, b)
}

// control junta uma sequência ESC [ até a letra que a termina.
func control(p *parser, b byte) {
	switch {
	case b == esc:
		p.state = escape
	case b == 0x18 || b == 0x1a:
		p.state = ground
	case b >= 0x40 && b <= 0x7e:
		p.state = ground
		if len(p.seq) <= maxSequence {
			p.control(string(p.seq), b)
		}
	case b >= 0x20 && b < 0x40 && len(p.seq) <= maxSequence:
		p.seq = append(p.seq, b)
	}
}

// screenModes são os modos ESC [ ? n h e l que só mudam o desenho: a origem, a quebra de
// linha, o cursor e a tela alternativa.
var screenModes = map[string]bool{"6": true, "7": true, "12": true, "25": true, "47": true, "1047": true, "1048": true, "1049": true}

// control deixa passar a sequência que só desenha.
func (p *parser) control(params string, final byte) {
	private := strings.HasPrefix(params, "?")
	body := strings.TrimPrefix(params, "?")
	for n := range strings.FieldsFuncSeq(body, func(r rune) bool { return r == ';' || r == ':' }) {
		if v, err := strconv.Atoi(n); err != nil || v > maxNumber { // outro prefixo, ou um número que ninguém usa
			return
		}
	}
	t := token{kind: move, text: "\x1b[" + params + string(rune(final)), at: p.at}
	switch {
	case final == 'm' && !private:
		t.kind = style
	case (final == 'h' || final == 'l') && (body == "12" || body == "25") && private: // só o cursor
		t.kind = style
	case (final == 'h' || final == 'l') && private:
		for mode := range strings.SplitSeq(body, ";") {
			if !screenModes[mode] {
				return
			}
		}
	case (final == 'h' || final == 'l') && body == "4":
	case final == 'J' || final == 'K' || final == 'X' && !private:
		t.kind = style // o tmux apaga o resto da linha entre duas letras dela
	case !private && strings.IndexByte("ABCDEFGHIJKLMPSTXZ@`abdefrsu", final) >= 0:
	default:
		return
	}
	p.emit(t)
}

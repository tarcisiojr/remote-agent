package recordings

import (
	"strconv"
	"strings"
)

// Este arquivo acompanha as linhas da tela, para um token quebrado em várias ser apagado
// inteiro. A quebra pode vir do programa ou do tmux, com o cursor indo para a linha de baixo
// (os casos reais estão em TestTokenQuebradoPeloTmux). Na dúvida, apaga a mais: a palavra que
// começa a linha seguinte à de um token some junto.

// line é onde o cursor está e como o que se apaga foi quebrado.
type line struct {
	width, col int
	// broken diz que houve uma quebra e ainda não veio uma letra, e whole, que a linha de
	// antes foi até a margem: o que vem é a continuação dela.
	broken, whole bool
	// breaks conta as quebras do que se apaga; part e before são as letras desta linha e da
	// anterior.
	breaks, part, before int
}

// begin começa a contar para o que se passa a apagar.
func (l *line) begin() { l.breaks, l.part, l.before, l.broken, l.whole = 0, 0, 0, false, false }

// full diz que o cursor chegou à margem direita.
func (l *line) full() bool { return l.width > 0 && l.col >= l.width }

// letter anota uma letra. Diz se ela é a primeira depois de uma quebra, e se a linha de antes
// foi até a margem.
func (l *line) letter() (broken, whole bool) {
	if l.full() { // o terminal quebrou sozinho
		l.col = 0
	}
	l.col++
	l.part++
	broken, whole = l.broken, l.whole
	l.broken = false
	return broken, whole
}

func (l *line) space(r rune) {
	if l.full() {
		l.col = 0
	}
	if l.col++; r == '\t' {
		l.col = (l.col + 7) / 8 * 8
	}
}

// move anota que o cursor andou ou a tela mudou de tamanho. Diz se o que se apagava acabou
// ali.
//
// Um token quebrado enche as linhas do meio, então a partir da segunda quebra só continua o
// que chegou à margem ou não encolheu: uma lista de nomes embaixo de um token fica.
func (l *line) move(t token) (over bool) {
	whole := l.full()
	l.follow(t)
	if l.broken { // uma quebra são várias sequências: ESC[24;1H e \n
		return false
	}
	over = l.breaks > 0 && !whole && l.part < l.before
	l.broken, l.whole = true, whole
	l.breaks, l.before, l.part = l.breaks+1, l.part, 0
	return over
}

// follow põe o cursor na coluna nova. A que não se conhece fica como a primeira: só deixa de
// perceber a margem.
func (l *line) follow(t token) {
	if t.kind == resize {
		cols, _, _ := strings.Cut(t.text, "x")
		l.width, _ = strconv.Atoi(cols)
		l.col = 0
		return
	}
	switch params, sequence := strings.CutPrefix(t.text, "\x1b["); {
	case t.text == "\n":
	case !sequence:
		l.col = 0
	default:
		final := params[len(params)-1]
		first, second, _ := strings.Cut(params[:len(params)-1], ";")
		col := 0
		switch final {
		case 'H', 'f':
			col, _ = strconv.Atoi(second)
		case 'G', '`':
			col, _ = strconv.Atoi(first)
		case 'C', 'a':
			n, _ := strconv.Atoi(first)
			col = l.col + max(n, 1) + 1
		}
		l.col = max(col-1, 0)
	}
}

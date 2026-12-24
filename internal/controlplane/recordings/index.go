package recordings

import (
	"maps"
	"slices"
	"strings"
	"unicode/utf8"
)

// Este arquivo procura todos os valores conhecidos de uma vez, letra por letra, sem guardar
// os valores. Uma pessoa pode ter mais de 1 MB deles, e um control plane grava várias ao
// mesmo tempo: a memória é o que manda aqui.
//
// O começo de cada valor, até window letras, está num autômato (Aho-Corasick), que diz também
// quanto do que chegou por último pode ser o começo de um. O resto está só como a impressão
// de cada trecho de window letras: 8 bytes por trecho. Uma impressão igual por acaso apagaria
// letras à toa, e nunca deixaria um segredo passar.

// window é o tamanho de um trecho, em letras.
const window = 16

// mark é o que fazer quando o começo de um valor ou de um token aparece.
type mark struct {
	// value diz que é um valor conhecido, e more, que ele continua depois daqui.
	value, more bool
	then        hiding
}

// node é um passo do autômato. Os filhos ficam juntos e em ordem: vão de first até o first do
// próximo.
type node struct {
	first, fail uint32
	r           rune
	// depth é quantas letras levam até aqui, e found, o tamanho do maior valor que acaba
	// aqui.
	depth, found uint8
	// then é o que apagar depois do que acaba aqui, em vez dele.
	then hiding
	more bool
}

// index é a procura pronta. Não muda: várias gravações a usam ao mesmo tempo.
type index struct {
	nodes  []node   // o último só marca onde acabam os filhos do anterior
	blocks []uint64 // em ordem; o último bit diz que o valor continua depois do trecho
}

// newIndex monta a procura. starts têm até window letras cada; blocks já vêm em ordem.
func newIndex(starts map[string]mark, blocks []uint64) *index {
	texts := slices.Sorted(maps.Keys(starts))
	size, before := 2, ""
	for _, text := range texts {
		size += utf8.RuneCountInString(text) // a mais: os começos iguais se juntam
		for a, b := text, before; ; {
			ca, na := utf8.DecodeRuneInString(a)
			cb, nb := utf8.DecodeRuneInString(b)
			if na == 0 || nb == 0 || ca != cb {
				break
			}
			a, b, size = a[na:], b[nb:], size-1
		}
		before = text
	}
	x := &index{nodes: make([]node, 1, size), blocks: blocks}
	// span são os textos que passam por um nó, e at, onde continuam.
	type span struct {
		from, to uint32
		at       uint8
	}
	spans := make([]span, 1, size)
	spans[0].to = uint32(len(texts))
	for i := 0; i < len(x.nodes); i++ {
		n, s := &x.nodes[i], spans[i]
		n.first = uint32(len(x.nodes))
		below := x.nodes[n.fail]
		if i > 0 {
			n.found, n.more, n.then = below.found, below.more, below.then
		}
		if s.from < s.to && len(texts[s.from]) == int(s.at) {
			m := starts[texts[s.from]]
			if s.from++; m.value {
				n.found, n.more = n.depth, m.more
			}
			if m.then != nothing {
				n.then = m.then
			}
		}
		fail, depth := n.fail, n.depth
		for s.from < s.to {
			c, size := utf8.DecodeRuneInString(texts[s.from][s.at:])
			end := s.from + 1
			for end < s.to && strings.HasPrefix(texts[end][s.at:], texts[s.from][s.at:int(s.at)+size]) {
				end++
			}
			child := node{r: c, depth: depth + 1}
			if i > 0 {
				child.fail = x.step(fail, c)
			}
			x.nodes = append(x.nodes, child)
			spans = append(spans, span{s.from, end, s.at + uint8(size)})
			s.from = end
		}
	}
	x.nodes = append(x.nodes, node{first: uint32(len(x.nodes))})
	return x
}

// step é para onde a letra leva.
func (x *index) step(n uint32, c rune) uint32 {
	for {
		from, end := x.nodes[n].first, x.nodes[n+1].first
		for from < end {
			if mid := from + (end-from)/2; x.nodes[mid].r < c {
				from = mid + 1
			} else {
				end = mid
			}
		}
		if from < x.nodes[n+1].first && x.nodes[from].r == c {
			return from
		}
		if n == 0 {
			return 0
		}
		n = x.nodes[n].fail
	}
}

// block diz se o trecho com esta impressão é de um valor, e se o valor continua.
func (x *index) block(print uint64) (hit, more bool) {
	print &^= 1
	i, hit := slices.BinarySearch(x.blocks, print)
	if hit {
		i++
	}
	if i < len(x.blocks) && x.blocks[i] == print|1 {
		return true, true
	}
	return hit, false
}

// roll é a impressão das últimas window letras.
type roll struct {
	last  [window]rune
	next  int
	seen  int
	print uint64
}

// base é ímpar e espalha os bits; oldest é o peso da letra que sai.
const base uint64 = 0x9E3779B97F4A7C15

var oldest = func() uint64 {
	w := uint64(1)
	for range window - 1 {
		w *= base
	}
	return w
}()

func (w *roll) add(c rune) {
	w.print = (w.print-uint64(w.last[w.next])*oldest)*base + uint64(c)
	w.last[w.next] = c
	w.next = (w.next + 1) % window
	w.seen++
}

// blocksOf acrescenta as impressões do que vem depois do primeiro trecho: uma a cada window
// letras, e a do fim.
func blocksOf(out []uint64, letters []rune) []uint64 {
	var w roll
	for i, c := range letters {
		w.add(c)
		switch end := i + 1; {
		case end == window:
		case end == len(letters):
			out = append(out, w.print&^1)
		case end%window == 0:
			out = append(out, w.print|1)
		}
	}
	return out
}

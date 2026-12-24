package recordings

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Este arquivo escreve o formato da gravação: asciicast v2, uma linha JSON por evento. É
// aberto e outros programas o tocam. O cabeçalho não leva título, comando nem ambiente.

// Tamanhos de um evento e de um pedaço, abertos.
const (
	maxEvent = 16 << 10
	maxChunk = 128 << 10
)

// maxSide é a maior largura ou altura aceita: o tamanho vem da sandbox.
const maxSide = 1000

// size é o tamanho da tela no formato do asciicast.
func size(cols, rows uint16) string {
	return fmt.Sprintf("%dx%d", min(max(cols, 1), maxSide), min(max(rows, 1), maxSide))
}

// caster junta os tokens em eventos.
type caster struct {
	started time.Time
	header  bool // já saiu, agora ou antes de a plataforma reiniciar
	size    string
	buf     bytes.Buffer
	text    strings.Builder // o evento que se junta
	at      time.Duration
	last    time.Duration
}

func (c *caster) write(t token) {
	if t.at != c.at || c.text.Len() >= maxEvent || t.kind == resize {
		c.event()
	}
	c.at = t.at
	switch t.kind {
	case resize:
		if t.text == c.size {
			return
		}
		c.size = t.text
		if c.start() {
			c.line("r", t.text)
		}
	case letter, space:
		c.text.WriteRune(t.r)
	default:
		c.text.WriteString(t.text)
	}
}

// start escreve o cabeçalho; false diz que ele saiu agora, com o tamanho da tela.
func (c *caster) start() bool {
	if c.header {
		return true
	}
	c.header = true
	if c.size == "" {
		c.size = "80x24"
	}
	var cols, rows int
	_, _ = fmt.Sscanf(c.size, "%dx%d", &cols, &rows)
	fmt.Fprintf(&c.buf, "{\"version\":2,\"width\":%d,\"height\":%d,\"timestamp\":%d}\n", cols, rows, c.started.Unix())
	return false
}

func (c *caster) event() {
	if c.text.Len() == 0 {
		return
	}
	c.start()
	c.line("o", c.text.String())
	c.text.Reset()
}

func (c *caster) line(kind, data string) {
	c.last = max(c.last, c.at)
	fmt.Fprintf(&c.buf, "[%.3f,%q,", c.last.Seconds(), kind)
	out := json.NewEncoder(&c.buf)
	out.SetEscapeHTML(false)
	_ = out.Encode(data) // um texto sempre vira JSON
	c.buf.Truncate(c.buf.Len() - 1)
	c.buf.WriteString("]\n")
}

// pending é quanto espera para ser guardado.
func (c *caster) pending() int { return c.buf.Len() + c.text.Len() }

// take tira o que está pronto, em linhas inteiras.
func (c *caster) take() []byte {
	c.event()
	out := bytes.Clone(c.buf.Bytes())
	c.buf.Reset()
	return out
}

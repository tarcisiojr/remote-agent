package gitpush

import (
	"bytes"
	"errors"
	"io"
	"regexp"
	"strconv"
	"strings"
)

// maxRefs é quanto se lê da lista de branches de um servidor.
const maxRefs = 64 << 20

// ErrRefs indica uma lista de branches que não se conseguiu ler inteira.
var ErrRefs = errors.New("a lista de branches do servidor não foi reconhecida")

// refLine é "commit ref", com as capacidades do servidor depois do NUL na primeira.
var refLine = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64}) ([^\x00-\x20\x7f]+)(\x00[^\n]*)?\n?$`)

// FilterRefs refaz a lista de branches que o servidor anuncia, no protocolo original do git,
// só com as referências que keep deixa. Uma linha que não se reconhece recusa a lista toda:
// nada passa sem ser conferido.
func FilterRefs(body io.Reader, keep func(ref string) bool) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(body, maxRefs+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxRefs {
		return nil, ErrRefs
	}
	var out bytes.Buffer
	caps, zero, sent, started := "", "", false, false
	for len(raw) > 0 {
		if len(raw) < 4 {
			return nil, ErrRefs
		}
		size, err := strconv.ParseUint(string(raw[:4]), 16, 16)
		if err != nil || size != 0 && size < 4 || int(size) > len(raw) {
			return nil, ErrRefs
		}
		if size == 0 {
			raw = raw[4:]
			if len(raw) > 0 { // o fim do cabeçalho "# service="
				if started || out.Len() == 0 {
					return nil, ErrRefs
				}
				started = true
			} else if started && !sent && caps != "" { // sobrou só o que o servidor sabe fazer
				out.WriteString(pkt(zero + " capabilities^{}" + caps + "\n"))
			}
			out.WriteString("0000")
			continue
		}
		line := string(raw[4:size])
		raw = raw[size:]
		if !started {
			if !strings.HasPrefix(line, "# service=") || out.Len() > 0 {
				return nil, ErrRefs
			}
			out.WriteString(pkt(line))
			continue
		}
		if strings.HasPrefix(line, "shallow ") {
			out.WriteString(pkt(line))
			continue
		}
		m := refLine.FindStringSubmatch(line)
		if m == nil {
			return nil, ErrRefs
		}
		if m[3] != "" {
			caps, zero = m[3], strings.Repeat("0", len(m[1]))
		}
		if m[2] == "capabilities^{}" || !keep(m[2]) {
			continue
		}
		first := ""
		if !sent {
			first, sent = caps, true
		}
		out.WriteString(pkt(m[1] + " " + m[2] + first + "\n"))
	}
	return out.Bytes(), nil
}

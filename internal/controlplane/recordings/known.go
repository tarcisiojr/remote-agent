package recordings

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"maps"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"
)

// Este arquivo guarda o que se procura para apagar. É um por pessoa, e não por gravação:
// quem grava várias sessões não multiplica a memória. Uma sessão apaga também os valores
// das outras sandboxes da mesma pessoa que estão gravando.

const (
	// minPattern é o menor trecho procurado: um mais curto apagaria palavras comuns.
	minPattern = 4
	// minLine é a menor linha procurada sozinha, num valor de várias.
	minLine = 16

	// maxKnown e maxKnownAll são quantos bytes a procura pode ocupar: a de uma pessoa e a de
	// todas. O máximo de variáveis, com 8 KB cada, cabe com folga (ver TestMemoriaDosValores).
	maxKnown    = 64 << 20
	maxKnownAll = 96 << 20
	// startWeight e blockWeight são quanto ocupam o começo de um valor e uma impressão.
	startWeight = 320
	blockWeight = 8
)

// errTooManySecrets é de quando não dá para procurar todos os valores: não se grava sem isso.
var errTooManySecrets = errors.New("os valores das variáveis são grandes demais para apagar da gravação")

// known são os valores conhecidos de uma pessoa.
type known struct {
	index atomic.Pointer[index]

	// O que segue é protegido por library.mu.
	users  int               // quantas gravações o usam
	seen   map[[32]byte]bool // os valores que já entraram
	starts map[string]mark
	weight int
}

// library são os de todas as pessoas que estão gravando. O valor zero está pronto para uso.
type library struct {
	mu     sync.Mutex // um monta por vez: montar vários juntos somaria a memória
	people map[string]*known
	weight int
}

func baseStarts() map[string]mark {
	out := map[string]mark{keyStart: {then: restOfKey}}
	for _, start := range tokenStarts {
		out[start] = mark{then: restOfToken}
	}
	return out
}

// noValues é a procura só dos tokens de formato conhecido.
var noValues = newIndex(baseStarts(), nil)

// open devolve os valores da pessoa. Chame close ao terminar.
func (l *library) open(ownerID string) *known {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.people == nil {
		l.people = map[string]*known{}
	}
	k := l.people[ownerID]
	if k == nil {
		k = &known{seen: map[[32]byte]bool{}, starts: baseStarts()}
		k.index.Store(noValues)
		l.people[ownerID] = k
	}
	k.users++
	return k
}

func (l *library) close(ownerID string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if k := l.people[ownerID]; k != nil {
		if k.users--; k.users == 0 {
			l.weight -= k.weight
			delete(l.people, ownerID)
		}
	}
}

// learn passa a procurar também estes valores. Os que já se conhecem ficam: a pessoa pode
// trocar um segredo que a sandbox ainda mostra. Com um erro, nada muda.
func (l *library) learn(k *known, values []string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	seen, starts := map[[32]byte]bool{}, map[string]mark{}
	var blocks []uint64
	weight := 0
	for _, value := range values {
		id := sha256.Sum256([]byte(value))
		if k.seen[id] || seen[id] {
			continue
		}
		seen[id] = true
		for letters := range forms(value) {
			start := string(letters[:min(len(letters), window)])
			m := starts[start]
			m.value, m.more = true, m.more || len(letters) > window
			starts[start] = m
			blocks = blocksOf(blocks, letters)
		}
		weight = len(starts)*startWeight + len(blocks)*blockWeight
		if k.weight+weight > maxKnown || l.weight+weight > maxKnownAll {
			return errTooManySecrets
		}
	}
	if len(seen) == 0 {
		return nil
	}
	maps.Copy(k.seen, seen)
	for start, m := range starts {
		old := k.starts[start]
		k.starts[start] = mark{value: true, more: m.more || old.more, then: old.then}
	}
	blocks = append(blocks, k.index.Load().blocks...)
	slices.Sort(blocks)
	k.index.Store(newIndex(k.starts, slices.Clip(slices.Compact(blocks))))
	k.weight += weight
	l.weight += weight
	return nil
}

// forms são os jeitos em que o valor costuma aparecer, já sem o que não é letra.
func forms(value string) func(yield func([]rune) bool) {
	return func(yield func([]rune) bool) {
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
		for i, text := range texts {
			letters := []rune(strings.Map(func(r rune) rune {
				if unicode.IsSpace(r) || unicode.IsControl(r) {
					return -1
				}
				return r
			}, strings.ToValidUTF8(text, "")))
			if len(letters) >= minPattern && !slices.Contains(texts[:i], text) && !yield(letters) {
				return
			}
		}
	}
}

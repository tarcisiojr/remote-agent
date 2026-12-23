package egress

import (
	"sort"
	"strings"
	"sync"
	"time"

	"remote-agents/internal/protocol"
)

// maxBlocked limita os domínios distintos guardados entre duas sincronias, e
// maxBlockedEach, os de cada sandbox: uma tentando nomes aleatórios não enche a memória do
// proxy nem esconde as recusas das outras.
const (
	maxBlocked     = 400
	maxBlockedEach = 50
)

type blockKey struct{ sandbox, host string }

// blockLog conta as recusas por sandbox e domínio até a próxima sincronia.
type blockLog struct {
	mu    sync.Mutex
	hosts map[blockKey]*protocol.EgressBlock
}

// add conta uma recusa. O que não pode ser o nome de um site não entra: nada disso se libera
// na tela, e um nome gigante não caberia na sincronia.
func (b *blockLog) add(host, sandbox, cause string, at time.Time) {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if !protocol.ValidHostname(host) {
		return
	}
	b.merge([]protocol.EgressBlock{{Host: host, Sandbox: sandbox, Cause: cause, Count: 1, LastAt: at}})
}

// merge soma as recusas; também devolve as de uma sincronia que falhou.
func (b *blockLog) merge(blocks []protocol.EgressBlock) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.hosts == nil {
		b.hosts = map[blockKey]*protocol.EgressBlock{}
	}
	for _, n := range blocks {
		key := blockKey{n.Sandbox, n.Host}
		cur, ok := b.hosts[key]
		if !ok {
			if len(b.hosts) >= maxBlocked || b.full(n.Sandbox) {
				continue
			}
			cur = &protocol.EgressBlock{Host: n.Host, Sandbox: n.Sandbox}
			b.hosts[key] = cur
		}
		cur.Count += n.Count
		if !n.LastAt.Before(cur.LastAt) {
			cur.LastAt, cur.Cause = n.LastAt, n.Cause
		}
	}
}

// full diz se a sandbox já tem domínios demais. As recusas sem dono dividem o limite geral.
func (b *blockLog) full(sandbox string) bool {
	if sandbox == "" {
		return false
	}
	n := 0
	for key := range b.hosts {
		if key.sandbox == sandbox {
			n++
		}
	}
	return n >= maxBlockedEach
}

// take devolve as recusas acumuladas e recomeça a contagem.
func (b *blockLog) take() []protocol.EgressBlock {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]protocol.EgressBlock, 0, len(b.hosts))
	for _, v := range b.hosts {
		out = append(out, *v)
	}
	b.hosts = nil
	sort.Slice(out, func(i, j int) bool {
		return out[i].Host < out[j].Host || out[i].Host == out[j].Host && out[i].Sandbox < out[j].Sandbox
	})
	return out
}

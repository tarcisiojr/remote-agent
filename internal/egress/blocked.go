package egress

import (
	"sort"
	"strings"
	"sync"
	"time"

	"remote-agents/internal/protocol"
)

// maxBlocked limita os domínios distintos guardados entre duas sincronias:
// uma sandbox tentando nomes aleatórios não enche a memória do proxy.
const maxBlocked = 200

// blockLog conta as recusas por domínio até a próxima sincronia.
type blockLog struct {
	mu    sync.Mutex
	hosts map[string]*protocol.EgressBlock
}

func (b *blockLog) add(host string, at time.Time) {
	b.merge([]protocol.EgressBlock{{Host: strings.TrimSuffix(strings.ToLower(host), "."), Count: 1, LastAt: at}})
}

// merge soma as recusas; também devolve as de uma sincronia que falhou.
func (b *blockLog) merge(blocks []protocol.EgressBlock) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.hosts == nil {
		b.hosts = map[string]*protocol.EgressBlock{}
	}
	for _, n := range blocks {
		cur, ok := b.hosts[n.Host]
		if !ok {
			if len(b.hosts) >= maxBlocked || n.Host == "" {
				continue
			}
			cur = &protocol.EgressBlock{Host: n.Host}
			b.hosts[n.Host] = cur
		}
		cur.Count += n.Count
		if n.LastAt.After(cur.LastAt) {
			cur.LastAt = n.LastAt
		}
	}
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
	sort.Slice(out, func(i, j int) bool { return out[i].Host < out[j].Host })
	return out
}

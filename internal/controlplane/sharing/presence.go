package sharing

import (
	"context"
	"sync"
	"time"

	cp "remote-agents/internal/controlplane"
)

// Este arquivo diz se o dono continua diante da sessão que outra pessoa conduz. Conta o
// que ele faz na interface, como no tempo sem uso do login (ADR 0055): a tela aberta se
// atualiza sozinha, e não prova nada.

type screenKey struct{ sandbox, session string }

// screens são as telas do dono abertas em cada sessão, por login. O valor zero está pronto
// para uso.
type screens struct {
	mu   sync.Mutex
	open map[screenKey]map[string]int
}

// OwnerScreen registra que o dono abriu o terminal da sessão com este login. closed a
// esquece, e precisa ser chamado no fim da conexão.
func (s *Service) OwnerScreen(sandboxID, session, loginID string) (closed func()) {
	g, key := &s.screens, screenKey{sandboxID, session}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.open == nil {
		g.open = map[screenKey]map[string]int{}
	}
	if g.open[key] == nil {
		g.open[key] = map[string]int{}
	}
	g.open[key][loginID]++
	return func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		if g.open[key][loginID]--; g.open[key][loginID] == 0 {
			delete(g.open[key], loginID)
		}
		if len(g.open[key]) == 0 {
			delete(g.open, key)
		}
	}
}

func (g *screens) has(key screenKey, loginID string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.open[key][loginID] > 0
}

// ownerPresent é até quando o dono conta como presente no controle d. O uso em outro
// computador, sem esta sessão aberta, não vale: de lá, ele não vê o que a pessoa faz. Dar
// o controle é o primeiro sinal.
func (s *Service) ownerPresent(ctx context.Context, sb cp.Sandbox, policy cp.SharingPolicy, d cp.SessionDrive) (time.Time, error) {
	logins, err := s.store.ListWebLogins(ctx, sb.OwnerID)
	if err != nil {
		return time.Time{}, err
	}
	open, key := map[string]time.Time{}, screenKey{d.SandboxID, d.Session}
	for _, l := range logins {
		if s.screens.has(key, l.ID) {
			open[l.ID] = l.LastSeenAt
		}
	}
	seen := s.driving.used(d.ID, open)
	if seen.Before(d.CreatedAt) {
		seen = d.CreatedAt
	}
	return seen.Add(time.Duration(policy.DriveIdleSeconds.Value) * time.Second), nil
}

// stillPresent é o ownerPresent de quem está conduzindo, com a regra de agora. Não pergunta
// ao Relay: uma falha dele não diz nada do dono.
func (s *Service) stillPresent(ctx context.Context, d *Drive) (time.Time, error) {
	look := s.look()
	sb, err := look.sandbox(ctx, d.SandboxID)
	if err != nil {
		return time.Time{}, err
	}
	policy, err := look.policy(ctx, sb)
	if err != nil {
		return time.Time{}, err
	}
	return s.ownerPresent(ctx, sb, policy, cp.SessionDrive{ID: d.id, SandboxID: d.SandboxID, Session: d.Session, CreatedAt: d.given})
}

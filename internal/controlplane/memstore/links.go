package memstore

import (
	"context"
	"slices"
	"time"

	cp "remote-agents/internal/controlplane"
)

// ListLinks traz os vínculos da sandbox, os mais antigos primeiro.
func (s *Store) ListLinks(_ context.Context, sandboxID string) ([]cp.Link, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]cp.Link{}, s.links[sandboxID]...), nil
}

// PutLink cria ou atualiza o vínculo; sem estado novo, mantém o atual.
func (s *Store) PutLink(_ context.Context, sandboxID string, l cp.Link) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	links := s.links[sandboxID]
	l.CreatedAt = time.Now().UTC()
	if i := slices.IndexFunc(links, func(o cp.Link) bool { return o.URL == l.URL }); i >= 0 {
		l.CreatedAt = links[i].CreatedAt
		if l.State == "" {
			l.State = links[i].State
		}
		links[i] = l
		return nil
	}
	s.links[sandboxID] = append(links, l)
	s.emit(cp.ChangeFacts(s.sandboxes[sandboxID], l))
	return nil
}

// SetLinkState muda o estado do endereço em todas as sandboxes da pessoa.
func (s *Store) SetLinkState(_ context.Context, ownerID, url, state string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, links := range s.links {
		for i := range links {
			if links[i].URL == url && s.sandboxes[id].OwnerID == ownerID {
				links[i].State = state
			}
		}
	}
	return nil
}

// TargetAudit traz o que aconteceu com os alvos, o mais recente primeiro.
func (s *Store) TargetAudit(_ context.Context, targets []string, limit int) ([]cp.AuditEntry, error) {
	return s.recentAudit(limit, func(e cp.AuditEntry) bool { return slices.Contains(targets, e.Target) }), nil
}

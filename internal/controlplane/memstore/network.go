package memstore

import (
	"context"
	"sort"
	"time"

	cp "remote-agents/internal/controlplane"
)

// ListNetworkRules traz as regras em ordem de domínio.
func (s *Store) ListNetworkRules(context.Context) ([]cp.NetworkRule, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]cp.NetworkRule, 0, len(s.networkRules))
	for _, r := range s.networkRules {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Host < out[j].Host })
	return out, nil
}

// PutNetworkRule cria ou substitui a regra do host.
func (s *Store) PutNetworkRule(_ context.Context, r cp.NetworkRule) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.putNetworkRule(r)
	return nil
}

// putNetworkRule grava a regra, com a trava de quem chama.
func (s *Store) putNetworkRule(r cp.NetworkRule) {
	if s.networkRules == nil {
		s.networkRules = map[string]cp.NetworkRule{}
	}
	s.networkRules[r.Host] = r
}

// DeleteNetworkRule devolve ErrNotFound se o host não tiver regra.
func (s *Store) DeleteNetworkRule(_ context.Context, host string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.networkRules[host]; !ok {
		return cp.ErrNotFound
	}
	delete(s.networkRules, host)
	return nil
}

// RecordNetworkBlocks soma as tentativas e poda os antigos e os excedentes.
func (s *Store) RecordNetworkBlocks(_ context.Context, blocks []cp.NetworkBlock, since time.Time, max int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.networkBlocks == nil {
		s.networkBlocks = map[string]cp.NetworkBlock{}
	}
	for _, b := range blocks {
		old := s.networkBlocks[b.Host]
		b.Count += old.Count
		if old.LastAt.After(b.LastAt) {
			b.LastAt = old.LastAt
		}
		s.networkBlocks[b.Host] = b
	}
	for _, b := range s.sortedBlocks() {
		if b.LastAt.Before(since) {
			delete(s.networkBlocks, b.Host)
		}
	}
	for i, b := range s.sortedBlocks() {
		if i >= max {
			delete(s.networkBlocks, b.Host)
		}
	}
	return nil
}

// ListNetworkBlocks traz os bloqueios, o mais recente primeiro.
func (s *Store) ListNetworkBlocks(context.Context) ([]cp.NetworkBlock, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sortedBlocks(), nil
}

func (s *Store) sortedBlocks() []cp.NetworkBlock {
	out := make([]cp.NetworkBlock, 0, len(s.networkBlocks))
	for _, b := range s.networkBlocks {
		out = append(out, b)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].LastAt.Equal(out[j].LastAt) {
			return out[i].LastAt.After(out[j].LastAt)
		}
		return out[i].Host < out[j].Host
	})
	return out
}

package memstore

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"time"

	cp "remote-agents/internal/controlplane"
)

// copySplit não deixa quem leu mudar o que está guardado, como num banco.
func copySplit(sp cp.Split) cp.Split {
	data, _ := json.Marshal(sp.SplitData) // só textos, números e datas: não falha
	sp.SplitData = cp.SplitData{}
	_ = json.Unmarshal(data, &sp.SplitData)
	return sp
}

func (s *Store) checkSplit(sp cp.Split) error {
	old, ok := s.splits[sp.ID]
	switch {
	case sp.Version == 0 && ok:
		return cp.ErrConflict
	case sp.Version != 0 && !ok:
		return cp.ErrNotFound
	case old.Version != sp.Version:
		return cp.ErrSplitChanged
	}
	return nil
}

func (s *Store) putSplit(sp cp.Split) int {
	now := time.Now().UTC()
	if sp.Version == 0 {
		sp.CreatedAt = now
	}
	sp.Version, sp.UpdatedAt = sp.Version+1, now
	s.splits[sp.ID] = copySplit(sp)
	return sp.Version
}

// PutSplit grava a divisão se ninguém a mudou desde que foi lida.
func (s *Store) PutSplit(_ context.Context, sp cp.Split) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkSplit(sp); err != nil {
		return 0, err
	}
	return s.putSplit(sp), nil
}

// StartPart grava a divisão e cria a sandbox da parte.
func (s *Store) StartPart(_ context.Context, sp cp.Split, sb cp.Sandbox, quota cp.Quota) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkSplit(sp); err != nil {
		return err
	}
	if err := s.createSandbox(sb, quota); err != nil {
		return err
	}
	s.putSplit(sp)
	return nil
}

// GetSplit devolve uma divisão.
func (s *Store) GetSplit(_ context.Context, id string) (cp.Split, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sp, ok := s.splits[id]
	if !ok {
		return cp.Split{}, cp.ErrNotFound
	}
	return copySplit(sp), nil
}

func (s *Store) listSplits(match func(cp.Split) bool, order func(a, b cp.Split) int) []cp.Split {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []cp.Split{}
	for _, sp := range s.splits {
		if match(sp) {
			out = append(out, copySplit(sp))
		}
	}
	slices.SortFunc(out, func(a, b cp.Split) int { return cmp.Or(order(a, b), cmp.Compare(a.ID, b.ID)) })
	return out
}

// ListSplits traz as da pessoa.
func (s *Store) ListSplits(_ context.Context, ownerID string) ([]cp.Split, error) {
	return s.listSplits(func(sp cp.Split) bool { return sp.OwnerID == ownerID }, func(a, b cp.Split) int { return b.CreatedAt.Compare(a.CreatedAt) }), nil
}

// OpenSplits traz as que a plataforma leva.
func (s *Store) OpenSplits(context.Context) ([]cp.Split, error) {
	return s.listSplits(func(sp cp.Split) bool { return sp.Open() && !sp.Held }, func(a, b cp.Split) int { return a.UpdatedAt.Compare(b.UpdatedAt) }), nil
}

// DeleteSplit apaga o registro.
func (s *Store) DeleteSplit(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.splits[id]; !ok {
		return cp.ErrNotFound
	}
	delete(s.splits, id)
	return nil
}

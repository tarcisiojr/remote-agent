package controlplane

import (
	"context"
	"fmt"
	"time"
)

// Este arquivo é o que a pessoa decide sobre o ciclo de vida de uma sandbox:
// fixar, manter ligada e escolher o tamanho.

// PinSandbox fixa a sandbox, para a plataforma não a apagar sozinha, ou a solta.
func (s *Service) PinSandbox(ctx context.Context, user User, id string, pinned bool) error {
	sb, err := s.Get(ctx, user, KeepSandbox, id)
	if err != nil {
		return err
	}
	limits, err := s.Limits(ctx)
	if err != nil {
		return err
	}
	if err := s.store.PinSandbox(ctx, sb.ID, pinned, limits.PinnedPerUser); err != nil {
		return err
	}
	action := "sandbox.pin"
	if !pinned {
		action = "sandbox.unpin"
	}
	s.Audit(ctx, user, action, id, "")
	return nil
}

// KeepOn mantém a sandbox ligada por este tempo mesmo sem uso; 0 volta à regra.
func (s *Service) KeepOn(ctx context.Context, user User, id string, d time.Duration) error {
	sb, err := s.Get(ctx, user, KeepSandbox, id)
	if err != nil {
		return err
	}
	if d == 0 {
		if err := s.store.SetSandboxKeepOn(ctx, id, s.now().UTC(), nil); err != nil {
			return err
		}
		s.Audit(ctx, user, "sandbox.keep_on", id, "cancelado")
		return nil
	}
	p, err := s.PolicyFor(ctx, sb.TeamID)
	if err != nil {
		return err
	}
	limit := time.Duration(p.KeepOnMax.Value) * time.Second
	switch {
	case limit == 0:
		return fmt.Errorf("%w: a política não permite manter a sandbox ligada sem uso", ErrConflict)
	case d < 0 || d > limit:
		return fmt.Errorf("%w: a sandbox pode ficar ligada sem uso por até %s", ErrInvalidInput, limit)
	case sb.State != StateRunning:
		return fmt.Errorf("%w: a sandbox não está ligada", ErrConflict)
	}
	since := s.now().UTC()
	until := since.Add(d)
	if err := s.store.SetSandboxKeepOn(ctx, id, since, &until); err != nil {
		return err
	}
	s.Audit(ctx, user, "sandbox.keep_on", id, "até "+until.Format(time.RFC3339))
	return nil
}

// ResizeSandbox troca o tamanho; vazio volta ao do blueprint. A sandbox ligada
// muda quando for retomada.
func (s *Service) ResizeSandbox(ctx context.Context, user User, id, size string) error {
	sb, err := s.Get(ctx, user, ResumeSandbox, id)
	if err != nil {
		return err
	}
	p, err := s.PolicyFor(ctx, sb.TeamID)
	if err == nil {
		err = p.CheckSize(size)
	}
	if err != nil {
		return err
	}
	if err := s.store.SetSandboxSize(ctx, id, size); err != nil {
		return err
	}
	s.Audit(ctx, user, "sandbox.resize", id, "tamanho="+size)
	return nil
}

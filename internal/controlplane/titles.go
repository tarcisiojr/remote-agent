package controlplane

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"
)

// MaxSandboxTitle limita o título, em caracteres.
const MaxSandboxTitle = 80

// cleanTitle confere um título escrito por uma pessoa ou pelo agente.
func cleanTitle(title string) (string, error) {
	title = strings.Join(strings.Fields(title), " ")
	if utf8.RuneCountInString(title) > MaxSandboxTitle || strings.ContainsFunc(title, HiddenRune) {
		return "", fmt.Errorf("%w: o título aceita até %d caracteres", ErrInvalidInput, MaxSandboxTitle)
	}
	return title, nil
}

// RenameSandbox muda o título. Vazio devolve a escolha ao agente.
func (s *Service) RenameSandbox(ctx context.Context, user User, id, title string) error {
	if _, err := s.Get(ctx, user, RenameSandbox, id); err != nil {
		return err
	}
	title, err := cleanTitle(title)
	if err != nil {
		return err
	}
	if err := s.store.SetSandboxTitle(ctx, id, title, title != ""); err != nil {
		return err
	}
	s.Audit(ctx, user, "sandbox.rename", id, title)
	return nil
}

// AgentRename é o título dado pelo agente; não troca o que a pessoa escolheu.
func (s *Service) AgentRename(ctx context.Context, id, title string) error {
	sb, _, err := s.AgentSandbox(ctx, id)
	if err != nil {
		return err
	}
	if sb.TitleByUser {
		return fmt.Errorf("%w: a pessoa já escolheu o título %q; mantenha-o", ErrConflict, sb.Title)
	}
	title, err = cleanTitle(title)
	if err != nil {
		return err
	}
	if title == "" {
		return fmt.Errorf("%w: informe o título", ErrInvalidInput)
	}
	return s.store.SetSandboxTitle(ctx, id, title, false)
}

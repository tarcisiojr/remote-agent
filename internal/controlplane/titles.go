package controlplane

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"
)

const maxSandboxTitle = 80

// cleanTitle confere um título escrito por uma pessoa ou pelo agente.
func cleanTitle(title string) (string, error) {
	title = strings.Join(strings.Fields(title), " ")
	if utf8.RuneCountInString(title) > maxSandboxTitle || strings.ContainsFunc(title, hiddenRune) {
		return "", fmt.Errorf("%w: o título aceita até %d caracteres", ErrInvalidInput, maxSandboxTitle)
	}
	return title, nil
}

// taskTitle adapta o título de uma issue ou evento, que pode ter qualquer texto.
func taskTitle(title string) string {
	title = strings.Map(func(r rune) rune {
		if hiddenRune(r) {
			return -1
		}
		return r
	}, strings.Join(strings.Fields(title), " "))
	if r := []rune(title); len(r) > maxSandboxTitle {
		return strings.TrimSpace(string(r[:maxSandboxTitle-1])) + "…"
	}
	return title
}

// RenameSandbox muda o título. Vazio devolve a escolha ao agente.
func (s *Service) RenameSandbox(ctx context.Context, user User, id, title string) error {
	if _, err := s.Get(ctx, user, id); err != nil {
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

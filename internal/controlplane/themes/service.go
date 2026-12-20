package themes

import (
	"context"
	"errors"
	"log/slog"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/ids"
)

// Service instala, ativa e apaga os temas da empresa.
type Service struct {
	store cp.ThemeStore
	audit cp.Auditor
	log   *slog.Logger
	now   func() time.Time
}

// New cria o serviço.
func New(store cp.ThemeStore, audit cp.Auditor, log *slog.Logger) *Service {
	return &Service{store: store, audit: audit, log: log, now: time.Now}
}

// Active devolve o tema ativo; o valor zero é o tema padrão.
func (s *Service) Active(ctx context.Context) (cp.Theme, error) {
	t, err := s.store.ActiveTheme(ctx)
	if errors.Is(err, cp.ErrNotFound) {
		return cp.Theme{}, nil
	}
	return t, err
}

// Get devolve um tema instalado.
func (s *Service) Get(ctx context.Context, id string) (cp.Theme, error) {
	return s.store.GetTheme(ctx, id)
}

// List devolve os temas instalados, os mais recentes primeiro.
func (s *Service) List(ctx context.Context) ([]cp.Theme, error) { return s.store.ListThemes(ctx) }

// CSS gera o CSS do tema. O manifesto guardado é validado de novo: o CSS só sai
// do gerador, e um que não passe mais vale como o padrão.
func (s *Service) CSS(t cp.Theme) string {
	if len(t.Manifest) == 0 {
		return ""
	}
	parsed, err := Parse(t.Manifest)
	if err != nil {
		s.log.Error("tema guardado não passa mais na validação; usando o padrão", "tema", t.ID, "erro", err)
		return ""
	}
	return parsed.CSS()
}

// Install guarda um tema, sem ativá-lo, e devolve o que foi ignorado no manifesto.
func (s *Service) Install(ctx context.Context, user cp.User, manifest []byte) (cp.Theme, []string, error) {
	parsed, err := Parse(manifest)
	if err != nil {
		return cp.Theme{}, nil, err
	}
	t := cp.Theme{
		ID: "thm-" + ids.Hex(4), Name: parsed.Name, Title: parsed.Title, Version: parsed.Version,
		ProductName: parsed.ProductName, Manifest: manifest, CreatedBy: user.ID, CreatedAt: s.now().UTC(),
	}
	if err := s.store.CreateTheme(ctx, t); err != nil {
		return cp.Theme{}, nil, err
	}
	s.audit.Audit(ctx, user, "theme.install", t.ID, t.Name+" "+t.Version)
	return t, parsed.Ignored, nil
}

// Activate troca o tema de todos; id vazio volta ao padrão.
func (s *Service) Activate(ctx context.Context, user cp.User, id string) error {
	if err := s.store.ActivateTheme(ctx, id); err != nil {
		return err
	}
	s.audit.Audit(ctx, user, "theme.activate", id, "")
	return nil
}

// Delete apaga um tema que não esteja ativo.
func (s *Service) Delete(ctx context.Context, user cp.User, id string) error {
	if err := s.store.DeleteTheme(ctx, id); err != nil {
		return err
	}
	s.audit.Audit(ctx, user, "theme.delete", id, "")
	return nil
}

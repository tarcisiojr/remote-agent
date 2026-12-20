package controlplane

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"remote-agents/internal/controlplane/provider"
)

// SaveBlueprintRequest transforma o workspace de uma sandbox em blueprint.
type SaveBlueprintRequest struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	// Context são instruções extras; só chegam por uma proposta aprovada.
	Context string `json:"-"`
	// Setup substitui o script de preparação; vazio mantém o de origem.
	Setup string `json:"-"`
	// privateRepo marca o que o agente criou sozinho: só do dono e deste repositório.
	privateRepo string
}

const (
	maxBlueprintName        = 60
	maxBlueprintDescription = 300
)

// TemplateVolume é o volume com o workspace de um blueprint salvo.
func TemplateVolume(blueprintID string) string { return "ra-tpl-" + blueprintID }

// SaveBlueprint copia o workspace da sandbox para um blueprint novo, visível a
// todos. Agente, imagem, memória e contexto vêm do blueprint de origem; a home
// do usuário (login do Claude Code) nunca entra na cópia.
func (s *Service) SaveBlueprint(ctx context.Context, user User, sandboxID string, req SaveBlueprintRequest) (Blueprint, error) {
	name, desc := strings.TrimSpace(req.Name), strings.TrimSpace(req.Description)
	if err := validateBlueprintText(name, desc, req.Context, req.Setup); err != nil {
		return Blueprint{}, err
	}
	sb, err := s.Get(ctx, user, sandboxID)
	if err != nil {
		return Blueprint{}, err
	}
	if sb.State != StateRunning && sb.State != StateSuspended {
		return Blueprint{}, fmt.Errorf("%w: a sandbox precisa estar rodando ou suspensa", ErrConflict)
	}
	base, err := s.blueprint(ctx, sb.Blueprint)
	if err != nil {
		return Blueprint{}, err
	}
	suffix, err := randomHex(4)
	if err != nil {
		return Blueprint{}, err
	}
	bp := base
	bp.Version = 0
	bp.ID, bp.Name, bp.Description = "snap-"+suffix, name, desc
	bp.Context = joinContext(base.Context, req.Context)
	if req.Setup != "" {
		bp.Setup = req.Setup
	}
	bp.Source, bp.CreatedBy = BlueprintSnapshot, user.ID
	bp.Private, bp.Repo = req.privateRepo != "", req.privateRepo
	bp.TemplateVolume, bp.CreatedAt = TemplateVolume(bp.ID), s.now().UTC()
	if bp.Image == "" {
		bp.Image = s.cfg.SandboxImage
	}

	err = s.prov.SnapshotVolume(ctx, s.cfg.SandboxImage, WorkspaceVolume(sb.ID), bp.TemplateVolume)
	if errors.Is(err, provider.ErrCredentialsFound) {
		return Blueprint{}, fmt.Errorf("%w: o workspace tem credenciais (chaves, .netrc, .env ou .npmrc com tokens); "+
			"remova-as e use as variáveis de ambiente das Configurações", ErrInvalidInput)
	}
	if err != nil {
		return Blueprint{}, fmt.Errorf("copiando o workspace: %w", err)
	}
	if err := s.store.CreateBlueprint(ctx, bp); err != nil {
		s.dropTemplate(ctx, bp.TemplateVolume)
		return Blueprint{}, err
	}
	s.Audit(ctx, user, "blueprint.create", bp.ID, "sandbox="+sb.ID)
	return bp, nil
}

// DeleteBlueprint remove um blueprint salvo (só quem criou ou um admin). É
// recusado enquanto houver sandboxes ou gatilhos que dependam dele.
func (s *Service) DeleteBlueprint(ctx context.Context, user User, id string) error {
	saved, err := s.store.ListBlueprints(ctx)
	if err != nil {
		return err
	}
	var bp *Blueprint
	for i := range saved {
		if saved[i].ID == id {
			bp = &saved[i]
		}
	}
	if bp == nil {
		return ErrNotFound
	}
	if bp.CreatedBy != user.ID && !user.IsAdmin() {
		return ErrForbidden
	}
	sandboxes, err := s.store.ListSandboxes(ctx, "")
	if err != nil {
		return err
	}
	for _, sb := range sandboxes {
		if sb.Blueprint == id {
			return fmt.Errorf("%w: há sandboxes criadas a partir deste blueprint", ErrConflict)
		}
	}
	triggers, err := s.store.ListTriggers(ctx, "")
	if err != nil {
		return err
	}
	for _, t := range triggers {
		if t.Blueprint == id {
			return fmt.Errorf("%w: há gatilhos que usam este blueprint", ErrConflict)
		}
	}
	if err := s.store.DeleteBlueprint(ctx, id); err != nil {
		return err
	}
	if err := s.dropVersions(ctx, id); err != nil {
		s.log.Warn("versões do blueprint não removidas", "blueprint", id, "erro", err)
	}
	s.dropTemplate(ctx, bp.TemplateVolume)
	s.Audit(ctx, user, "blueprint.delete", id, bp.Name)
	return nil
}

func (s *Service) dropTemplate(ctx context.Context, volume string) {
	if volume == "" { // cópia de um blueprint sem workspace
		return
	}
	err := s.prov.DeleteVolume(context.WithoutCancel(ctx), volume)
	if err != nil && !errors.Is(err, provider.ErrNotFound) {
		s.log.Warn("volume de blueprint não removido", "volume", volume, "erro", err)
	}
}

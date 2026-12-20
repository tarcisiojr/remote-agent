package blueprints

import (
	"context"
	"errors"
	"fmt"
	"strings"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/provider"
	"remote-agents/internal/ids"
)

// SaveRequest transforma o workspace de uma sandbox em blueprint.
type SaveRequest struct {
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

// Save copia o workspace da sandbox para um blueprint novo, visível a
// todos. Agente, imagem, memória e contexto vêm do blueprint de origem; a home
// do usuário (login do Claude Code) nunca entra na cópia.
func (s *Service) Save(ctx context.Context, user cp.User, sandboxID string, req SaveRequest) (cp.Blueprint, error) {
	name, desc := strings.TrimSpace(req.Name), strings.TrimSpace(req.Description)
	if err := validateBlueprintText(name, desc, req.Context, req.Setup); err != nil {
		return cp.Blueprint{}, err
	}
	sb, err := s.sandboxes.Get(ctx, user, sandboxID)
	if err != nil {
		return cp.Blueprint{}, err
	}
	if sb.State != cp.StateRunning && sb.State != cp.StateSuspended {
		return cp.Blueprint{}, fmt.Errorf("%w: a sandbox precisa estar rodando ou suspensa", cp.ErrConflict)
	}
	base, err := s.ByID(ctx, sb.Blueprint)
	if err != nil {
		return cp.Blueprint{}, err
	}
	suffix := ids.Hex(4)
	bp := base
	bp.Version = 0
	bp.ID, bp.Name, bp.Description = "snap-"+suffix, name, desc
	bp.Context = cp.JoinContext(base.Context, req.Context)
	if req.Setup != "" {
		bp.Setup = req.Setup
	}
	bp.Source, bp.CreatedBy = cp.BlueprintSnapshot, user.ID
	bp.Private, bp.Repo = req.privateRepo != "", req.privateRepo
	bp.TemplateVolume, bp.CreatedAt = TemplateVolume(bp.ID), s.now().UTC()
	if bp.Image == "" {
		bp.Image = s.cfg.SandboxImage
	}

	err = s.prov.SnapshotVolume(ctx, s.cfg.SandboxImage, cp.WorkspaceVolume(sb.ID), bp.TemplateVolume)
	if errors.Is(err, provider.ErrCredentialsFound) {
		return cp.Blueprint{}, fmt.Errorf("%w: o workspace tem credenciais (chaves, .netrc, .env ou .npmrc com tokens); "+
			"remova-as e use as variáveis de ambiente das Configurações", cp.ErrInvalidInput)
	}
	if err != nil {
		return cp.Blueprint{}, fmt.Errorf("copiando o workspace: %w", err)
	}
	if err := s.store.CreateBlueprint(ctx, bp); err != nil {
		s.dropTemplate(ctx, bp.TemplateVolume)
		return cp.Blueprint{}, err
	}
	s.sandboxes.Audit(ctx, user, "blueprint.create", bp.ID, "sandbox="+sb.ID)
	return bp, nil
}

// Delete remove um blueprint salvo (só quem criou ou um admin). É
// recusado enquanto houver sandboxes ou gatilhos que dependam dele.
func (s *Service) Delete(ctx context.Context, user cp.User, id string) error {
	saved, err := s.store.ListBlueprints(ctx)
	if err != nil {
		return err
	}
	var bp *cp.Blueprint
	for i := range saved {
		if saved[i].ID == id {
			bp = &saved[i]
		}
	}
	if bp == nil {
		return cp.ErrNotFound
	}
	if bp.CreatedBy != user.ID && !user.IsAdmin() {
		return cp.ErrForbidden
	}
	sandboxes, err := s.store.ListSandboxes(ctx, "")
	if err != nil {
		return err
	}
	for _, sb := range sandboxes {
		if sb.Blueprint == id {
			return fmt.Errorf("%w: há sandboxes criadas a partir deste blueprint", cp.ErrConflict)
		}
	}
	triggers, err := s.store.ListTriggers(ctx, "")
	if err != nil {
		return err
	}
	for _, t := range triggers {
		if t.Blueprint == id {
			return fmt.Errorf("%w: há gatilhos que usam este blueprint", cp.ErrConflict)
		}
	}
	if err := s.store.DeleteBlueprint(ctx, id); err != nil {
		return err
	}
	if err := s.dropVersions(ctx, id); err != nil {
		s.log.Warn("versões do blueprint não removidas", "blueprint", id, "erro", err)
	}
	s.dropTemplate(ctx, bp.TemplateVolume)
	s.sandboxes.Audit(ctx, user, "blueprint.delete", id, bp.Name)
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

package blueprints

import (
	"context"
	"errors"
	"fmt"

	cp "remote-agents/internal/controlplane"
)

// maxRepoBlueprints limita as cópias de workspace que os agentes mantêm por
// repositório. As antigas só saem quando nenhuma sandbox as usa.
const maxRepoBlueprints = 3

func (s *Service) agentRepo(ctx context.Context, sandboxID string) (cp.Sandbox, cp.User, string, error) {
	sb, owner, err := s.sandboxes.AgentSandbox(ctx, sandboxID)
	if err != nil {
		return sb, owner, "", err
	}
	// O blueprint serve às próximas sandboxes, também às de outras partes: levaria até elas
	// os commits que o git lhes esconde.
	if _, part := sb.Part(); part {
		return sb, owner, "", fmt.Errorf("%w: uma parte de uma tarefa dividida não muda o blueprint do repositório", cp.ErrConflict)
	}
	if sb.RepoURL == "" {
		return sb, owner, "", fmt.Errorf("%w: esta sandbox não tem um repositório", cp.ErrInvalidInput)
	}
	return sb, owner, cp.RepoKey(sb.RepoURL), nil
}

// AgentUse define o blueprint das próximas sandboxes automáticas do
// repositório em que o agente trabalha.
func (s *Service) AgentUse(ctx context.Context, sandboxID, id string) (cp.Blueprint, error) {
	sb, owner, repo, err := s.agentRepo(ctx, sandboxID)
	if err != nil {
		return cp.Blueprint{}, err
	}
	b, err := s.UserBlueprint(ctx, owner, id)
	if err != nil {
		return cp.Blueprint{}, err
	}
	if b.Repo != "" && b.Repo != repo {
		return cp.Blueprint{}, fmt.Errorf("%w: %q foi preparado para outro repositório", cp.ErrInvalidInput, b.Name)
	}
	// As próximas nasceriam sem o limite desta: só a pessoa amplia.
	_, widens, err := s.sandboxes.Network().MoveLimit(ctx, sb, b.ID)
	if err != nil {
		return cp.Blueprint{}, err
	}
	if widens {
		return cp.Blueprint{}, fmt.Errorf("%w: %q alcança destinos da internet que esta sandbox não alcança; "+
			"diga à pessoa que ela pode escolhê-lo ao criar a sandbox", cp.ErrInvalidInput, b.Name)
	}
	if err := s.store.SetRepoBlueprint(ctx, owner.ID, repo, b.ID); err != nil {
		return cp.Blueprint{}, err
	}
	s.sandboxes.Audit(ctx, owner, "blueprint.choose", b.ID, repo)
	return b, nil
}

// AgentCreate copia o workspace para um blueprint só do dono e deste
// repositório, e passa a usá-lo nas próximas sandboxes automáticas. Não espera
// aprovação porque não alcança mais ninguém: para a equipe, há a proposta.
func (s *Service) AgentCreate(ctx context.Context, sandboxID string, req SaveRequest) (cp.Blueprint, error) {
	sb, owner, repo, err := s.agentRepo(ctx, sandboxID)
	if err == nil {
		err = s.checkCopy(ctx, owner, sb, "") // antes de apagar as cópias antigas
	}
	if err != nil {
		return cp.Blueprint{}, err
	}
	if err := s.pruneRepoBlueprints(ctx, owner, repo); err != nil {
		return cp.Blueprint{}, err
	}
	req.privateRepo = repo
	b, err := s.Save(ctx, owner, sandboxID, req)
	if err != nil {
		return cp.Blueprint{}, err
	}
	return b, s.store.SetRepoBlueprint(ctx, owner.ID, repo, b.ID)
}

// pruneRepoBlueprints apaga as cópias antigas sem uso e recusa passar do limite.
func (s *Service) pruneRepoBlueprints(ctx context.Context, owner cp.User, repo string) error {
	saved, err := s.store.ListBlueprints(ctx)
	if err != nil {
		return err
	}
	current, err := s.store.RepoBlueprint(ctx, owner.ID, repo)
	if err != nil && !errors.Is(err, cp.ErrNotFound) {
		return err
	}
	kept := 0
	for _, b := range saved {
		if !b.Private || b.CreatedBy != owner.ID || b.Repo != repo {
			continue
		}
		// O que está valendo fica até o novo existir.
		if b.ID != current {
			err := s.Delete(ctx, owner, b.ID)
			if err == nil {
				continue
			}
			if !errors.Is(err, cp.ErrConflict) { // ErrConflict: em uso
				return err
			}
		}
		kept++
	}
	if kept >= maxRepoBlueprints {
		return fmt.Errorf("%w: já há %d blueprints deste repositório em uso por sandboxes", cp.ErrConflict, kept)
	}
	return nil
}

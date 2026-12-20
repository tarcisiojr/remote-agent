package controlplane

import (
	"context"
	"errors"
	"fmt"
	"slices"
)

// AutoBlueprint deixa a plataforma escolher: o que o agente definiu para o
// repositório ou, sem isso, o primeiro do catálogo.
const AutoBlueprint = "auto"

// maxRepoBlueprints limita as cópias de workspace que os agentes mantêm por
// repositório. As antigas só saem quando nenhuma sandbox as usa.
const maxRepoBlueprints = 3

// visible diz se a pessoa vê e usa o blueprint. O que um agente criou sozinho é
// só do dono: ele pode ter seguido conteúdo de terceiros, como uma issue.
func visible(b Blueprint, user User) bool { return !b.Private || b.CreatedBy == user.ID }

// UserBlueprints devolve os blueprints que a pessoa pode usar.
func (s *Service) UserBlueprints(ctx context.Context, user User) ([]Blueprint, error) {
	all, err := s.Blueprints(ctx)
	return slices.DeleteFunc(all, func(b Blueprint) bool { return !visible(b, user) }), err
}

// userBlueprint devolve um blueprint que a pessoa pode usar.
func (s *Service) userBlueprint(ctx context.Context, user User, id string) (Blueprint, error) {
	b, err := s.blueprint(ctx, id)
	if err == nil && !visible(b, user) {
		return Blueprint{}, fmt.Errorf("%w: blueprint %q não existe", ErrInvalidInput, id)
	}
	return b, err
}

// checkBlueprint confere a escolha de um gatilho ou agendamento.
func (s *Service) checkBlueprint(ctx context.Context, user User, id string) error {
	if id == AutoBlueprint {
		return nil
	}
	_, err := s.userBlueprint(ctx, user, id)
	return err
}

// chooseBlueprint resolve AutoBlueprint para o repositório; os demais passam.
func (s *Service) chooseBlueprint(ctx context.Context, user User, id, repoURL string) (Blueprint, error) {
	if id != AutoBlueprint {
		return s.userBlueprint(ctx, user, id)
	}
	if repoURL != "" {
		chosen, err := s.store.RepoBlueprint(ctx, user.ID, RepoKey(repoURL))
		if err != nil && !errors.Is(err, ErrNotFound) {
			return Blueprint{}, err
		}
		if err == nil {
			b, err := s.userBlueprint(ctx, user, chosen)
			if !errors.Is(err, ErrInvalidInput) { // apagado: segue para o padrão
				return b, err
			}
		}
	}
	return s.defaultBlueprint(ctx)
}

// defaultBlueprint é o primeiro do catálogo da empresa.
func (s *Service) defaultBlueprint(ctx context.Context) (Blueprint, error) {
	if len(s.builtin) == 0 {
		return Blueprint{}, fmt.Errorf("%w: a instalação não tem blueprints", ErrInvalidInput)
	}
	return s.blueprint(ctx, s.builtin[0].ID)
}

func (s *Service) agentRepo(ctx context.Context, sandboxID string) (Sandbox, User, string, error) {
	sb, owner, err := s.AgentSandbox(ctx, sandboxID)
	if err != nil {
		return sb, owner, "", err
	}
	if sb.RepoURL == "" {
		return sb, owner, "", fmt.Errorf("%w: esta sandbox não tem um repositório", ErrInvalidInput)
	}
	return sb, owner, RepoKey(sb.RepoURL), nil
}

// AgentUseBlueprint define o blueprint das próximas sandboxes automáticas do
// repositório em que o agente trabalha.
func (s *Service) AgentUseBlueprint(ctx context.Context, sandboxID, id string) (Blueprint, error) {
	_, owner, repo, err := s.agentRepo(ctx, sandboxID)
	if err != nil {
		return Blueprint{}, err
	}
	b, err := s.userBlueprint(ctx, owner, id)
	if err != nil {
		return Blueprint{}, err
	}
	if b.Private && b.Repo != repo {
		return Blueprint{}, fmt.Errorf("%w: %q foi preparado para outro repositório", ErrInvalidInput, b.Name)
	}
	if err := s.store.SetRepoBlueprint(ctx, owner.ID, repo, b.ID); err != nil {
		return Blueprint{}, err
	}
	s.Audit(ctx, owner, "blueprint.choose", b.ID, repo)
	return b, nil
}

// AgentCreateBlueprint copia o workspace para um blueprint só do dono e deste
// repositório, e passa a usá-lo nas próximas sandboxes automáticas. Não espera
// aprovação porque não alcança mais ninguém: para a equipe, há a proposta.
func (s *Service) AgentCreateBlueprint(ctx context.Context, sandboxID string, req SaveBlueprintRequest) (Blueprint, error) {
	_, owner, repo, err := s.agentRepo(ctx, sandboxID)
	if err != nil {
		return Blueprint{}, err
	}
	if err := s.pruneRepoBlueprints(ctx, owner, repo); err != nil {
		return Blueprint{}, err
	}
	req.privateRepo = repo
	b, err := s.SaveBlueprint(ctx, owner, sandboxID, req)
	if err != nil {
		return Blueprint{}, err
	}
	return b, s.store.SetRepoBlueprint(ctx, owner.ID, repo, b.ID)
}

// pruneRepoBlueprints apaga as cópias antigas sem uso e recusa passar do limite.
func (s *Service) pruneRepoBlueprints(ctx context.Context, owner User, repo string) error {
	saved, err := s.store.ListBlueprints(ctx)
	if err != nil {
		return err
	}
	current, err := s.store.RepoBlueprint(ctx, owner.ID, repo)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	kept := 0
	for _, b := range saved {
		if !b.Private || b.CreatedBy != owner.ID || b.Repo != repo {
			continue
		}
		// O que está valendo fica até o novo existir.
		if b.ID != current {
			err := s.DeleteBlueprint(ctx, owner, b.ID)
			if err == nil {
				continue
			}
			if !errors.Is(err, ErrConflict) { // ErrConflict: em uso
				return err
			}
		}
		kept++
	}
	if kept >= maxRepoBlueprints {
		return fmt.Errorf("%w: já há %d blueprints deste repositório em uso por sandboxes", ErrConflict, kept)
	}
	return nil
}

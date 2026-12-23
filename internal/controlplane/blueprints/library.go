package blueprints

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"

	cp "remote-agents/internal/controlplane"
)

// LibraryStore é o que a consulta de blueprints lê do banco.
type LibraryStore interface {
	ListBlueprints(ctx context.Context) ([]cp.Blueprint, error)
	ReadyBlueprintVersions(ctx context.Context) ([]cp.BlueprintVersion, error)
	RepoBlueprint(ctx context.Context, ownerID, repo string) (string, error)
}

// Library consulta os blueprints: os do catálogo e os salvos, com as edições em
// vigor, e qual deles cada pessoa pode usar.
type Library struct {
	store   LibraryStore
	builtin []cp.Blueprint
	log     *slog.Logger
}

// NewLibrary cria a consulta sobre os blueprints embutidos e os salvos.
func NewLibrary(store LibraryStore, builtin []cp.Blueprint, log *slog.Logger) *Library {
	return &Library{store: store, builtin: builtin, log: log}
}

// All devolve os embutidos e os salvos, com as edições em vigor.
func (l *Library) All(ctx context.Context) ([]cp.Blueprint, error) {
	saved, err := l.store.ListBlueprints(ctx)
	if err != nil {
		return nil, err
	}
	ready, err := l.store.ReadyBlueprintVersions(ctx)
	if err != nil {
		return nil, err
	}
	edits := make(map[string]cp.BlueprintVersion, len(ready))
	for _, v := range ready {
		edits[v.BlueprintID] = v
	}
	all := append(append([]cp.Blueprint{}, l.builtin...), saved...)
	for i, b := range all {
		if v, ok := edits[b.ID]; ok {
			if all[i], err = applyVersion(b, v); err != nil {
				l.log.ErrorContext(ctx, "versão de blueprint ilegível; valendo a original", "blueprint", b.ID, "versao", v.Version, "erro", err)
			}
		}
	}
	return all, nil
}

// ByID devolve um blueprint sem conferir quem pode usá-lo.
func (l *Library) ByID(ctx context.Context, id string) (cp.Blueprint, error) {
	all, err := l.All(ctx)
	if err != nil {
		return cp.Blueprint{}, err
	}
	for _, b := range all {
		if b.ID == id {
			return b, nil
		}
	}
	return cp.Blueprint{}, notThere(id)
}

// original devolve o blueprint sem as edições; ErrNotFound se ele não existe.
func (l *Library) original(ctx context.Context, id string) (cp.Blueprint, error) {
	saved, err := l.store.ListBlueprints(ctx)
	if err != nil {
		return cp.Blueprint{}, err
	}
	all := append(slices.Clone(l.builtin), saved...)
	i := slices.IndexFunc(all, func(b cp.Blueprint) bool { return b.ID == id })
	if i < 0 {
		return cp.Blueprint{}, cp.ErrNotFound
	}
	return all[i], nil
}

func notThere(id string) error {
	return fmt.Errorf("%w: blueprint %q não existe", cp.ErrInvalidInput, id)
}

// ForUser devolve os blueprints que a pessoa pode usar. O que um agente criou
// sozinho é só do dono: ele pode ter seguido conteúdo de terceiros, como uma issue.
func (l *Library) ForUser(ctx context.Context, user cp.User) ([]cp.Blueprint, error) {
	all, err := l.All(ctx)
	return slices.DeleteFunc(all, func(b cp.Blueprint) bool { return !b.UsableBy(user) }), err
}

// UserBlueprint devolve um blueprint que a pessoa pode usar.
func (l *Library) UserBlueprint(ctx context.Context, user cp.User, id string) (cp.Blueprint, error) {
	b, err := l.ByID(ctx, id)
	if err == nil && !b.UsableBy(user) {
		return cp.Blueprint{}, notThere(id)
	}
	return b, err
}

// Check confere a escolha de um gatilho ou agendamento.
func (l *Library) Check(ctx context.Context, user cp.User, id string) error {
	if id == cp.AutoBlueprint {
		return nil
	}
	_, err := l.UserBlueprint(ctx, user, id)
	return err
}

// Choose resolve AutoBlueprint para o repositório; os demais passam.
func (l *Library) Choose(ctx context.Context, user cp.User, id, repoURL string) (cp.Blueprint, error) {
	if id != cp.AutoBlueprint {
		return l.UserBlueprint(ctx, user, id)
	}
	if repoURL != "" {
		chosen, err := l.store.RepoBlueprint(ctx, user.ID, cp.RepoKey(repoURL))
		if err != nil && !errors.Is(err, cp.ErrNotFound) {
			return cp.Blueprint{}, err
		}
		if err == nil {
			b, err := l.UserBlueprint(ctx, user, chosen)
			if !errors.Is(err, cp.ErrInvalidInput) { // apagado: segue para o padrão
				return b, err
			}
		}
	}
	return l.Default(ctx)
}

// Default é o primeiro do catálogo da empresa.
func (l *Library) Default(ctx context.Context) (cp.Blueprint, error) {
	if len(l.builtin) == 0 {
		return cp.Blueprint{}, fmt.Errorf("%w: a instalação não tem blueprints", cp.ErrInvalidInput)
	}
	return l.ByID(ctx, l.builtin[0].ID)
}

// hasAgent diz se o comando é um agente que a plataforma conhece ou o de um
// blueprint do catálogo da empresa.
func (l *Library) hasAgent(command string) bool {
	return cp.KnownAgentCommand(command) || slices.ContainsFunc(l.builtin, func(b cp.Blueprint) bool { return b.SessionInit == command })
}

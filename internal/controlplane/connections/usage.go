package connections

import (
	"context"
	"errors"
	"slices"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/scm"
)

// Usage é o que usa uma conta e deixaria de funcionar sem ela.
type Usage struct {
	Sandboxes []SandboxUse `json:"sandboxes"`
	Triggers  []TriggerUse `json:"triggers"`
}

// SandboxUse é uma sandbox que usa a conta.
type SandboxUse struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	RepoURL string `json:"repoUrl"`
}

// TriggerUse é um gatilho ou agendamento que usa a conta.
type TriggerUse struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	RepoURL  string `json:"repoUrl"`
	Schedule bool   `json:"schedule"`

	provider, teamID string
}

// Match é a conta que um repositório usaria, para a pessoa ver antes de criar
// uma sandbox ou um gatilho.
type Match struct {
	// ConnectionID é a escolhida; vazio, Reason diz o motivo (cp.Account*).
	ConnectionID string `json:"connectionId"`
	Reason       string `json:"reason"`
	// Blocked diz quem não deixa trabalhar neste repositório; vazio, pode.
	Blocked string `json:"blocked"`
	// Candidates são todas as contas da pessoa no servidor do repositório.
	Candidates []cp.Connection `json:"candidates"`
}

// Match escolhe, entre as contas da pessoa, a do repositório. teamID e
// connectionID são o time e a conta que ela já escolheu; podem ser vazios.
func (s *Service) Match(ctx context.Context, user cp.User, repoURL, teamID, connectionID string) (Match, error) {
	if err := cp.ValidateRepoURL(repoURL); err != nil {
		return Match{}, err
	}
	if err := cp.CheckShare(user, teamID); err != nil {
		return Match{}, err
	}
	blocked := ""
	err := s.accounts.CheckRepo(ctx, cp.RepoUse{OwnerID: user.ID, TeamID: teamID, ConnectionID: connectionID, RepoURL: repoURL})
	switch {
	case cp.RepoDenied(err):
		blocked = err.Error()
	case err != nil && !errors.Is(err, cp.ErrSecretsUnavailable): // contas ainda sendo importadas: criar diz isso
		return Match{}, err
	}
	conns, err := s.store.ListConnections(ctx, user.ID)
	if err != nil {
		return Match{}, err
	}
	chosen, reason := cp.PickConnection(conns, "", repoURL)
	return Match{ConnectionID: chosen.ID, Reason: reason, Blocked: blocked, Candidates: slices.DeleteFunc(conns, func(c cp.Connection) bool {
		return !scm.SameHost(repoURL, c.BaseURL)
	})}, nil
}

// Usage diz o que usa a conta, inclusive o que chega a ela pela regra automática.
func (s *Service) Usage(ctx context.Context, user cp.User, id string) (Usage, error) {
	c, err := s.get(ctx, user, cp.ViewConnection, id)
	if err != nil {
		return Usage{}, err
	}
	return s.usage(ctx, c)
}

func (s *Service) usage(ctx context.Context, c cp.Connection) (Usage, error) {
	conns, err := s.store.ListConnections(ctx, c.OwnerID)
	if err != nil {
		return Usage{}, err
	}
	sandboxes, triggers, err := s.resources(ctx, c.OwnerID)
	if err != nil {
		return Usage{}, err
	}
	uses := func(boundID, repoURL string) bool {
		chosen, reason := cp.PickConnection(conns, boundID, repoURL)
		return repoURL != "" && reason == "" && chosen.ID == c.ID
	}
	out := Usage{Sandboxes: []SandboxUse{}, Triggers: []TriggerUse{}}
	for _, sb := range sandboxes {
		// A reserva é do gatilho, que já está na lista.
		if sb.Pool == "" && uses(sb.ConnectionID, sb.RepoURL) {
			out.Sandboxes = append(out.Sandboxes, SandboxUse{ID: sb.ID, Title: sb.Title, RepoURL: sb.RepoURL})
		}
	}
	for _, t := range triggers {
		if uses(t.ConnectionID, t.RepoURL) {
			out.Triggers = append(out.Triggers, TriggerUse{ID: t.ID, Name: t.Name, RepoURL: t.RepoURL, Schedule: t.IsSchedule(), provider: t.Provider, teamID: t.TeamID})
		}
	}
	return out, nil
}

// resources são as sandboxes e os gatilhos da pessoa.
func (s *Service) resources(ctx context.Context, ownerID string) ([]cp.Sandbox, []cp.Trigger, error) {
	sandboxes, err := s.store.ListSandboxes(ctx, cp.OwnedBy(ownerID))
	if err != nil {
		return nil, nil, err
	}
	triggers, err := s.store.ListTriggers(ctx, cp.OwnedBy(ownerID))
	return slices.DeleteFunc(sandboxes, func(sb cp.Sandbox) bool { return sb.State == cp.StateDeleting }), triggers, err
}

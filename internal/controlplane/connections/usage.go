package connections

import (
	"context"
	"errors"
	"slices"

	cp "remote-agents/internal/controlplane"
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
	// Owner é de quem ela é, na conta de um time.
	Owner string `json:"owner,omitempty"`
}

// TriggerUse é um gatilho ou agendamento que usa a conta.
type TriggerUse struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	RepoURL  string `json:"repoUrl"`
	Schedule bool   `json:"schedule"`
	// Owner é de quem ele é, na conta de um time.
	Owner string `json:"owner,omitempty"`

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
	// Candidates são as contas da pessoa no servidor do repositório e as do time
	// liberadas para ele.
	Candidates []cp.Connection `json:"candidates"`
}

// MatchQuery é o recurso que a pessoa está criando ou mudando.
type MatchQuery struct {
	RepoURL string
	// TeamID e ConnectionID são o time e a conta que ela já escolheu; podem ser vazios.
	TeamID, ConnectionID string
	// Unattended é um gatilho ou agendamento: num novo, a conta do time vem antes.
	Unattended bool
	// Existing é um recurso que já existe: a conta do time não entra sozinha nele.
	Existing bool
}

// Match escolhe, entre as contas da pessoa e as do time, a do repositório.
func (s *Service) Match(ctx context.Context, user cp.User, q MatchQuery) (Match, error) {
	if err := cp.ValidateRepoURL(q.RepoURL); err != nil {
		return Match{}, err
	}
	if err := cp.CheckShare(user, q.TeamID); err != nil {
		return Match{}, err
	}
	blocked := ""
	use := cp.RepoUse{OwnerID: user.ID, TeamID: q.TeamID, ConnectionID: q.ConnectionID, RepoURL: q.RepoURL, New: !q.Existing, Unattended: q.Unattended}
	err := s.accounts.CheckRepo(ctx, use)
	switch {
	case cp.RepoDenied(err):
		blocked = err.Error()
	case err != nil && !errors.Is(err, cp.ErrSecretsUnavailable): // contas ainda sendo importadas: criar diz isso
		return Match{}, err
	}
	use.ConnectionID = ""
	chosen, reason, candidates, err := s.accounts.Candidates(ctx, use)
	if err != nil {
		return Match{}, err
	}
	return Match{ConnectionID: chosen.ID, Reason: reason, Blocked: blocked, Candidates: candidates}, nil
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
	if c.TeamID != "" {
		return s.teamUsage(ctx, c)
	}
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

// teamUsage são os recursos do time que usam a conta dele. Ela nunca chega a um
// que já existia sem ser escolhida: basta olhar a gravada.
func (s *Service) teamUsage(ctx context.Context, c cp.Connection) (Usage, error) {
	reach := cp.Reach{TeamIDs: []string{c.TeamID}}
	sandboxes, err := s.store.ListSandboxes(ctx, reach)
	if err != nil {
		return Usage{}, err
	}
	triggers, err := s.store.ListTriggers(ctx, reach)
	if err != nil {
		return Usage{}, err
	}
	members, err := s.store.ListMembers(ctx, c.TeamID)
	if err != nil {
		return Usage{}, err
	}
	names := map[string]string{}
	for _, m := range members {
		names[m.UserID] = m.Name
	}
	out := Usage{Sandboxes: []SandboxUse{}, Triggers: []TriggerUse{}}
	for _, sb := range sandboxes {
		if sb.Pool == "" && sb.ConnectionID == c.ID && sb.State != cp.StateDeleting {
			out.Sandboxes = append(out.Sandboxes, SandboxUse{ID: sb.ID, Title: sb.Title, RepoURL: sb.RepoURL, Owner: names[sb.OwnerID]})
		}
	}
	for _, t := range triggers {
		if t.ConnectionID == c.ID {
			out.Triggers = append(out.Triggers, TriggerUse{ID: t.ID, Name: t.Name, RepoURL: t.RepoURL, Schedule: t.IsSchedule(), Owner: names[t.OwnerID], provider: t.Provider, teamID: t.TeamID})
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

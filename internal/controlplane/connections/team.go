package connections

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/scm"
)

// ErrPersonalAccount pede confirmação para cadastrar no time uma conta que
// alguém já usa como pessoal: todos do time agiriam com o nome dessa pessoa.
var ErrPersonalAccount = errors.New("esta conta é de uma pessoa")

// Team são as mesmas operações sobre as contas de um time. Quem as cadastra é
// quem cuida dele; os membros só as veem e usam.
func (s *Service) Team(id string) *Service {
	team := *s
	team.teamID = id
	return &team
}

// action é a ação numa conta pessoal como a autorização a conhece para o
// titular: na do time, tudo que não é ver é de quem cuida delas.
func (s *Service) action(asked cp.Action) cp.Action {
	if s.teamID == "" || asked == cp.ViewTeamAccounts {
		return asked
	}
	return cp.ManageTeamAccounts
}

// auditName é o nome da ação na auditoria.
func (s *Service) auditName(verb string) string {
	if s.teamID == "" {
		return "connection." + verb
	}
	return "team.connection_" + verb
}

// rules são as regras das contas de time neste time.
func (s *Service) rules(ctx context.Context) (cp.TeamAccountRules, error) {
	org, err := s.store.Organization(ctx)
	if err != nil {
		return cp.TeamAccountRules{}, err
	}
	team, err := s.store.GetTeam(ctx, s.teamID)
	if err != nil {
		return cp.TeamAccountRules{}, err
	}
	return cp.EffectiveRules(org.Policy, &team.Policy).TeamAccounts.Rules(), nil
}

// checkRepos recusa, na conta de um time, a lista aberta que a organização não permite.
func (s *Service) checkRepos(ctx context.Context, r cp.RepoRule) error {
	if s.teamID == "" || !r.All {
		return nil
	}
	rules, err := s.rules(ctx)
	if err == nil && !rules.AnyRepo {
		err = fmt.Errorf("%w: diga em quais repositórios ou grupos a conta do time trabalha; a organização não permite todos", cp.ErrInvalidInput)
	}
	return err
}

// checkShared confere se a conta do time não é a pessoal de alguém.
func (s *Service) checkShared(ctx context.Context, c cp.Connection) error {
	if s.teamID == "" {
		return nil
	}
	personal, err := s.store.PersonalConnectionExists(ctx, c.BaseURL, c.Username)
	if err == nil && personal {
		err = fmt.Errorf("%w: alguém já usa %s em %s como conta pessoal, e o time inteiro agiria com o nome dela; confirme para cadastrar assim mesmo",
			ErrPersonalAccount, c.Username, scm.Host(c.BaseURL))
	}
	return err
}

// maxMemberQueries é quantas perguntas ao servidor a busca de um membro faz.
const maxMemberQueries = 10

// memberRepositories são os repositórios liberados que têm o termo no caminho. O
// membro não pode descobrir que existem outros: o que se pergunta ao servidor
// sai só da lista da conta, que ele já vê, e nunca do que ele digitou. Assim nem
// a demora nem a falta de uma página dizem que algo ficou de fora.
func (s *Service) memberRepositories(ctx context.Context, p scm.Provider, c cp.Connection, token string, q RepoSearch) (RepoResults, error) {
	queries := memberQueries(c.Repositories)
	pages, errs := make([]scm.RepoPage, len(queries)), make([]error, len(queries))
	var wait sync.WaitGroup
	for i, term := range queries {
		wait.Go(func() {
			pages[i], errs[i] = p.Client.SearchRepositories(ctx, c.BaseURL, token, scm.RepoQuery{Term: term, Page: 1})
		})
	}
	wait.Wait()
	if err := errors.Join(errs...); err != nil {
		// O motivo do servidor pode citar o que ele achou.
		s.log.WarnContext(ctx, "busca de repositórios do time recusada", "conta", c.ID, "erro", err)
		return RepoResults{}, &RejectedError{p, errors.New("o servidor de código não respondeu à busca")}
	}
	paths := []string{}
	add := func(path string) {
		same := func(p string) bool { return strings.EqualFold(p, path) }
		if !slices.ContainsFunc(paths, same) && strings.Contains(strings.ToLower(path), strings.ToLower(q.Term)) {
			paths = append(paths, path)
		}
	}
	reached := []string{}
	for _, page := range pages {
		reached = append(reached, page.Paths...)
	}
	for _, path := range reached {
		add(path)
	}
	// O servidor responde só uma página, e uma lista longa nem é toda perguntada:
	// as entradas entram direto, menos a que se sabe que é um grupo.
	for _, entry := range c.Repositories.Only {
		path := entryPath(entry)
		inside := func(p string) bool { return strings.HasPrefix(strings.ToLower(p), strings.ToLower(path)+"/") }
		if strings.Contains(path, "/") && !slices.ContainsFunc(reached, inside) {
			add(path)
		}
	}
	out, err := s.found(ctx, c, c.TeamID, paths)
	out.Items = slices.DeleteFunc(out.Items, func(r RepoFound) bool { return !r.Allowed })
	return out, err
}

// entryPath é a entrada da lista sem o servidor.
func entryPath(entry string) string {
	_, path, _ := strings.Cut(entry, "/")
	return path
}

// memberQueries são os caminhos da lista; numa lista longa, só os grupos do
// começo deles. Com "todos", uma pergunta só, sem termo.
func memberQueries(r cp.RepoRule) []string {
	if r.All {
		return []string{""}
	}
	whole, groups := []string{}, []string{}
	for _, entry := range r.Only {
		path := entryPath(entry)
		group, _, _ := strings.Cut(path, "/")
		whole = append(whole, path)
		if !slices.Contains(groups, group) {
			groups = append(groups, group)
		}
	}
	if len(whole) <= maxMemberQueries {
		return whole
	}
	return groups[:min(len(groups), maxMemberQueries)]
}

// effective é a conta do time com a lista que vale agora: "todos" só se a
// organização permite. Desligada, a conta não serve nem para procurar.
func (s *Service) effective(ctx context.Context, c cp.Connection) (cp.Connection, error) {
	rules, err := s.rules(ctx)
	if err == nil && !rules.Enabled {
		err = cp.ErrTeamAccountsOff
	}
	c.Repositories = rules.List(c.Repositories)
	return c, err
}

// TeamAccount é a conta de um time como quem é dele a vê.
type TeamAccount struct {
	cp.Connection
	// CreatedBy é o nome de quem a cadastrou. Só quem cuida das contas o recebe.
	CreatedBy string `json:"createdBy,omitempty"`
}

// TeamAccounts são as contas do time e as regras delas.
type TeamAccounts struct {
	Rules cp.TeamAccountRules `json:"rules"`
	Items []TeamAccount       `json:"items"`
}

// Accounts são as contas do time, por nome, para quem é dele ou cuida delas.
func (s *Service) Accounts(ctx context.Context, user cp.User) (TeamAccounts, error) {
	conns, err := s.List(ctx, user)
	if err != nil {
		return TeamAccounts{}, err
	}
	rules, err := s.rules(ctx)
	if err != nil {
		return TeamAccounts{}, err
	}
	manages := cp.Can(user, cp.ManageTeamAccounts, cp.Resource{TeamID: s.teamID})
	out := TeamAccounts{Rules: rules, Items: make([]TeamAccount, len(conns))}
	for i, c := range conns {
		out.Items[i].Connection = c
		if !manages || c.CreatedBy == "" {
			continue
		}
		u, err := s.store.GetUser(ctx, c.CreatedBy)
		if err != nil && !errors.Is(err, cp.ErrNotFound) {
			return TeamAccounts{}, err
		}
		out.Items[i].CreatedBy = u.Name
	}
	return out, nil
}

// DropTeam apaga os tokens das contas do time e, com nenhum a mais podendo
// entrar, chama then, que apaga o time e os registros. Se o cofre não responder,
// o time fica: sem ele, ninguém mais acharia os tokens.
func (s *Service) DropTeam(ctx context.Context, teamID string, then func() error) error {
	defer s.lock(teamID)()
	conns, err := s.store.TeamConnections(ctx, teamID)
	if err != nil {
		return err
	}
	for _, c := range conns {
		if err := s.vault.DeleteConnectionToken(ctx, c.ID); err != nil {
			return fmt.Errorf("%w: %w", cp.ErrSecretsUnavailable, err)
		}
	}
	if err := then(); err != nil {
		return err
	}
	for _, c := range conns {
		s.dropTokens(ctx, c)
		s.forgetRef(c.ID)
	}
	return nil
}

// describeList é a lista como a auditoria a guarda. A do time vai por extenso:
// é o que os membros passam a alcançar.
func describeList(c cp.Connection) string {
	if c.TeamID == "" || c.Repositories.All {
		return describeRepos(c.Repositories)
	}
	return "[" + strings.Join(c.Repositories.Only, " ") + "]"
}

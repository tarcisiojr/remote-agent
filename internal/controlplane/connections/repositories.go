package connections

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/scm"
)

const (
	maxSearchTerm = 100
	maxSearchPage = 1000
)

// searchTimeout é quanto a pessoa espera por uma busca no servidor de código.
const searchTimeout = 10 * time.Second

// RepoSearch procura repositórios com o token de uma conta.
type RepoSearch struct {
	Term string
	Page int // a partir de 1
	// TeamID é o time do recurso que usaria o repositório: a lista dele também vale.
	TeamID string
}

// RepoFound é um repositório que o token da conta alcança.
type RepoFound struct {
	// Name é como as listas o escrevem: servidor/caminho.
	Name string `json:"name"`
	URL  string `json:"url"`
	// Allowed diz se as listas da organização, do time e da conta o liberam.
	Allowed bool `json:"allowed"`
}

// RepoResults é um trecho da busca.
type RepoResults struct {
	Items []RepoFound `json:"items"`
	// NextPage é nulo quando não há mais o que procurar.
	NextPage *int `json:"nextPage"`
	// More diz que a instalação do App tem repositórios demais, e faltam alguns aqui.
	More bool `json:"more,omitempty"`
}

// Repositories procura no servidor, com o token da conta, os repositórios que
// ela alcança. Só o dono procura ou, na conta de um time, quem cuida dele; os
// membros recebem só os liberados (memberRepositories). O que volta não vai
// para os registros.
func (s *Service) Repositories(ctx context.Context, user cp.User, id string, q RepoSearch) (RepoResults, error) {
	action := cp.EditConnection
	if s.teamID != "" {
		action = cp.ViewTeamAccounts
	}
	c, err := s.get(ctx, user, action, id)
	if err != nil {
		return RepoResults{}, err
	}
	if c.TeamID != "" {
		if c, err = s.effective(ctx, c); err != nil {
			return RepoResults{}, err
		}
		q.TeamID = c.TeamID
	} else if err := cp.CheckShare(user, q.TeamID); err != nil {
		return RepoResults{}, err
	}
	q.Term = strings.TrimSpace(q.Term)
	if utf8.RuneCountInString(q.Term) > maxSearchTerm || strings.ContainsFunc(q.Term, cp.HiddenRune) {
		return RepoResults{}, fmt.Errorf("%w: procure por até %d caracteres", cp.ErrInvalidInput, maxSearchTerm)
	}
	if q.Page < 1 || q.Page > maxSearchPage {
		return RepoResults{}, fmt.Errorf("%w: a página vai de 1 a %d", cp.ErrInvalidInput, maxSearchPage)
	}
	if c.Auth == cp.AuthInstallation {
		return s.installedRepositories(ctx, user, c, q)
	}
	p, token, err := s.token(ctx, c)
	if err != nil {
		return RepoResults{}, err
	}
	searching, cancel := context.WithTimeout(ctx, searchTimeout)
	defer cancel()
	if c.TeamID != "" && !cp.Can(user, cp.ManageTeamAccounts, c.Resource()) {
		return s.memberRepositories(searching, p, c, token, q)
	}
	page, err := p.Client.SearchRepositories(searching, c.BaseURL, token, scm.RepoQuery{Term: q.Term, Page: q.Page})
	if errors.Is(searching.Err(), context.DeadlineExceeded) {
		err = errors.New("a busca demorou demais")
	}
	if err != nil {
		return RepoResults{}, rejected(p, err)
	}
	out, err := s.found(ctx, c, q.TeamID, page.Paths)
	if err != nil {
		return RepoResults{}, err
	}
	if page.Next > 0 {
		out.NextPage = &page.Next
	}
	return out, nil
}

// found são os repositórios que o servidor devolveu, com o que as listas dizem de cada um.
func (s *Service) found(ctx context.Context, c cp.Connection, teamID string, paths []string) (RepoResults, error) {
	out := RepoResults{Items: []RepoFound{}}
	uses := []cp.RepoUse{}
	for _, path := range paths {
		if !scm.CleanPath(path) {
			continue // o caminho vem do servidor: só passa o que é um repositório
		}
		url := c.BaseURL + "/" + path
		out.Items = append(out.Items, RepoFound{Name: cp.RepoName(url), URL: url})
		uses = append(uses, cp.RepoUse{OwnerID: c.OwnerID, TeamID: teamID, ConnectionID: c.ID, RepoURL: url})
	}
	refusals, err := s.refusals(ctx, c, uses)
	if err != nil {
		return RepoResults{}, err
	}
	for i, why := range refusals {
		out.Items[i].Allowed = why == ""
	}
	return out, nil
}

// refusals diz, para cada uso da conta, quem não o deixa; vazio, pode.
func (s *Service) refusals(ctx context.Context, c cp.Connection, uses []cp.RepoUse) ([]string, error) {
	if c.TeamID == "" {
		return s.accounts.Refusals(ctx, uses)
	}
	return s.accounts.TeamRefusals(ctx, c, uses)
}

// Impact diz o que usa a conta e perderia o repositório se a lista dela passasse
// a ser rule.
func (s *Service) Impact(ctx context.Context, user cp.User, id string, rule cp.RepoRule) (Usage, error) {
	c, err := s.get(ctx, user, cp.EditConnection, id)
	if err != nil {
		return Usage{}, err
	}
	if rule, err = rule.Clean(c.BaseURL); err != nil {
		return Usage{}, err
	}
	usage, err := s.usage(ctx, c)
	if err != nil {
		return Usage{}, err
	}
	stays := func(repoURL string) bool { return !c.Repositories.Allows(repoURL) || rule.Allows(repoURL) }
	usage.Sandboxes = slices.DeleteFunc(usage.Sandboxes, func(u SandboxUse) bool { return stays(u.RepoURL) })
	usage.Triggers = slices.DeleteFunc(usage.Triggers, func(u TriggerUse) bool { return stays(u.RepoURL) })
	return usage, nil
}

// token é o token da conta, com o servidor dela.
func (s *Service) token(ctx context.Context, c cp.Connection) (scm.Provider, string, error) {
	p, ok := s.scm.ByID(c.Provider)
	if !ok {
		return scm.Provider{}, "", cp.ErrNotFound
	}
	token, err := s.ConnectionToken(ctx, c)
	if err != nil {
		return scm.Provider{}, "", cp.TokenError(err)
	}
	if token == "" {
		return scm.Provider{}, "", cp.TokenMissing(c)
	}
	return p, token, nil
}

// describeRepos diz na auditoria o tamanho da lista. Os nomes ficam de fora: a
// conta é pessoal, e a auditoria não é só do dono.
func describeRepos(r cp.RepoRule) string {
	if r.All {
		return "todos"
	}
	return fmt.Sprintf("só %d", len(r.Only))
}

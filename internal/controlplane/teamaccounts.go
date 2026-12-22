package controlplane

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"remote-agents/internal/controlplane/scm"
)

// Este arquivo diz quando a conta de código de um time (um robô) serve a um
// recurso. Quem escolhe entre as contas é PickConnection.

// MaxTeamConnections é quantas contas de código cada time cadastra.
const MaxTeamConnections = 10

// TeamAccountPolicy são as regras das contas de time, com a origem de cada valor.
type TeamAccountPolicy struct {
	// Enabled deixa o time cadastrar e usar contas.
	Enabled Toggle `json:"enabled"`
	// AnyRepo deixa a lista de uma conta ser "todos os repositórios".
	AnyRepo Toggle `json:"anyRepo"`
}

// effectiveTeamAccounts junta a escolha da organização, que as permite, e a do
// time, que as recusa. Sem escolha da organização, ficam desligadas, e a lista de
// cada uma, fechada. Sem contas, não há lista a abrir.
func effectiveTeamAccounts(org, team TeamPolicy) TeamAccountPolicy {
	p := TeamAccountPolicy{Enabled: onlyOff(switched(org.TeamAccounts, false), new(!team.NoTeamAccounts)), AnyRepo: switched(org.TeamAccountsAnyRepo, false)}
	if !p.Enabled.Value {
		p.AnyRepo = p.Enabled
	}
	return p
}

// Rules são só os valores.
func (p TeamAccountPolicy) Rules() TeamAccountRules {
	return TeamAccountRules{Enabled: p.Enabled.Value, AnyRepo: p.AnyRepo.Value}
}

// TeamAccountRules são as regras das contas de time em vigor num time.
type TeamAccountRules struct {
	// Enabled deixa o time cadastrar e usar contas.
	Enabled bool `json:"enabled"`
	// AnyRepo deixa a lista de uma conta ser "todos os repositórios".
	AnyRepo bool `json:"anyRepo"`
}

// List é a lista que vale para uma conta do time: "todos" sem permissão da
// organização não libera nada.
func (r TeamAccountRules) List(repos RepoRule) RepoRule {
	if repos.All && !r.AnyRepo {
		return RepoRule{Only: []string{}}
	}
	return repos
}

// ErrTeamAccountsOff recusa o cadastro onde as contas de time estão desligadas.
var ErrTeamAccountsOff = fmt.Errorf("%w: %s", ErrConflict, teamAccountsOff)

const teamAccountsOff = "as contas de código do time estão desligadas; quem administra a plataforma pode ligá-las em Times"

// teamAccounts são as contas do time que o dono do recurso pode usar agora: ele
// ainda é do time e opera agentes. off diz que há contas, mas estão desligadas.
// Só o recurso do time as usa, e quem sai leva os recursos dele para fora.
func (a *Accounts) teamAccounts(ctx context.Context, use RepoUse) (conns []Connection, off bool, err error) {
	if use.TeamID == "" {
		return nil, false, nil
	}
	owner, err := a.store.GetUser(ctx, use.OwnerID)
	if errors.Is(err, ErrNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	m, member := owner.membership(use.TeamID)
	if !member || owner.Disabled || !Can(owner, UseTeamAccount, Resource{TeamID: use.TeamID}) {
		return nil, false, nil
	}
	if conns, err = a.store.TeamConnections(ctx, use.TeamID); err != nil {
		return nil, false, err
	}
	conns = slices.Clone(conns)
	rules := EffectiveRules(m.Org, &m.Team).TeamAccounts.Rules()
	for i := range conns {
		conns[i].Repositories = rules.List(conns[i].Repositories)
	}
	return conns, !rules.Enabled, nil
}

// pick escolhe a conta do recurso entre as da pessoa e, se ele é de um time, as
// do time. A pessoal vem antes: a do time só entra sozinha num recurso novo da
// pessoa (use.New) que não tem nenhuma conta dela no servidor.
func (a *Accounts) pick(ctx context.Context, conns []Connection, use RepoUse) (Connection, string, error) {
	chosen, reason := PickConnection(conns, use.ConnectionID, use.RepoURL)
	if reason != AccountGone && (reason != AccountNone || !use.New) {
		return chosen, reason, nil
	}
	ofTeam, off, err := a.teamAccounts(ctx, use)
	if err != nil || len(ofTeam) == 0 {
		return Connection{}, reason, err
	}
	bot, why := PickConnection(ofTeam, use.ConnectionID, use.RepoURL)
	switch {
	case use.ConnectionID == "" && (off || why == AccountRefused):
		// Ninguém a escolheu: o repositório segue sem conta, como se ela não existisse.
		return Connection{}, reason, nil
	case why == "" && off:
		return Connection{}, "", &RepoDeniedError{RepoLevelTeamAccounts, RepoName(use.RepoURL)}
	}
	return bot, why, nil
}

// Candidates escolhe a conta como Connection e diz entre quais: as da pessoa no
// servidor do repositório e as do time liberadas para ele. Não confere as listas
// da organização e do time.
func (a *Accounts) Candidates(ctx context.Context, use RepoUse) (chosen Connection, reason string, all []Connection, err error) {
	conns, err := a.store.ListConnections(ctx, use.OwnerID)
	if err != nil {
		return Connection{}, "", nil, err
	}
	if chosen, reason, err = a.pick(ctx, conns, use); err != nil {
		return Connection{}, "", nil, err
	}
	ofTeam, off, err := a.teamAccounts(ctx, use)
	if err != nil {
		return Connection{}, "", nil, err
	}
	if !off && !use.Unattended {
		conns = append(conns, slices.DeleteFunc(ofTeam, func(c Connection) bool { return !c.Repositories.Allows(use.RepoURL) })...)
	}
	return chosen, reason, slices.DeleteFunc(conns, func(c Connection) bool { return !scm.SameHost(use.RepoURL, c.BaseURL) }), nil
}

// TeamRefusals diz, para cada repositório, quem não deixa trabalhar nele com a
// conta do time; vazio, pode. Não depende de quem pergunta.
func (a *Accounts) TeamRefusals(ctx context.Context, c Connection, uses []RepoUse) ([]string, error) {
	once := a.once()
	out := make([]string, len(uses))
	for i, use := range uses {
		err := once.checkRules(ctx, RepoUse{TeamID: c.TeamID, RepoURL: use.RepoURL}, &c)
		if err != nil && !RepoDenied(err) {
			return nil, err
		}
		if err != nil {
			out[i] = err.Error()
		}
	}
	return out, nil
}

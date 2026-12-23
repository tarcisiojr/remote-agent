package controlplane

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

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
	if use.TeamID == "" || use.ByToken {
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

// ownerStopped é a perda da conta do time porque o dono do recurso não pode mais
// ter agentes; nil, o motivo é outro.
func (a *Accounts) ownerStopped(ctx context.Context, use RepoUse) error {
	owner, err := a.store.GetUser(ctx, use.OwnerID)
	switch {
	case errors.Is(err, ErrNotFound):
		return nil
	case err != nil:
		return err
	case owner.Disabled:
		return &AccountMissingError{"", AccountGone, "o acesso de quem é dono está bloqueado, e a conta de código do time não trabalha em nome dessa pessoa"}
	case CheckOperator(owner) != nil:
		return &AccountMissingError{"", AccountGone, "o papel de quem é dono não deixa mais usar agentes, e a conta de código do time não trabalha em nome dessa pessoa"}
	}
	return nil
}

// pick escolhe a conta do recurso entre as da pessoa e, se ele é de um time, as
// do time. A pessoal vem antes: a do time só entra sozinha num recurso novo da
// pessoa (use.New) que não tem nenhuma conta dela no servidor. Num gatilho ou
// agendamento novo é o contrário: ninguém está à frente dele, e a do time que
// está liberada para o repositório vem antes.
func (a *Accounts) pick(ctx context.Context, conns []Connection, use RepoUse) (Connection, string, error) {
	if use.New && use.Unattended && use.ConnectionID == "" {
		ofTeam, off, err := a.teamAccounts(ctx, use)
		if err != nil {
			return Connection{}, "", err
		}
		if bot, why := PickConnection(ofTeam, "", use.RepoURL); !off && (why == "" || why == AccountAmbiguous) {
			return bot, why, nil
		}
	}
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
	if !off {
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

// Commanders é quem comanda o agente num gatilho de repositório.
type Commanders struct {
	// Users são os usuários do servidor que o agente obedece.
	Users []string
	// Ignored são os liberados que não comandam, por serem contas de um time.
	Ignored []string
	// Robots são as contas do time no servidor e as de App instalado, de qualquer time:
	// o que elas escrevem não é um comando nem um aviso de quem foi recusado.
	Robots []string
	// Owner indica que o dono do gatilho tem uma conta pessoal no servidor.
	Owner bool
}

// Allows diz se o usuário comanda o agente.
func (c Commanders) Allows(username string) bool { return username != "" && hasFold(c.Users, username) }

// IsRobot diz se o usuário é uma conta do time.
func (c Commanders) IsRobot(username string) bool { return hasFold(c.Robots, username) }

func hasFold(list []string, name string) bool {
	return slices.ContainsFunc(list, func(o string) bool { return strings.EqualFold(o, name) })
}

// PersonalCommanders é quem comanda o gatilho que age com a conta de uma
// pessoa: ela, pelo usuário dessa conta, e quem ela liberou.
func PersonalCommanders(t Trigger, c Connection) Commanders {
	if c.Username == "" {
		return Commanders{}
	}
	return Commanders{Users: append([]string{c.Username}, t.AllowedUsers...)}
}

// Commanders é quem comanda o agente de um gatilho que age com a conta c. Com a
// de um time, que é de todos, comandam os usuários das contas pessoais do dono
// naquele servidor e quem ele liberou. Um robô nunca comanda: ele obedeceria a
// si mesmo.
func (a *Accounts) Commanders(ctx context.Context, t Trigger, c Connection) (Commanders, error) {
	if t.IsTool() || t.IsSchedule() {
		return Commanders{}, nil // quem aciona é o segredo ou o relógio
	}
	if c.TeamID == "" {
		return a.besideRobots(ctx, t, c)
	}
	mine, err := a.store.ListConnections(ctx, t.OwnerID)
	if err != nil {
		return Commanders{}, err
	}
	ofTeam, err := a.store.TeamConnections(ctx, c.TeamID)
	if err != nil {
		return Commanders{}, err
	}
	apps, err := a.store.AppRobots(ctx)
	if err != nil {
		return Commanders{}, err
	}
	out := Commanders{Robots: append(usernamesAt(ofTeam, c.BaseURL), usernamesAt(apps, c.BaseURL)...)}
	for _, name := range usernamesAt(mine, c.BaseURL) {
		if !out.IsRobot(name) && !out.Allows(name) {
			out.Users = append(out.Users, name)
			out.Owner = true
		}
	}
	for _, name := range t.AllowedUsers {
		switch {
		case out.IsRobot(name):
			out.Ignored = append(out.Ignored, name)
		case !out.Allows(name):
			out.Users = append(out.Users, name)
		}
	}
	return out, nil
}

// besideRobots é quem comanda o gatilho com a conta pessoal c. Os robôs do time dele e os
// de App instalado também não comandam: um deles move cartões e comenta no mesmo lugar, a
// mando de outro gatilho. A própria conta c fica: é a pessoa.
func (a *Accounts) besideRobots(ctx context.Context, t Trigger, c Connection) (Commanders, error) {
	out := PersonalCommanders(t, c)
	if c.Username == "" {
		return out, nil
	}
	apps, err := a.store.AppRobots(ctx)
	if err != nil {
		return Commanders{}, err
	}
	robots := usernamesAt(apps, c.BaseURL)
	if t.TeamID != "" {
		ofTeam, err := a.store.TeamConnections(ctx, t.TeamID)
		if err != nil {
			return Commanders{}, err
		}
		robots = append(robots, usernamesAt(ofTeam, c.BaseURL)...)
	}
	out.Robots = slices.DeleteFunc(robots, func(name string) bool { return strings.EqualFold(name, c.Username) })
	out.Users = slices.DeleteFunc(out.Users, func(name string) bool {
		robot := out.IsRobot(name)
		if robot {
			out.Ignored = append(out.Ignored, name)
		}
		return robot
	})
	return out, nil
}

// usernamesAt são os usuários das contas num servidor.
func usernamesAt(conns []Connection, baseURL string) []string {
	var out []string
	for _, c := range conns {
		if c.Username != "" && scm.SameHost(baseURL, c.BaseURL) {
			out = append(out, c.Username)
		}
	}
	return out
}

// CheckCommanders recusa o gatilho de repositório que age com a conta de um time
// e que ninguém comanda.
func CheckCommanders(t Trigger, c Connection, who Commanders) error {
	if c.TeamID == "" || t.IsTool() || t.IsSchedule() || len(who.Users) > 0 {
		return nil
	}
	return &AccountMissingError{c.Provider, AccountUncommanded, "ninguém pode comandar o agente: a conta do time não comanda, e o dono do gatilho não tem uma conta pessoal de " +
		scm.Host(c.BaseURL) + "; ele pode conectar a dele em Configurações ou liberar o usuário de alguém"}
}

// CheckBoardOwner recusa o quadro usado com a conta de um time, account, se o dono
// do gatilho não tem uma pessoal no servidor: ele leria e moveria, pelo robô,
// quadros de um lugar em que a plataforma não o conhece.
func CheckBoardOwner(account GitAccount) error {
	if account.TeamID == "" || account.Commanders.Owner {
		return nil
	}
	return &AccountMissingError{account.Provider, AccountUncommanded, "para acompanhar um quadro com a conta do time, o dono do gatilho precisa de uma conta pessoal de " +
		scm.Host(account.BaseURL) + "; ele pode conectar a dele em Configurações"}
}

// AccountLost diz se err é a perda da conta com que um recurso trabalha: ela
// sumiu, ou alguém deixou de permiti-la ou tirou o repositório da instalação dela. A falta de uma, num repositório que pode
// ser público, não é.
func AccountLost(err error) bool {
	var missing *AccountMissingError
	return RepoDenied(err) || errors.As(err, &missing) && (missing.Reason == AccountGone || missing.Reason == AccountUncommanded || missing.Reason == AccountOutside)
}

// CheckTrigger diz se o gatilho ainda pode trabalhar; ver GitAccounts.
func (a *Accounts) CheckTrigger(ctx context.Context, t Trigger) error {
	_, err := a.Connection(ctx, t.RepoUse())
	var missing *AccountMissingError
	if errors.As(err, &missing) && !AccountLost(err) {
		return nil
	}
	return err
}

// TriggerState é a situação de um gatilho ou agendamento.
type TriggerState struct {
	// Blocked é por que ele está parado; vazio, trabalha.
	Blocked string
	// TeamAccount é o usuário da conta do time com que ele age; vazio, é uma pessoal.
	TeamAccount string
	Commanders  Commanders
}

// TriggerStates é a situação de cada gatilho. Enquanto as contas antigas de
// alguém são importadas, não há recusa conhecida.
func (a *Accounts) TriggerStates(ctx context.Context, list []Trigger) ([]TriggerState, error) {
	once := a.once()
	out := make([]TriggerState, len(list))
	for i, t := range list {
		if t.RepoURL == "" {
			continue
		}
		c, err := once.Connection(ctx, t.RepoUse())
		if err == nil {
			if c.TeamID != "" {
				out[i].TeamAccount = c.Username
			}
			if c.Auth == AuthInstallation && c.Reconnect != "" {
				out[i].Blocked = ReconnectNeeded(c).Error()
				continue
			}
			if out[i].Commanders, err = once.Commanders(ctx, t, c); err == nil {
				err = CheckCommanders(t, c, out[i].Commanders)
			}
		}
		var missing *AccountMissingError
		switch {
		case AccountLost(err):
			out[i].Blocked = err.Error()
		case err != nil && !errors.As(err, &missing) && !errors.Is(err, ErrSecretsUnavailable):
			return nil, err
		}
	}
	return out, nil
}

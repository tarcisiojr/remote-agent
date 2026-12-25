// Package teams cuida da organização, dos times e de quem faz parte deles.
package teams

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/ids"
)

const maxName = 60

// Store é o que o serviço guarda e consulta.
type Store interface {
	cp.TeamStore
	cp.RepoRuleStore
	ListSandboxes(ctx context.Context, reach cp.Reach) ([]cp.Sandbox, error)
	ListTriggers(ctx context.Context, reach cp.Reach) ([]cp.Trigger, error)
	GetUser(ctx context.Context, id string) (cp.User, error)
	ListUsers(ctx context.Context) ([]cp.User, error)
}

// Sandboxes é o que o serviço das sandboxes faz por este: a auditoria e os
// prazos, que dependem dos times.
type Sandboxes interface {
	cp.Auditor
	FollowPolicies(ctx context.Context)
	// TeamVariablesHeld anota quais sandboxes têm variáveis do time antes de uma mudança
	// em quem as recebe; changed as avisa depois.
	TeamVariablesHeld(ctx context.Context, teamID, userID string) (changed func())
	// RefreshTaskVariables avisa as sandboxes de tarefas de que a regra delas mudou.
	RefreshTaskVariables(teamID string)
}

// Secrets é o que um time tem no cofre: as contas de código e as variáveis.
type Secrets interface {
	// DropTeam apaga os segredos e chama then, que apaga o time.
	DropTeam(ctx context.Context, teamID string, then func() error) error
}

// Service cria os times e muda quem faz parte deles. Tudo vai para a auditoria.
type Service struct {
	store   Store
	audit   Sandboxes
	secrets []Secrets
	// AccessChanged avisa que alguém saiu de um time ou que uma regra mudou, para
	// o que dependia disso acabar na hora; nil não avisa ninguém.
	AccessChanged func(ctx context.Context)
	// Leaving anota o que acaba junto com a saída de alguém do time, ou com o time
	// se userID é vazio; left é chamado depois que ela vale.
	Leaving func(ctx context.Context, teamID, userID string) (left func(ctx context.Context))
	// WouldBlock conta os blueprints em uso que as regras org deixariam sem abrir
	// sandboxes novas; nil não conta.
	WouldBlock func(ctx context.Context, org cp.TeamPolicy) (int, error)
}

func (s *Service) leaving(ctx context.Context, teamID, userID string) (left func(context.Context)) {
	if s.Leaving == nil {
		return func(context.Context) {}
	}
	return s.Leaving(ctx, teamID, userID)
}

// accessChanged termina mesmo que a pessoa feche a aba: a mudança já foi gravada.
func (s *Service) accessChanged(ctx context.Context) {
	if s.AccessChanged != nil {
		s.AccessChanged(context.WithoutCancel(ctx))
	}
}

// New cria o serviço. O que secrets guarda dos times vai junto com cada um.
func New(store Store, audit Sandboxes, secrets ...Secrets) *Service {
	return &Service{store: store, audit: audit, secrets: secrets}
}

func cleanName(name string) (string, error) {
	name = strings.Join(strings.Fields(name), " ")
	if name == "" || utf8.RuneCountInString(name) > maxName || strings.ContainsFunc(name, cp.HiddenRune) {
		return "", fmt.Errorf("%w: dê um nome de até %d caracteres", cp.ErrInvalidInput, maxName)
	}
	return name, nil
}

// describe diz, para a auditoria, o que mudou: de quanto para quanto, e o que
// ficou mais aberto.
func describe(oldName, name string, changes []cp.RuleChange) string {
	var parts []string
	if name != oldName {
		parts = append(parts, "nome de "+oldName+" para "+name)
	}
	for _, c := range changes {
		parts = append(parts, c.String())
	}
	if len(parts) == 0 {
		parts = append(parts, "sem mudanças")
	}
	return name + ": " + strings.Join(parts, "; ")
}

// PolicyChange é a troca das regras do time ou da organização.
type PolicyChange struct {
	// MaintainersEdit ausente é falso, o mais restrito.
	MaintainersEdit bool `json:"maintainersEdit"`
	// NoWebhooks ausente fica como está: quem não o conhece não reabre um time
	// fechado.
	NoWebhooks *bool `json:"noWebhooks,omitempty"`
	// BoardMovers é só da organização, e NoBoardMovers, só dos times. Ausentes,
	// ficam como estão.
	BoardMovers   *bool `json:"boardMovers,omitempty"`
	NoBoardMovers *bool `json:"noBoardMovers,omitempty"`
	// Limits é só dos times: ausente, fica como está; vazio, volta a herdar tudo.
	Limits *cp.TeamLimits `json:"limits,omitempty"`
	// Authorship ausente fica como está; vazio, volta a herdar tudo.
	Authorship *cp.Authorship `json:"authorship,omitempty"`
	// TeamAccounts e TeamAccountsAnyRepo são só da organização, e NoTeamAccounts,
	// só dos times. Ausentes, ficam como estão.
	TeamAccounts        *bool `json:"teamAccounts,omitempty"`
	TeamAccountsAnyRepo *bool `json:"teamAccountsAnyRepo,omitempty"`
	NoTeamAccounts      *bool `json:"noTeamAccounts,omitempty"`
	// PersonalTokensOff é só da organização. Ausente, fica como está.
	PersonalTokensOff *bool `json:"personalTokensOff,omitempty"`
	// Sharing ausente fica como está; vazio, volta a herdar tudo.
	Sharing *cp.Sharing `json:"sharing,omitempty"`
	// Git ausente fica como está; vazio, volta a herdar tudo.
	Git *cp.GitRules `json:"git,omitempty"`
	// Sandbox ausente fica como está; vazio, volta a herdar tudo, menos as regras dos editores
	// (editor, editorSeconds, webEditor, webEditorSeconds e webEditorMemoryMb). Essas, ausentes, ficam como estão, e com null voltam a herdar: quem não os conhece
	// não reabre um time fechado.
	Sandbox *cp.SandboxRules `json:"sandbox,omitempty"`
	// Blueprints ausente fica como está; vazio, volta a herdar tudo.
	Blueprints *cp.BlueprintRules `json:"blueprints,omitempty"`
	// Review ausente fica como está; vazio, volta a herdar tudo.
	Review *cp.ReviewRules `json:"review,omitempty"`
	// Fix ausente fica como está; vazio, volta a herdar tudo.
	Fix *cp.FixRules `json:"fix,omitempty"`
	// Recording ausente fica como está; vazio, volta a herdar tudo.
	Recording *cp.RecordingRules `json:"recording,omitempty"`
	// Split ausente fica como está; vazio, volta a herdar tudo.
	Split *cp.SplitRules `json:"split,omitempty"`
	// Login é só da organização. Ausente fica como está; vazio, volta ao padrão.
	Login *cp.LoginRules `json:"login,omitempty"`

	// unsaid devolve às regras novas os campos dos editores que o JSON não trouxe em sandbox.
	unsaid func(next *cp.SandboxRules, was cp.SandboxRules)
}

// UnmarshalJSON separa, nas regras do editor, o campo ausente do null.
func (c *PolicyChange) UnmarshalJSON(data []byte) error {
	type plain PolicyChange
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields() // o de fora não vale aqui dentro
	if err := dec.Decode((*plain)(c)); err != nil {
		return err
	}
	var said struct {
		Sandbox struct {
			Editor, EditorSeconds, WebEditor, WebEditorSeconds json.RawMessage
			WebEditorMemoryMB                                  json.RawMessage `json:"webEditorMemoryMb"`
		}
	}
	if err := json.Unmarshal(data, &said); err != nil {
		return err
	}
	c.unsaid = func(next *cp.SandboxRules, was cp.SandboxRules) {
		keep(said.Sandbox.Editor, &next.Editor, was.Editor)
		keep(said.Sandbox.EditorSeconds, &next.EditorSeconds, was.EditorSeconds)
		keep(said.Sandbox.WebEditor, &next.WebEditor, was.WebEditor)
		keep(said.Sandbox.WebEditorSeconds, &next.WebEditorSeconds, was.WebEditorSeconds)
		keep(said.Sandbox.WebEditorMemoryMB, &next.WebEditorMemoryMB, was.WebEditorMemoryMB)
	}
	return nil
}

// keep mantém em next o valor de antes, se o JSON não disse nada dele.
func keep[T any](said json.RawMessage, next **T, was *T) {
	if said == nil {
		*next = was
	}
}

func (c PolicyChange) apply(p cp.TeamPolicy) (cp.TeamPolicy, error) {
	p.MaintainersEdit = c.MaintainersEdit
	for _, flag := range []struct{ from, to *bool }{
		{c.NoWebhooks, &p.NoWebhooks}, {c.TeamAccounts, &p.TeamAccounts},
		{c.TeamAccountsAnyRepo, &p.TeamAccountsAnyRepo}, {c.NoTeamAccounts, &p.NoTeamAccounts},
		{c.PersonalTokensOff, &p.PersonalTokensOff}, {c.BoardMovers, &p.BoardMovers}, {c.NoBoardMovers, &p.NoBoardMovers},
	} {
		if flag.from != nil {
			*flag.to = *flag.from
		}
	}
	if c.Limits != nil {
		if err := c.Limits.Check(); err != nil {
			return cp.TeamPolicy{}, err
		}
		p.Limits = *c.Limits
	}
	if c.Authorship != nil {
		if err := c.Authorship.Check(); err != nil {
			return cp.TeamPolicy{}, err
		}
		p.Authorship = *c.Authorship
	}
	if c.Sharing != nil {
		if err := c.Sharing.Check(); err != nil {
			return cp.TeamPolicy{}, err
		}
		p.Sharing = *c.Sharing
	}
	if c.Git != nil {
		if err := c.Git.Check(); err != nil {
			return cp.TeamPolicy{}, err
		}
		p.Git = *c.Git
	}
	if c.Sandbox != nil {
		if err := c.Sandbox.Check(); err != nil {
			return cp.TeamPolicy{}, err
		}
		next := *c.Sandbox
		if c.unsaid != nil {
			c.unsaid(&next, p.Sandbox)
		}
		p.Sandbox = next
	}
	if c.Blueprints != nil {
		if err := c.Blueprints.Check(); err != nil {
			return cp.TeamPolicy{}, err
		}
		p.Blueprints = *c.Blueprints
	}
	if c.Review != nil {
		if err := c.Review.Check(); err != nil {
			return cp.TeamPolicy{}, err
		}
		p.Review = *c.Review
	}
	if c.Fix != nil {
		if err := c.Fix.Check(); err != nil {
			return cp.TeamPolicy{}, err
		}
		p.Fix = *c.Fix
	}
	if c.Recording != nil {
		if err := c.Recording.Check(); err != nil {
			return cp.TeamPolicy{}, err
		}
		p.Recording = *c.Recording
	}
	if c.Split != nil {
		if err := c.Split.Check(); err != nil {
			return cp.TeamPolicy{}, err
		}
		p.Split = *c.Split
	}
	if c.Login != nil {
		if err := c.Login.Check(); err != nil {
			return cp.TeamPolicy{}, err
		}
		p.Login = *c.Login
	}
	return p, nil
}

// Organization devolve o nome e as regras da organização.
func (s *Service) Organization(ctx context.Context) (cp.Organization, error) {
	return s.store.Organization(ctx)
}

// seen confere se quem muda viu as regras de agora; sem dizer o que viu, passa.
func seen(revision, now string) error {
	if revision != "" && revision != now {
		return cp.ErrPolicyChanged
	}
	return nil
}

// SetOrganization troca o nome e as regras da organização. revision é a que a
// pessoa viu, ou vazia.
func (s *Service) SetOrganization(ctx context.Context, user cp.User, name string, policy PolicyChange, revision string) (cp.Organization, error) {
	if err := cp.Authorize(user, cp.ManageOrganization, cp.OrgWide); err != nil {
		return cp.Organization{}, err
	}
	o, err := s.store.Organization(ctx)
	if err != nil {
		return cp.Organization{}, err
	}
	if err := seen(revision, o.Revision); err != nil {
		return cp.Organization{}, err
	}
	old := o
	if o.Name, err = cleanName(name); err != nil {
		return cp.Organization{}, err
	}
	if policy.Limits != nil {
		return cp.Organization{}, fmt.Errorf("%w: os limites da organização mudam em Tempos e limites (PUT /limits)", cp.ErrInvalidInput)
	}
	if policy.NoTeamAccounts != nil {
		return cp.Organization{}, fmt.Errorf("%w: na organização, as contas de time se desligam em teamAccounts", cp.ErrInvalidInput)
	}
	if policy.NoBoardMovers != nil {
		return cp.Organization{}, fmt.Errorf("%w: na organização, use boardMovers", cp.ErrInvalidInput)
	}
	if o.Policy, err = policy.apply(o.Policy); err != nil {
		return cp.Organization{}, err
	}
	if err := cp.CheckSecondFactorRule(user, old.Policy.Login, o.Policy.Login); err != nil {
		return cp.Organization{}, err
	}
	variables := s.followVariables(ctx, "", old.Policy, o.Policy)
	if err := s.store.SetOrganization(ctx, o); err != nil {
		return cp.Organization{}, err
	}
	// Antes do resto, que demora, e mesmo que a pessoa feche a aba.
	s.audit.Audit(context.WithoutCancel(ctx), user, "organization.update", "", describe(old.Name, o.Name, cp.OrganizationChanges(old.Policy, o.Policy)))
	variables()
	s.accessChanged(ctx)
	return s.store.Organization(ctx)
}

// List devolve os times que a pessoa vê: os dela ou, se ela administra, todos.
func (s *Service) List(ctx context.Context, user cp.User) ([]cp.Team, error) {
	list, err := s.store.ListTeams(ctx)
	return slices.DeleteFunc(list, func(t cp.Team) bool { return !cp.Can(user, cp.ViewTeam, t.Resource()) }), err
}

// Get devolve o time se a pessoa puder fazer a ação nele.
func (s *Service) Get(ctx context.Context, user cp.User, action cp.Action, id string) (cp.Team, error) {
	t, err := s.store.GetTeam(ctx, id)
	if err == nil {
		err = cp.Authorize(user, action, t.Resource())
	}
	if err != nil {
		return cp.Team{}, err
	}
	return t, nil
}

// Create cria um time vazio, que segue as regras da organização.
func (s *Service) Create(ctx context.Context, user cp.User, name string) (cp.Team, error) {
	if err := cp.Authorize(user, cp.CreateTeam, cp.OrgWide); err != nil {
		return cp.Team{}, err
	}
	name, err := cleanName(name)
	if err != nil {
		return cp.Team{}, err
	}
	t := cp.Team{ID: ids.New("team-"), Name: name, Policy: cp.Unrestricted}
	if err := s.store.CreateTeam(ctx, t); err != nil {
		return cp.Team{}, nameTaken(err)
	}
	s.audit.Audit(ctx, user, "team.create", t.ID, name)
	return s.store.GetTeam(ctx, t.ID)
}

func nameTaken(err error) error {
	if errors.Is(err, cp.ErrConflict) && !errors.Is(err, cp.ErrPolicyChanged) {
		return fmt.Errorf("%w: já existe um time com este nome", cp.ErrConflict)
	}
	return err
}

// Update troca o nome e as regras do time. revision é a que a pessoa viu, ou vazia.
func (s *Service) Update(ctx context.Context, user cp.User, id, name string, policy PolicyChange, revision string) (cp.Team, error) {
	t, err := s.Get(ctx, user, cp.EditTeam, id)
	if err != nil {
		return cp.Team{}, err
	}
	if err := seen(revision, t.Revision); err != nil {
		return cp.Team{}, err
	}
	old := t
	if t.Name, err = cleanName(name); err != nil {
		return cp.Team{}, err
	}
	if policy.TeamAccounts != nil || policy.TeamAccountsAnyRepo != nil {
		return cp.Team{}, fmt.Errorf("%w: quem permite contas de time é a organização; o time só as recusa, em noTeamAccounts", cp.ErrInvalidInput)
	}
	if policy.PersonalTokensOff != nil {
		return cp.Team{}, fmt.Errorf("%w: quem recusa tokens pessoais é a organização, em personalTokensOff: as contas são das pessoas, e não do time", cp.ErrInvalidInput)
	}
	if policy.BoardMovers != nil {
		return cp.Team{}, fmt.Errorf("%w: só a organização permite boardMovers; o time recusa com noBoardMovers", cp.ErrInvalidInput)
	}
	if policy.Login != nil {
		return cp.Team{}, fmt.Errorf("%w: a validade do login é uma regra da organização; um time não a muda", cp.ErrInvalidInput)
	}
	if t.Policy, err = policy.apply(t.Policy); err != nil {
		return cp.Team{}, err
	}
	variables := s.followVariables(ctx, id, old.Policy, t.Policy)
	if err := s.store.UpdateTeam(ctx, t); err != nil {
		return cp.Team{}, nameTaken(err)
	}
	s.audit.Audit(context.WithoutCancel(ctx), user, "team.update", id, describe(old.Name, t.Name, cp.TeamChanges(old.Policy, t.Policy)))
	variables()
	s.audit.FollowPolicies(ctx)
	s.accessChanged(ctx)
	return s.store.GetTeam(ctx, id)
}

// followVariables devolve o que avisa as sandboxes, depois da troca de regras, se ela muda
// quem recebe as variáveis do time ou as da pessoa nas tarefas.
func (s *Service) followVariables(ctx context.Context, teamID string, from, to cp.TeamPolicy) (changed func()) {
	was, now := cp.EffectiveSandbox(from.Sandbox, nil), cp.EffectiveSandbox(to.Sandbox, nil)
	ofTeam := func() {}
	if was.TeamVariables.Value != now.TeamVariables.Value {
		ofTeam = s.audit.TeamVariablesHeld(ctx, teamID, "")
	}
	return func() {
		ofTeam()
		if was.TaskVariables.Value != now.TaskVariables.Value {
			s.audit.RefreshTaskVariables(teamID)
		}
	}
}

// Delete apaga o time, as contas de código e as variáveis dele. Os recursos dele voltam a
// ser pessoais de cada dono.
func (s *Service) Delete(ctx context.Context, user cp.User, id string) error {
	t, err := s.Get(ctx, user, cp.EditTeam, id)
	if err != nil {
		return err
	}
	left, variables := s.leaving(ctx, id, ""), s.audit.TeamVariablesHeld(ctx, id, "")
	drop := func() error { return s.store.DeleteTeam(ctx, id) }
	for _, held := range s.secrets {
		then := drop
		drop = func() error { return held.DropTeam(ctx, id, then) }
	}
	if err := drop(); err != nil {
		variables() // parte delas pode já não valer
		return err
	}
	left(ctx)
	variables()
	s.audit.FollowPolicies(ctx)
	s.accessChanged(ctx)
	s.audit.Audit(ctx, user, "team.delete", id, t.Name)
	return nil
}

// Members lista quem faz parte do time.
func (s *Service) Members(ctx context.Context, user cp.User, id string) ([]cp.Member, error) {
	if _, err := s.Get(ctx, user, cp.ViewTeam, id); err != nil {
		return nil, err
	}
	return s.store.ListMembers(ctx, id)
}

func checkRole(role cp.TeamRole) error {
	if !cp.ValidTeamRole(role) {
		return fmt.Errorf("%w: o papel no time é maintainer ou member", cp.ErrInvalidInput)
	}
	return nil
}

// Add põe no time quem tem este e-mail. É pelo e-mail porque um maintainer não
// vê a lista de pessoas da organização.
func (s *Service) Add(ctx context.Context, user cp.User, teamID, email string, role cp.TeamRole) (cp.Member, error) {
	if _, err := s.Get(ctx, user, cp.ManageMembers, teamID); err != nil {
		return cp.Member{}, err
	}
	if err := checkRole(role); err != nil {
		return cp.Member{}, err
	}
	person, err := s.byEmail(ctx, strings.TrimSpace(email))
	if err != nil {
		return cp.Member{}, err
	}
	err = s.store.AddMember(ctx, teamID, person.ID, role)
	if errors.Is(err, cp.ErrConflict) {
		err = fmt.Errorf("%w: esta pessoa já está no time", cp.ErrConflict)
	}
	if err != nil {
		return cp.Member{}, err
	}
	s.audit.Audit(ctx, user, "team.member_add", teamID, person.Email+", "+string(role))
	return cp.Member{UserID: person.ID, Name: person.Name, Email: person.Email, Role: role}, nil
}

func (s *Service) byEmail(ctx context.Context, email string) (cp.User, error) {
	people, err := s.store.ListUsers(ctx)
	if err != nil {
		return cp.User{}, err
	}
	people = slices.DeleteFunc(people, func(u cp.User) bool { return u.Disabled || !strings.EqualFold(u.Email, email) })
	switch {
	case email == "" || len(people) == 0:
		return cp.User{}, fmt.Errorf("%w: ninguém com este e-mail entrou na plataforma ainda", cp.ErrInvalidInput)
	case len(people) > 1:
		// Duas formas de entrar com o mesmo e-mail são duas contas: não adivinha.
		return cp.User{}, fmt.Errorf("%w: há mais de uma conta com este e-mail; peça a quem administra a plataforma para bloquear a que sobra", cp.ErrConflict)
	}
	return people[0], nil
}

// member devolve um membro do time que a pessoa pode gerenciar.
func (s *Service) member(ctx context.Context, user cp.User, teamID, userID string) (cp.Member, error) {
	if _, err := s.Get(ctx, user, cp.ManageMembers, teamID); err != nil {
		return cp.Member{}, err
	}
	members, err := s.store.ListMembers(ctx, teamID)
	if err != nil {
		return cp.Member{}, err
	}
	i := slices.IndexFunc(members, func(m cp.Member) bool { return m.UserID == userID })
	if i < 0 {
		return cp.Member{}, cp.ErrNotFound
	}
	return members[i], nil
}

// SetRole muda o papel de quem já está no time.
func (s *Service) SetRole(ctx context.Context, user cp.User, teamID, userID string, role cp.TeamRole) (cp.Member, error) {
	m, err := s.member(ctx, user, teamID, userID)
	if err != nil {
		return cp.Member{}, err
	}
	if err := checkRole(role); err != nil {
		return cp.Member{}, err
	}
	if m.Fixed {
		return cp.Member{}, errFixed
	}
	if err := s.store.SetMemberRole(ctx, teamID, userID, role); err != nil {
		return cp.Member{}, err
	}
	s.audit.Audit(ctx, user, "team.member_role", teamID, m.Email+", "+string(role))
	m.Role = role
	return m, nil
}

// Remove tira a pessoa do time; o que era dela volta a ser pessoal.
func (s *Service) Remove(ctx context.Context, user cp.User, teamID, userID string) error {
	m, err := s.member(ctx, user, teamID, userID)
	if err != nil {
		return err
	}
	if m.Fixed {
		return errFixed
	}
	return s.remove(ctx, user, teamID, userID, m.Email, func() error { return s.store.RemoveMember(ctx, teamID, userID) })
}

// remove tira a pessoa do time, por take, e acaba com o que ela tinha por ele, mesmo que quem
// pediu desista no meio. detail vai para a auditoria.
func (s *Service) remove(ctx context.Context, by cp.User, teamID, userID, detail string, take func() error) error {
	left, variables := s.leaving(ctx, teamID, userID), s.audit.TeamVariablesHeld(ctx, teamID, userID)
	if err := take(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	left(ctx)
	variables()
	s.accessChanged(ctx)
	s.audit.Audit(ctx, by, "team.member_remove", teamID, detail)
	return nil
}

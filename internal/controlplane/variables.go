package controlplane

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
	"time"

	"remote-agents/internal/controlplane/scm"
	"remote-agents/internal/protocol"
)

// Este arquivo é o único lugar que decide que variáveis uma sandbox recebe, e de quem é
// cada valor (ADR 0039). As da pessoa para todos os repositórios são de UserSecrets.Env;
// as outras são Variable.

// Limites de cada titular, a pessoa ou o time. Com o tamanho máximo de cada valor, o
// ambiente inteiro ainda cabe no que o Linux passa a um processo.
const (
	MaxOwnVariables  = 100 // para todos os repositórios
	MaxRepoVariables = 50  // da pessoa, somando os repositórios
	MaxTeamVariables = 50
)

// VariableScope diz de quem é a variável e onde ela vale.
type VariableScope string

// Os escopos, do que vence ao que cede quando o nome se repete.
const (
	VariableOwnRepo  VariableScope = "own_repo"
	VariableOwn      VariableScope = "own"
	VariableTeamRepo VariableScope = "team_repo"
	VariableTeam     VariableScope = "team"
)

// Variable é uma variável de um time, ou de uma pessoa num repositório. O valor fica só
// no cofre.
type Variable struct {
	ID      string `json:"id"`
	OwnerID string `json:"-"`
	TeamID  string `json:"-"`
	// Repo é "servidor/caminho", em minúsculas; vazio, vale em todos.
	Repo string `json:"repo"`
	Name string `json:"name"`
	// HasValue diz que o cofre confirmou o valor. Sem isso, ela não chega a nenhuma sandbox.
	HasValue bool `json:"hasValue"`
	// SavedBy é quem guardou o valor de agora.
	SavedBy   string    `json:"-"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// Holder é o titular: o time ou a pessoa.
func (v Variable) Holder() string { return cmp.Or(v.TeamID, v.OwnerID) }

// Scope é o escopo dela.
func (v Variable) Scope() VariableScope {
	switch {
	case v.TeamID == "":
		return VariableOwnRepo
	case v.Repo != "":
		return VariableTeamRepo
	}
	return VariableTeam
}

// VariableStore guarda as variáveis, sem os valores.
type VariableStore interface {
	// OwnVariables e TeamVariables vêm por nome e repositório.
	OwnVariables(ctx context.Context, ownerID string) ([]Variable, error)
	TeamVariables(ctx context.Context, teamID string) ([]Variable, error)
	GetVariable(ctx context.Context, id string) (Variable, error)
	// PutVariable cria a variável, ainda sem valor, ou devolve a que o titular já tem com o
	// nome no mesmo repositório, como está; created diz qual foi. Com limit variáveis,
	// recusa outra com ErrVariableLimit. ErrNotFound se o time não existe.
	PutVariable(ctx context.Context, v Variable, limit int) (saved Variable, created bool, err error)
	// ConfirmVariable diz que o cofre tem o valor, e quem o guardou.
	ConfirmVariable(ctx context.Context, id, savedBy string) (Variable, error)
	// EmptyVariable diz que ela está sem valor.
	EmptyVariable(ctx context.Context, id string) error
	DeleteVariable(ctx context.Context, id string) error
}

// VariableValues lê o valor do cofre. ok é falso se não há um gravado para esta mesma
// variável: um caminho trocado nunca entrega o valor de outra.
type VariableValues interface {
	VariableValue(ctx context.Context, v Variable) (value string, ok bool, err error)
}

// ErrVariableLimit recusa mais uma variável de quem está no limite.
var ErrVariableLimit = fmt.Errorf("%w: o limite de variáveis foi atingido; apague uma que não se usa", ErrConflict)

// VariableRepo escreve o repositório de uma variável de um jeito só. Aceita a URL ou
// "servidor/caminho"; um grupo não vale.
func VariableRepo(raw string) (string, error) {
	entry, err := cleanRepoEntry(raw, "")
	if err != nil {
		return "", err
	}
	entry = strings.TrimPrefix(entry, "https://")
	if strings.Count(entry, "/") < 2 {
		return "", fmt.Errorf("%w: %q é um grupo; a variável vale num repositório só (ex.: gitlab.example.com/acme/api)", ErrInvalidInput, raw)
	}
	return strings.ToLower(entry), nil
}

// sandboxRepo é o repositório de criação da sandbox no formato de VariableRepo. Um
// endereço que o servidor poderia entender de outro jeito não casa com nenhuma variável.
func sandboxRepo(repoURL string) string {
	u, err := url.Parse(repoURL)
	if repoURL == "" || err != nil || strings.Contains(u.EscapedPath(), "%") || !scm.CleanPath(scm.RepoPath(repoURL)) {
		return ""
	}
	return strings.ToLower(RepoName(repoURL))
}

// VariableOrigin é de onde vem um valor.
type VariableOrigin struct {
	Scope VariableScope `json:"scope"`
	// Repo é o repositório da variável; vazio, vale em todos.
	Repo string `json:"repo,omitempty"`
}

// SandboxVariable é uma variável que a sandbox recebe, sem o valor na resposta.
type SandboxVariable struct {
	Name string         `json:"name"`
	From VariableOrigin `json:"from"`
	// Over são as que têm o mesmo nome e cederam, da mais forte para a mais fraca.
	Over  []VariableOrigin `json:"over"`
	value string
}

// SandboxVariables é o que uma sandbox recebe.
type SandboxVariables struct {
	Items []SandboxVariable `json:"items"`
	// TeamOff diz que o time tem variáveis para esta sandbox, e a regra não as deixa.
	TeamOff bool `json:"teamOff"`
	// Outdated diz que a sandbox, ligada, é de antes das variáveis de time e de
	// repositório: ela só recebe as da pessoa que valem em todos.
	Outdated bool `json:"outdated"`
	// Task é o que a sandbox de uma tarefa recebe das variáveis da pessoa; ausente, foi a
	// pessoa que a abriu, e nada dela fica de fora.
	Task *TaskVariables `json:"task,omitempty"`
}

func (v SandboxVariables) find(name string) (SandboxVariable, bool) {
	i := slices.IndexFunc(v.Items, func(item SandboxVariable) bool { return item.Name == name })
	if i < 0 {
		return SandboxVariable{}, false
	}
	return v.Items[i], true
}

// resolveVariables decide o que a sandbox recebe. owner é o dono como está no banco
// agora: o time só vale enquanto ele é membro. A de um teste e a de um revisor não
// recebem nada por aqui, e a reserva não recebe as do time até uma tarefa a pegar. À de
// uma tarefa só chegam as da pessoa que ela escolheu (taskvariables.go).
func (s *Service) resolveVariables(ctx context.Context, sb Sandbox, owner User) (SandboxVariables, error) {
	out := SandboxVariables{Items: []SandboxVariable{}}
	if s.secrets == nil || sb.Locked() {
		return out, nil
	}
	access, err := s.ownAccess(ctx, sb)
	if err != nil {
		return out, err
	}
	general, err := s.secrets.Env(ctx, owner.ID)
	if err != nil {
		return out, fmt.Errorf("%w: lendo as variáveis da pessoa: %w", ErrSecretsUnavailable, err)
	}
	own, err := s.store.OwnVariables(ctx, owner.ID)
	if err != nil {
		return out, err
	}
	team, off, err := s.teamVariables(ctx, sb, owner)
	if err != nil {
		return out, err
	}
	taken, err := s.platformEnvNames(ctx)
	if err != nil {
		return out, err
	}
	repo := sandboxRepo(sb.RepoURL)
	here := func(v Variable) bool { return repo != "" && v.Repo == repo }
	if off {
		out.TeamOff = slices.ContainsFunc(team, func(v Variable) bool { return v.Repo == "" || here(v) })
		team = nil
	}
	var names []string
	found := map[string][]variableCandidate{}
	held := map[string]bool{}
	add := func(name string, c variableCandidate) {
		if !ValidEnvName(name) || taken[name] || !c.general && !c.HasValue {
			return
		}
		if c.TeamID == "" && !access.allows(name) {
			held[name] = true
			return
		}
		if found[name] == nil {
			names = append(names, name)
		}
		found[name] = append(found[name], c)
	}
	// Na ordem em que vencem.
	for _, v := range own {
		if here(v) {
			add(v.Name, variableCandidate{Variable: v})
		}
	}
	for name, value := range general {
		add(name, variableCandidate{general: true, value: value})
	}
	for _, scope := range []VariableScope{VariableTeamRepo, VariableTeam} {
		for _, v := range team {
			if v.Scope() == scope && (v.Repo == "" || here(v)) && ValidTeamEnvName(v.Name) {
				add(v.Name, variableCandidate{Variable: v})
			}
		}
	}
	if !access.all {
		out.Task = &TaskVariables{Mode: access.choice.Mode, Off: access.off, Freed: append([]string{}, access.freed...), Held: slices.AppendSeq([]string{}, maps.Keys(held))}
		slices.Sort(out.Task.Held)
	}
	slices.Sort(names)
	for _, name := range names {
		item, ok, err := s.winner(ctx, name, found[name])
		if err != nil {
			return out, err
		}
		if ok {
			out.Items = append(out.Items, item)
		}
	}
	return out, nil
}

// variableCandidate é um dos valores possíveis de um nome.
type variableCandidate struct {
	Variable
	general bool   // da pessoa, para todos os repositórios
	value   string // só com general; o dos outros é lido se vencer
}

func (c variableCandidate) origin() VariableOrigin {
	if c.general {
		return VariableOrigin{Scope: VariableOwn}
	}
	return VariableOrigin{Scope: c.Scope(), Repo: c.Repo}
}

// winner lê o valor da mais forte. A que o banco diz ter um valor que o cofre perdeu não
// conta.
func (s *Service) winner(ctx context.Context, name string, from []variableCandidate) (SandboxVariable, bool, error) {
	for i, c := range from {
		value, ok := c.value, c.general
		if !c.general {
			var err error
			if value, ok, err = s.secrets.VariableValue(ctx, c.Variable); err != nil {
				return SandboxVariable{}, false, fmt.Errorf("%w: lendo a variável %s: %w", ErrSecretsUnavailable, name, err)
			}
		}
		if !ok {
			s.log.WarnContext(ctx, "variável sem valor no cofre", "variavel", c.ID)
			continue
		}
		item := SandboxVariable{Name: name, From: c.origin(), Over: []VariableOrigin{}, value: value}
		for _, o := range from[i+1:] {
			item.Over = append(item.Over, o.origin())
		}
		return item, true, nil
	}
	return SandboxVariable{}, false, nil
}

// teamVariables são as do time da sandbox que o dono recebe agora; off diz que a regra
// as desligou.
func (s *Service) teamVariables(ctx context.Context, sb Sandbox, owner User) (vars []Variable, off bool, err error) {
	m, member := owner.membership(sb.TeamID)
	if !member || owner.Disabled || sb.Pool != "" || !Can(owner, UseTeamVariables, Resource{TeamID: sb.TeamID}) {
		return nil, false, nil
	}
	vars, err = s.store.TeamVariables(ctx, sb.TeamID)
	return vars, !EffectiveRules(m.Org, &m.Team).Sandbox.TeamVariables.Value, err
}

// platformEnvNames são as variáveis que a plataforma define em toda sandbox, com os
// agentes de agora: nenhuma de uma pessoa ou time toma o lugar delas.
func (s *Service) platformEnvNames(ctx context.Context) (map[string]bool, error) {
	agents, err := s.Agents(ctx)
	if err != nil {
		return nil, err
	}
	taken := map[string]bool{}
	for _, vars := range []map[string]string{s.agentState(agents), s.adapterEnv()} {
		for name := range vars {
			taken[name] = true
		}
	}
	return taken, nil
}

// SandboxVariables diz à dona da sandbox de onde vem cada variável dela, sem o valor.
func (s *Service) SandboxVariables(ctx context.Context, user User, id string) (SandboxVariables, error) {
	sb, err := s.Get(ctx, user, ViewSandboxVariables, id)
	if err != nil {
		return SandboxVariables{}, err
	}
	owner, err := s.store.GetUser(ctx, sb.OwnerID)
	if err != nil {
		return SandboxVariables{}, err
	}
	out, err := s.resolveVariables(ctx, sb, owner)
	if err != nil || sb.State != StateRunning {
		return out, err
	}
	// Sem o Relay, a lista continua certa; só não se sabe se a sandbox é antiga.
	if live, on, err := s.Live(ctx, id); err == nil && on {
		out.Outdated = !live.Variables
	}
	return out, nil
}

// StartingVariables são as variáveis que o agentd busca ao partir, antes de cada sessão e
// quando algo muda. O
// id vem do token conferido pelo Relay.
func (s *Service) StartingVariables(ctx context.Context, sandboxID string) (protocol.Variables, error) {
	sb, owner, err := s.StartingSandbox(ctx, sandboxID)
	if err != nil {
		return protocol.Variables{}, err
	}
	vars, err := s.resolveVariables(ctx, sb, owner)
	if err != nil {
		return protocol.Variables{}, err
	}
	out := protocol.Variables{Values: map[string]string{}, Team: []string{}}
	for _, item := range vars.Items {
		out.Values[item.Name] = item.value
		if item.From.Scope == VariableTeam || item.From.Scope == VariableTeamRepo {
			out.Team = append(out.Team, item.Name)
		}
	}
	s.sending(sandboxID, slices.Collect(maps.Values(out.Values))...)
	return out, nil
}

// AgentVariables são os nomes que a sandbox de um agente tem.
func (s *Service) AgentVariables(ctx context.Context, sb Sandbox, owner User) ([]string, error) {
	vars, err := s.resolveVariables(ctx, sb, owner)
	names := make([]string, len(vars.Items))
	for i, item := range vars.Items {
		names[i] = item.Name
	}
	return names, err
}

// SavedValueIn devolve o nome de uma variável cujo valor aparece no texto; vazio se
// nenhuma. Olha tudo o que as sandboxes da pessoa podem receber: as dela, em qualquer
// repositório, e as dos times dela. Das do time, só conta o que parece um segredo: um
// valor comum, como "production", barraria os textos de todos os membros, e nenhum deles
// pode trocá-lo.
func (s *Service) SavedValueIn(ctx context.Context, userID, text string) (string, error) {
	found := ""
	err := s.savedValues(ctx, userID, func(name, value string, team bool) bool {
		if len(value) >= minSecretLength && strings.Contains(text, value) && (!team || secretVariable(name, value)) {
			found = name
		}
		return found == ""
	})
	return found, err
}

// savedValues chama visit com cada valor que as sandboxes da pessoa podem receber, até ele
// devolver false: os dela, em qualquer repositório, e os dos times dela.
func (s *Service) savedValues(ctx context.Context, userID string, visit func(name, value string, team bool) bool) error {
	if s.secrets == nil {
		return nil
	}
	general, err := s.secrets.Env(ctx, userID)
	if err != nil {
		return fmt.Errorf("lendo as variáveis da pessoa: %w", err)
	}
	for name, value := range general {
		if !visit(name, value, false) {
			return nil
		}
	}
	vars, err := s.store.OwnVariables(ctx, userID)
	if err != nil {
		return err
	}
	user, err := s.store.GetUser(ctx, userID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	for _, m := range user.Teams {
		ofTeam, err := s.store.TeamVariables(ctx, m.TeamID)
		if err != nil {
			return err
		}
		vars = append(vars, ofTeam...)
	}
	for _, v := range vars {
		value, _, err := s.secrets.VariableValue(ctx, v)
		if err != nil {
			return fmt.Errorf("lendo a variável %s: %w", v.Name, err)
		}
		if !visit(v.Name, value, v.TeamID != "") {
			return nil
		}
	}
	return nil
}

// Package variables cadastra as variáveis de ambiente de um time e as de uma pessoa num
// repositório. Quem decide quais uma sandbox recebe é cp.Service (ADR 0039).
package variables

import (
	"context"
	"errors"
	"fmt"
	"sync"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/secrets"
	"remote-agents/internal/ids"
)

// Store é o que o serviço guarda e consulta.
type Store interface {
	cp.VariableStore
	Organization(ctx context.Context) (cp.Organization, error)
	GetTeam(ctx context.Context, id string) (cp.Team, error)
	GetUser(ctx context.Context, id string) (cp.User, error)
}

// Vault guarda os valores.
type Vault interface {
	SetVariableValue(ctx context.Context, v cp.Variable, value string) error
	DeleteVariableValue(ctx context.Context, id string) error
}

// Sandboxes leva a mudança às sandboxes ligadas e registra quem a fez.
type Sandboxes interface {
	cp.Auditor
	RefreshOwnVariables(ownerID string)
	RefreshTeamVariables(teamID string)
}

// Service cadastra as variáveis. Nenhum método devolve um valor.
type Service struct {
	store     Store
	vault     Vault
	sandboxes Sandboxes
	holders   sync.Map // por titular: uma mudança de cada vez, no banco e no cofre
}

// New cria o serviço.
func New(store Store, vault Vault, sandboxes Sandboxes) *Service {
	return &Service{store: store, vault: vault, sandboxes: sandboxes}
}

func (s *Service) lock(holder string) (unlock func()) {
	v, _ := s.holders.LoadOrStore(holder, &sync.Mutex{})
	mu := v.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// Request guarda uma variável: a que já existe com o nome, no mesmo repositório, troca de
// valor.
type Request struct {
	Name  string `json:"name"`
	Value string `json:"value"`
	// Repo é a URL ou "servidor/caminho". Vazio, vale em todos: só no time, porque as da
	// pessoa para todos ficam em /secrets.
	Repo string `json:"repo"`
}

// Item é uma variável na lista.
type Item struct {
	cp.Variable
	// SavedBy é o nome de quem guardou o valor. Só quem cuida das do time o recebe.
	SavedBy string `json:"savedBy,omitempty"`
}

// List são as variáveis de um titular.
type List struct {
	Items []Item `json:"items"`
	Limit int    `json:"limit"`
}

// TeamList são as do time, com a regra que as deixa chegar às sandboxes.
type TeamList struct {
	List
	Enabled cp.Toggle `json:"enabled"`
}

// ErrOff recusa guardar uma variável de time onde a regra as desliga.
var ErrOff = fmt.Errorf("%w: as variáveis de time estão desligadas; quem administra a plataforma pode ligá-las em Segurança", cp.ErrConflict)

// Own são as da pessoa, cada uma num repositório.
func (s *Service) Own(ctx context.Context, user cp.User) (List, error) {
	vars, err := s.store.OwnVariables(ctx, user.ID)
	return list(vars, cp.MaxRepoVariables), err
}

func list(vars []cp.Variable, limit int) List {
	out := List{Items: make([]Item, len(vars)), Limit: limit}
	for i, v := range vars {
		out.Items[i].Variable = v
	}
	return out
}

// Team são as do time, para quem é dele ou cuida delas.
func (s *Service) Team(ctx context.Context, user cp.User, teamID string) (TeamList, error) {
	if err := cp.Authorize(user, cp.ViewTeamVariables, cp.Resource{TeamID: teamID}); err != nil {
		return TeamList{}, err
	}
	enabled, err := s.enabled(ctx, teamID)
	if err != nil {
		return TeamList{}, err
	}
	vars, err := s.store.TeamVariables(ctx, teamID)
	if err != nil {
		return TeamList{}, err
	}
	out := TeamList{list(vars, cp.MaxTeamVariables), enabled}
	if !cp.Can(user, cp.ManageTeamVariables, cp.Resource{TeamID: teamID}) {
		return out, nil
	}
	for i, v := range vars {
		u, err := s.store.GetUser(ctx, v.SavedBy)
		if err != nil && !errors.Is(err, cp.ErrNotFound) {
			return TeamList{}, err
		}
		out.Items[i].SavedBy = u.Name
	}
	return out, nil
}

func (s *Service) enabled(ctx context.Context, teamID string) (cp.Toggle, error) {
	team, err := s.store.GetTeam(ctx, teamID)
	if err != nil {
		return cp.Toggle{}, err
	}
	org, err := s.store.Organization(ctx)
	return cp.EffectiveRules(org.Policy, &team.Policy).Sandbox.TeamVariables, err
}

// PutOwn guarda uma variável da pessoa num repositório.
func (s *Service) PutOwn(ctx context.Context, user cp.User, req Request) (Item, error) {
	if err := cp.Authorize(user, cp.UseAgents, cp.OrgWide); err != nil {
		return Item{}, err
	}
	if req.Repo == "" {
		return Item{}, fmt.Errorf("%w: diga o repositório da variável", cp.ErrInvalidInput)
	}
	if !cp.ValidEnvName(req.Name) {
		return Item{}, fmt.Errorf("%w: use MAIÚSCULAS, números e _ no nome; alguns nomes são da plataforma", cp.ErrInvalidInput)
	}
	return s.put(ctx, user, cp.Variable{OwnerID: user.ID}, req, cp.MaxRepoVariables)
}

// PutTeam guarda uma variável do time.
func (s *Service) PutTeam(ctx context.Context, user cp.User, teamID string, req Request) (Item, error) {
	if err := cp.Authorize(user, cp.ManageTeamVariables, cp.Resource{TeamID: teamID}); err != nil {
		return Item{}, err
	}
	enabled, err := s.enabled(ctx, teamID)
	if err == nil && !enabled.Value {
		err = ErrOff
	}
	if err != nil {
		return Item{}, err
	}
	if !cp.ValidTeamEnvName(req.Name) {
		return Item{}, fmt.Errorf("%w: num time, use MAIÚSCULAS, números e _ no nome, e nenhum da plataforma nem dos que mudam como os programas rodam, para onde falam ou com que login o agente entra", cp.ErrInvalidInput)
	}
	return s.put(ctx, user, cp.Variable{TeamID: teamID}, req, cp.MaxTeamVariables)
}

func (s *Service) put(ctx context.Context, user cp.User, v cp.Variable, req Request, limit int) (Item, error) {
	if req.Value == "" || len(req.Value) > secrets.MaxValueSize {
		return Item{}, fmt.Errorf("%w: informe um valor de até %d KB", cp.ErrInvalidInput, secrets.MaxValueSize>>10)
	}
	if req.Repo != "" {
		repo, err := cp.VariableRepo(req.Repo)
		if err != nil {
			return Item{}, err
		}
		v.Repo = repo
	}
	v.ID, v.Name = ids.New("var-"), req.Name
	defer s.lock(v.Holder())()
	// O registro antes: um valor que ele não aponta não seria achado para apagar.
	saved, created, err := s.store.PutVariable(ctx, v, limit)
	if err != nil {
		return Item{}, err
	}
	// Só depois do cofre ela tem valor, e alguém que a salvou.
	if err = s.vault.SetVariableValue(ctx, saved, req.Value); err != nil {
		err = fmt.Errorf("%w: %w", cp.ErrSecretsUnavailable, err)
	} else {
		saved, err = s.store.ConfirmVariable(ctx, saved.ID, user.ID)
	}
	if err != nil {
		if created {
			// O cofre pode ter gravado e só a resposta se perdido.
			err = errors.Join(err, s.drop(context.WithoutCancel(ctx), v))
		}
		return Item{}, err
	}
	s.changed(ctx, user, "put", saved)
	return Item{Variable: saved}, nil
}

// drop apaga o valor e, sem ele, o registro. Se o cofre não responde, o registro fica,
// sem valor, para alguém poder apagar de novo.
func (s *Service) drop(ctx context.Context, v cp.Variable) error {
	if err := s.empty(ctx, v); err != nil {
		return err
	}
	return s.store.DeleteVariable(ctx, v.ID)
}

// empty tira o valor. O banco diz antes que ela não o tem: pare onde parar, ela não chega
// a mais nenhuma sandbox.
func (s *Service) empty(ctx context.Context, v cp.Variable) error {
	if err := s.store.EmptyVariable(ctx, v.ID); err != nil {
		return err
	}
	if err := s.vault.DeleteVariableValue(ctx, v.ID); err != nil {
		return fmt.Errorf("%w: %w", cp.ErrSecretsUnavailable, err)
	}
	return nil
}

// Delete apaga a variável de holder, que é a pessoa ou, com teamID, o time. A regra
// desligada não impede.
func (s *Service) Delete(ctx context.Context, user cp.User, teamID, id string) error {
	holder := user.ID
	if teamID != "" {
		holder = teamID
		if err := cp.Authorize(user, cp.ManageTeamVariables, cp.Resource{TeamID: teamID}); err != nil {
			return err
		}
	}
	defer s.lock(holder)()
	v, err := s.store.GetVariable(ctx, id)
	if err == nil && (v.TeamID != teamID || v.Holder() != holder) {
		err = cp.ErrNotFound
	}
	if err != nil {
		return err
	}
	if err := s.drop(ctx, v); err != nil {
		s.refresh(v) // ela já pode não valer mais
		return err
	}
	s.changed(ctx, user, "delete", v)
	return nil
}

// changed registra o nome, nunca o valor, e avisa as sandboxes ligadas. A mudança já foi
// feita: o registro fica mesmo que a pessoa feche a aba.
func (s *Service) changed(ctx context.Context, user cp.User, verb string, v cp.Variable) {
	ctx = context.WithoutCancel(ctx)
	detail := v.Name
	if v.Repo != "" {
		detail += " em " + v.Repo
	}
	if v.TeamID == "" {
		s.sandboxes.Audit(ctx, user, "secret."+verb, v.Name, "em "+v.Repo)
	} else {
		s.sandboxes.Audit(ctx, user, "team.variable_"+verb, v.TeamID, detail)
	}
	s.refresh(v)
}

func (s *Service) refresh(v cp.Variable) {
	if v.TeamID == "" {
		s.sandboxes.RefreshOwnVariables(v.OwnerID)
		return
	}
	s.sandboxes.RefreshTeamVariables(v.TeamID)
}

// DropTeam apaga os valores do time e, com nenhum a mais podendo entrar, chama then, que
// apaga o time e os registros. Se o cofre falha, mesmo no meio, o time fica: sem os
// registros, ninguém mais acharia o que sobrou, e apagar de novo termina o serviço. As que
// já perderam o valor aparecem sem ele.
func (s *Service) DropTeam(ctx context.Context, teamID string, then func() error) error {
	defer s.lock(teamID)()
	vars, err := s.store.TeamVariables(ctx, teamID)
	if err != nil {
		return err
	}
	for _, v := range vars {
		if err := s.empty(ctx, v); err != nil {
			return err
		}
	}
	return then()
}

package controlplane

import (
	"context"
	"crypto/sha256"
	"fmt"
	"slices"
	"time"
)

// Este arquivo diz que variáveis da pessoa chegam às sandboxes que um gatilho ou
// agendamento abre. Quem escreve a issue influencia o que o agente faz com elas: por isso
// quem não escolhe não leva nenhuma (ADR 0049).

// VariableMode é quais variáveis da pessoa uma tarefa recebe.
type VariableMode string

// Os modos, do mais fechado ao mais aberto.
const (
	VariablesNone  VariableMode = "none"
	VariablesNamed VariableMode = "named"
	VariablesAll   VariableMode = "all"
)

// VariableChoice é a escolha do dono de um gatilho. O valor zero é nenhuma.
type VariableChoice struct {
	Mode VariableMode `json:"mode"`
	// Names são as escolhidas, em ordem, só com VariablesNamed. São nomes de variáveis da
	// pessoa: ninguém além dela os vê.
	Names []string `json:"names,omitempty"`
	// Unreviewed diz que ela veio da atualização, com todas, e o dono ainda não a conferiu.
	// Só a migração a marca: qualquer escolha do dono a tira.
	Unreviewed bool `json:"unreviewed,omitempty"`
}

// Clean confere a escolha e a escreve de um jeito só.
func (c VariableChoice) Clean() (VariableChoice, error) {
	switch c.Mode {
	case "", VariablesNone:
		return VariableChoice{Mode: VariablesNone}, nil
	case VariablesAll:
		return VariableChoice{Mode: VariablesAll}, nil
	case VariablesNamed:
	default:
		return VariableChoice{}, fmt.Errorf("%w: variables.mode é none, named ou all", ErrInvalidInput)
	}
	names := slices.Clone(c.Names)
	slices.Sort(names)
	names = slices.Compact(names)
	if len(names) == 0 || len(names) > MaxOwnVariables {
		return VariableChoice{}, fmt.Errorf("%w: escolha de 1 a %d variáveis pelo nome, ou nenhuma", ErrInvalidInput, MaxOwnVariables)
	}
	for _, name := range names {
		if !ValidEnvName(name) {
			return VariableChoice{}, fmt.Errorf("%w: %q não é um nome de variável", ErrInvalidInput, name)
		}
	}
	return VariableChoice{Mode: VariablesNamed, Names: names}, nil
}

// Open diz se alguma variável da pessoa passa.
func (c VariableChoice) Open() bool { return c.Mode == VariablesAll || c.Mode == VariablesNamed }

// Allows diz se a variável da pessoa com o nome passa.
func (c VariableChoice) Allows(name string) bool {
	return c.Mode == VariablesAll || c.Mode == VariablesNamed && slices.Contains(c.Names, name)
}

// Equal compara duas escolhas.
func (c VariableChoice) Equal(o VariableChoice) bool {
	return c.Open() == o.Open() && (!c.Open() || c.Mode == o.Mode && slices.Equal(c.Names, o.Names))
}

// Within é o que as duas deixam passar.
func (c VariableChoice) Within(limit VariableChoice) VariableChoice {
	switch {
	case !c.Open() || !limit.Open():
		return VariableChoice{Mode: VariablesNone}
	case limit.Mode == VariablesAll:
		return c
	case c.Mode == VariablesAll:
		return limit
	}
	names := slices.DeleteFunc(slices.Clone(c.Names), func(name string) bool { return !limit.Allows(name) })
	if len(names) == 0 {
		return VariableChoice{Mode: VariablesNone}
	}
	return VariableChoice{Mode: VariablesNamed, Names: names}
}

// Summary é a escolha para a auditoria, que outras pessoas leem: sem os nomes.
func (c VariableChoice) Summary() string {
	switch c.Mode {
	case VariablesAll:
		return "todas"
	case VariablesNamed:
		return fmt.Sprintf("%d escolhidas", len(c.Names))
	}
	return "nenhuma"
}

// Closes diz se trocar c por next tira alguma variável que passava.
func (c VariableChoice) Closes(next VariableChoice) bool { return !c.Within(next).Equal(c) }

// Changes diz se há o que gravar ao trocar c por next: a escolha, ou só que o dono a reviu.
func (c VariableChoice) Changes(next VariableChoice) bool {
	return !c.Equal(next) || c.Unreviewed != next.Unreviewed
}

// FollowVariables leva à sandbox da tarefa a escolha do gatilho, que era from e agora é to.
// Ela só fecha, a não ser a current, que é a do agendamento nas próximas execuções: essa
// acompanha a escolha também para abrir. Se a mudança fechou, saem as liberadas que ela não
// deixa; depois disso o dono pode liberar de novo. A sandbox da pessoa não muda.
func (sb *Sandbox) FollowVariables(from, to VariableChoice, current bool) (changed bool) {
	if sb.OwnVariables == nil {
		return false
	}
	next := sb.OwnVariables.Within(to)
	if current {
		next = to
	}
	next.Unreviewed = false
	changed = !next.Equal(*sb.OwnVariables)
	sb.OwnVariables = &next
	if from.Closes(to) {
		freed := slices.DeleteFunc(slices.Clone(sb.FreedVariables), func(name string) bool { return !to.Allows(name) })
		changed = changed || len(freed) != len(sb.FreedVariables)
		sb.FreedVariables = freed
	}
	return changed
}

// ScheduleBranch identifica a tarefa do agendamento. Trocar o repositório ou o blueprint
// exige outra sandbox e, com isso, outra tarefa.
func (t Trigger) ScheduleBranch() string {
	sum := sha256.Sum256([]byte(t.ID + "\n" + t.RepoURL + "\n" + t.Blueprint))
	return fmt.Sprintf("agent/agenda-%x", sum[:3])
}

// RunsIn diz se a tarefa é a das próximas execuções do agendamento.
func (t Trigger) RunsIn(k Task) bool {
	return t.Provider == ProviderSchedule && k.TriggerID == t.ID && k.Branch == t.ScheduleBranch()
}

// Free põe ou tira o nome das que o dono liberou nela.
func (sb *Sandbox) Free(name string, on bool) error {
	next := slices.DeleteFunc(slices.Clone(sb.FreedVariables), func(n string) bool { return n == name })
	if on {
		if len(next) >= MaxOwnVariables {
			return fmt.Errorf("%w: esta sandbox já tem %d variáveis liberadas", ErrConflict, MaxOwnVariables)
		}
		next = append(next, name)
		slices.Sort(next)
	}
	sb.FreedVariables = next
	return nil
}

// BornWith diz se a sandbox nasceu com esta escolha.
func (sb Sandbox) BornWith(c VariableChoice) bool {
	return sb.OwnVariables != nil && sb.OwnVariables.Equal(c)
}

// TaskVariableStore guarda a escolha dos gatilhos e as liberações das sandboxes.
type TaskVariableStore interface {
	// SetTriggerVariables troca a escolha do gatilho e, na mesma transação, a leva às
	// sandboxes das tarefas dele (FollowVariables). As reservas ficam como estão: KeepWarm
	// descarta as que têm outra. UpdateSchedule e UpdateTask, que liga a sandbox à tarefa,
	// a levam do mesmo jeito.
	SetTriggerVariables(ctx context.Context, id string, c VariableChoice) error
	// ReleaseVariable libera uma variável da pessoa para a sandbox de uma tarefa, ou desfaz.
	// ErrConflict se ela já tem MaxOwnVariables.
	ReleaseVariable(ctx context.Context, sandboxID, name string, on bool) error
}

// CheckTaskVariables diz se a pessoa pode fazer esta escolha num gatilho dela, do time.
func (s *Service) CheckTaskVariables(ctx context.Context, user User, t Trigger, c VariableChoice) error {
	if !c.Open() && t.ID == "" { // nascer com nenhuma é o padrão: um token também cria assim
		return nil
	}
	if err := Authorize(user, ChooseTriggerVariables, t.Resource()); err != nil {
		return err
	}
	if !c.Open() {
		return nil
	}
	p, err := s.PolicyFor(ctx, t.TeamID)
	if err != nil {
		return err
	}
	if rule := p.Sandbox.TaskVariables; !rule.Value {
		return taskVariablesOff(rule)
	}
	return nil
}

func taskVariablesOff(rule Toggle) error {
	return fmt.Errorf("%w: %s não deixa as tarefas de gatilhos e agendamentos receberem as variáveis da pessoa", ErrInvalidInput, rule.Origin.who())
}

// ownAccess é o que uma sandbox recebe das variáveis do dono dela.
type ownAccess struct {
	all    bool // foi a pessoa que a abriu
	off    bool // a regra fecha
	choice VariableChoice
	freed  []string
}

func (a ownAccess) allows(name string) bool {
	return a.all || !a.off && (a.choice.Allows(name) || slices.Contains(a.freed, name))
}

func (s *Service) ownAccess(ctx context.Context, sb Sandbox) (ownAccess, error) {
	if sb.OwnVariables == nil {
		return ownAccess{all: true}, nil
	}
	p, err := s.PolicyFor(ctx, sb.TeamID)
	return ownAccess{off: !p.Sandbox.TaskVariables.Value, choice: *sb.OwnVariables, freed: sb.FreedVariables}, err
}

// TaskVariables diz ao dono o que a sandbox de uma tarefa recebe das variáveis dele.
type TaskVariables struct {
	Mode VariableMode `json:"mode"`
	// Off diz que a regra as fecha, seja qual for a escolha.
	Off bool `json:"off"`
	// Freed são as que o dono liberou só nesta sandbox.
	Freed []string `json:"freed"`
	// Held são as que o dono tem, valeriam aqui e não chegam.
	Held []string `json:"held"`
}

// FreeVariable libera ao agente de uma tarefa a variável do dono com este nome, ou desfaz.
// Vale para as sessões novas, e só nesta sandbox.
func (s *Service) FreeVariable(ctx context.Context, user User, id, name string, on bool) error {
	sb, err := s.Get(ctx, user, FreeSandboxVariable, id)
	if err != nil {
		return err
	}
	if !ValidEnvName(name) {
		return fmt.Errorf("%w: nome de variável inválido", ErrInvalidInput)
	}
	if sb.OwnVariables == nil {
		return fmt.Errorf("%w: foi você que abriu esta sandbox, e ela já recebe as suas variáveis", ErrConflict)
	}
	if on {
		p, err := s.PolicyFor(ctx, sb.TeamID)
		if err != nil {
			return err
		}
		if rule := p.Sandbox.TaskVariables; !rule.Value {
			return taskVariablesOff(rule)
		}
	}
	if err := s.store.ReleaseVariable(ctx, id, name, on); err != nil {
		return err
	}
	action := "sandbox.variable_free"
	if !on {
		action = "sandbox.variable_hold"
	}
	s.Audit(ctx, user, action, id, name)
	s.Go(envPushLimit+5*time.Second, func(ctx context.Context) { s.refreshVariables(ctx, []Sandbox{sb}, nil) })
	return nil
}

// RefreshTaskVariables avisa as sandboxes de tarefas ligadas do time, ou de todos sem
// teamID, de que a regra sobre as variáveis da pessoa mudou.
func (s *Service) RefreshTaskVariables(teamID string) {
	reach := Everything
	if teamID != "" {
		reach = sharedWith(teamID)
	}
	s.refreshLater(reach, func(sb Sandbox) bool { return sb.OwnVariables != nil })
}

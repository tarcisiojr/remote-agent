package controlplane

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"remote-agents/internal/protocol"
)

// EnvCommands entrega variáveis às sandboxes que já estão ligadas (o Relay).
type EnvCommands interface {
	SetEnv(ctx context.Context, sandboxID, name, value string) error
	UnsetEnv(ctx context.Context, sandboxID, name string) error
	// RefreshEnv pede à sandbox que busque de novo as variáveis dela
	// (StartingVariables); ErrVariablesOutdated se ela é de antes disso.
	RefreshEnv(ctx context.Context, sandboxID string) error
	// NoteSession anota na sessão o que o agente pediu à pessoa.
	NoteSession(ctx context.Context, sandboxID, session, text, want string) error
}

// ErrVariablesOutdated é a recusa de uma sandbox criada antes das variáveis de time e de
// repositório: ela só recebe as da pessoa que valem em todos.
var ErrVariablesOutdated = fmt.Errorf("%w: esta sandbox é de antes das variáveis de time e de repositório; crie outra para recebê-las", ErrConflict)

// AuditSecretRequest registra o pedido de uma variável pelo agente.
const AuditSecretRequest = "agent.secret_request"

const maxSecretReason = 300

// UseEnv liga a entrega de variáveis às sandboxes ligadas. Sem ela, as
// variáveis só chegam quando a sandbox parte.
func (s *Service) UseEnv(env EnvCommands) { s.env = env }

// envPushLimit é o prazo de cada sandbox para confirmar a variável: uma
// antiga, que não conhece a mensagem, não segura a entrega às outras.
const envPushLimit = 15 * time.Second

// PushEnvLater entrega a variável em segundo plano, para quem salvou não
// esperar pelas sandboxes; value nil a apaga.
func (s *Service) PushEnvLater(user User, name string, value *string) {
	s.Go(envPushLimit+5*time.Second, func(ctx context.Context) { s.PushEnv(ctx, user, name, value) })
}

// PushEnv avisa as sandboxes ligadas da pessoa de que ela salvou a variável, que vale em
// todos os repositórios; value nil diz que a apagou. Cada uma busca o que recebe agora,
// porque outra variável pode vencer esta; as antigas recebem o valor direto. Devolve em
// quantas chegou: as desligadas a recebem quando partirem, e uma falha numa não impede as
// outras.
func (s *Service) PushEnv(ctx context.Context, user User, name string, value *string) int {
	if s.env == nil || !ValidEnvName(name) {
		return 0
	}
	sbs, err := s.store.ListSandboxes(ctx, OwnedBy(user.ID))
	if err != nil {
		s.log.WarnContext(ctx, "variável não entregue às sandboxes ligadas", "variavel", name, "erro", err)
		return 0
	}
	return s.refreshVariables(ctx, sbs, func(ctx context.Context, sb Sandbox) error {
		access, err := s.ownAccess(ctx, sb)
		if err != nil {
			return err
		}
		if value == nil || !access.allows(name) {
			return s.env.UnsetEnv(ctx, sb.ID, name)
		}
		return s.setEnv(ctx, sb.ID, name, *value)
	})
}

// setEnv entrega um valor à sandbox, depois de dizer às gravações dela que não o gravem.
func (s *Service) setEnv(ctx context.Context, sandboxID, name, value string) error {
	s.sending(sandboxID, value)
	return s.env.SetEnv(ctx, sandboxID, name, value)
}

// refreshVariables pede às sandboxes ligadas que busquem as variáveis delas e devolve
// quantas confirmaram. Cada uma tem o próprio prazo. old atende as antigas; nil, elas
// ficam como estão.
func (s *Service) refreshVariables(ctx context.Context, sbs []Sandbox, old func(ctx context.Context, sb Sandbox) error) int {
	if s.env == nil {
		return 0
	}
	var done atomic.Int32
	var wg sync.WaitGroup
	turns := make(chan struct{}, maxRefreshes)
	for _, sb := range sbs {
		if sb.State != StateRunning || sb.Locked() {
			continue
		}
		wg.Go(func() {
			turns <- struct{}{}
			defer func() { <-turns }()
			ctx, cancel := context.WithTimeout(ctx, envPushLimit)
			defer cancel()
			err := s.env.RefreshEnv(ctx, sb.ID)
			if errors.Is(err, ErrVariablesOutdated) {
				if old == nil {
					return
				}
				err = old(ctx, sb)
			}
			if err != nil {
				// Ela busca de novo quando voltar a falar com o Relay ou partir.
				s.log.WarnContext(ctx, "variáveis não atualizadas na sandbox", "sandbox", sb.ID, "erro", err)
				return
			}
			done.Add(1)
		})
	}
	wg.Wait()
	return int(done.Load())
}

// maxRefreshes é quantas sandboxes são avisadas ao mesmo tempo.
const maxRefreshes = 32

// refreshLimit é o prazo de uma rodada de avisos.
const refreshLimit = 2 * time.Minute

// RefreshOwnVariables avisa, em segundo plano, as sandboxes ligadas da pessoa de que uma
// variável dela num repositório mudou, ou de que elas trocaram de time.
func (s *Service) RefreshOwnVariables(ownerID string) { s.refreshLater(OwnedBy(ownerID), nil) }

// RefreshTeamVariables faz o mesmo com as do time.
func (s *Service) RefreshTeamVariables(teamID string) { s.refreshLater(sharedWith(teamID), nil) }

// refreshLater avisa as sandboxes do alcance que only escolhe; nil, todas.
func (s *Service) refreshLater(reach Reach, only func(Sandbox) bool) {
	if s.env == nil {
		return
	}
	s.Go(refreshLimit, func(ctx context.Context) {
		sbs, err := s.store.ListSandboxes(ctx, reach)
		if err != nil {
			s.log.WarnContext(ctx, "variáveis não atualizadas nas sandboxes ligadas", "erro", err)
			return
		}
		if only != nil {
			sbs = slices.DeleteFunc(slices.Clone(sbs), func(sb Sandbox) bool { return !only(sb) })
		}
		s.refreshVariables(ctx, sbs, nil)
	})
}

// TeamVariablesHeld anota as sandboxes ligadas que têm variáveis do time, antes de algo
// mudar quem as recebe: a saída de userID, o fim do time (userID vazio) ou uma regra. Sem
// teamID, são as de todos os times. changed, chamado depois da mudança, as avisa.
func (s *Service) TeamVariablesHeld(ctx context.Context, teamID, userID string) (changed func()) {
	if s.env == nil {
		return func() {}
	}
	reach := Everything
	if teamID != "" {
		reach = sharedWith(teamID)
	}
	sbs, err := s.store.ListSandboxes(ctx, reach)
	if err != nil {
		s.log.WarnContext(ctx, "as sandboxes ligadas podem ficar com variáveis do time até partirem de novo", "time", teamID, "erro", err)
		return func() {}
	}
	has := map[string]bool{}
	sbs = slices.DeleteFunc(slices.Clone(sbs), func(sb Sandbox) bool {
		if sb.TeamID == "" || sb.State != StateRunning || userID != "" && sb.OwnerID != userID {
			return true
		}
		if _, known := has[sb.TeamID]; !known {
			vars, err := s.store.TeamVariables(ctx, sb.TeamID)
			has[sb.TeamID] = err != nil || len(vars) > 0 // na dúvida, avisa
		}
		return !has[sb.TeamID]
	})
	return func() {
		if len(sbs) > 0 {
			s.Go(refreshLimit, func(ctx context.Context) { s.refreshVariables(ctx, sbs, nil) })
		}
	}
}

// SecretRequest é o pedido de uma variável feito pelo agente.
type SecretRequest struct {
	Name   string
	Reason string
	// Delivered diz que a sandbox já recebe a variável, e ela foi entregue agora.
	Delivered bool
	// Held diz que a sandbox é de uma tarefa que não recebe todas as variáveis da pessoa, e
	// Off, que as regras não a deixam receber nenhuma. Nada aqui diz se a pessoa tem esta.
	Held, Off bool
}

// AgentRequestSecret registra o pedido de uma variável à pessoa. O valor nunca
// volta ao agente por aqui: se ela já existe, vai direto para a sandbox.
func (s *Service) AgentRequestSecret(ctx context.Context, sandboxID, name, reason string) (SecretRequest, error) {
	sb, owner, err := s.AgentSandbox(ctx, sandboxID)
	if err != nil {
		return SecretRequest{}, err
	}
	if !ValidEnvName(name) {
		return SecretRequest{}, fmt.Errorf("%w: nome de variável inválido (use MAIÚSCULAS, números e _; os da plataforma são reservados)", ErrInvalidInput)
	}
	req := SecretRequest{Name: name, Reason: strings.Join(strings.Fields(reason), " ")}
	if err := checkNote(req.Reason, maxSecretReason, "o motivo"); err != nil {
		return SecretRequest{}, err
	}
	if req.Delivered, err = s.deliver(ctx, owner, sb, name); err != nil {
		return SecretRequest{}, err
	}
	if !req.Delivered {
		access, err := s.ownAccess(ctx, sb)
		if err != nil {
			return SecretRequest{}, err
		}
		req.Off = access.off
		req.Held = !access.all && access.choice.Mode != VariablesAll
	}
	detail := name + ": " + req.Reason
	if req.Delivered {
		detail = name + " (já existia; entregue à sandbox)"
	}
	s.Audit(ctx, owner, AuditSecretRequest, sandboxID, auditLine(detail))
	return req, nil
}

// deliver entrega à sandbox a variável com este nome que ela recebe, se há uma. De quem
// ela é, quem decide é a precedência: o agente só diz o nome.
func (s *Service) deliver(ctx context.Context, owner User, sb Sandbox, name string) (bool, error) {
	if s.secrets == nil || s.env == nil {
		return false, nil
	}
	vars, err := s.resolveVariables(ctx, sb, owner)
	if err != nil {
		return false, err
	}
	item, ok := vars.find(name)
	if !ok {
		return false, nil
	}
	// Buscando antes, a sandbox sabe tirar a variável quando ela deixar de valer.
	err = s.env.RefreshEnv(ctx, sb.ID)
	if errors.Is(err, ErrVariablesOutdated) && item.From.Scope == VariableOwn {
		err = nil
	}
	if err == nil {
		err = s.setEnv(ctx, sb.ID, name, item.value)
	}
	if err != nil {
		return false, fmt.Errorf("%w: a variável existe, mas não chegou à sandbox: %s", ErrConflict, err)
	}
	return true, nil
}

// deliverSaved entrega ao revisor a variável, se a pessoa já a tiver salvo para todos os
// repositórios.
func (s *Service) deliverSaved(ctx context.Context, owner User, sandboxID, name string) (bool, error) {
	if s.secrets == nil || s.env == nil {
		return false, nil
	}
	saved, err := s.secrets.Env(ctx, owner.ID)
	if err != nil {
		return false, fmt.Errorf("lendo as variáveis da pessoa: %w", err)
	}
	value, ok := saved[name]
	if !ok {
		return false, nil
	}
	if err := s.setEnv(ctx, sandboxID, name, value); err != nil {
		return false, fmt.Errorf("%w: a variável existe, mas não chegou à sandbox: %s", ErrConflict, err)
	}
	return true, nil
}

// noteLimit é o prazo da anotação: ela só acende o alerta, e a ferramenta do
// agente não espera por ela.
const noteLimit = 10 * time.Second

// NoteSessionLater anota, em segundo plano, o pedido do agente na sessão que o
// fez, para virar alerta dela em qualquer agente. Sem sessão (um agente que não
// se identifica) não faz nada: o pedido já está na atividade da sandbox.
func (s *Service) NoteSessionLater(from context.Context, sandboxID, session, text, want string) {
	if s.env == nil || !protocol.ValidID(session) {
		return
	}
	s.GoFrom(from, noteLimit, func(ctx context.Context) {
		if err := s.env.NoteSession(ctx, sandboxID, session, text, want); err != nil {
			s.log.WarnContext(ctx, "pedido do agente sem alerta na sessão", "sandbox", sandboxID, "sessao", session, "erro", err)
		}
	})
}

// SecretNote é o texto do alerta de uma variável pedida; a interface reconhece
// o formato para levar a pessoa ao formulário com o nome preenchido.
func SecretNote(name, reason string) string { return "Pede a variável " + name + ": " + reason }

package controlplane

import (
	"context"
	"fmt"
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
	// NoteSession anota na sessão o que o agente pediu à pessoa.
	NoteSession(ctx context.Context, sandboxID, session, text, want string) error
}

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

// PushEnv entrega às sandboxes ligadas da pessoa a variável que ela salvou;
// value nil a apaga. Devolve em quantas chegou: as desligadas a recebem quando
// partirem, e uma falha numa não impede as outras.
func (s *Service) PushEnv(ctx context.Context, user User, name string, value *string) int {
	if s.env == nil || !ValidEnvName(name) {
		return 0
	}
	sbs, err := s.store.ListSandboxes(ctx, OwnedBy(user.ID))
	if err != nil {
		s.log.WarnContext(ctx, "variável não entregue às sandboxes ligadas", "variavel", name, "erro", err)
		return 0
	}
	var delivered atomic.Int32
	var wg sync.WaitGroup
	for _, sb := range sbs {
		if sb.State != StateRunning || sb.Locked() {
			continue
		}
		wg.Go(func() {
			if s.pushEnvTo(ctx, sb.ID, name, value) {
				delivered.Add(1)
			}
		})
	}
	wg.Wait()
	return int(delivered.Load())
}

// pushEnvTo entrega a variável a uma sandbox, dentro do prazo de cada uma.
func (s *Service) pushEnvTo(ctx context.Context, sandboxID, name string, value *string) bool {
	ctx, cancel := context.WithTimeout(ctx, envPushLimit)
	defer cancel()
	var err error
	if value == nil {
		err = s.env.UnsetEnv(ctx, sandboxID, name)
	} else {
		err = s.env.SetEnv(ctx, sandboxID, name, *value)
	}
	if err != nil {
		s.log.WarnContext(ctx, "variável não entregue à sandbox", "sandbox", sandboxID, "variavel", name, "erro", err)
		return false
	}
	return true
}

// SecretRequest é o pedido de uma variável feito pelo agente.
type SecretRequest struct {
	Name   string
	Reason string
	// Delivered diz que a pessoa já tinha a variável, e ela foi entregue agora.
	Delivered bool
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
	if req.Delivered, err = s.deliverSaved(ctx, owner, sb.ID, name); err != nil {
		return SecretRequest{}, err
	}
	detail := name + ": " + req.Reason
	if req.Delivered {
		detail = name + " (já existia; entregue à sandbox)"
	}
	s.Audit(ctx, owner, AuditSecretRequest, sandboxID, auditLine(detail))
	return req, nil
}

// deliverSaved entrega a variável se a pessoa já a tiver salvo.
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
	if err := s.env.SetEnv(ctx, sandboxID, name, value); err != nil {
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

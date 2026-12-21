package controlplane

import (
	"context"
	"fmt"
	"strings"
)

// EnvCommands entrega variáveis às sandboxes que já estão ligadas (o Relay).
type EnvCommands interface {
	SetEnv(ctx context.Context, sandboxID, name, value string) error
	UnsetEnv(ctx context.Context, sandboxID, name string) error
}

// AuditSecretRequest registra o pedido de uma variável pelo agente.
const AuditSecretRequest = "agent.secret_request"

const maxSecretReason = 300

// UseEnv liga a entrega de variáveis às sandboxes ligadas. Sem ela, as
// variáveis só chegam quando a sandbox parte.
func (s *Service) UseEnv(env EnvCommands) { s.env = env }

// PushEnv entrega às sandboxes ligadas da pessoa a variável que ela salvou;
// value nil a apaga. Devolve em quantas chegou: as desligadas a recebem quando
// partirem, e uma falha numa não impede as outras.
func (s *Service) PushEnv(ctx context.Context, user User, name string, value *string) int {
	if s.env == nil || !ValidEnvName(name) {
		return 0
	}
	sbs, err := s.store.ListSandboxes(ctx, user.ID)
	if err != nil {
		s.log.Warn("variável não entregue às sandboxes ligadas", "variavel", name, "erro", err)
		return 0
	}
	delivered := 0
	for _, sb := range sbs {
		if sb.State != StateRunning {
			continue
		}
		if value == nil {
			err = s.env.UnsetEnv(ctx, sb.ID, name)
		} else {
			err = s.env.SetEnv(ctx, sb.ID, name, *value)
		}
		if err != nil {
			s.log.Warn("variável não entregue à sandbox", "sandbox", sb.ID, "variavel", name, "erro", err)
			continue
		}
		delivered++
	}
	return delivered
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

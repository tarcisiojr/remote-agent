package access

import (
	"context"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/ids"
)

// SessionTTL é por quanto tempo um login vale.
const SessionTTL = 12 * time.Hour

// SessionStore é o que os logins em andamento guardam e consultam.
type SessionStore interface {
	cp.WebSessionStore
	UpsertUser(ctx context.Context, u cp.User) (cp.User, error)
}

// Sessions cuida dos logins em andamento no navegador.
type Sessions struct {
	store SessionStore
	audit cp.Auditor
	now   func() time.Time
}

// NewSessions cria o serviço.
func NewSessions(store SessionStore, audit cp.Auditor) *Sessions {
	return &Sessions{store: store, audit: audit, now: time.Now}
}

// SignIn registra quem um provedor autenticou. Papel vazio mantém o atual.
// Devolve cp.ErrForbidden se a pessoa está bloqueada.
func (s *Sessions) SignIn(ctx context.Context, subject, email, name string, role cp.Role) (cp.User, error) {
	user, err := s.store.UpsertUser(ctx, cp.User{Subject: subject, Email: email, Name: name, Role: role})
	if err == nil && user.Disabled {
		err = cp.ErrForbidden
	}
	return user, err
}

// Start começa um login e devolve o token dele.
func (s *Sessions) Start(ctx context.Context, user cp.User) (string, error) {
	token := ids.Hex(32)
	if err := s.store.CreateWebSession(ctx, token, user.ID, s.now().Add(SessionTTL)); err != nil {
		return "", err
	}
	s.audit.Audit(ctx, user, "auth.login", user.Email, "")
	return token, nil
}

// User devolve a pessoa de um login ainda válido.
func (s *Sessions) User(ctx context.Context, token string) (cp.User, error) {
	return s.store.WebSessionUser(ctx, token, s.now())
}

// End encerra um login.
func (s *Sessions) End(ctx context.Context, token string) error {
	return s.store.DeleteWebSession(ctx, token)
}

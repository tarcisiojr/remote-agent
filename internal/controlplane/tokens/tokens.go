// Package tokens cuida dos tokens pessoais da API: quem os cria e revoga, as
// regras da organização e a conferência de cada pedido.
package tokens

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/ids"
)

const (
	// defaultDays é a validade de quem não escolhe outra.
	defaultDays = 30
	maxPerUser  = 20
	maxName     = 60
	hintSize    = 4
	// useEvery é de quanto em quanto tempo o último uso é gravado.
	useEvery = 5 * time.Minute
)

// ErrRejected é a recusa de um token. O texto diz o motivo a quem o apresentou.
var ErrRejected = errors.New("token recusado")

// Store é o que o serviço guarda e consulta.
type Store interface {
	cp.APITokenStore
	GetUser(ctx context.Context, id string) (cp.User, error)
	Organization(ctx context.Context) (cp.Organization, error)
}

// Service administra os tokens e reconhece quem chega com um.
type Service struct {
	store Store
	audit cp.Auditor
	log   *slog.Logger
	now   func() time.Time

	// LocalEnabled diz se dá para entrar com senha; nil, sim. Muda só o que se diz a quem
	// precisa entrar para o token voltar.
	LocalEnabled func(ctx context.Context) (bool, error)
}

// New cria o serviço.
func New(store Store, audit cp.Auditor, log *slog.Logger) *Service {
	return &Service{store: store, audit: audit, log: log, now: time.Now}
}

// Token é um token de API como a pessoa o vê, já sob as regras de agora.
type Token struct {
	cp.APIToken
	Expired bool `json:"expired"`
	// NeedsLogin diz que o token está parado até o dono entrar na plataforma.
	NeedsLogin bool `json:"needsLogin"`
}

// view aplica as regras: a validade mostrada é a que vale.
func (s *Service) view(p cp.APITokenPolicy, t cp.APIToken) Token {
	now := s.now()
	t.ExpiresAt = p.Expiry(t)
	return Token{APIToken: t, Expired: !now.Before(t.ExpiresAt), NeedsLogin: p.NeedsLogin(t, now)}
}

// CreateRequest é o pedido de um token.
type CreateRequest struct {
	Name   string     `json:"name"`
	Scopes []cp.Scope `json:"scopes"`
	// ExpiresInDays é a validade; zero usa a padrão.
	ExpiresInDays int `json:"expiresInDays,omitempty"`
}

func (r *CreateRequest) check(p cp.APITokenPolicy) error {
	r.Name = strings.Join(strings.Fields(r.Name), " ")
	if r.Name == "" || utf8.RuneCountInString(r.Name) > maxName || strings.ContainsFunc(r.Name, cp.HiddenRune) {
		return fmt.Errorf("%w: dê um nome ao token, com até %d caracteres", cp.ErrInvalidInput, maxName)
	}
	if len(r.Scopes) == 0 {
		return fmt.Errorf("%w: escolha ao menos uma permissão", cp.ErrInvalidInput)
	}
	for _, scope := range r.Scopes {
		if !slices.Contains(cp.Scopes, scope) {
			return fmt.Errorf("%w: a permissão %q não existe", cp.ErrInvalidInput, scope)
		}
	}
	// Guardado sem repetir e na ordem de sempre.
	r.Scopes = slices.DeleteFunc(slices.Clone(cp.Scopes), func(s cp.Scope) bool { return !slices.Contains(r.Scopes, s) })
	if r.ExpiresInDays == 0 {
		r.ExpiresInDays = min(defaultDays, p.MaxDays)
	}
	if r.ExpiresInDays < 1 || r.ExpiresInDays > p.MaxDays {
		return fmt.Errorf("%w: a validade vai de 1 a %d dias", cp.ErrInvalidInput, p.MaxDays)
	}
	return nil
}

// Create cria um token da própria pessoa e devolve o valor, que não volta mais.
func (s *Service) Create(ctx context.Context, user cp.User, req CreateRequest) (Token, string, error) {
	policy, err := s.store.APITokenPolicy(ctx)
	if err != nil {
		return Token{}, "", err
	}
	if !policy.Enabled {
		return Token{}, "", fmt.Errorf("%w: a organização desligou os tokens de API", cp.ErrConflict)
	}
	if err := req.check(policy); err != nil {
		return Token{}, "", err
	}
	mine, err := s.store.ListAPITokens(ctx, user.ID)
	if err != nil {
		return Token{}, "", err
	}
	if len(mine) >= maxPerUser {
		return Token{}, "", fmt.Errorf("%w: o limite é de %d tokens por pessoa; revogue um que não usa mais", cp.ErrConflict, maxPerUser)
	}
	secret := cp.APITokenPrefix + ids.Hex(32)
	now := s.now().UTC()
	t := cp.APIToken{
		ID: ids.New("tok-"), OwnerID: user.ID, Owner: user.Name, OwnerEmail: user.Email, Name: req.Name, Scopes: req.Scopes,
		OwnerLocal: user.IsLocal(), OwnerLogin: user.LastLoginAt,
		Hint: secret[len(secret)-hintSize:], CreatedAt: now, ExpiresAt: now.AddDate(0, 0, req.ExpiresInDays),
	}
	err = s.store.CreateAPIToken(ctx, t, secret, maxPerUser)
	if errors.Is(err, cp.ErrConflict) {
		return Token{}, "", fmt.Errorf("%w: você já tem um token chamado %q", cp.ErrConflict, req.Name)
	}
	if err != nil {
		return Token{}, "", err
	}
	s.audit.Audit(ctx, user, "token.create", t.ID, fmt.Sprintf("%s: %s, por %d dias", t.Name, joinScopes(t.Scopes), req.ExpiresInDays))
	return s.view(policy, t), secret, nil
}

func joinScopes(scopes []cp.Scope) string {
	out := make([]string, len(scopes))
	for i, s := range scopes {
		out[i] = string(s)
	}
	return strings.Join(out, " ")
}

// List traz os tokens da própria pessoa.
func (s *Service) List(ctx context.Context, user cp.User) ([]Token, error) {
	return s.list(ctx, user.ID)
}

// ListAll traz os de todos, para quem administra o acesso.
func (s *Service) ListAll(ctx context.Context, user cp.User) ([]Token, error) {
	if err := cp.Authorize(user, cp.ManageAccess, cp.OrgWide); err != nil {
		return nil, err
	}
	return s.list(ctx, "")
}

func (s *Service) list(ctx context.Context, ownerID string) ([]Token, error) {
	policy, err := s.store.APITokenPolicy(ctx)
	if err != nil {
		return nil, err
	}
	list, err := s.store.ListAPITokens(ctx, ownerID)
	if err != nil {
		return nil, err
	}
	out := make([]Token, len(list))
	for i, t := range list {
		out[i] = s.view(policy, t)
	}
	return out, nil
}

// Revoke apaga um token; quem o usa é recusado no pedido seguinte.
func (s *Service) Revoke(ctx context.Context, user cp.User, id string) error {
	t, err := s.store.GetAPIToken(ctx, id)
	if err == nil {
		err = cp.Authorize(user, cp.RevokeToken, t.Resource())
	}
	if err != nil {
		return err
	}
	if err := s.store.DeleteAPIToken(ctx, id); err != nil {
		return err
	}
	detail := t.Name
	if t.OwnerID != user.ID {
		detail += ", de " + t.OwnerEmail
	}
	s.audit.Audit(ctx, user, "token.revoke", id, detail)
	return nil
}

// Policy são as regras da organização; qualquer pessoa as vê ao criar um token.
func (s *Service) Policy(ctx context.Context) (cp.APITokenPolicy, error) {
	return s.store.APITokenPolicy(ctx)
}

// SetPolicy troca as regras da organização.
func (s *Service) SetPolicy(ctx context.Context, user cp.User, p cp.APITokenPolicy) error {
	if err := cp.Authorize(user, cp.ManageAccess, cp.OrgWide); err != nil {
		return err
	}
	if err := p.Check(); err != nil {
		return err
	}
	if err := s.store.SetAPITokenPolicy(ctx, p); err != nil {
		return err
	}
	state := "desligados"
	if p.Enabled {
		state = "ligados"
	}
	login := "sem exigir login recente"
	if p.LoginDays > 0 {
		login = fmt.Sprintf("com login a cada %d dias", p.LoginDays)
	}
	s.audit.Audit(ctx, user, "token.policy", "", fmt.Sprintf("%s, até %d dias, %s", state, p.MaxDays, login))
	return nil
}

func rejected(reason string) error { return fmt.Errorf("%w: %s", ErrRejected, reason) }

// User reconhece quem apresentou o token. A pessoa vem do banco a cada pedido,
// com o papel e os times de agora, e leva os escopos do token.
func (s *Service) User(ctx context.Context, secret string) (cp.User, error) {
	if !strings.HasPrefix(secret, cp.APITokenPrefix) {
		return cp.User{}, rejected("o token não existe ou foi revogado")
	}
	t, err := s.store.FindAPIToken(ctx, secret)
	if errors.Is(err, cp.ErrNotFound) {
		return cp.User{}, rejected("o token não existe ou foi revogado")
	}
	if err != nil {
		return cp.User{}, err
	}
	policy, err := s.store.APITokenPolicy(ctx)
	if err != nil {
		return cp.User{}, err
	}
	now := s.now()
	switch {
	case !policy.Enabled:
		return cp.User{}, rejected("a organização desligou os tokens de API")
	case !now.Before(policy.Expiry(t)):
		return cp.User{}, rejected("o token venceu")
	case policy.NeedsLogin(t, now):
		return cp.User{}, rejected(fmt.Sprintf("faz %d dias ou mais que o dono do token não entra na plataforma; saia e entre de novo nela para reativar", policy.LoginDays))
	}
	user, err := s.store.GetUser(ctx, t.OwnerID)
	if err != nil && !errors.Is(err, cp.ErrNotFound) {
		return cp.User{}, err
	}
	// Com a senha provisória, a conta ainda não é de ninguém: pode ter sido
	// redefinida porque vazou.
	if err != nil || user.Disabled || user.MustChangePassword {
		return cp.User{}, rejected("o acesso de quem criou o token está bloqueado")
	}
	if err := s.checkFactor(ctx, user); err != nil {
		return cp.User{}, err
	}
	if now.Sub(t.LastUsedAt) >= useEvery {
		if err := s.store.SetAPITokenUsed(ctx, t.ID, now.UTC()); err != nil {
			s.log.WarnContext(ctx, "último uso do token não gravado", "token", t.ID, "erro", err)
		}
	}
	user.Token = &cp.TokenUse{ID: t.ID, Name: t.Name, Scopes: t.Scopes}
	return user, nil
}

// checkFactor para o token de quem ainda não ligou o segundo fator que a organização exige:
// senão ele faria o que a pessoa já não pode fazer no navegador. Volta quando ela ligar.
func (s *Service) checkFactor(ctx context.Context, user cp.User) error {
	if user.SecondFactor || !user.IsLocal() {
		return nil
	}
	org, err := s.store.Organization(ctx)
	if err != nil || !cp.EffectiveLogin(org.Policy.Login).Demands(user) {
		return err
	}
	if s.LocalEnabled != nil {
		on, err := s.LocalEnabled(ctx)
		if err != nil {
			return err
		}
		if !on {
			return rejected("a organização exige o segundo fator, e o login com senha, onde o dono do token o ligaria, está desligado; crie o token com a conta do provedor de login ou peça ajuda a quem administra")
		}
	}
	return rejected("a organização exige o segundo fator, e o dono do token ainda não o ligou; entre na plataforma para ligar")
}

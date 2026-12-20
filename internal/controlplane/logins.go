package controlplane

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net/mail"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/argon2"
)

// Tipos de provedor de login cadastrados pela interface.
const (
	LoginGoogle = "google"
	LoginOIDC   = "oidc"

	googleIssuer = "https://accounts.google.com"
	localPrefix  = "local|"
	// LoginProviderPrefix começa o ID dos provedores cadastrados pela interface.
	LoginProviderPrefix = "idp-"
)

// LoginProvider é uma forma de entrar cadastrada pelo administrador.
type LoginProvider struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	IssuerURL string `json:"issuerUrl"`
	ClientID  string `json:"clientId"`
	// Allowed são os domínios e e-mails aceitos. Obrigatório no Google, em que
	// qualquer pessoa tem conta; nos demais, vazio aceita todos do provedor.
	Allowed []string `json:"allowed"`
	// AdminRole é o papel do provedor que dá acesso de administrador; vazio
	// deixa o papel por conta da lista de pessoas.
	AdminRole string `json:"adminRole"`
	Enabled   bool   `json:"enabled"`
}

// Erros do login com senha.
var (
	ErrWrongPassword      = errors.New("e-mail ou senha incorretos")
	ErrTooManyAttempts    = errors.New("muitas tentativas; espere alguns minutos e tente de novo")
	ErrMustChangePassword = errors.New("escolha uma nova senha para continuar")
)

// LoginSecrets guarda no cofre o segredo do client de cada provedor.
type LoginSecrets interface {
	SetLoginSecret(ctx context.Context, providerID, secret string) error
	DeleteLoginSecret(ctx context.Context, providerID string) error
}

// Logins administra as formas de entrar na plataforma e quem tem acesso.
type Logins struct {
	svc     *Service
	store   Store
	secrets LoginSecrets
	// LocalRequired impede desligar o login próprio: é o único da instalação.
	LocalRequired bool
	now           func() time.Time
	hashing       chan struct{} // limita a memória gasta por quem tenta senhas

	mu       sync.Mutex
	attempts map[string]attempts
}

type attempts struct {
	count int
	until time.Time
}

const (
	maxAttempts    = 10
	attemptsWindow = 15 * time.Minute
	minPassword    = 12
	maxPassword    = 200
)

// NewLogins cria o serviço.
func NewLogins(svc *Service, store Store, secrets LoginSecrets) *Logins {
	return &Logins{svc: svc, store: store, secrets: secrets, now: time.Now, hashing: make(chan struct{}, 4), attempts: map[string]attempts{}}
}

// --- login próprio

func localSubject(email string) string {
	return localPrefix + strings.ToLower(strings.TrimSpace(email))
}

// IsLocal informa se a conta é da própria plataforma (com senha).
func (u User) IsLocal() bool { return strings.HasPrefix(u.Subject, localPrefix) }

// LocalEnabled informa se o login com senha está ligado.
func (l *Logins) LocalEnabled(ctx context.Context) (bool, error) {
	if l.LocalRequired {
		return true, nil
	}
	return l.store.LocalLogin(ctx)
}

// SetLocalEnabled liga ou desliga o login com senha.
func (l *Logins) SetLocalEnabled(ctx context.Context, actor User, on bool) error {
	if l.LocalRequired && !on {
		return fmt.Errorf("%w: a instalação só tem o login próprio; ele não pode ser desligado", ErrConflict)
	}
	if err := l.store.SetLocalLogin(ctx, on); err != nil {
		return err
	}
	action := "login.local_disable"
	if on {
		action = "login.local_enable"
	}
	l.svc.Audit(ctx, actor, action, "", "")
	return nil
}

// CheckPassword confere e-mail e senha. Se a senha precisa ser trocada, exige
// newPassword e já a grava.
func (l *Logins) CheckPassword(ctx context.Context, email, password, newPassword string) (User, error) {
	on, err := l.LocalEnabled(ctx)
	if err != nil {
		return User{}, err
	}
	if !on {
		return User{}, ErrWrongPassword
	}
	subject := localSubject(email)
	if !l.attempt(subject) {
		return User{}, ErrTooManyAttempts
	}
	user, hash, err := l.store.LocalUser(ctx, subject)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return User{}, err
	}
	// Sem conta, o custo é o mesmo: o tempo não revela quem existe.
	if !l.verify(hash, password) || user.ID == "" || user.Disabled {
		return User{}, ErrWrongPassword
	}
	l.forget(subject)
	if !user.MustChangePassword {
		return user, nil
	}
	if newPassword == "" {
		return User{}, ErrMustChangePassword
	}
	return user, l.replacePassword(ctx, user, password, newPassword)
}

// ChangePassword troca a senha da própria pessoa e encerra as sessões dela.
func (l *Logins) ChangePassword(ctx context.Context, user User, current, next string) error {
	if !l.attempt(user.Subject) {
		return ErrTooManyAttempts
	}
	_, hash, err := l.store.LocalUser(ctx, user.Subject)
	if err != nil {
		return err
	}
	if !l.verify(hash, current) {
		return fmt.Errorf("%w: a senha atual não confere", ErrInvalidInput)
	}
	l.forget(user.Subject)
	return l.replacePassword(ctx, user, current, next)
}

func (l *Logins) replacePassword(ctx context.Context, user User, current, next string) error {
	if n := len([]rune(next)); n < minPassword || len(next) > maxPassword {
		return fmt.Errorf("%w: a senha precisa ter de %d a %d caracteres", ErrInvalidInput, minPassword, maxPassword)
	}
	if next == current || strings.EqualFold(next, user.Email) {
		return fmt.Errorf("%w: escolha uma senha diferente da atual e do e-mail", ErrInvalidInput)
	}
	if err := l.store.SetPassword(ctx, user.ID, l.hash(next), false); err != nil {
		return err
	}
	l.svc.Audit(ctx, user, "login.password_change", user.Email, "")
	return nil
}

// attempt conta uma tentativa e informa se ela é permitida.
func (l *Logins) attempt(subject string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	for k, a := range l.attempts {
		if !now.Before(a.until) {
			delete(l.attempts, k)
		}
	}
	a, ok := l.attempts[subject]
	if !ok {
		a.until = now.Add(attemptsWindow)
	}
	if a.count >= maxAttempts {
		return false
	}
	a.count++
	l.attempts[subject] = a
	return true
}

func (l *Logins) forget(subject string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.attempts, subject)
}

// Parâmetros do Argon2id recomendados pela OWASP.
const argonTime, argonMemory, argonThreads, argonKey = 2, 19 * 1024, 1, 32

func (l *Logins) derive(password string, salt []byte) []byte {
	l.hashing <- struct{}{}
	defer func() { <-l.hashing }()
	return argon2.IDKey([]byte(password), salt, argonTime, argonMemory, argonThreads, argonKey)
}

func (l *Logins) hash(password string) string {
	salt := make([]byte, 16)
	_, _ = rand.Read(salt) // nunca falha: crypto/rand encerra o programa
	enc := base64.RawStdEncoding
	return "argon2id$" + enc.EncodeToString(salt) + "$" + enc.EncodeToString(l.derive(password, salt))
}

func (l *Logins) verify(stored, password string) bool {
	if len(password) > maxPassword {
		return false
	}
	parts := strings.Split(stored, "$")
	if len(parts) != 3 {
		l.derive(password, make([]byte, 16))
		return false
	}
	salt, err1 := base64.RawStdEncoding.DecodeString(parts[1])
	want, err2 := base64.RawStdEncoding.DecodeString(parts[2])
	return err1 == nil && err2 == nil && subtle.ConstantTimeCompare(l.derive(password, salt), want) == 1
}

// --- pessoas

// People lista quem já entrou ou tem conta.
func (l *Logins) People(ctx context.Context) ([]User, error) { return l.store.ListUsers(ctx) }

func newPassword() string {
	b := make([]byte, 15)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func validRole(r Role) bool { return r == RoleAdmin || r == RoleDev }

// CreatePerson cria uma conta própria e devolve a senha inicial, mostrada uma
// vez só e trocada no primeiro acesso.
func (l *Logins) CreatePerson(ctx context.Context, actor User, email, name string, role Role) (User, string, error) {
	password := newPassword()
	u, err := l.createPerson(ctx, email, name, role, password)
	if err != nil {
		return User{}, "", err
	}
	l.svc.Audit(ctx, actor, "person.create", u.Email, string(role))
	return u, password, nil
}

func (l *Logins) createPerson(ctx context.Context, email, name string, role Role, password string) (User, error) {
	email, name = strings.ToLower(strings.TrimSpace(email)), strings.TrimSpace(name)
	if addr, err := mail.ParseAddress(email); err != nil || addr.Address != email || len(email) > 200 {
		return User{}, fmt.Errorf("%w: e-mail inválido", ErrInvalidInput)
	}
	if name == "" || len(name) > 100 || !validRole(role) {
		return User{}, fmt.Errorf("%w: informe o nome e o papel", ErrInvalidInput)
	}
	u, err := l.store.CreateLocalUser(ctx, User{Subject: localSubject(email), Email: email, Name: name, Role: role}, l.hash(password))
	if errors.Is(err, ErrConflict) {
		return User{}, fmt.Errorf("%w: já existe uma conta com este e-mail", ErrConflict)
	}
	return u, err
}

// EnsureAdmin cria a primeira conta da instalação, se ela ainda não existir.
func (l *Logins) EnsureAdmin(ctx context.Context, email, password string) error {
	if len(password) < minPassword {
		return fmt.Errorf("a senha inicial do administrador precisa ter ao menos %d caracteres", minPassword)
	}
	_, err := l.createPerson(ctx, email, "Administração", RoleAdmin, password)
	if errors.Is(err, ErrConflict) {
		return nil
	}
	return err
}

// ResetPassword troca a senha de uma conta própria por outra, mostrada uma vez.
func (l *Logins) ResetPassword(ctx context.Context, actor User, userID string) (string, error) {
	u, err := l.store.GetUser(ctx, userID)
	if err != nil {
		return "", err
	}
	password := newPassword()
	if err := l.store.SetPassword(ctx, userID, l.hash(password), true); err != nil {
		return "", err
	}
	l.forget(u.Subject)
	l.svc.Audit(ctx, actor, "person.password_reset", u.Email, "")
	return password, nil
}

// SetAccess muda o papel de uma pessoa ou bloqueia o acesso dela.
func (l *Logins) SetAccess(ctx context.Context, actor User, userID string, role Role, disabled bool) error {
	u, err := l.store.GetUser(ctx, userID)
	if err != nil {
		return err
	}
	switch {
	case !validRole(role):
		return fmt.Errorf("%w: papel desconhecido", ErrInvalidInput)
	case u.ID == actor.ID:
		// Assim, sempre sobra um administrador com acesso.
		return fmt.Errorf("%w: peça a outro administrador para mudar o seu acesso", ErrConflict)
	case role != u.Role && u.ExternalRole:
		return fmt.Errorf("%w: o papel desta pessoa vem do provedor de login", ErrConflict)
	}
	if err := l.store.SetUserAccess(ctx, userID, role, disabled); err != nil {
		return err
	}
	detail := string(role)
	if disabled {
		detail += ", bloqueado"
	}
	l.svc.Audit(ctx, actor, "person.access", u.Email, detail)
	return nil
}

// --- provedores

// Providers lista os provedores cadastrados.
func (l *Logins) Providers(ctx context.Context) ([]LoginProvider, error) {
	return l.store.ListLoginProviders(ctx)
}

// Provider devolve um provedor cadastrado.
func (l *Logins) Provider(ctx context.Context, id string) (LoginProvider, error) {
	list, err := l.store.ListLoginProviders(ctx)
	if err != nil {
		return LoginProvider{}, err
	}
	i := slices.IndexFunc(list, func(p LoginProvider) bool { return p.ID == id })
	if i < 0 {
		return LoginProvider{}, ErrNotFound
	}
	return list[i], nil
}

var domainPattern = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]*[a-z0-9])?\.)+[a-z]{2,}$`)

// NormalizeProvider confere e completa os dados de um provedor.
func NormalizeProvider(p LoginProvider) (LoginProvider, error) {
	p.Name, p.ClientID, p.AdminRole = strings.TrimSpace(p.Name), strings.TrimSpace(p.ClientID), strings.TrimSpace(p.AdminRole)
	p.IssuerURL = strings.TrimSpace(p.IssuerURL)
	if p.Kind == LoginGoogle || strings.TrimRight(p.IssuerURL, "/") == googleIssuer {
		p.Kind, p.IssuerURL, p.AdminRole = LoginGoogle, googleIssuer, ""
		if p.Name == "" {
			p.Name = "Google"
		}
	}
	u, err := url.Parse(p.IssuerURL)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return p, fmt.Errorf("%w: o endereço do provedor precisa começar com https://", ErrInvalidInput)
	}
	if p.Kind != LoginGoogle && p.Kind != LoginOIDC || p.Name == "" || len(p.Name) > 60 || p.ClientID == "" || len(p.ClientID) > 300 {
		return p, fmt.Errorf("%w: informe o nome e o client ID", ErrInvalidInput)
	}
	allowed := []string{}
	for _, a := range p.Allowed {
		a = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(a), "@"))
		if a == "" || slices.Contains(allowed, a) {
			continue
		}
		_, domain, isEmail := strings.Cut(a, "@")
		if !isEmail {
			domain = a
		}
		if !domainPattern.MatchString(domain) {
			return p, fmt.Errorf("%w: %q não é um domínio nem um e-mail", ErrInvalidInput, a)
		}
		allowed = append(allowed, a)
	}
	p.Allowed = allowed
	if p.Kind == LoginGoogle && len(allowed) == 0 {
		return p, fmt.Errorf("%w: diga quais domínios ou e-mails podem entrar; sem isso, qualquer conta do Google entraria", ErrInvalidInput)
	}
	if len(allowed) > 200 {
		return p, fmt.Errorf("%w: domínios e e-mails demais", ErrInvalidInput)
	}
	return p, nil
}

// SaveProvider grava um provedor já conferido por NormalizeProvider; sem ID,
// cria outro. secret vazio mantém o atual.
func (l *Logins) SaveProvider(ctx context.Context, actor User, p LoginProvider, secret string) (LoginProvider, error) {
	action := "login.provider_update"
	if p.ID == "" {
		if secret == "" {
			return p, fmt.Errorf("%w: informe o segredo do client", ErrInvalidInput)
		}
		b := make([]byte, 6)
		_, _ = rand.Read(b)
		p.ID, action = fmt.Sprintf("%s%x", LoginProviderPrefix, b), "login.provider_create"
	}
	if secret != "" {
		if err := l.secrets.SetLoginSecret(ctx, p.ID, secret); err != nil {
			return p, err
		}
	}
	if err := l.store.PutLoginProvider(ctx, p); err != nil {
		return p, err
	}
	l.svc.Audit(ctx, actor, action, p.Name, p.IssuerURL)
	return p, nil
}

// DeleteProvider remove um provedor. As contas que entraram por ele continuam
// na lista, sem ter como entrar de novo.
func (l *Logins) DeleteProvider(ctx context.Context, actor User, id string) error {
	p, err := l.Provider(ctx, id)
	if err != nil {
		return err
	}
	if err := l.store.DeleteLoginProvider(ctx, id); err != nil {
		return err
	}
	l.svc.Audit(ctx, actor, "login.provider_delete", p.Name, p.IssuerURL)
	return l.secrets.DeleteLoginSecret(ctx, id)
}

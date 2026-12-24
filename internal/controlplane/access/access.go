// Package access administra quem entra na plataforma e por onde: contas com
// senha, provedores de login e papéis.
package access

import (
	"cmp"
	"context"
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

	"remote-agents/internal/ids"

	"golang.org/x/crypto/argon2"

	cp "remote-agents/internal/controlplane"
)

const googleIssuer = "https://accounts.google.com"

// Erros do login com senha.
var (
	ErrWrongPassword      = errors.New("e-mail ou senha incorretos")
	ErrTooManyAttempts    = errors.New("muitas tentativas; espere alguns minutos e tente de novo")
	ErrMustChangePassword = errors.New("escolha uma nova senha para continuar")
)

// Secrets guarda no cofre o segredo do client de cada provedor e a chave de cada segundo fator.
type Secrets interface {
	SetLoginSecret(ctx context.Context, providerID, secret string) error
	DeleteLoginSecret(ctx context.Context, providerID string) error
	FactorSecret(ctx context.Context, f cp.SecondFactor) (string, error)
	SetFactorSecret(ctx context.Context, f cp.SecondFactor, secret string) error
	DeleteFactorSecret(ctx context.Context, id string) error
}

// Store é o que o acesso guarda e consulta.
type Store interface {
	cp.UserStore
	cp.LoginStore
	cp.LoginGroupStore
	cp.SecondFactorStore
	Organization(ctx context.Context) (cp.Organization, error)
	cp.DirectoryStore
}

// Service administra as formas de entrar na plataforma e quem tem acesso.
type Service struct {
	audit   cp.Auditor
	store   Store
	secrets Secrets
	// LocalRequired impede desligar o login próprio: é o único da instalação.
	LocalRequired bool
	// CutOff corta o acesso das sandboxes de quem perdeu o direito de usá-las;
	// nil espera os tokens delas vencerem.
	CutOff func(ctx context.Context, userID string)
	// LoginsEnded avisa que a troca de senha ou o bloqueio acabou com logins no
	// navegador; nil espera as conexões abertas conferirem sozinhas.
	LoginsEnded func(ctx context.Context)
	// Notify avisa a pessoa do que mudou na senha ou no segundo fator dela; nil não avisa.
	Notify func(userID, text string)

	now     func() time.Time
	hashing chan struct{} // limita a memória gasta por quem tenta senhas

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

// New cria o serviço.
func New(audit cp.Auditor, store Store, secrets Secrets) *Service {
	return &Service{audit: audit, store: store, secrets: secrets, now: time.Now, hashing: make(chan struct{}, 4), attempts: map[string]attempts{}}
}

// --- login próprio

func localSubject(email string) string {
	return cp.LocalPrefix + strings.ToLower(strings.TrimSpace(email))
}

// LocalEnabled informa se o login com senha está ligado.
func (l *Service) LocalEnabled(ctx context.Context) (bool, error) {
	if l.LocalRequired {
		return true, nil
	}
	return l.store.LocalLogin(ctx)
}

// SetLocalEnabled liga ou desliga o login com senha.
func (l *Service) SetLocalEnabled(ctx context.Context, actor cp.User, on bool) error {
	if l.LocalRequired && !on {
		return fmt.Errorf("%w: a instalação só tem o login próprio; ele não pode ser desligado", cp.ErrConflict)
	}
	if err := l.store.SetLocalLogin(ctx, on); err != nil {
		return err
	}
	action := "login.local_disable"
	if on {
		action = "login.local_enable"
	}
	l.audit.Audit(ctx, actor, action, "", "")
	return nil
}

// Entered é o que a senha certa dá: a pessoa, já dentro, ou o login à espera do segundo fator.
type Entered struct {
	User cp.User
	// Step é o valor do cookie do login à espera; vazio, a pessoa já pode entrar.
	Step string
	// Setup diz que ela precisa ligar o segundo fator, porque a organização o exige.
	Setup bool
	// TTL é por quanto tempo o login espera.
	TTL time.Duration
}

// CheckPassword confere e-mail e senha. Se a senha precisa ser trocada, exige newPassword; ela
// só é gravada quando a pessoa entra, depois do segundo fator se houver.
func (l *Service) CheckPassword(ctx context.Context, email, password, newPassword string) (Entered, error) {
	user, err := l.checkPassword(ctx, email, password)
	if err != nil {
		return Entered{}, err
	}
	hash := ""
	if user.MustChangePassword {
		if newPassword == "" {
			return Entered{}, ErrMustChangePassword
		}
		if err := checkNew(user, password, newPassword); err != nil {
			return Entered{}, err
		}
		hash = l.hash(newPassword)
	}
	policy, err := l.policy(ctx)
	if err != nil {
		return Entered{}, err
	}
	if user.SecondFactor || policy.Demands(user) {
		return l.wait(ctx, user, hash)
	}
	return Entered{User: user}, l.savePassword(ctx, user, hash, false)
}

func (l *Service) checkPassword(ctx context.Context, email, password string) (cp.User, error) {
	on, err := l.LocalEnabled(ctx)
	if err != nil {
		return cp.User{}, err
	}
	if !on {
		return cp.User{}, ErrWrongPassword
	}
	subject := localSubject(email)
	if !l.attempt(subject) {
		return cp.User{}, ErrTooManyAttempts
	}
	user, hash, err := l.store.LocalUser(ctx, subject)
	if err != nil && !errors.Is(err, cp.ErrNotFound) {
		return cp.User{}, err
	}
	// Sem conta, o custo é o mesmo: o tempo não revela quem existe.
	if !l.verify(hash, password) || user.ID == "" || user.Disabled {
		return cp.User{}, ErrWrongPassword
	}
	l.forget(subject)
	return user, nil
}

// ChangePassword troca a senha da própria pessoa e encerra as sessões dela. Os tokens
// de API e as contas de chat ficam, a não ser que ela peça o contrário em dropAccess.
func (l *Service) ChangePassword(ctx context.Context, user cp.User, current, next string, dropAccess bool) error {
	if err := l.checkCurrent(ctx, user, current); err != nil {
		return err
	}
	if err := checkNew(user, current, next); err != nil {
		return err
	}
	return l.savePassword(ctx, user, l.hash(next), dropAccess)
}

// checkCurrent confere a senha de quem já entrou.
func (l *Service) checkCurrent(ctx context.Context, user cp.User, current string) error {
	if !l.attempt(user.Subject) {
		return ErrTooManyAttempts
	}
	_, hash, err := l.store.LocalUser(ctx, user.Subject)
	if err != nil {
		return err
	}
	if !l.verify(hash, current) {
		return fmt.Errorf("%w: a senha atual não confere", cp.ErrInvalidInput)
	}
	l.forget(user.Subject)
	return nil
}

// checkNew recusa uma senha nova fraca.
func checkNew(user cp.User, current, next string) error {
	if n := len([]rune(next)); n < minPassword || len(next) > maxPassword {
		return fmt.Errorf("%w: a senha precisa ter de %d a %d caracteres", cp.ErrInvalidInput, minPassword, maxPassword)
	}
	if next == current || strings.EqualFold(next, user.Email) {
		return fmt.Errorf("%w: escolha uma senha diferente da atual e do e-mail", cp.ErrInvalidInput)
	}
	return nil
}

// savePassword grava a senha que a pessoa escolheu; hash vazio não a troca.
func (l *Service) savePassword(ctx context.Context, user cp.User, hash string, dropAccess bool) error {
	if hash == "" {
		return nil
	}
	dropped, err := l.store.SetPassword(ctx, user.ID, hash, false, dropAccess)
	if err != nil {
		return err
	}
	l.audit.Audit(ctx, user, "login.password_change", user.Email, droppedText(dropped))
	l.loginsEnded(ctx)
	return nil
}

// attempt conta uma tentativa e informa se ela é permitida.
func (l *Service) attempt(subject string) bool {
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

func (l *Service) forget(subject string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.attempts, subject)
}

// Parâmetros do Argon2id recomendados pela OWASP.
const argonTime, argonMemory, argonThreads, argonKey = 2, 19 * 1024, 1, 32

func (l *Service) derive(password string, salt []byte) []byte {
	l.hashing <- struct{}{}
	defer func() { <-l.hashing }()
	return argon2.IDKey([]byte(password), salt, argonTime, argonMemory, argonThreads, argonKey)
}

func (l *Service) hash(password string) string {
	salt := ids.Bytes(16)
	enc := base64.RawStdEncoding
	return "argon2id$" + enc.EncodeToString(salt) + "$" + enc.EncodeToString(l.derive(password, salt))
}

func (l *Service) verify(stored, password string) bool {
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
func (l *Service) People(ctx context.Context) ([]cp.User, error) {
	list, err := l.store.ListUsers(ctx)
	if err != nil {
		return nil, err
	}
	return list, l.settleRoles(ctx, list)
}

// settleRoles acerta ExternalRole de quem um grupo do SCIM promoveu: se ele não responde mais pelo
// papel, porque a opção ou o SCIM foi desligado, quem administra pode mudá-lo.
func (l *Service) settleRoles(ctx context.Context, people []cp.User) error {
	gives := map[string]bool{}
	for i, u := range people {
		if u.Role != cp.RoleAdmin || u.AdminGroup == "" {
			continue
		}
		if _, seen := gives[u.AdminGroup]; !seen {
			rules, err := l.store.LoginGroups(ctx, u.AdminGroup)
			if err != nil {
				return err
			}
			gives[u.AdminGroup] = rules.GivesAdmin()
		}
		people[i].ExternalRole = gives[u.AdminGroup]
	}
	return nil
}

func newPassword() string {
	return base64.RawURLEncoding.EncodeToString(ids.Bytes(15))
}

// CreatePerson cria uma conta própria e devolve a senha inicial, mostrada uma
// vez só e trocada no primeiro acesso.
func (l *Service) CreatePerson(ctx context.Context, actor cp.User, email, name string, role cp.Role) (cp.User, string, error) {
	password := newPassword()
	u, err := l.createPerson(ctx, email, name, role, password)
	if err != nil {
		return cp.User{}, "", err
	}
	l.audit.Audit(ctx, actor, "person.create", u.Email, string(role))
	return u, password, nil
}

func (l *Service) createPerson(ctx context.Context, email, name string, role cp.Role, password string) (cp.User, error) {
	email, name = strings.ToLower(strings.TrimSpace(email)), strings.TrimSpace(name)
	if addr, err := mail.ParseAddress(email); err != nil || addr.Address != email || len(email) > 200 {
		return cp.User{}, fmt.Errorf("%w: e-mail inválido", cp.ErrInvalidInput)
	}
	if name == "" || len(name) > 100 || !cp.ValidRole(role) {
		return cp.User{}, fmt.Errorf("%w: informe o nome e o papel", cp.ErrInvalidInput)
	}
	u, err := l.store.CreateLocalUser(ctx, cp.User{Subject: localSubject(email), Email: email, Name: name, Role: role}, l.hash(password))
	if errors.Is(err, cp.ErrConflict) {
		return cp.User{}, fmt.Errorf("%w: já existe uma conta com este e-mail", cp.ErrConflict)
	}
	return u, err
}

// EnsureAdmin cria a primeira conta da instalação, se ela ainda não existir.
func (l *Service) EnsureAdmin(ctx context.Context, email, password string) error {
	if len(password) < minPassword {
		return fmt.Errorf("a senha inicial do administrador precisa ter ao menos %d caracteres", minPassword)
	}
	_, err := l.createPerson(ctx, email, "Administração", cp.RoleAdmin, password)
	if errors.Is(err, cp.ErrConflict) {
		return nil
	}
	return err
}

// droppedText conta na auditoria o que foi apagado com a senha.
func droppedText(d cp.DroppedAccess) string {
	var out []string
	switch d.Tokens {
	case 0:
	case 1:
		out = append(out, "1 token de API apagado")
	default:
		out = append(out, fmt.Sprintf("%d tokens de API apagados", d.Tokens))
	}
	switch d.Chats {
	case 0:
	case 1:
		out = append(out, "1 conta de chat desligada")
	default:
		out = append(out, fmt.Sprintf("%d contas de chat desligadas", d.Chats))
	}
	return strings.Join(out, ", ")
}

// ResetPassword troca a senha de uma conta própria por outra, mostrada uma vez.
// Apaga os tokens de API da pessoa e desfaz as contas de chat: quem tinha a senha antiga
// pode ter criado um, ou ligado a sua.
func (l *Service) ResetPassword(ctx context.Context, actor cp.User, userID string) (string, error) {
	u, err := l.store.GetUser(ctx, userID)
	if err != nil {
		return "", err
	}
	password := newPassword()
	dropped, err := l.store.SetPassword(ctx, userID, l.hash(password), true, true)
	if err != nil {
		return "", err
	}
	l.forget(u.Subject)
	l.audit.Audit(ctx, actor, "person.password_reset", u.Email, droppedText(dropped))
	l.notify(u, "Quem administra a plataforma gerou uma senha nova para a sua conta.", true)
	l.loginsEnded(ctx)
	return password, nil
}

func (l *Service) loginsEnded(ctx context.Context) {
	if l.LoginsEnded != nil {
		l.LoginsEnded(ctx)
	}
}

// SetAccess muda o papel de uma pessoa ou bloqueia o acesso dela.
func (l *Service) SetAccess(ctx context.Context, actor cp.User, userID string, role cp.Role, disabled bool) error {
	u, err := l.store.GetUser(ctx, userID)
	if err != nil {
		return err
	}
	one := []cp.User{u}
	if err := l.settleRoles(ctx, one); err != nil {
		return err
	}
	u = one[0]
	switch {
	case !cp.ValidRole(role):
		return fmt.Errorf("%w: papel desconhecido", cp.ErrInvalidInput)
	case u.ID == actor.ID:
		// Um engano aqui trancaria quem o cometeu para fora.
		return fmt.Errorf("%w: peça a outro administrador para mudar o seu acesso", cp.ErrConflict)
	case role != u.Role && u.ExternalRole:
		return fmt.Errorf("%w: o papel desta pessoa vem do provedor de login", cp.ErrConflict)
	}
	// Mudar só o papel de quem o provedor desligou não cria um bloqueio da administração.
	byAdmin := disabled && (u.BlockedByAdmin || !u.BlockedByProvider)
	if !disabled && u.BlockedByProvider {
		if err := l.release(ctx, u); err != nil {
			return err
		}
	}
	if err := l.store.SetUserAccess(ctx, userID, role, byAdmin); err != nil {
		return err
	}
	detail := string(role)
	if disabled {
		detail += ", bloqueado"
	}
	l.audit.Audit(ctx, actor, "person.access", u.Email, detail)
	if disabled {
		l.loginsEnded(ctx)
	}
	if u.Role, u.Disabled = role, disabled; l.CutOff != nil && cp.CheckOperator(u) != nil {
		l.CutOff(ctx, userID)
	}
	return nil
}

// release desfaz o bloqueio do provedor se ele não responde mais pela pessoa; senão, só ele o
// desfaz: aqui duraria até o próximo aviso dele.
func (l *Service) release(ctx context.Context, u cp.User) error {
	d, err := l.store.Directory(ctx, u.Origin())
	if err != nil {
		return err
	}
	_, known, err := l.store.FindDirectoryUsers(ctx, u.Origin(), cp.DirectoryQuery{Field: cp.DirectoryByAccount, Value: u.ID})
	if err != nil {
		return err
	}
	if d.Active() && known > 0 {
		return fmt.Errorf("%w: quem bloqueou esta pessoa foi o provedor de login, por SCIM; reative-a nele", cp.ErrConflict)
	}
	return l.store.ReleaseFromProvider(ctx, u.ID)
}

// --- provedores

// Providers lista os provedores cadastrados.
func (l *Service) Providers(ctx context.Context) ([]cp.LoginProvider, error) {
	return l.store.ListLoginProviders(ctx)
}

// Provider devolve um provedor cadastrado.
func (l *Service) Provider(ctx context.Context, id string) (cp.LoginProvider, error) {
	list, err := l.store.ListLoginProviders(ctx)
	if err != nil {
		return cp.LoginProvider{}, err
	}
	i := slices.IndexFunc(list, func(p cp.LoginProvider) bool { return p.ID == id })
	if i < 0 {
		return cp.LoginProvider{}, cp.ErrNotFound
	}
	return list[i], nil
}

var domainPattern = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]*[a-z0-9])?\.)+[a-z]{2,}$`)

// NormalizeProvider confere e completa os dados de um provedor.
func NormalizeProvider(p cp.LoginProvider) (cp.LoginProvider, error) {
	p.Name, p.ClientID, p.AdminRole = strings.TrimSpace(p.Name), strings.TrimSpace(p.ClientID), strings.TrimSpace(p.AdminRole)
	p.IssuerURL = strings.TrimSpace(p.IssuerURL)
	if p.Kind == cp.LoginGoogle || strings.TrimRight(p.IssuerURL, "/") == googleIssuer {
		p.Kind, p.IssuerURL, p.AdminRole = cp.LoginGoogle, googleIssuer, ""
		if p.Name == "" {
			p.Name = "Google"
		}
	}
	u, err := url.Parse(p.IssuerURL)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return p, fmt.Errorf("%w: o endereço do provedor precisa começar com https://", cp.ErrInvalidInput)
	}
	if p.Kind != cp.LoginGoogle && p.Kind != cp.LoginOIDC || p.Name == "" || len(p.Name) > 60 || p.ClientID == "" || len(p.ClientID) > 300 {
		return p, fmt.Errorf("%w: informe o nome e o client ID", cp.ErrInvalidInput)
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
			return p, fmt.Errorf("%w: %q não é um domínio nem um e-mail", cp.ErrInvalidInput, a)
		}
		allowed = append(allowed, a)
	}
	p.Allowed = allowed
	if p.Kind == cp.LoginGoogle && len(allowed) == 0 {
		return p, fmt.Errorf("%w: diga quais domínios ou e-mails podem entrar; sem isso, qualquer conta do Google entraria", cp.ErrInvalidInput)
	}
	if len(allowed) > 200 {
		return p, fmt.Errorf("%w: domínios e e-mails demais", cp.ErrInvalidInput)
	}
	if p.RequireACR, err = cp.CleanFactorValues(p.RequireACR); err != nil {
		return p, err
	}
	if p.RequireAMR, err = cp.CleanFactorValues(p.RequireAMR); err != nil {
		return p, err
	}
	if p.Kind == cp.LoginGoogle && p.DemandsFactor() {
		return p, fmt.Errorf("%w: o Google não diz no token se a pessoa usou um segundo fator, e ninguém entraria; exija a verificação em duas etapas no painel dele", cp.ErrInvalidInput)
	}
	return p, nil
}

// SaveProvider grava um provedor já conferido por NormalizeProvider; sem ID,
// cria outro. secret vazio mantém o atual.
func (l *Service) SaveProvider(ctx context.Context, actor cp.User, p cp.LoginProvider, secret string) (cp.LoginProvider, error) {
	action, stopped, before := "login.provider_update", "", ""
	if p.ID == "" {
		if secret == "" {
			return p, fmt.Errorf("%w: informe o segredo do client", cp.ErrInvalidInput)
		}
		p.ID, action = ids.New(cp.LoginProviderPrefix), "login.provider_create"
	} else {
		old, err := l.Provider(ctx, p.ID)
		if err == nil {
			stopped, err = l.movedGroups(ctx, old, p)
		}
		if err != nil {
			return p, err
		}
		before = factorDemand(old)
	}
	if secret != "" {
		if err := l.secrets.SetLoginSecret(ctx, p.ID, secret); err != nil {
			return p, err
		}
	}
	if err := l.store.PutLoginProvider(ctx, p); err != nil {
		return p, err
	}
	l.audit.Audit(ctx, actor, action, p.Name, p.IssuerURL+stopped+demandChange(before, factorDemand(p)))
	return p, nil
}

// factorDemand escreve o que o provedor precisa provar, para a auditoria.
func factorDemand(p cp.LoginProvider) string {
	var parts []string
	if len(p.RequireACR) > 0 {
		parts = append(parts, "acr "+strings.Join(p.RequireACR, " ou "))
	}
	if len(p.RequireAMR) > 0 {
		parts = append(parts, "amr "+strings.Join(p.RequireAMR, " ou "))
	}
	return strings.Join(parts, " e ")
}

func demandChange(before, now string) string {
	if before == now {
		return ""
	}
	return "; segundo fator exigido do provedor: de " + cmp.Or(before, "nenhum") + " para " + cmp.Or(now, "nenhum")
}

// movedGroups diz, para a auditoria, se a mudança do provedor para os grupos dele: um grupo de
// mesmo nome em outro endereço não é o que alguém ligou a um time.
func (l *Service) movedGroups(ctx context.Context, old, p cp.LoginProvider) (string, error) {
	if old.IssuerURL == p.IssuerURL {
		return "", nil
	}
	rules, err := l.store.LoginGroups(ctx, p.ID)
	if err != nil || rules.Claim == "" || rules.Issuer == p.IssuerURL {
		return "", err
	}
	return "; os grupos ligados a times pararam até alguém os conferir", nil
}

// DeleteProvider remove um provedor. As contas que entraram por ele continuam
// na lista, sem ter como entrar de novo.
func (l *Service) DeleteProvider(ctx context.Context, actor cp.User, id string) error {
	p, err := l.Provider(ctx, id)
	if err != nil {
		return err
	}
	if err := l.store.DeleteLoginProvider(ctx, id); err != nil {
		return err
	}
	l.audit.Audit(ctx, actor, "login.provider_delete", p.Name, p.IssuerURL)
	return l.secrets.DeleteLoginSecret(ctx, id)
}

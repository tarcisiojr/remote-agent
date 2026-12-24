// Package scim atende o provedor de login que avisa, por SCIM 2.0 (RFC 7643 e 7644), quem
// entrou, mudou ou saiu (ADR 0059): a configuração, os tokens, as pessoas e o protocolo.
package scim

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/notify"
	"remote-agents/internal/ids"
)

const (
	hintSize = 4
	// overlap é por quanto tempo o token anterior ainda vale depois de nascer outro.
	overlap = 7 * 24 * time.Hour
	// maxTokenDays é a maior validade que se escolhe; zero não vence.
	maxTokenDays = 730
	maxClaim     = 200
	maxBrake     = 10000
	// useEvery é de quanto em quanto tempo o último uso é gravado.
	useEvery = 5 * time.Minute
	// noticeEvery é de quanto em quanto tempo quem administra é avisado do mesmo assunto.
	noticeEvery = time.Hour
	// recordEvery é de quanto em quanto tempo a mesma recusa volta à auditoria: o provedor a repete.
	recordEvery = time.Minute
	// lostNotices é quantas pessoas desligadas sem conta achada são avisadas uma a uma por hora.
	lostNotices = 10
	// maxPeople é quantas pessoas um provedor pode mandar.
	maxPeople = 100_000
	// attentionLimit é quantas pessoas a tela mostra em cada situação.
	attentionLimit = 50
	// perSecond e burst limitam os pedidos de cada provedor.
	perSecond, burst = 25, 100
)

// personalClaims são os campos que a própria pessoa, ou quem cuida do e-mail dela, muda: não
// provam de quem é a conta.
var personalClaims = []string{
	"email", "emails", "mail", "preferred_username", "username", "upn", "unique_name", "name", "nickname", "given_name", "family_name", "middle_name",
	"phone_number", "profile", "picture", "website", "email_verified",
}

// ErrToken recusa quem chegou sem um token que valha.
var ErrToken = errors.New("o token do SCIM não existe, venceu ou foi revogado")

// Store é o que o serviço guarda e consulta.
type Store interface {
	cp.DirectoryStore
	ListUsers(ctx context.Context) ([]cp.User, error)
	ListLoginProviders(ctx context.Context) ([]cp.LoginProvider, error)
}

// Platform é o que o SCIM usa do resto da plataforma.
type Platform interface {
	cp.Auditor
	NotifyAdmins(ctx context.Context, text string)
}

// Service administra o SCIM de cada provedor de login.
type Service struct {
	store    Store
	platform Platform
	log      *slog.Logger
	now      func() time.Time
	// CutOff e LoginsEnded são os de access.Service: o que um bloqueio encerra é o mesmo.
	CutOff      func(ctx context.Context, userID string)
	LoginsEnded func(ctx context.Context)

	// Meter recebe o fim de cada rodada de Watch; nil não mede.
	Meter interface{ Routine(name string, err error) }

	mu      sync.Mutex
	buckets map[string]bucket // por provedor
}

// bucket é quanto um provedor ainda pode pedir.
type bucket struct {
	left float64
	at   time.Time
}

// New cria o serviço.
func New(store Store, platform Platform, log *slog.Logger) *Service {
	return &Service{store: store, platform: platform, log: log, now: time.Now, buckets: map[string]bucket{}}
}

const ssoName = "SSO da instalação"

// name é o nome de um provedor de login.
func (s *Service) name(ctx context.Context, provider string) (string, error) {
	if provider == cp.SSOProvider {
		return ssoName, nil
	}
	list, err := s.store.ListLoginProviders(ctx)
	if err != nil {
		return "", err
	}
	i := slices.IndexFunc(list, func(p cp.LoginProvider) bool { return p.ID == provider })
	if i < 0 {
		return "", cp.ErrNotFound
	}
	return list[i].Name, nil
}

// author assina na auditoria o que o provedor fez.
func author(name string) cp.User { return cp.User{Name: "SCIM de " + name} }

// View é o SCIM de um provedor para quem administra.
type View struct {
	cp.Directory
	Tokens []cp.DirectoryToken `json:"tokens"`
	// Total e Off são quantas pessoas o provedor mandou, e quantas ele desligou.
	Total int `json:"total"`
	Off   int `json:"off"`
	// Attention são as que pedem alguém, até 50 de cada situação; Pending, quantas são.
	Attention []Attention     `json:"attention"`
	Pending   map[Problem]int `json:"pending"`
}

// Problem é por que uma pessoa pede a atenção de quem administra.
type Problem string

const (
	// Waiting: o provedor a mandou, e ela ainda não entrou.
	Waiting Problem = "waiting"
	// Conflict: mais de uma conta tem o identificador.
	Conflict Problem = "conflict"
	// Lost: o provedor a desligou, e nenhuma conta foi achada para bloquear.
	Lost Problem = "lost"
	// Restored: veio de um backup e espera confirmação.
	Restored Problem = "restored"
	// Unmanaged: entra por este provedor, mas ele não a mandou: não a desliga.
	Unmanaged Problem = "unmanaged"
	// OtherAccount: o provedor a desligou, e outra conta com o mesmo e-mail continua ativa.
	OtherAccount Problem = "other_account"
)

// Attention é uma pessoa que pede atenção.
type Attention struct {
	Problem Problem `json:"problem"`
	Name    string  `json:"name"`
	Email   string  `json:"email"`
	// UserID é a conta; vazio, não há uma.
	UserID string `json:"userId,omitempty"`
}

// Show devolve o SCIM de um provedor.
func (s *Service) Show(ctx context.Context, user cp.User, provider string) (View, error) {
	if err := cp.Authorize(user, cp.ManageAccess, cp.OrgWide); err != nil {
		return View{}, err
	}
	if _, err := s.name(ctx, provider); err != nil {
		return View{}, err
	}
	d, err := s.store.Directory(ctx, provider)
	if err != nil {
		return View{}, err
	}
	v := View{Directory: d, Attention: []Attention{}, Pending: map[Problem]int{}}
	if v.Tokens, err = s.store.ListDirectoryTokens(ctx, provider); err != nil {
		return View{}, err
	}
	now := s.now()
	v.Tokens = slices.DeleteFunc(v.Tokens, func(t cp.DirectoryToken) bool { return t.Expired(now) })
	people, total, err := s.store.FindDirectoryUsers(ctx, provider, cp.DirectoryQuery{Limit: maxPeople})
	if err != nil {
		return View{}, err
	}
	accounts, err := s.store.ListUsers(ctx)
	if err != nil {
		return View{}, err
	}
	v.Total = total
	v.review(people, accounts)
	return v, nil
}

// review conta as pessoas e separa as que pedem atenção.
func (v *View) review(people []cp.DirectoryUser, accounts []cp.User) {
	add := func(p Problem, name, email, id string) {
		if v.Pending[p]++; v.Pending[p] <= attentionLimit {
			v.Attention = append(v.Attention, Attention{Problem: p, Name: name, Email: email, UserID: id})
		}
	}
	sent := map[string]bool{}
	var lost []Attention
	for _, u := range people {
		if sent[u.AccountID] = true; u.Off() && !u.Restored {
			v.Off++
		}
		name, email := display(u), cmp.Or(u.Profile.Email, u.UserName)
		switch {
		case u.AccountID == "" && u.Off() && !u.Restored:
			id := ""
			if same := lookalikes(accounts, u); len(same) > 0 {
				id = same[0].ID
			}
			lost = append(lost, Attention{Name: name, Email: email, UserID: id})
		case u.Conflict:
			add(Conflict, name, email, u.AccountID)
		case u.Restored:
			add(Restored, name, email, u.AccountID)
		case u.AccountID == "":
			add(Waiting, name, email, "")
		}
	}
	// Primeiro quem parece ter uma conta ativa: é quem pode continuar entrando.
	slices.SortStableFunc(lost, func(a, b Attention) int { return -cmp.Compare(min(len(a.UserID), 1), min(len(b.UserID), 1)) })
	for _, a := range lost {
		add(Lost, a.Name, a.Email, a.UserID)
	}
	for _, a := range accounts {
		if a.Origin() != v.Provider {
			continue
		}
		if !a.Disabled && v.Enabled && !sent[a.ID] {
			add(Unmanaged, a.Name, a.Email, a.ID)
		}
		if a.BlockedByProvider {
			for _, o := range sameEmail(accounts, a) {
				add(OtherAccount, o.Name, o.Email, o.ID)
			}
		}
	}
}

// sameEmail são as outras contas ativas com o e-mail de a. Só o e-mail as liga, e ele não
// prova que sejam da mesma pessoa: quem administra decide.
func sameEmail(accounts []cp.User, a cp.User) []cp.User {
	return slices.DeleteFunc(slices.Clone(accounts), func(o cp.User) bool {
		return o.ID == a.ID || o.Disabled || a.Email == "" || !strings.EqualFold(o.Email, a.Email)
	})
}

// lookalikes são as contas ativas do provedor de u com o e-mail ou o nome de entrada dela. Só
// servem para avisar: o e-mail não prova de quem é a conta.
func lookalikes(accounts []cp.User, u cp.DirectoryUser) []cp.User {
	return slices.DeleteFunc(slices.Clone(accounts), func(a cp.User) bool {
		return a.Disabled || a.Email == "" || a.Origin() != u.Provider || !strings.EqualFold(a.Email, u.Profile.Email) && !strings.EqualFold(a.Email, u.UserName)
	})
}

func display(u cp.DirectoryUser) string {
	return cmp.Or(u.Profile.DisplayName, u.Profile.Formatted, strings.TrimSpace(u.Profile.GivenName+" "+u.Profile.FamilyName), u.UserName)
}

// sources são os provedores que podem falar SCIM, com o nome de cada um.
func (s *Service) sources(ctx context.Context) ([]cp.LoginProvider, error) {
	list, err := s.store.ListLoginProviders(ctx)
	return append([]cp.LoginProvider{{ID: cp.SSOProvider, Name: ssoName}}, list...), err
}

// Managed diz que contas um provedor desliga e religa.
func (s *Service) Managed(ctx context.Context) (map[string]bool, error) {
	list, err := s.sources(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, provider := range list {
		d, err := s.store.Directory(ctx, provider.ID)
		if err != nil {
			return nil, err
		}
		if !d.Active() {
			continue
		}
		accounts, err := s.store.ManagedAccounts(ctx, provider.ID)
		if err != nil {
			return nil, err
		}
		for _, id := range accounts {
			out[id] = true
		}
	}
	return out, nil
}

// Settings é o que quem administra escolhe.
type Settings struct {
	Enabled bool `json:"enabled"`
	// Claim é o campo do ID token que traz o externalId do SCIM; vazio é sub.
	Claim string `json:"claim"`
	// MaxBlocks é quantas pessoas o provedor desliga por hora; zero não limita.
	MaxBlocks *int `json:"maxBlocksPerHour"`
}

// Configure liga, desliga ou muda o SCIM de um provedor.
func (s *Service) Configure(ctx context.Context, user cp.User, provider string, set Settings) (View, error) {
	if err := cp.Authorize(user, cp.ManageAccess, cp.OrgWide); err != nil {
		return View{}, err
	}
	name, err := s.name(ctx, provider)
	if err != nil {
		return View{}, err
	}
	old, err := s.store.Directory(ctx, provider)
	if err != nil {
		return View{}, err
	}
	if old.Stopped == cp.GroupsAbsent && set.Enabled {
		return View{}, fmt.Errorf("%w: a instalação não tem este login", cp.ErrConflict)
	}
	d := old
	d.Enabled, d.Claim = set.Enabled, cmp.Or(strings.TrimSpace(set.Claim), cp.SubClaim)
	if set.MaxBlocks != nil {
		d.MaxBlocks = *set.MaxBlocks
	}
	switch {
	case !clean(d.Claim, maxClaim):
		return View{}, fmt.Errorf("%w: o nome do campo tem até %d caracteres, sem quebra de linha", cp.ErrInvalidInput, maxClaim)
	case slices.Contains(personalClaims, strings.ToLower(d.Claim)):
		return View{}, fmt.Errorf("%w: o campo %q pode mudar de mãos e não prova de quem é a conta; use um identificador fixo, como sub", cp.ErrInvalidInput, d.Claim)
	case d.MaxBlocks < 0 || d.MaxBlocks > maxBrake:
		return View{}, fmt.Errorf("%w: o freio vai de 1 a %d pessoas por hora; 0 não limita", cp.ErrInvalidInput, maxBrake)
	}
	if err := s.store.PutDirectory(ctx, d); err != nil {
		return View{}, err
	}
	s.platform.Audit(context.WithoutCancel(ctx), user, "directory.update", provider, name+": "+describe(old, d))
	return s.Show(ctx, user, provider)
}

// describe diz, para a auditoria, o que mudou.
func describe(old, now cp.Directory) string {
	var parts []string
	if old.Stopped == cp.GroupsMoved {
		parts = append(parts, "conferiu para o endereço novo do provedor; as pessoas e os tokens do anterior foram apagados")
	}
	if old.Enabled != now.Enabled {
		parts = append(parts, map[bool]string{true: "ligou", false: "desligou"}[now.Enabled])
	}
	if old.Claim != now.Claim {
		parts = append(parts, fmt.Sprintf("campo de %q para %q", old.Claim, now.Claim))
	}
	if old.MaxBlocks != now.MaxBlocks {
		parts = append(parts, fmt.Sprintf("freio de %d para %d por hora", old.MaxBlocks, now.MaxBlocks))
	}
	return cmp.Or(strings.Join(parts, "; "), "sem mudanças")
}

// NewToken cria um token e devolve o valor, que não volta mais. days zero não vence.
func (s *Service) NewToken(ctx context.Context, user cp.User, provider string, days int) (cp.DirectoryToken, string, error) {
	if err := cp.Authorize(user, cp.ManageAccess, cp.OrgWide); err != nil {
		return cp.DirectoryToken{}, "", err
	}
	name, err := s.name(ctx, provider)
	if err != nil {
		return cp.DirectoryToken{}, "", err
	}
	if days < 0 || days > maxTokenDays {
		return cp.DirectoryToken{}, "", fmt.Errorf("%w: a validade vai de 1 a %d dias; 0 não vence", cp.ErrInvalidInput, maxTokenDays)
	}
	d, err := s.store.Directory(ctx, provider)
	if err != nil {
		return cp.DirectoryToken{}, "", err
	}
	if !d.Active() {
		return cp.DirectoryToken{}, "", fmt.Errorf("%w: ligue o SCIM deste provedor antes de criar o token", cp.ErrConflict)
	}
	secret, now := cp.DirectoryTokenPrefix+ids.Hex(32), s.now().UTC()
	t := cp.DirectoryToken{ID: ids.New("sct-"), Provider: provider, Hint: secret[len(secret)-hintSize:], CreatedAt: now}
	detail := name + ", sem prazo"
	if days > 0 {
		t.ExpiresAt, detail = new(now.AddDate(0, 0, days)), fmt.Sprintf("%s, por %d dias", name, days)
	}
	if err := s.store.CreateDirectoryToken(ctx, t, secret, now.Add(overlap)); err != nil {
		if errors.Is(err, cp.ErrConflict) {
			err = fmt.Errorf("%w: já há %d tokens valendo; revogue o que o provedor não usa mais", cp.ErrConflict, cp.MaxDirectoryTokens)
		}
		return cp.DirectoryToken{}, "", err
	}
	s.platform.Audit(context.WithoutCancel(ctx), user, "directory.token_create", t.ID, detail)
	return t, secret, nil
}

// RevokeToken apaga um token; quem o usa é recusado no pedido seguinte.
func (s *Service) RevokeToken(ctx context.Context, user cp.User, provider, id string) error {
	if err := cp.Authorize(user, cp.ManageAccess, cp.OrgWide); err != nil {
		return err
	}
	if !idForm.MatchString(id) {
		return cp.ErrNotFound
	}
	if err := s.store.DeleteDirectoryToken(ctx, provider, id); err != nil {
		return err
	}
	name, err := s.name(ctx, provider)
	if err != nil {
		name = provider // o token já foi apagado
	}
	s.platform.Audit(context.WithoutCancel(ctx), user, "directory.token_revoke", id, name)
	return nil
}

// Caller é um provedor que apresentou um token que vale.
type Caller struct {
	provider, name string
}

// Caller reconhece quem mandou o token. ErrToken se ele não vale; um *Error, se o SCIM do
// provedor está desligado ou parado, ou se ele pede demais.
func (s *Service) Caller(ctx context.Context, secret string) (Caller, error) {
	if !strings.HasPrefix(secret, cp.DirectoryTokenPrefix) {
		return Caller{}, ErrToken
	}
	t, err := s.store.FindDirectoryToken(ctx, secret)
	now := s.now()
	if errors.Is(err, cp.ErrNotFound) || err == nil && t.Expired(now) {
		return Caller{}, ErrToken
	}
	if err != nil {
		return Caller{}, err
	}
	if !s.allow(t.Provider, now) {
		return Caller{}, &Error{Status: 429, Detail: "pedidos demais; espere e tente de novo", Retry: time.Second}
	}
	d, err := s.store.Directory(ctx, t.Provider)
	if err != nil {
		return Caller{}, err
	}
	switch {
	case d.Stopped != "":
		return Caller{}, &Error{Status: 403, Detail: "o endereço deste provedor de login mudou; quem administra a plataforma precisa conferir o SCIM em Configurações > Acesso"}
	case !d.Enabled:
		return Caller{}, &Error{Status: 403, Detail: "o SCIM deste provedor está desligado na plataforma"}
	}
	name, err := s.name(ctx, t.Provider)
	if err != nil {
		return Caller{}, err
	}
	if t.LastUsedAt == nil || now.Sub(*t.LastUsedAt) >= useEvery {
		if err := s.store.SetDirectoryTokenUsed(ctx, t.ID, now.UTC()); err != nil {
			s.log.WarnContext(ctx, "último uso do token do SCIM não gravado", "token", t.ID, "erro", err)
		}
	}
	return Caller{provider: t.Provider, name: name}, nil
}

// allow gasta um pedido do provedor.
func (s *Service) allow(provider string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.buckets[provider]
	if !ok {
		b = bucket{burst, now}
	}
	b.left = min(burst, b.left+now.Sub(b.at).Seconds()*perSecond)
	b.at = now
	allowed := b.left >= 1
	if allowed {
		b.left--
	}
	s.buckets[provider] = b
	return allowed
}

// Met liga a conta que acabou de entrar à pessoa que o provedor mandou, e diz como a conta
// ficou: quem ele já desligou não entra. claims são os campos do token do login.
func (s *Service) Met(ctx context.Context, user cp.User, claims map[string]any) (cp.User, error) {
	provider := user.Origin()
	d, err := s.store.Directory(ctx, provider)
	if err != nil {
		return user, err
	}
	if d.Issuer == "" {
		return user, nil // nunca foi ligado
	}
	key, _ := claims[d.Claim].(string)
	if d.Active() && key == "" {
		s.refused(ctx, provider, "claim", "", "um login não trouxe o campo "+d.Claim+", e a pessoa não foi achada")
	}
	out, err := s.store.MeetDirectory(ctx, provider, user.ID, key, s.now().UTC())
	if errors.Is(err, cp.ErrLastAdmin) {
		// Quem ele desligou é o único administrador que entra: recusá-lo trancaria a plataforma.
		s.refused(ctx, provider, "last_admin", user.ID, "o provedor desligou "+user.Email+", que é o último administrador com acesso")
		return user, nil
	}
	if err != nil {
		return user, err
	}
	name, err := s.name(ctx, provider)
	if err != nil {
		name = provider // só o nome na auditoria
	}
	s.settled(ctx, name, out)
	if out.Refused {
		s.refused(ctx, provider, "login", user.ID, "o login de "+user.Email+" foi recusado: tem o identificador de alguém que o provedor desligou, mas a conta não está ligada a essa pessoa. Se for ela, bloqueie a conta em Pessoas")
		return user, cp.ErrForbidden
	}
	return out.Account, nil
}

// settled faz a conta que mudou perder o que está aberto, registra, e avisa do que o provedor
// pediu e não alcançou uma conta. Repetir um desligamento encerra tudo de novo: a primeira
// vez pode ter parado no meio.
func (s *Service) settled(ctx context.Context, name string, out cp.DirectoryChange) {
	ctx = context.WithoutCancel(ctx)
	u, acc := out.User, out.Account
	if u.ID == "" {
		return // quem entrou não é ninguém que o provedor mandou
	}
	if u.Conflict && !out.Before.Conflict {
		s.refused(ctx, u.Provider, "conflict", "", "mais de uma conta tem o identificador de "+known(out).UserName+", e o provedor não alcança todas")
	}
	if u.AccountID == "" {
		s.lost(ctx, name, out)
	}
	if u.AccountID == "" || u.AccountID != acc.ID {
		return
	}
	if out.Before.AccountID == "" {
		s.platform.Audit(ctx, author(name), "directory.user_link", acc.ID, acc.Email)
	}
	if u.Off() {
		if s.LoginsEnded != nil {
			s.LoginsEnded(ctx)
		}
		if s.CutOff != nil {
			s.CutOff(ctx, acc.ID)
		}
	}
	switch {
	case out.Released && acc.Disabled:
		s.platform.Audit(ctx, author(name), "directory.user_on", acc.ID, acc.Email+", que continua bloqueada pela administração")
	case out.Released:
		s.platform.Audit(ctx, author(name), "directory.user_on", acc.ID, acc.Email)
	case out.Blocked:
		s.platform.Audit(ctx, author(name), "directory.user_off", acc.ID, acc.Email)
		s.warnOthers(ctx, name, acc)
	}
}

// known é a pessoa com os dados que o provedor mandou: apagar os tira.
func known(out cp.DirectoryChange) cp.DirectoryUser {
	if out.User.DeletedAt != nil {
		return out.Before
	}
	return out.User
}

// lost registra que o provedor desligou alguém sem conta achada: nada foi bloqueado. Se uma
// conta ativa pode ser dela, avisa: ela continua entrando até alguém a bloquear.
func (s *Service) lost(ctx context.Context, name string, out cp.DirectoryChange) {
	before := out.Before
	if !out.User.Off() || out.User.Restored || before.ID != "" && before.Off() && !before.Restored {
		return
	}
	u := known(out)
	s.platform.Audit(ctx, author(name), "directory.user_lost", u.ID, u.UserName)
	accounts, err := s.store.ListUsers(ctx)
	if err != nil {
		s.log.WarnContext(ctx, "as contas parecidas com a de quem foi desligada não foram conferidas", "pessoa", u.ID, "erro", err)
	} else if !out.User.Conflict && len(lookalikes(accounts, u)) == 0 {
		return
	}
	problem := "o provedor desligou " + u.UserName + ", mas a plataforma não sabe qual é a conta dela, e nenhuma foi bloqueada. Se ela tem uma, bloqueie-a em Pessoas"
	s.problem(ctx, u.Provider, problem)
	for i := range lostNotices { // cada pessoa tem o seu aviso, até o limite da hora
		if s.claim(ctx, u.Provider, fmt.Sprint("lost:", i), noticeEvery) {
			if i == lostNotices-1 {
				problem += ". Pode haver outras: a lista está na tela"
			}
			s.tell(ctx, name, problem)
			return
		}
	}
}

// warnOthers avisa que quem foi desligada tem outras contas com o mesmo e-mail.
func (s *Service) warnOthers(ctx context.Context, name string, acc cp.User) {
	accounts, err := s.store.ListUsers(ctx)
	if err != nil {
		s.log.WarnContext(ctx, "as outras contas de quem foi desligada não foram conferidas", "pessoa", acc.ID, "erro", err)
		return
	}
	if n := len(sameEmail(accounts, acc)); n > 0 {
		s.platform.NotifyAdmins(ctx, fmt.Sprintf("*Conta ainda ativa* · %s desligou %s, mas há outra conta com o mesmo e-mail (%d), por outro login. O provedor não alcança essa. Confira em Configurações > Acesso.",
			notify.Plain(name), notify.Plain(acc.Email), n))
	}
}

// refused anota o que não foi feito, na tela, na auditoria e para quem administra. Cada
// assunto (kind) tem o seu limite: um não esconde o outro. Com who, a recusa vai sempre para
// a auditoria, sem uma linha igual a cada tentativa do provedor; sem who, só junto do aviso.
func (s *Service) refused(ctx context.Context, provider, kind, who, problem string) {
	ctx = context.WithoutCancel(ctx)
	name, err := s.name(ctx, provider)
	if err != nil {
		name = provider
	}
	s.problem(ctx, provider, problem)
	told := s.claim(ctx, provider, kind, noticeEvery)
	if who == "" && told || who != "" && s.claim(ctx, provider, kind+":"+who, recordEvery) {
		s.platform.Audit(ctx, author(name), "directory.refused", provider, problem)
	}
	if told {
		s.tell(ctx, name, problem)
	}
}

func (s *Service) tell(ctx context.Context, name, problem string) {
	s.platform.NotifyAdmins(ctx, fmt.Sprintf("*SCIM* · %s: %s. Confira em Configurações > Acesso.", notify.Plain(name), notify.Plain(problem)))
}

// problem mostra na tela a última recusa.
func (s *Service) problem(ctx context.Context, provider, problem string) {
	if err := s.store.NoteDirectoryProblem(ctx, provider, problem, s.now().UTC()); err != nil {
		s.log.WarnContext(ctx, "recusa do SCIM não anotada", "provedor", provider, "motivo", problem, "erro", err)
	}
}

// claim diz se é hora de avisar de key outra vez.
func (s *Service) claim(ctx context.Context, provider, key string, every time.Duration) bool {
	now := s.now().UTC()
	due, err := s.store.ClaimDirectoryNotice(ctx, provider, key, now, now.Add(-every))
	if err != nil {
		s.log.WarnContext(ctx, "aviso do SCIM não reservado", "provedor", provider, "assunto", key, "erro", err)
	}
	return due && err == nil
}

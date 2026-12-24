package access

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/ids"
)

const (
	// recheckEvery é de quanto em quanto tempo uma conexão aberta confere o login.
	recheckEvery = 15 * time.Second
	// recheckPatience é por quanto tempo ela segue sem resposta do banco.
	recheckPatience = time.Minute
	// recheckTimeout é o prazo de cada conferência.
	recheckTimeout = 5 * time.Second
	// deviceMax é o maior User-Agent lido.
	deviceMax = 1024
)

// SessionStore é o que os logins em andamento guardam e consultam.
type SessionStore interface {
	cp.WebSessionStore
	SweepLoginSteps(ctx context.Context, now time.Time) error
	UpsertUser(ctx context.Context, u cp.User) (cp.User, error)
	GetUser(ctx context.Context, id string) (cp.User, error)
	Organization(ctx context.Context) (cp.Organization, error)
}

// Sessions cuida dos logins em andamento no navegador (ADR 0045).
type Sessions struct {
	store SessionStore
	audit cp.Auditor
	log   *slog.Logger
	now   func() time.Time
	// CutOff é como o de Service: o provedor também rebaixa.
	CutOff func(ctx context.Context, userID string)
	// Ended avisa quem mantém conexões abertas por fora de Hold que um login acabou.
	Ended func(ctx context.Context)

	mu sync.Mutex
	// wake se fecha quando um login acaba, e outro toma o lugar dele.
	wake chan struct{}
}

// NewSessions cria o serviço.
func NewSessions(store SessionStore, audit cp.Auditor, log *slog.Logger) *Sessions {
	return &Sessions{store: store, audit: audit, log: log, now: time.Now, wake: make(chan struct{})}
}

// SignIn registra quem um provedor autenticou. Papel vazio mantém o atual.
// Devolve cp.ErrForbidden se a pessoa está bloqueada. O provedor não rebaixa o
// último administrador: ele continua, e a recusa fica registrada.
func (s *Sessions) SignIn(ctx context.Context, subject, email, name string, role cp.Role) (cp.User, error) {
	user, err := s.store.UpsertUser(ctx, cp.User{Subject: subject, Email: email, Name: name, Role: role, LastLoginAt: s.now().UTC()})
	if err == nil && role != "" && user.Role != role && user.AdminGroup == "" { // um grupo do SCIM também o mantém
		s.audit.Audit(ctx, user, "person.last_admin", user.Email, string(role))
		s.log.WarnContext(ctx, "o provedor de login rebaixaria o último administrador; o papel foi mantido", "pessoa", user.ID, "papel", role)
	}
	if err == nil && s.CutOff != nil && cp.CheckOperator(user) != nil {
		s.CutOff(ctx, user.ID)
	}
	if err == nil && user.Disabled {
		err = cp.ErrForbidden
	}
	return user, err
}

func (s *Sessions) policy(ctx context.Context) (cp.LoginPolicy, error) {
	o, err := s.store.Organization(ctx)
	return cp.EffectiveLogin(o.Policy.Login), err
}

// Start começa um login. Devolve o valor do cookie e por quanto tempo ele vale.
// proven diz que a pessoa provou o segundo fator. userAgent é o do navegador; dele só fica o
// nome do navegador e do sistema. previous é o cookie que ele tinha: o login que ainda vale é
// renovado, com outro cookie, e as outras abas continuam; o de outra pessoa acaba.
func (s *Sessions) Start(ctx context.Context, user cp.User, proven bool, userAgent, previous string) (token string, ttl time.Duration, err error) {
	policy, err := s.policy(ctx)
	if err != nil {
		return "", 0, err
	}
	token, ttl = ids.Hex(32), time.Duration(policy.MaxSeconds.Value)*time.Second
	now := s.now().UTC()
	l := cp.WebLogin{ID: ids.New("lgn-"), UserID: user.ID, Device: cp.DeviceName(userAgent[:min(len(userAgent), deviceMax)]), CreatedAt: now, LastSeenAt: now, ExpiresAt: now.Add(ttl), SecondFactor: proven}
	if err := s.replace(ctx, token, l, previous); err != nil {
		return "", 0, err
	}
	detail := ""
	if proven {
		detail = "com segundo fator"
	}
	s.audit.Audit(ctx, user, "auth.login", user.Email, detail)
	return token, ttl, nil
}

// replace guarda o login novo no lugar do anterior do mesmo navegador.
func (s *Sessions) replace(ctx context.Context, token string, l cp.WebLogin, previous string) error {
	_, old, err := s.Find(ctx, previous)
	switch {
	case errors.Is(err, cp.ErrNotFound): // não há, ou já não valia
		return s.store.CreateWebLogin(ctx, token, l)
	case err != nil:
		return err
	case old.UserID != l.UserID:
		if _, err := s.drop(ctx, old.UserID, []string{old.ID}); err != nil {
			return err
		}
		return s.store.CreateWebLogin(ctx, token, l)
	}
	renewed := l
	renewed.ID = old.ID
	if err := s.store.RenewWebLogin(ctx, token, renewed); !errors.Is(err, cp.ErrNotFound) {
		return err
	}
	return s.store.CreateWebLogin(ctx, token, l) // encerrado enquanto a pessoa entrava
}

// User devolve a pessoa de um login ainda válido.
func (s *Sessions) User(ctx context.Context, token string) (cp.User, error) {
	user, _, err := s.Find(ctx, token)
	return user, err
}

// Find devolve a pessoa e o login do cookie. ErrNotFound é um login que não vale: não
// existe, venceu pelas regras de agora ou é de quem foi bloqueado.
func (s *Sessions) Find(ctx context.Context, token string) (cp.User, cp.WebLogin, error) {
	got, err := s.valid(s.store.FindWebLogin(ctx, token))
	return got.User, got.WebLogin, err
}

// holds diz se o login vale: está no prazo e foi feito com o segundo fator de quem precisa
// de um. É aqui que a regra passa a valer para quem já tinha entrado.
func (s *Sessions) holds(got cp.SignedIn) bool {
	policy := cp.EffectiveLogin(got.Rules)
	return got.Valid(policy, s.now()) && got.Proven(policy, got.User)
}

// valid troca por ErrNotFound o login que não vale.
func (s *Sessions) valid(got cp.SignedIn, err error) (cp.SignedIn, error) {
	if err == nil && (got.User.Disabled || !s.holds(got)) {
		err = cp.ErrNotFound
	}
	if err != nil {
		return cp.SignedIn{}, err
	}
	return got, nil
}

// Check confere o login da pessoa pelo id, para o que fica aberto: o preview não tem o
// cookie dela, e renovar o login o troca. cp.ErrLoginEnded é um login que não vale mais.
func (s *Sessions) Check(ctx context.Context, userID, id string) error {
	got, err := s.valid(s.store.GetWebLogin(ctx, id))
	if errors.Is(err, cp.ErrNotFound) || err == nil && got.UserID != userID {
		return cp.ErrLoginEnded
	}
	return err
}

// LoginTime é quanto falta para o login vencer.
type LoginTime struct {
	// EndsIn é em quantos segundos ele acaba, use a pessoa ou não.
	EndsIn int64 `json:"endsIn"`
	// IdleIn é em quantos segundos ele acaba se ninguém usar; ausente, isso não o limita.
	IdleIn *int64 `json:"idleIn,omitempty"`
	// IdleSeconds é o tempo sem uso que a organização deixa; zero não limita.
	IdleSeconds int64 `json:"idleSeconds"`
}

// Time diz quanto falta para o login vencer, sem contar como uso.
func (s *Sessions) Time(ctx context.Context, token string) (LoginTime, error) {
	got, err := s.valid(s.store.FindWebLogin(ctx, token))
	if err != nil {
		return LoginTime{}, err
	}
	return s.timeLeft(got), nil
}

func (s *Sessions) timeLeft(got cp.SignedIn) LoginTime {
	policy, now := cp.EffectiveLogin(got.Rules), s.now()
	end, idle := got.Until(policy)
	left := LoginTime{EndsIn: int64(end.Sub(now) / time.Second), IdleSeconds: policy.IdleSeconds.Value}
	if !idle.IsZero() {
		left.IdleIn = new(int64(idle.Sub(now) / time.Second))
	}
	return left
}

// Used anota que a pessoa usou a plataforma agora. É a única coisa que conta como uso:
// a interface consulta sozinha, e um pedido não diz se há alguém. O login que já venceu
// não volta.
func (s *Sessions) Used(ctx context.Context, token string) (LoginTime, error) {
	got, err := s.valid(s.store.FindWebLogin(ctx, token))
	if err != nil {
		return LoginTime{}, err
	}
	got.LastSeenAt = s.now().UTC()
	if err := s.store.TouchWebLogin(ctx, got.ID, got.LastSeenAt); err != nil {
		return LoginTime{}, err
	}
	return s.timeLeft(got), nil
}

// Place é um lugar em que a pessoa está conectada.
type Place struct {
	cp.WebLogin
	// EndsAt é quando ele vence, se a pessoa não parar de usar.
	EndsAt time.Time `json:"endsAt"`
	// Current é o login de quem perguntou.
	Current bool `json:"current"`
}

// Places lista onde a pessoa está conectada. token é o cookie de quem perguntou.
func (s *Sessions) Places(ctx context.Context, user cp.User, token string) ([]Place, error) {
	policy, err := s.policy(ctx)
	if err != nil {
		return nil, err
	}
	list, err := s.store.ListWebLogins(ctx, user.ID)
	if err != nil {
		return nil, err
	}
	current, err := s.store.FindWebLogin(ctx, token)
	if err != nil {
		return nil, err
	}
	out := []Place{}
	for _, l := range list {
		if l.Valid(policy, s.now()) && l.Proven(policy, user) {
			end, _ := l.Until(policy)
			out = append(out, Place{l, end, l.ID == current.ID})
		}
	}
	return out, nil
}

// End encerra o login do cookie, porque a pessoa saiu.
func (s *Sessions) End(ctx context.Context, token string) error {
	l, err := s.store.FindWebLogin(ctx, token)
	if errors.Is(err, cp.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = s.drop(ctx, l.UserID, []string{l.ID})
	return err
}

// EndPlace encerra um login da própria pessoa.
func (s *Sessions) EndPlace(ctx context.Context, user cp.User, id string) error {
	n, err := s.drop(ctx, user.ID, []string{id})
	if err == nil && n == 0 {
		return cp.ErrNotFound
	}
	if err == nil {
		s.audit.Audit(ctx, user, "auth.logout_place", user.Email, places(n))
	}
	return err
}

// EndPlaces encerra os logins da própria pessoa. keep é o cookie do que continua; vazio,
// nenhum.
func (s *Sessions) EndPlaces(ctx context.Context, user cp.User, keep string) error {
	var kept cp.SignedIn
	if keep != "" {
		var err error
		if kept, err = s.store.FindWebLogin(ctx, keep); err != nil {
			return err
		}
	}
	n, err := s.dropAll(ctx, user.ID, kept.ID)
	if err == nil {
		s.audit.Audit(ctx, user, "auth.logout_place", user.Email, places(n))
	}
	return err
}

// EndPerson encerra os logins de alguém, a pedido de quem administra, e diz quantos eram.
// A pessoa pode entrar de novo: para impedir, bloqueia-se o acesso dela.
func (s *Sessions) EndPerson(ctx context.Context, actor cp.User, userID string) (int, error) {
	if err := cp.Authorize(actor, cp.ManageAccess, cp.OrgWide); err != nil {
		return 0, err
	}
	u, err := s.store.GetUser(ctx, userID)
	if err != nil {
		return 0, err
	}
	n, err := s.dropAll(ctx, u.ID, "")
	if err == nil {
		s.audit.Audit(ctx, actor, "person.logins_end", u.Email, places(n))
	}
	return n, err
}

func places(n int) string {
	if n == 1 {
		return "1 login encerrado"
	}
	return fmt.Sprintf("%d logins encerrados", n)
}

func (s *Sessions) dropAll(ctx context.Context, userID, except string) (int, error) {
	list, err := s.store.ListWebLogins(ctx, userID)
	if err != nil {
		return 0, err
	}
	var gone []string
	for _, l := range list {
		if l.ID != except {
			gone = append(gone, l.ID)
		}
	}
	return s.drop(ctx, userID, gone)
}

// drop apaga os logins e só então derruba as conexões deles: a que abrir no meio confere
// de novo e não acha o login.
func (s *Sessions) drop(ctx context.Context, userID string, gone []string) (int, error) {
	n, err := s.store.DeleteWebLogins(ctx, userID, gone)
	if err == nil && n > 0 {
		s.Recheck(ctx)
	}
	return n, err
}

// Recheck faz as conexões abertas conferirem o login agora. Chame depois de acabar com um
// por fora daqui, como na troca de senha.
func (s *Sessions) Recheck(ctx context.Context) {
	s.mu.Lock()
	close(s.wake)
	s.wake = make(chan struct{})
	s.mu.Unlock()
	if s.Ended != nil {
		s.Ended(context.WithoutCancel(ctx))
	}
}

func (s *Sessions) woken() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.wake
}

// Hold devolve um contexto que acaba quando o login da pessoa não vale mais, para uma
// conexão que fica aberta. release precisa ser chamado no fim dela.
func (s *Sessions) Hold(ctx context.Context, userID, id string) (held context.Context, release func()) {
	held, cancel := context.WithCancel(ctx)
	// Lido antes de voltar: o que acabar daqui em diante acorda a conferência.
	wake := s.woken()
	var watching sync.WaitGroup
	watching.Go(func() {
		defer cancel()
		confirmed := s.now()
		for {
			check, done := context.WithTimeout(held, recheckTimeout)
			err := s.Check(check, userID, id)
			done()
			switch {
			case held.Err() != nil, errors.Is(err, cp.ErrLoginEnded):
				return
			case err == nil:
				confirmed = s.now()
			case s.now().Sub(confirmed) > recheckPatience:
				s.log.WarnContext(ctx, "conexão encerrada: não foi possível conferir o login", "erro", err)
				return
			}
			tick := time.NewTimer(recheckEvery)
			select {
			case <-held.Done():
			case <-tick.C:
			case <-wake:
				wake = s.woken()
			}
			tick.Stop()
		}
	})
	return held, func() { cancel(); watching.Wait() }
}

// Sweep apaga de vez em quando os logins vencidos e os que esperavam o segundo fator, até ctx
// acabar. Sem isso, aumentar o tempo sem uso reviveria um que já tinha caído.
func (s *Sessions) Sweep(ctx context.Context, every time.Duration) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		policy, err := s.policy(ctx)
		if err == nil {
			err = errors.Join(s.store.SweepWebLogins(ctx, policy, s.now()), s.store.SweepLoginSteps(ctx, s.now()))
		}
		if err != nil && ctx.Err() == nil {
			s.log.WarnContext(ctx, "os logins vencidos não foram apagados", "erro", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

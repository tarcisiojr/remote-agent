// Package editor deixa a pessoa abrir a sandbox dela no editor que tem na máquina, por SSH
// (ADR 0065).
//
// Ela pede um código na interface e o entrega ao ra-editor, que o troca por uma credencial.
// Cada conexão do editor vira um WebSocket até aqui, e daqui vai pelo Relay ao servidor SSH do
// agentd. A credencial é de uma pessoa, um login e uma sandbox, e acaba com qualquer um deles.
//
// Tudo fica na memória deste processo, só com o hash do código e da credencial: um reinício
// encerra os acessos, e nenhum backup os traz de volta.
package editor

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/ids"
)

const (
	codePrefix, tokenPrefix = "rac_", "rae_"
	// CodeTTL é por quanto tempo o código espera o programa.
	CodeTTL = 5 * time.Minute
	// MaxAccesses é quantos acessos uma sandbox tem, com o código que espera.
	MaxAccesses = 4
	// maxConnections é quantas conexões cada acesso abre ao mesmo tempo.
	maxConnections = 8

	checkEvery   = 30 * time.Second
	checkTimeout = 5 * time.Second
	// checkPatience é quanto um acesso aberto espera por uma conferência sem resposta.
	checkPatience = time.Minute
)

// ErrRejected é o código ou a credencial que não vale, ou não vale mais.
var ErrRejected = errors.New("este código ou acesso não vale mais; peça outro código na página da sessão")

// Dialer abre um fluxo com o servidor SSH da sandbox (o Relay). A sandbox antiga demais é
// cp.ErrEditorOutdated.
type Dialer interface {
	Editor(ctx context.Context, sandboxID string) (*websocket.Conn, error)
}

// Platform é o que se usa do serviço de sandboxes.
type Platform interface {
	Get(ctx context.Context, user cp.User, action cp.Action, id string) (cp.Sandbox, error)
	CheckEditor(ctx context.Context, userID, sandboxID string) (cp.EditorTerms, error)
	Audit(ctx context.Context, user cp.User, action, target, detail string)
}

// Service guarda os acessos.
type Service struct {
	platform Platform
	dial     Dialer
	// login confere que o login ainda vale (cp.ErrLoginEnded).
	login func(ctx context.Context, userID, loginID string) error
	log   *slog.Logger
	now   func() time.Time
	after func(time.Duration) <-chan time.Time
	// patience é quanto se espera pela resposta da máquina da pessoa.
	patience time.Duration

	mu     sync.Mutex
	grants map[string]*grant
	// wake se fecha quando tudo precisa ser conferido de novo, e outro toma o lugar dele.
	wake    chan struct{}
	closed  bool
	running sync.WaitGroup
}

type digest = [sha256.Size]byte

// grant é um acesso, ou o código que ainda vai virar um. O que muda é de Service.mu.
type grant struct {
	id, login, sandbox, team string
	user                     cp.User

	code, token digest
	active      bool // o código já virou credencial
	device      string
	started     time.Time
	until       time.Time // o fim do código ou da credencial
	lastUsed    time.Time
	open        int

	// over se fecha no fim do acesso; why diz o motivo, e se escreve antes.
	over chan struct{}
	why  string
}

// Access é um acesso, para a interface.
type Access struct {
	ID string `json:"id"`
	// Device é o sistema da máquina, como "darwin/arm64". Quem diz é o programa.
	Device      string     `json:"device,omitempty"`
	StartedAt   time.Time  `json:"startedAt"`
	ExpiresAt   time.Time  `json:"expiresAt"`
	Connections int        `json:"connections"`
	LastUsedAt  *time.Time `json:"lastUsedAt,omitempty"`
}

// Code é o código de um acesso novo.
type Code struct {
	Code      string    `json:"code"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// Credential é o que o programa recebe em troca do código.
type Credential struct {
	Token     string    `json:"token"`
	SandboxID string    `json:"sandboxId"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// New cria o serviço. login confere o login da pessoa (Sessions.Check).
func New(platform Platform, dial Dialer, login func(ctx context.Context, userID, loginID string) error, log *slog.Logger) *Service {
	return &Service{platform: platform, dial: dial, login: login, log: log, now: time.Now, after: time.After, patience: pingTimeout, grants: map[string]*grant{}, wake: make(chan struct{})}
}

// check diz por quanto tempo o acesso vale, se a pessoa ainda pode tê-lo e a sandbox continua
// no mesmo time.
func (s *Service) check(ctx context.Context, g *grant) (time.Duration, error) {
	if err := s.login(ctx, g.user.ID, g.login); err != nil {
		return 0, err
	}
	terms, err := s.platform.CheckEditor(ctx, g.user.ID, g.sandbox)
	if err == nil && terms.TeamID != g.team {
		err = cp.ErrNotFound
	}
	return terms.Lasts, err
}

// NewCode cria o código de um acesso. O que ainda esperava na sandbox deixa de valer.
func (s *Service) NewCode(ctx context.Context, user cp.User, loginID, sandboxID string) (Code, error) {
	sb, err := s.platform.Get(ctx, user, cp.ConnectEditor, sandboxID)
	if err != nil {
		return Code{}, err
	}
	g := &grant{id: ids.New("edt-"), login: loginID, sandbox: sandboxID, team: sb.TeamID, user: user, over: make(chan struct{})}
	if _, err := s.check(ctx, g); err != nil {
		return Code{}, err
	}
	code := codePrefix + ids.Hex(20)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return Code{}, fmt.Errorf("%w: a plataforma está reiniciando", cp.ErrConflict)
	}
	count := 0
	for _, other := range s.grants {
		switch {
		case other.sandbox != sandboxID:
		case other.active:
			count++
		default:
			s.end(other, "")
		}
	}
	if count >= MaxAccesses {
		return Code{}, fmt.Errorf("%w: a sandbox já tem %d acessos de editor; encerre um deles", cp.ErrConflict, count)
	}
	g.code, g.until = sha256.Sum256([]byte(code)), s.now().Add(CodeTTL)
	s.grants[g.id] = g
	wake := s.wake
	s.running.Go(func() { s.watch(g, wake) })
	return Code{Code: code, ExpiresAt: g.until}, nil
}

// find procura o acesso que ainda vale. Chame com mu.
func (s *Service) find(match func(*grant) bool) (*grant, error) {
	for _, g := range s.grants {
		if match(g) && s.now().Before(g.until) {
			return g, nil
		}
	}
	return nil, ErrRejected
}

var devicePattern = regexp.MustCompile(`^[a-z0-9]{1,16}/[a-z0-9]{1,16}$`)

// Exchange troca o código, que serve uma vez, pela credencial. device é o sistema da máquina.
func (s *Service) Exchange(ctx context.Context, code, device string) (Credential, error) {
	sum := sha256.Sum256([]byte(strings.TrimSpace(code)))
	waiting := func(g *grant) bool { return !g.active && g.code == sum }
	s.mu.Lock()
	g, err := s.find(waiting)
	s.mu.Unlock()
	if err != nil {
		return Credential{}, err
	}
	lasts, err := s.check(ctx, g)
	if err != nil {
		return Credential{}, err
	}
	if !devicePattern.MatchString(device) {
		device = ""
	}
	token := tokenPrefix + ids.Hex(32)
	s.mu.Lock()
	if _, err := s.find(waiting); err != nil { // outro o usou, ou o acesso acabou, durante a conferência
		s.mu.Unlock()
		return Credential{}, err
	}
	g.active, g.token, g.device, g.started = true, sha256.Sum256([]byte(token)), device, s.now()
	g.until = g.started.Add(lasts)
	out := Credential{Token: token, SandboxID: g.sandbox, ExpiresAt: g.until}
	s.mu.Unlock()
	s.platform.Audit(ctx, g.user, "sandbox.editor_open", g.sandbox, device)
	return out, nil
}

// List são os acessos da sandbox, do mais antigo para o mais novo.
func (s *Service) List(ctx context.Context, user cp.User, sandboxID string) ([]Access, error) {
	if _, err := s.platform.Get(ctx, user, cp.ConnectEditor, sandboxID); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []Access{}
	for _, g := range s.grants {
		if g.sandbox != sandboxID || !g.active || !s.now().Before(g.until) {
			continue
		}
		a := Access{ID: g.id, Device: g.device, StartedAt: g.started, ExpiresAt: g.until, Connections: g.open}
		if !g.lastUsed.IsZero() {
			a.LastUsedAt = new(g.lastUsed)
		}
		out = append(out, a)
	}
	slices.SortFunc(out, func(a, b Access) int {
		if by := a.StartedAt.Compare(b.StartedAt); by != 0 {
			return by
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out, nil
}

// End encerra um acesso da sandbox, com as conexões dele.
func (s *Service) End(ctx context.Context, user cp.User, sandboxID, id string) error {
	if _, err := s.platform.Get(ctx, user, cp.ConnectEditor, sandboxID); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	g := s.grants[id]
	if g == nil || g.sandbox != sandboxID || !g.active {
		return cp.ErrNotFound
	}
	s.end(g, "encerrado na plataforma")
	return nil
}

// Leave encerra o acesso da credencial, a pedido do programa.
func (s *Service) Leave(token string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	g, err := s.byToken(token)
	if err != nil {
		return err
	}
	s.end(g, "encerrado pelo programa")
	return nil
}

func (s *Service) byToken(token string) (*grant, error) {
	sum := sha256.Sum256([]byte(token))
	return s.find(func(g *grant) bool { return g.active && g.token == sum })
}

// Recheck faz os acessos conferirem agora se ainda valem.
func (s *Service) Recheck() {
	s.mu.Lock()
	defer s.mu.Unlock()
	close(s.wake)
	s.wake = make(chan struct{})
}

// Close encerra todos os acessos e espera as conexões acabarem. Nenhum outro começa.
func (s *Service) Close() {
	s.mu.Lock()
	s.closed = true
	for _, g := range s.grants {
		s.end(g, "a plataforma reiniciou")
	}
	s.mu.Unlock()
	s.running.Wait()
}

// Closed diz se Close já foi chamado.
func (s *Service) Closed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

// end acaba com o acesso. Chame com mu; watch registra o fim.
func (s *Service) end(g *grant, why string) {
	if s.grants[g.id] != g {
		return
	}
	delete(s.grants, g.id)
	g.why = why
	close(g.over)
}

// watch confere o acesso enquanto ele existe, com ou sem conexão: um que deixou de valer não
// volta quando a pessoa retorna ao time.
func (s *Service) watch(g *grant, wake <-chan struct{}) {
	confirmed := s.now()
	for {
		s.mu.Lock()
		wait := min(g.until.Sub(s.now()), checkEvery)
		s.mu.Unlock()
		select {
		case <-g.over:
			s.ended(g)
			return
		case <-s.after(wait):
		case <-wake:
			s.mu.Lock()
			wake = s.wake
			s.mu.Unlock()
		}
		ctx, cancel := context.WithTimeout(context.Background(), checkTimeout)
		lasts, err := s.check(ctx, g)
		cancel()
		s.mu.Lock()
		switch {
		case err == nil:
			confirmed = s.now()
			if g.active { // encurtar o prazo vale para os que já existem; aumentar, não
				g.until = earliest(g.until, g.started.Add(lasts))
			}
			if !s.now().Before(g.until) {
				s.end(g, "o prazo dele acabou")
			}
		case refused(err):
			s.end(g, reason(err))
		case !s.now().Before(g.until):
			s.end(g, "o prazo dele acabou")
		case s.now().Sub(confirmed) >= checkPatience:
			s.log.Warn("acesso de editor encerrado sem conferência", "sandbox", g.sandbox, "erro", err)
			s.end(g, "não foi possível conferir se ele ainda vale")
		}
		s.mu.Unlock()
	}
}

func (s *Service) ended(g *grant) {
	if g.active { // over já fechou: ninguém mais escreve no acesso
		s.platform.Audit(context.Background(), g.user, "sandbox.editor_end", g.sandbox, g.why)
	}
}

func earliest(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}

// refused diz se err é um não, e não a falta de resposta.
func refused(err error) bool {
	_, off := errors.AsType[*cp.EditorOffError](err)
	return off || errors.Is(err, cp.ErrLoginEnded) || errors.Is(err, cp.ErrNotFound) || errors.Is(err, cp.ErrForbidden) || errors.Is(err, cp.ErrConflict)
}

// reason é o que a pessoa lê no terminal e a auditoria guarda.
func reason(err error) string {
	switch off, is := errors.AsType[*cp.EditorOffError](err); {
	case is:
		return off.Error()
	case errors.Is(err, cp.ErrLoginEnded):
		return "o seu login na plataforma acabou"
	case errors.Is(err, cp.ErrConflict):
		return "a sandbox não está mais ligada"
	}
	return "você não tem mais acesso a esta sandbox"
}

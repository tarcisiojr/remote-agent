package chat

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	cp "remote-agents/internal/controlplane"
)

const (
	// codeLife é quanto vale o código que liga a conta.
	codeLife = 10 * time.Minute
	// maxSecret é o maior segredo de um canal: a chave de uma conta de serviço do Google tem
	// por volta de 2,5 KB.
	maxSecret = 8 << 10
	// probeFor é quanto se espera o serviço ao conferir os segredos.
	probeFor = 15 * time.Second
)

// Store é o que a conversa guarda e consulta.
type Store interface {
	cp.ChatStore
	GetUser(ctx context.Context, id string) (cp.User, error)
	GetSandbox(ctx context.Context, id string) (cp.Sandbox, error)
	Organization(ctx context.Context) (cp.Organization, error)
	APITokenPolicy(ctx context.Context) (cp.APITokenPolicy, error)
}

// Vault guarda os segredos dos canais.
type Vault interface {
	ChatSecrets(ctx context.Context, service string) (map[string]string, error)
	SetChatSecrets(ctx context.Context, service string, values map[string]string) error
	DeleteChatSecrets(ctx context.Context, service string) error
}

// Platform é o que a conversa usa do domínio.
type Platform interface {
	Audit(ctx context.Context, actor cp.User, action, target, detail string)
	ChatContent(ctx context.Context, sb cp.Sandbox) (bool, error)
	SessionURL(sandboxID, session string) string
	Notify(userID, text string)
}

// Replies lê a resposta do agente na sandbox (o cliente do Relay).
type Replies interface {
	Workspace(ctx context.Context, sandboxID, path string, out any) error
}

// Deps são as dependências do serviço.
type Deps struct {
	Store     Store
	Vault     Vault
	Platform  Platform
	Live      cp.LiveSource
	Typist    cp.Typist
	Replies   Replies
	Providers []Provider
	// HookURL é o endereço público em que os serviços entregam, sem o nome deles no fim;
	// PublicURL é o da interface.
	HookURL, PublicURL string
	Log                *slog.Logger
	Now                func() time.Time
}

// Service é a conversa pelos serviços de chat.
type Service struct {
	Deps
	cp.Background

	mu sync.Mutex
	// keys são os segredos já lidos do cofre, com a data da configuração a que pertencem: o
	// pedido que chega ainda não provou nada, e não pode custar uma leitura.
	keys map[string]keyring
	// rest é até quando não insistir com um serviço, ou com uma conversa dele.
	rest map[string]time.Time
	// notices são as datas dos avisos recentes de cada conversa.
	notices map[string][]time.Time
	// turns são as travas de hold.
	turns map[string]chan struct{}

	// told são os alertas já resolvidos. É só para não perguntar de novo ao banco, que é
	// quem sabe: recomeçar vazio não repete nada. Só Pass mexe em told e round.
	told  map[string]bool
	round int
}

type keyring struct {
	at      time.Time
	secrets Secrets
}

// New cria o serviço.
func New(d Deps) *Service {
	return &Service{Deps: d, keys: map[string]keyring{}, told: map[string]bool{}, rest: map[string]time.Time{}, notices: map[string][]time.Time{}, turns: map[string]chan struct{}{}}
}

func (s *Service) provider(id string) (Provider, error) {
	i := slices.IndexFunc(s.Providers, func(p Provider) bool { return p.ID() == id })
	if i < 0 {
		return nil, cp.ErrNotFound
	}
	return s.Providers[i], nil
}

// secrets são os segredos do canal como ele está agora.
func (s *Service) secrets(ctx context.Context, c cp.ChatChannel) (Secrets, error) {
	s.mu.Lock()
	k, ok := s.keys[c.Service]
	s.mu.Unlock()
	if ok && k.at.Equal(c.UpdatedAt) {
		return k.secrets, nil
	}
	values, err := s.Vault.ChatSecrets(ctx, c.Service)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.keys[c.Service] = keyring{c.UpdatedAt, values}
	return values, nil
}

// Channel é um serviço como quem administra o vê. Nenhum segredo volta.
type Channel struct {
	Service string `json:"service"`
	Name    string `json:"name"`
	// Configured diz que os segredos foram informados e conferidos.
	Configured bool `json:"configured"`
	Enabled    bool `json:"enabled"`
	// App é o nome do app, como o serviço o conhece.
	App string `json:"app,omitempty"`
	// Endpoint é o endereço que se cadastra no serviço.
	Endpoint string `json:"endpoint"`
	// People é quantas pessoas ligaram a conta.
	People     int        `json:"people"`
	ReceivedAt *time.Time `json:"receivedAt,omitempty"`
	SentAt     *time.Time `json:"sentAt,omitempty"`
	FailedAt   *time.Time `json:"failedAt,omitempty"`
	Failure    string     `json:"failure,omitempty"`
}

func (s *Service) endpoint(service string) string {
	return strings.TrimRight(s.HookURL, "/") + "/api/hooks/chat/" + service
}

// Channels lista os serviços que esta versão conhece, para quem administra.
func (s *Service) Channels(ctx context.Context, user cp.User) ([]Channel, error) {
	if err := cp.Authorize(user, cp.ManageChat, cp.OrgWide); err != nil {
		return nil, err
	}
	saved, err := s.Store.ChatChannels(ctx)
	if err != nil {
		return nil, err
	}
	links, err := s.Store.ChatLinks(ctx, "")
	if err != nil {
		return nil, err
	}
	out := make([]Channel, len(s.Providers))
	for i, p := range s.Providers {
		c, ok := cp.ChatServiceOf(saved, p.ID())
		out[i] = Channel{
			Service: p.ID(), Name: p.Name(), Configured: ok, Enabled: c.Enabled, App: c.Name, Endpoint: s.endpoint(p.ID()),
			ReceivedAt: c.ReceivedAt, SentAt: c.SentAt, FailedAt: c.FailedAt, Failure: c.Failure,
		}
		for _, l := range links {
			if l.Service == p.ID() {
				out[i].People++
			}
		}
	}
	return out, nil
}

// Settings é a configuração de um canal.
type Settings struct {
	Enabled bool `json:"enabled"`
	// Secrets são os segredos do serviço, pelo nome. O que falta fica como estava.
	Secrets map[string]string `json:"secrets,omitempty"`
}

// Configure grava o canal, depois de conferir os segredos no próprio serviço.
func (s *Service) Configure(ctx context.Context, user cp.User, service string, want Settings) error {
	if err := cp.Authorize(user, cp.ManageChat, cp.OrgWide); err != nil {
		return err
	}
	p, err := s.provider(service)
	if err != nil {
		return err
	}
	old, known, err := s.channel(ctx, service)
	if err != nil {
		return err
	}
	undo := func() error { return nil }
	c := cp.ChatChannel{Service: service, Enabled: want.Enabled, Account: old.Account, Name: old.Name, UpdatedAt: s.Now().UTC().Truncate(time.Microsecond)}
	if len(want.Secrets) > 0 || !known {
		secrets, err := s.merge(ctx, p, want.Secrets)
		if err != nil {
			return err
		}
		app, err := s.probe(ctx, p, secrets)
		if err != nil {
			return err
		}
		c.Account, c.Name = app.ID, app.Name
		saved, err := s.Vault.ChatSecrets(ctx, service)
		if err != nil {
			return err
		}
		undo = func() error { return s.putBack(ctx, service, saved) }
		if err := s.Vault.SetChatSecrets(ctx, service, secrets); err != nil {
			return err
		}
	}
	if err := s.Store.PutChatChannel(ctx, c); err != nil {
		return errors.Join(err, undo())
	}
	state := "desligado"
	if c.Enabled {
		state = "ligado"
	}
	if len(want.Secrets) > 0 {
		state += ", segredos trocados"
	}
	if known && old.Account != c.Account {
		state += ", outro app: as contas ligadas foram desfeitas"
	}
	s.Platform.Audit(ctx, user, "chat.channel", service, state)
	return nil
}

// putBack devolve ao cofre os segredos de antes: os do app novo com o canal do antigo fariam
// o serviço descartar tudo, sem um erro que alguém visse.
func (s *Service) putBack(ctx context.Context, service string, saved map[string]string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), probeFor)
	defer cancel()
	if len(saved) == 0 {
		return s.Vault.DeleteChatSecrets(ctx, service)
	}
	return s.Vault.SetChatSecrets(ctx, service, saved)
}

// merge junta os segredos novos aos guardados e confere se estão todos.
func (s *Service) merge(ctx context.Context, p Provider, values map[string]string) (Secrets, error) {
	for name, value := range values {
		if !slices.Contains(p.SecretNames(), name) {
			return nil, fmt.Errorf("%w: %s não tem o segredo %.40q", cp.ErrInvalidInput, p.Name(), name)
		}
		if len(value) > maxSecret {
			return nil, fmt.Errorf("%w: o segredo %s é grande demais", cp.ErrInvalidInput, name)
		}
	}
	saved, err := s.Vault.ChatSecrets(ctx, p.ID())
	if err != nil {
		return nil, err
	}
	out := Secrets{}
	maps.Copy(out, saved)
	for name, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			out[name] = value
		}
	}
	for _, name := range p.SecretNames() {
		if out[name] == "" {
			return nil, fmt.Errorf("%w: falta o segredo %s", cp.ErrInvalidInput, name)
		}
	}
	return out, nil
}

// probe confere os segredos no serviço. O motivo da recusa é para quem os informou.
func (s *Service) probe(ctx context.Context, p Provider, secrets Secrets) (App, error) {
	ctx, cancel := context.WithTimeout(ctx, probeFor)
	defer cancel()
	app, err := p.Probe(ctx, secrets)
	if err != nil {
		return App{}, fmt.Errorf("%w: %s: %s", cp.ErrInvalidInput, p.Name(), reason(err))
	}
	return app, nil
}

// reason é o que se pode mostrar de uma falha com o serviço.
func reason(err error) string {
	if refused, ok := errors.AsType[*Refused](err); ok {
		return refused.Reason
	}
	if busy, ok := errors.AsType[*Busy](err); ok {
		return busy.Error()
	}
	return ErrUnavailable.Error()
}

// Test confere de novo os segredos guardados e anota o resultado no canal.
func (s *Service) Test(ctx context.Context, user cp.User, service string) error {
	if err := cp.Authorize(user, cp.ManageChat, cp.OrgWide); err != nil {
		return err
	}
	p, err := s.provider(service)
	if err != nil {
		return err
	}
	c, known, err := s.channel(ctx, service)
	if err != nil {
		return err
	}
	if !known {
		return cp.ErrNotFound
	}
	secrets, err := s.secrets(ctx, c)
	if err != nil {
		return err
	}
	if _, err = s.probe(ctx, p, secrets); err != nil {
		s.note(ctx, service, false, false, err.Error())
	}
	return err
}

// Remove apaga o canal, os segredos e as contas ligadas a ele.
func (s *Service) Remove(ctx context.Context, user cp.User, service string) error {
	if err := cp.Authorize(user, cp.ManageChat, cp.OrgWide); err != nil {
		return err
	}
	if _, err := s.provider(service); err != nil {
		return err
	}
	if err := s.Store.DeleteChatChannel(ctx, service); err != nil && !errors.Is(err, cp.ErrNotFound) {
		return err
	}
	// Mesmo sem o canal: a vez anterior pode ter parado antes daqui.
	if err := s.Vault.DeleteChatSecrets(ctx, service); err != nil {
		return err
	}
	s.Platform.Audit(ctx, user, "chat.channel", service, "removido, com as contas ligadas")
	return nil
}

func (s *Service) channel(ctx context.Context, service string) (cp.ChatChannel, bool, error) {
	list, err := s.Store.ChatChannels(ctx)
	if err != nil {
		return cp.ChatChannel{}, false, err
	}
	c, ok := cp.ChatServiceOf(list, service)
	return c, ok, nil
}

func (s *Service) note(ctx context.Context, service string, received, sent bool, failure string) {
	if err := s.Store.NoteChatChannel(ctx, service, received, sent, failure, s.Now().UTC()); err != nil {
		s.Log.WarnContext(ctx, "a situação do canal de chat não foi guardada", "canal", service, "erro", err)
	}
}

// Account é um serviço ligado na organização e a conta da pessoa nele.
type Account struct {
	Service string `json:"service"`
	Name    string `json:"name"`
	// App é o nome do app a procurar no serviço.
	App    string `json:"app"`
	Linked bool   `json:"linked"`
	// As is é como o serviço mostra a conta; pode faltar.
	As string `json:"as,omitempty"`
	// ID é o identificador da conta no serviço: a pessoa reconhece por ele uma que não é
	// a dela, porque o nome quem escolhe é o dono da conta.
	ID       string     `json:"id,omitempty"`
	LinkedAt *time.Time `json:"linkedAt,omitempty"`
}

// AccountList são as contas da pessoa e se a organização deixa conversar por elas.
type AccountList struct {
	Items   []Account `json:"items"`
	Content bool      `json:"content"`
}

// Accounts são os serviços em que a pessoa pode conversar com as sessões dela.
func (s *Service) Accounts(ctx context.Context, user cp.User) (AccountList, error) {
	out := AccountList{Items: []Account{}}
	channels, err := s.Store.ChatChannels(ctx)
	if err != nil {
		return out, err
	}
	links, err := s.Store.ChatLinks(ctx, user.ID)
	if err != nil {
		return out, err
	}
	if out.Content, err = s.Platform.ChatContent(ctx, cp.Sandbox{}); err != nil {
		return out, err
	}
	for _, c := range channels {
		p, err := s.provider(c.Service)
		i := slices.IndexFunc(links, func(l cp.ChatLink) bool { return l.Service == c.Service })
		if err != nil || !c.Enabled && i < 0 {
			continue // desligado, só aparece para quem ainda tem o que desfazer
		}
		a := Account{Service: c.Service, Name: p.Name(), App: c.Name}
		if i >= 0 {
			a.Linked, a.As, a.ID, a.LinkedAt = true, links[i].Name, accountID(links[i].Account), &links[i].CreatedAt
		}
		out.Items = append(out.Items, a)
	}
	return out, nil
}

// accountID é a conta sem o espaço do serviço a que ela pertence.
func accountID(account string) string { return account[strings.LastIndex(account, "/")+1:] }

// Code é o que a pessoa manda ao app para provar que a conta é dela.
type Code struct {
	Code      string    `json:"code"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// NewCode gera o código, no lugar do anterior. Só aparece aqui.
func (s *Service) NewCode(ctx context.Context, user cp.User, service string) (Code, error) {
	if err := cp.CheckOperator(user); err != nil {
		return Code{}, err
	}
	if _, err := s.provider(service); err != nil {
		return Code{}, err
	}
	c, _, err := s.channel(ctx, service)
	if err != nil {
		return Code{}, err
	}
	if !c.Enabled {
		return Code{}, cp.ErrNotFound
	}
	out := Code{Code: newCode(), ExpiresAt: s.Now().UTC().Add(codeLife)}
	return out, s.Store.PutChatCode(ctx, user.ID, service, hashCode(out.Code), out.ExpiresAt)
}

// Unlink desfaz a ligação da própria pessoa.
func (s *Service) Unlink(ctx context.Context, user cp.User, service string) error {
	if err := s.Store.DeleteChatLink(ctx, user.ID, service); err != nil {
		return err
	}
	s.Platform.Audit(ctx, user, "chat.unlink", service, "")
	return nil
}

// codeSize dá 50 bits: com 10 minutos de prazo e as tentativas contadas por conta, não se
// adivinha.
const (
	codeAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	codeSize     = 10
)

func newCode() string {
	raw := make([]byte, codeSize)
	_, _ = rand.Read(raw) // não falha: o runtime encerra o processo antes
	for i, b := range raw {
		raw[i] = codeAlphabet[int(b)%len(codeAlphabet)]
	}
	return string(raw[:codeSize/2]) + "-" + string(raw[codeSize/2:])
}

// parseCode reconhece um código, como a pessoa o tenha colado.
func parseCode(text string) (string, bool) {
	code := strings.ToUpper(strings.TrimSpace(text))
	bare := strings.ReplaceAll(code, "-", "")
	if len(bare) != codeSize || len(code)-len(bare) > 1 || strings.Trim(bare, codeAlphabet) != "" {
		return "", false
	}
	return bare, true
}

func hashCode(code string) string {
	sum := sha256.Sum256([]byte(strings.ReplaceAll(code, "-", "")))
	return hex.EncodeToString(sum[:])
}

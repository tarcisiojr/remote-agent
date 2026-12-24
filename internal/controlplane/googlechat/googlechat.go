// Package googlechat é o adaptador do Google Chat para a conversa pelo chat: um app com
// endereço HTTP na entrada e a API do Chat, com uma conta de serviço, na saída.
package googlechat

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/jwt"

	"remote-agents/internal/controlplane/chat"
)

const (
	serviceAccount = "serviceAccount"
	issuer         = "https://accounts.google.com"
	// sender é quem assina os pedidos do Google Chat a um app.
	sender = "chat@system.gserviceaccount.com"
	scope  = "https://www.googleapis.com/auth/chat.bot"
	// maxToken evita trabalhar num cabeçalho que não pode ser um token do Google.
	maxToken = 8 << 10
)

var (
	spaceShape   = regexp.MustCompile(`^spaces/[A-Za-z0-9_-]{1,100}$`)
	threadShape  = regexp.MustCompile(`^spaces/[A-Za-z0-9_-]{1,100}/threads/[A-Za-z0-9._-]{1,200}$`)
	messageShape = regexp.MustCompile(`^spaces/[A-Za-z0-9_-]{1,100}/messages/[A-Za-z0-9._-]{1,200}$`)
	userShape    = regexp.MustCompile(`^users/[0-9]{1,40}$`)
	// escape troca os sinais de link e menção (<url|texto>, <users/all>, [texto](url)): a
	// documentação do Chat não diz como escapá-los.
	escape = strings.NewReplacer("<", "‹", ">", "›", "](", "] (").Replace
	bold   = strings.NewReplacer("*", "", "_", " ", "~", "", "`", "")
)

// URLs são os endereços do Google.
type URLs struct{ API, Token, Certs string }

// Google são os de verdade.
var Google = URLs{API: "https://chat.googleapis.com", Token: "https://oauth2.googleapis.com/token", Certs: "https://www.googleapis.com/oauth2/v3/certs"}

// At são os endereços de um substituto do Google, para os testes; vazio, os de verdade.
func At(base string) URLs {
	if base = strings.TrimRight(base, "/"); base == "" {
		return Google
	}
	return URLs{API: base, Token: base + "/token", Certs: base + "/oauth2/v3/certs"}
}

// Provider é o Google Chat.
type Provider struct {
	urls   URLs
	client *http.Client
	keys   oidc.KeySet

	mu sync.Mutex
	// tokens renova o acesso da conta de serviço em uso; account é o hash dela.
	tokens  oauth2.TokenSource
	account [sha256.Size]byte
}

var _ chat.Provider = (*Provider)(nil)

// New cria o adaptador.
func New(urls URLs, client *http.Client) *Provider {
	return &Provider{urls: urls, client: client, keys: oidc.NewRemoteKeySet(oidc.ClientContext(context.Background(), &http.Client{Timeout: client.Timeout, CheckRedirect: client.CheckRedirect, Transport: &fewer{next: client.Transport, now: time.Now}}), urls.Certs)}
}

// ID é o nome na API.
func (*Provider) ID() string { return "google-chat" }

// Name é o nome para as pessoas.
func (*Provider) Name() string { return "Google Chat" }

// SecretNames são os segredos do app.
func (*Provider) SecretNames() []string { return []string{serviceAccount} }

// key é o que se usa do arquivo da conta de serviço. O token_uri dele é ignorado: a
// credencial só vai ao endereço do Google.
type key struct {
	Email   string `json:"client_email"`
	Private string `json:"private_key"`
}

func parseKey(raw string) (key, error) {
	var k key
	bad := &chat.Refused{Reason: "o segredo não é o arquivo JSON de uma chave de conta de serviço"}
	if err := json.Unmarshal([]byte(raw), &k); err != nil {
		return k, bad // o erro da biblioteca poderia citar o arquivo
	}
	if block, _ := pem.Decode([]byte(k.Private)); block == nil || !strings.Contains(k.Email, "@") {
		return k, bad
	}
	return k, nil
}

// token é o acesso da conta de serviço, renovado quando vence.
func (p *Provider) token(secrets chat.Secrets) (string, error) {
	raw := secrets[serviceAccount]
	sum := sha256.Sum256([]byte(raw))
	p.mu.Lock()
	if p.tokens == nil || p.account != sum {
		k, err := parseKey(raw)
		if err != nil {
			p.mu.Unlock()
			return "", err
		}
		config := &jwt.Config{Email: k.Email, PrivateKey: []byte(k.Private), Scopes: []string{scope}, TokenURL: p.urls.Token}
		// O cliente tem prazo; o contexto de um pedido não serve, porque o token dura mais.
		p.tokens, p.account = config.TokenSource(oidc.ClientContext(context.Background(), p.client)), sum
	}
	source := p.tokens
	p.mu.Unlock()
	t, err := source.Token()
	if err == nil {
		return t.AccessToken, nil
	}
	if refused, ok := errors.AsType[*oauth2.RetrieveError](err); ok && refused.Response.StatusCode < http.StatusInternalServerError && refused.Response.StatusCode != http.StatusTooManyRequests {
		return "", &chat.Refused{Reason: "o Google não aceitou a chave da conta de serviço"}
	}
	return "", chat.ErrUnavailable
}

func (p *Provider) call(ctx context.Context, secrets chat.Secrets, method, path string, body, out any) error {
	token, err := p.token(secrets)
	if err != nil {
		return err
	}
	status, err := chat.Call(ctx, p.client, method, p.urls.API+path, token, body, out)
	switch {
	case err != nil:
		return err
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return &chat.Refused{Reason: "a conta de serviço não tem acesso: confira se a API do Google Chat está ligada e o app, configurado, no projeto dela"}
	case status == http.StatusNotFound:
		return &chat.Refused{Reason: "a conversa não existe mais, ou o app saiu dela"}
	case status >= http.StatusMultipleChoices:
		return &chat.Refused{Reason: "o Google Chat não aceitou o pedido"}
	}
	return nil
}

// Probe confere a chave e se a API responde a ela.
func (p *Provider) Probe(ctx context.Context, secrets chat.Secrets) (chat.App, error) {
	k, err := parseKey(secrets[serviceAccount])
	if err != nil {
		return chat.App{}, err
	}
	var ignored struct{}
	if err := p.call(ctx, secrets, http.MethodGet, "/v1/spaces?pageSize=1", nil, &ignored); err != nil {
		return chat.App{}, err
	}
	return chat.App{ID: k.Email, Name: k.Email}, nil
}

// signed confere que o token foi emitido pelo Google para o Google Chat falar com este
// endereço, e que está no prazo. Ele não diz de que app veio: outro, apontado para cá, também
// passa. Isso não o leva a sessão nenhuma, porque a conversa e a conta são de quem as ligou.
func (p *Provider) signed(ctx context.Context, req chat.Request) bool {
	raw, ok := strings.CutPrefix(req.Header.Get("Authorization"), "Bearer ")
	if !ok || len(raw) > maxToken {
		return false
	}
	verifier := oidc.NewVerifier(issuer, p.keys, &oidc.Config{ClientID: req.Endpoint, Now: func() time.Time { return req.Now }})
	token, err := verifier.Verify(ctx, raw)
	if err != nil {
		return false
	}
	var claims struct {
		Email    string `json:"email"`
		Verified bool   `json:"email_verified"`
	}
	return token.Claims(&claims) == nil && claims.Verified && claims.Email == sender
}

type event struct {
	Type    string `json:"type"`
	Message struct {
		Name         string `json:"name"`
		Text         string `json:"text"`
		ArgumentText string `json:"argumentText"`
		Sender       struct {
			Name        string `json:"name"`
			DisplayName string `json:"displayName"`
			Type        string `json:"type"`
		} `json:"sender"`
		Thread struct {
			Name string `json:"name"`
		} `json:"thread"`
		Attachment []json.RawMessage `json:"attachment"`
	} `json:"message"`
	Space struct {
		Name            string `json:"name"`
		Type            string `json:"type"`
		SingleUserBotDM bool   `json:"singleUserBotDm"`
	} `json:"space"`
}

// Receive lê um evento de interação.
func (p *Provider) Receive(ctx context.Context, req chat.Request) (chat.Event, error) {
	if !p.signed(ctx, req) {
		return chat.Event{}, chat.ErrSignature
	}
	none := chat.Event{Reply: struct{}{}} // o Chat espera um JSON, mesmo sem nada a dizer
	var in event
	if err := json.Unmarshal(req.Body, &in); err != nil {
		return none, nil
	}
	m := in.Message
	// Só o que veio num fio do próprio espaço: cada nome vira endereço depois.
	if in.Type != "MESSAGE" || m.Sender.Type != "HUMAN" || !userShape.MatchString(m.Sender.Name) || !spaceShape.MatchString(in.Space.Name) ||
		!messageShape.MatchString(m.Name) || !strings.HasPrefix(m.Name, in.Space.Name+"/") ||
		!threadShape.MatchString(m.Thread.Name) || !strings.HasPrefix(m.Thread.Name, in.Space.Name+"/") {
		return none, nil
	}
	none.Message = &chat.Incoming{
		ID: m.Name, Account: m.Sender.Name, Name: m.Sender.DisplayName, At: chat.Address{Channel: in.Space.Name, Thread: m.Thread.Name},
		Direct:  in.Space.SingleUserBotDM || in.Space.Type == "DM",
		Mention: true, // num espaço, o Chat só entrega ao app a mensagem que o menciona
		Text:    cmp.Or(m.ArgumentText, m.Text), Files: len(m.Attachment) > 0,
	}
	return none, nil
}

// Send publica na conversa direta. Se o fio não existe mais, o Chat começa outro.
func (p *Provider) Send(ctx context.Context, secrets chat.Secrets, to chat.Address, m chat.Message) (chat.Address, error) {
	if !spaceShape.MatchString(to.Channel) || to.Thread != "" && !threadShape.MatchString(to.Thread) {
		return to, &chat.Refused{Reason: "a conversa guardada não é do Google Chat"}
	}
	body, path := map[string]any{"text": text(m)}, "/v1/"+to.Channel+"/messages"
	if to.Thread != "" {
		body["thread"] = map[string]string{"name": to.Thread}
		path += "?messageReplyOption=REPLY_MESSAGE_FALLBACK_TO_NEW_THREAD"
	}
	var out struct {
		Thread struct {
			Name string `json:"name"`
		} `json:"thread"`
	}
	if err := p.call(ctx, secrets, http.MethodPost, path, body, &out); err != nil {
		return to, err
	}
	if threadShape.MatchString(out.Thread.Name) {
		to.Thread = out.Thread.Name
	}
	if to.Thread == "" {
		return to, chat.ErrUnavailable
	}
	return to, nil
}

// text escreve o endereço por extenso: <url|texto> só vale numa das duas sintaxes do Chat, e
// qual delas se aplica depende de quando o app foi criado.
func text(m chat.Message) string {
	return m.Format(escape,
		func(s string) string { return "*" + bold.Replace(s) + "*" },
		func(l chat.Link) string { return strings.ReplaceAll(escape(l.Label), "\n", " ") + ": " + l.URL })
}

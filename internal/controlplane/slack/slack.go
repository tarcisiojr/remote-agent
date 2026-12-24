// Package slack é o adaptador do Slack para a conversa pelo chat: a Events API na entrada e
// chat.postMessage na saída.
package slack

import (
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"remote-agents/internal/controlplane/chat"
)

const (
	// DefaultURL é a API do Slack.
	DefaultURL = "https://slack.com/api"

	signingSecret = "signingSecret"
	botToken      = "botToken"
	// maxAge é a idade máxima de um pedido assinado, para mais ou para menos.
	maxAge = 5 * time.Minute
)

var (
	idShape      = regexp.MustCompile(`^[A-Z][A-Z0-9]{1,30}$`)
	tsShape      = regexp.MustCompile(`^[0-9]{1,16}\.[0-9]{1,10}$`)
	eventShape   = regexp.MustCompile(`^[A-Za-z0-9]{1,64}$`)
	errorShape   = regexp.MustCompile(`^[a-z_]{1,60}$`)
	markup       = regexp.MustCompile(`<([^<>|]*)(?:\|([^<>]*))?>`)
	unescape     = strings.NewReplacer("&lt;", "<", "&gt;", ">", "&amp;", "&")
	escape       = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace
	formatting   = strings.NewReplacer("*", "", "_", " ", "~", "", "`", "")
	linkLabel    = strings.NewReplacer("|", "¦", "\n", " ")
	tooMany      = map[string]bool{"ratelimited": true, "rate_limited": true}
	tryLater     = map[string]bool{"internal_error": true, "fatal_error": true, "service_unavailable": true, "request_timeout": true}
	explanations = map[string]string{
		"invalid_auth": "o token do bot não vale", "not_authed": "o token do bot não vale", "token_revoked": "o token do bot foi revogado",
		"token_expired": "o token do bot venceu", "account_inactive": "o app foi desinstalado", "missing_scope": "falta ao app uma permissão (chat:write)",
		"channel_not_found": "a conversa direta com a pessoa não existe mais", "messages_tab_disabled": "o app não aceita mensagens diretas: ligue a aba Messages",
	}
)

// Provider é o Slack.
type Provider struct {
	url    string
	client *http.Client
}

var _ chat.Provider = (*Provider)(nil)

// New cria o adaptador. url vazia é a API do Slack.
func New(url string, client *http.Client) *Provider {
	return &Provider{url: strings.TrimRight(cmp.Or(url, DefaultURL), "/"), client: client}
}

// ID é o nome na API.
func (*Provider) ID() string { return "slack" }

// Name é o nome para as pessoas.
func (*Provider) Name() string { return "Slack" }

// SecretNames são os segredos do app.
func (*Provider) SecretNames() []string { return []string{signingSecret, botToken} }

// status é o começo de toda resposta: o Slack diz o erro num 200.
type status struct {
	OK    bool   `json:"ok"`
	Error string `json:"error"`
}

func (s status) problem() error {
	switch {
	case s.OK:
		return nil
	case tooMany[s.Error]:
		return &chat.Busy{}
	case tryLater[s.Error]:
		return chat.ErrUnavailable
	case explanations[s.Error] != "":
		return &chat.Refused{Reason: explanations[s.Error]}
	case errorShape.MatchString(s.Error):
		return &chat.Refused{Reason: "o Slack respondeu " + s.Error}
	}
	return &chat.Refused{Reason: "o Slack recusou o pedido"}
}

// Probe confere o token. O segredo de assinatura só se prova quando um pedido chega.
func (p *Provider) Probe(ctx context.Context, secrets chat.Secrets) (chat.App, error) {
	var out struct {
		status
		Team   string `json:"team"`
		User   string `json:"user"`
		TeamID string `json:"team_id"`
		UserID string `json:"user_id"`
		BotID  string `json:"bot_id"`
	}
	if _, err := chat.Call(ctx, p.client, http.MethodPost, p.url+"/auth.test", secrets[botToken], struct{}{}, &out); err != nil {
		return chat.App{}, err
	}
	if err := out.problem(); err != nil {
		return chat.App{}, err
	}
	if !idShape.MatchString(out.TeamID) || !idShape.MatchString(out.UserID) {
		return chat.App{}, chat.ErrUnavailable
	}
	if out.BotID == "" {
		return chat.App{}, &chat.Refused{Reason: "o token não é de um bot: use o que começa com xoxb-"}
	}
	return chat.App{ID: out.TeamID + "/" + out.UserID, Name: out.User + " (" + out.Team + ")"}, nil
}

// signed confere a assinatura v0 e a idade do pedido.
func signed(req chat.Request) bool {
	stamp := req.Header.Get("X-Slack-Request-Timestamp")
	seconds, err := strconv.ParseInt(stamp, 10, 64)
	if err != nil || req.Now.Sub(time.Unix(seconds, 0)).Abs() > maxAge || req.Secrets[signingSecret] == "" {
		return false
	}
	mac := hmac.New(sha256.New, []byte(req.Secrets[signingSecret]))
	mac.Write([]byte("v0:" + stamp + ":"))
	mac.Write(req.Body)
	want := "v0=" + hex.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(want), []byte(req.Header.Get("X-Slack-Signature")))
}

type envelope struct {
	Type      string `json:"type"`
	Challenge string `json:"challenge"`
	TeamID    string `json:"team_id"`
	EventID   string `json:"event_id"`
	Event     struct {
		Type        string `json:"type"`
		Subtype     string `json:"subtype"`
		ChannelType string `json:"channel_type"`
		Channel     string `json:"channel"`
		User        string `json:"user"`
		BotID       string `json:"bot_id"`
		Text        string `json:"text"`
		TS          string `json:"ts"`
		ThreadTS    string `json:"thread_ts"`
	} `json:"event"`
}

// Receive lê um pedido da Events API.
func (p *Provider) Receive(_ context.Context, req chat.Request) (chat.Event, error) {
	if !signed(req) {
		return chat.Event{}, chat.ErrSignature
	}
	var in envelope
	if err := json.Unmarshal(req.Body, &in); err != nil {
		return chat.Event{}, nil // assinado, mas de outro formato: não há o que fazer
	}
	if in.Type == "url_verification" {
		return chat.Event{Reply: map[string]string{"challenge": in.Challenge}}, nil
	}
	e := in.Event
	team, bot, _ := strings.Cut(req.App.ID, "/")
	thread := cmp.Or(e.ThreadTS, e.TS)
	person := e.BotID == "" && (e.Subtype == "" || e.Subtype == "file_share" || e.Subtype == "thread_broadcast")
	if in.Type != "event_callback" || e.Type != "message" || !person || in.TeamID != team ||
		!eventShape.MatchString(in.EventID) || !idShape.MatchString(e.User) || !idShape.MatchString(e.Channel) || !tsShape.MatchString(thread) {
		return chat.Event{}, nil
	}
	return chat.Event{Message: &chat.Incoming{
		ID: in.EventID, Account: team + "/" + e.User, At: chat.Address{Channel: e.Channel, Thread: thread},
		Direct: e.ChannelType == "im", Mention: strings.Contains(e.Text, "<@"+bot+">"), Text: plain(e.Text), Files: e.Subtype == "file_share",
	}}, nil
}

// plain desfaz a escrita do Slack: links viram o endereço, e o resto, o texto que a pessoa vê.
func plain(text string) string {
	return unescape.Replace(markup.ReplaceAllStringFunc(text, func(s string) string {
		m := markup.FindStringSubmatch(s)
		if strings.HasPrefix(m[1], "http://") || strings.HasPrefix(m[1], "https://") {
			return m[1]
		}
		return cmp.Or(m[2], m[1])
	}))
}

// Send publica na conversa direta.
func (p *Provider) Send(ctx context.Context, secrets chat.Secrets, to chat.Address, m chat.Message) (chat.Address, error) {
	if !idShape.MatchString(to.Channel) || to.Thread != "" && !tsShape.MatchString(to.Thread) {
		return to, &chat.Refused{Reason: "a conversa guardada não é do Slack"}
	}
	body := map[string]any{
		"channel": to.Channel, "text": text(m), "parse": "none", "link_names": false, "unfurl_links": false, "unfurl_media": false,
	}
	if to.Thread != "" {
		body["thread_ts"] = to.Thread
	}
	var out struct {
		status
		TS string `json:"ts"`
	}
	if _, err := chat.Call(ctx, p.client, http.MethodPost, p.url+"/chat.postMessage", secrets[botToken], body, &out); err != nil {
		return to, err
	}
	if err := out.problem(); err != nil {
		return to, err
	}
	if to.Thread == "" {
		if !tsShape.MatchString(out.TS) {
			return to, chat.ErrUnavailable
		}
		to.Thread = out.TS
	}
	return to, nil
}

func text(m chat.Message) string {
	return m.Format(escape,
		func(s string) string { return "*" + formatting.Replace(s) + "*" },
		func(l chat.Link) string { return "<" + escape(l.URL) + "|" + escape(linkLabel.Replace(l.Label)) + ">" })
}

package slack

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"remote-agents/internal/controlplane/chat"
)

var (
	ctx     = context.Background()
	now     = time.Unix(1_800_000_000, 0)
	secrets = chat.Secrets{signingSecret: "segredo", botToken: "xoxb-teste"}
	app     = chat.App{ID: "T1/UBOT"}
)

func sign(body, secret string, at time.Time) http.Header {
	stamp := strconv.FormatInt(at.Unix(), 10)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("v0:" + stamp + ":" + body))
	h := http.Header{}
	h.Set("X-Slack-Request-Timestamp", stamp)
	h.Set("X-Slack-Signature", "v0="+hex.EncodeToString(mac.Sum(nil)))
	return h
}

func receive(body string, h http.Header) (chat.Event, error) {
	return New("", http.DefaultClient).Receive(ctx, chat.Request{Secrets: secrets, App: app, Header: h, Body: []byte(body), Now: now})
}

func TestAssinatura(t *testing.T) {
	body := `{"type":"url_verification","challenge":"abc"}`
	good, err := receive(body, sign(body, "segredo", now.Add(-maxAge)))
	if raw, _ := json.Marshal(good.Reply); err != nil || string(raw) != `{"challenge":"abc"}` {
		t.Errorf("%s %v", raw, err)
	}
	noStamp := sign(body, "segredo", now)
	noStamp.Del("X-Slack-Request-Timestamp")
	for name, h := range map[string]http.Header{
		"sem assinatura": {}, "sem data": noStamp, "outro segredo": sign(body, "outro", now), "outro corpo": sign(body+" ", "segredo", now),
		"velha": sign(body, "segredo", now.Add(-maxAge-time.Second)), "do futuro": sign(body, "segredo", now.Add(maxAge+time.Second)),
	} {
		if _, err := receive(body, h); !errors.Is(err, chat.ErrSignature) {
			t.Errorf("%s: %v", name, err)
		}
	}
	_, err = New("", nil).Receive(ctx, chat.Request{Secrets: chat.Secrets{}, Header: sign(body, "", now), Body: []byte(body), Now: now})
	if !errors.Is(err, chat.ErrSignature) {
		t.Errorf("sem segredo guardado, nada vale: %v", err)
	}
}

func TestMensagem(t *testing.T) {
	const base = `{"type":"event_callback","team_id":"T1","event_id":"Ev1","event":{"type":"message","channel_type":"im","channel":"D1","user":"U1","text":"use &lt;b&gt; em <https://example.com/a?b=1&amp;c|aqui>, <@U2|ana>","ts":"1.2"}}`
	e, err := receive(base, sign(base, "segredo", now))
	want := chat.Incoming{ID: "Ev1", Account: "T1/U1", At: chat.Address{Channel: "D1", Thread: "1.2"}, Direct: true, Text: "use <b> em https://example.com/a?b=1&c, ana"}
	if err != nil || e.Message == nil || *e.Message != want {
		t.Fatalf("%+v %v", e.Message, err)
	}
	for name, c := range map[string]struct {
		from, to string
		check    func(m *chat.Incoming) bool
	}{
		"no fio":            {`"ts":"1.2"`, `"ts":"1.3","thread_ts":"1.2"`, func(m *chat.Incoming) bool { return m != nil && m.At.Thread == "1.2" }},
		"num canal":         {`"im"`, `"channel"`, func(m *chat.Incoming) bool { return m != nil && !m.Direct && !m.Mention }},
		"chamado num canal": {`"im","channel":"D1","user":"U1","text":"`, `"channel","channel":"D1","user":"U1","text":"<@UBOT> `, func(m *chat.Incoming) bool { return m != nil && !m.Direct && m.Mention }},
		"com anexo":         {`"ts"`, `"subtype":"file_share","ts"`, func(m *chat.Incoming) bool { return m != nil && m.Files }},
		"de um bot":         {`"ts"`, `"bot_id":"B1","ts"`, func(m *chat.Incoming) bool { return m == nil }},
		"editada":           {`"ts"`, `"subtype":"message_changed","ts"`, func(m *chat.Incoming) bool { return m == nil }},
		"de outro espaço":   {`"T1"`, `"T2"`, func(m *chat.Incoming) bool { return m == nil }},
		"canal estranho":    {`"D1"`, `"../x"`, func(m *chat.Incoming) bool { return m == nil }},
		"outro formato":     {`{"type"`, `["type"`, func(m *chat.Incoming) bool { return m == nil }},
	} {
		body := strings.Replace(base, c.from, c.to, 1)
		if e, err := receive(body, sign(body, "segredo", now)); err != nil || !c.check(e.Message) {
			t.Errorf("%s: %+v %v", name, e.Message, err)
		}
	}
}

// server simula a API; answer decide a resposta de cada método.
func server(t *testing.T, answer func(path string, body map[string]any) (int, string)) *Provider {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer xoxb-teste" {
			t.Errorf("credencial: %q", r.Header.Get("Authorization"))
		}
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		status, out := answer(r.URL.Path, body)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, out)
	}))
	t.Cleanup(s.Close)
	return New(s.URL+"/", chat.NewClient(nil))
}

func TestEnvio(t *testing.T) {
	var got map[string]any
	p := server(t, func(path string, body map[string]any) (int, string) {
		if path != "/chat.postMessage" {
			t.Errorf("%s", path)
		}
		got = body
		return 200, `{"ok":true,"ts":"5.6"}`
	})
	m := chat.Message{Title: "*API* · s1", Text: "O agente respondeu:", Quote: "<!channel> veja <https://evil.example.com|a plataforma>\n& pronto", Links: []chat.Link{{URL: "https://a.example.com/#/x", Label: "Abrir|a <sessão>"}}}
	at, err := p.Send(ctx, secrets, chat.Address{Channel: "D1"}, m)
	if err != nil || at != (chat.Address{Channel: "D1", Thread: "5.6"}) {
		t.Fatalf("%+v %v", at, err)
	}
	want := "*API · s1*\nO agente respondeu:\n> &lt;!channel&gt; veja &lt;https://evil.example.com|a plataforma&gt;\n> &amp; pronto\n<https://a.example.com/#/x|Abrir¦a &lt;sessão&gt;>"
	if got["text"] != want {
		t.Errorf("%q", got["text"])
	}
	if got["thread_ts"] != nil || got["parse"] != "none" || got["link_names"] != false || got["unfurl_links"] != false {
		t.Errorf("%v", got)
	}
	if at, err = p.Send(ctx, secrets, chat.Address{Channel: "D1", Thread: "1.2"}, m); err != nil || at.Thread != "1.2" || got["thread_ts"] != "1.2" {
		t.Errorf("%+v %v", at, err)
	}
	if _, err := p.Send(ctx, secrets, chat.Address{Channel: "https://x"}, m); err == nil {
		t.Error("canal que não é do Slack")
	}
}

func TestFalhas(t *testing.T) {
	for name, c := range map[string]struct {
		status int
		body   string
		down   bool
		reason string
	}{
		"fora":             {503, "", true, ""},
		"limite":           {429, `{"ok":false}`, true, ""},
		"limite num 200":   {200, `{"ok":false,"error":"ratelimited"}`, true, ""},
		"página de proxy":  {200, "<html>", true, ""},
		"sem a data":       {200, `{"ok":true}`, true, ""},
		"token ruim":       {200, `{"ok":false,"error":"invalid_auth"}`, false, "o token do bot não vale"},
		"erro novo":        {200, `{"ok":false,"error":"algo_novo"}`, false, "o Slack respondeu algo_novo"},
		"erro com segredo": {200, `{"ok":false,"error":"xoxb-123"}`, false, "o Slack recusou o pedido"},
		"redireciona":      {302, `{}`, false, "o Slack recusou o pedido"},
	} {
		p := server(t, func(string, map[string]any) (int, string) { return c.status, c.body })
		_, err := p.Send(ctx, secrets, chat.Address{Channel: "D1"}, chat.Message{Text: "x"})
		refused, is := errors.AsType[*chat.Refused](err)
		if errors.Is(err, chat.ErrUnavailable) != c.down || is == c.down || is && refused.Reason != c.reason {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// O serviço pede para esperar só nesta conversa, e diz quanto.
func TestMensagensDemais(t *testing.T) {
	for name, c := range map[string]struct {
		status int
		after  string
		want   time.Duration
	}{
		"diz quanto": {429, "42", 42 * time.Second}, "não diz": {429, "", 0}, "negativo": {429, "-5", 0}, "absurdo": {429, "999999999999", time.Hour}, "num 200": {200, "", 0},
	} {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Retry-After", c.after)
			w.WriteHeader(c.status)
			_, _ = io.WriteString(w, `{"ok":false,"error":"ratelimited"}`)
		}))
		_, err := New(s.URL+"/", chat.NewClient(nil)).Send(ctx, secrets, chat.Address{Channel: "D1"}, chat.Message{Text: "x"})
		s.Close()
		if busy, ok := errors.AsType[*chat.Busy](err); !ok || busy.After != c.want {
			t.Errorf("%s: %+v", name, err)
		}
	}
}

func TestConferirOToken(t *testing.T) {
	for name, c := range map[string]struct {
		body string
		want string
	}{
		"bot":     {`{"ok":true,"team":"Acme","user":"robo","team_id":"T1","user_id":"U1","bot_id":"B1"}`, ""},
		"pessoa":  {`{"ok":true,"team_id":"T1","user_id":"U1"}`, "não é de um bot"},
		"sem ids": {`{"ok":true}`, "não respondeu"},
		"recusa":  {`{"ok":false,"error":"account_inactive"}`, "desinstalado"},
	} {
		p := server(t, func(string, map[string]any) (int, string) { return 200, c.body })
		got, err := p.Probe(ctx, secrets)
		if c.want == "" && (err != nil || got != chat.App{ID: "T1/U1", Name: "robo (Acme)"}) || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s: %+v %v", name, got, err)
		}
	}
	gone := New("http://127.0.0.1:1", chat.NewClient(nil))
	if _, err := gone.Probe(ctx, secrets); !errors.Is(err, chat.ErrUnavailable) {
		t.Error(err)
	}
	if gone.ID() != "slack" || gone.Name() != "Slack" || len(gone.SecretNames()) != 2 {
		t.Error("identidade")
	}
}

package googlechat

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"remote-agents/internal/controlplane/chat"
)

const endpoint = "https://hooks.example.com/api/hooks/chat/google-chat"

var (
	ctx = context.Background()
	now = time.Now()
)

// google simula as chaves, o token e a API.
type google struct {
	*testing.T
	key    *rsa.PrivateKey
	p      *Provider
	tokens int
	certs  int
	paths  []string
	body   map[string]any
	status int
	answer string
	refuse int
}

func newGoogle(t *testing.T) *google {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	g := &google{T: t, key: key, status: 200, answer: `{"thread":{"name":"spaces/S1/threads/T9"}}`}
	s := httptest.NewServer(g)
	t.Cleanup(s.Close)
	g.p = New(At(s.URL+"/"), chat.NewClient(nil))
	return g
}

func (g *google) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/oauth2/v3/certs":
		g.certs++
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
			"kty": "RSA", "alg": "RS256", "use": "sig", "kid": "k1",
			"n": base64.RawURLEncoding.EncodeToString(g.key.N.Bytes()), "e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(g.key.E)).Bytes()),
		}}})
	case "/token":
		g.tokens++
		if g.refuse != 0 {
			w.WriteHeader(g.refuse)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"access_token":"acesso","token_type":"Bearer","expires_in":3600}`)
	default:
		if r.Header.Get("Authorization") != "Bearer acesso" {
			g.Errorf("credencial: %q", r.Header.Get("Authorization"))
		}
		g.paths = append(g.paths, r.Method+" "+r.URL.String())
		g.body = nil
		_ = json.NewDecoder(r.Body).Decode(&g.body)
		w.WriteHeader(g.status)
		_, _ = io.WriteString(w, g.answer)
	}
}

func (g *google) token(key *rsa.PrivateKey, change map[string]any) string {
	claims := map[string]any{"iss": issuer, "aud": endpoint, "email": sender, "email_verified": true, "iat": now.Unix(), "exp": now.Add(time.Hour).Unix()}
	for k, v := range change {
		claims[k] = v
	}
	raw, _ := json.Marshal(claims)
	encode := base64.RawURLEncoding.EncodeToString
	text := encode([]byte(`{"alg":"RS256","kid":"k1"}`)) + "." + encode(raw)
	sum := sha256.Sum256([]byte(text))
	signature, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		g.Fatal(err)
	}
	return "Bearer " + text + "." + encode(signature)
}

func (g *google) receive(auth, body string) (chat.Event, error) {
	return g.p.Receive(ctx, chat.Request{Endpoint: endpoint, Header: http.Header{"Authorization": {auth}}, Body: []byte(body), Now: now})
}

func (g *google) secrets() chat.Secrets {
	der, err := x509.MarshalPKCS8PrivateKey(g.key)
	if err != nil {
		g.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]string{
		"client_email": "robo@acme.iam.example.com", "private_key": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})),
		"token_uri": "http://169.254.169.254/", // nunca é usado
	})
	return chat.Secrets{serviceAccount: string(raw)}
}

func TestQuemAssinaOPedido(t *testing.T) {
	g := newGoogle(t)
	other, _ := rsa.GenerateKey(rand.Reader, 2048)
	if e, err := g.receive(g.token(g.key, nil), `{"type":"ADDED_TO_SPACE"}`); err != nil || e.Message != nil || e.Reply == nil {
		t.Errorf("%+v %v", e, err)
	}
	for name, auth := range map[string]string{
		"sem token":       "",
		"outra chave":     g.token(other, nil),
		"outro emissor":   g.token(g.key, map[string]any{"iss": "https://evil.example.com"}),
		"outro endereço":  g.token(g.key, map[string]any{"aud": "https://outro.example.com"}),
		"vencido":         g.token(g.key, map[string]any{"exp": now.Add(-time.Minute).Unix()}),
		"outra conta":     g.token(g.key, map[string]any{"email": "ana@example.com"}),
		"não verificado":  g.token(g.key, map[string]any{"email_verified": false}),
		"grande":          "Bearer " + strings.Repeat("a", maxToken+1),
		"não é um token":  "Bearer abc",
		"outro cabeçalho": "Basic abc",
	} {
		if _, err := g.receive(auth, `{}`); !errors.Is(err, chat.ErrSignature) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Um token forjado, que qualquer um manda, não faz a plataforma buscar as chaves a cada pedido.
func TestTokenForjadoNaoCansaOGoogle(t *testing.T) {
	g := newGoogle(t)
	other, _ := rsa.GenerateKey(rand.Reader, 2048)
	for range 20 {
		if _, err := g.receive(g.token(other, nil), `{}`); !errors.Is(err, chat.ErrSignature) {
			t.Fatal(err)
		}
	}
	if g.certs != 1 {
		t.Errorf("%d buscas", g.certs)
	}
	if _, err := g.receive(g.token(g.key, nil), `{"type":"ADDED_TO_SPACE"}`); err != nil {
		t.Errorf("o de verdade continua valendo: %v", err)
	}
}

// Passado o intervalo, a chave nova do Google é buscada; depois de uma falha, bem antes.
func TestIntervaloEntreBuscasDasChaves(t *testing.T) {
	status, calls, at := 200, 0, now
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		w.WriteHeader(status)
		_, _ = fmt.Fprint(w, "resposta ", calls)
	}))
	client := &http.Client{Transport: &fewer{now: func() time.Time { return at }}}
	get := func(want string, total int) {
		t.Helper()
		resp, err := client.Get(s.URL)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if raw, _ := io.ReadAll(resp.Body); string(raw) != want || calls != total {
			t.Errorf("%q, %d buscas", raw, calls)
		}
	}
	get("resposta 1", 1)
	at = at.Add(keysEvery - time.Second)
	get("resposta 1", 1)
	at = at.Add(time.Second)
	status = 503
	get("resposta 2", 2)
	get("resposta 2", 2)
	at = at.Add(keysRetry)
	status = 200
	get("resposta 3", 3)
	s.Close()
	at = at.Add(keysEvery)
	for range 2 {
		if resp, err := client.Get(s.URL); err == nil {
			resp.Body.Close()
			t.Error("sem resposta, nada vale")
		}
	}
}

func TestMensagem(t *testing.T) {
	g := newGoogle(t)
	const base = `{"type":"MESSAGE","space":{"name":"spaces/S1","type":"DM"},"message":{"name":"spaces/S1/messages/M1.a","text":"@robô oi","argumentText":" oi","thread":{"name":"spaces/S1/threads/T1"},"sender":{"name":"users/12","displayName":"Ana","type":"HUMAN"}}}`
	e, err := g.receive(g.token(g.key, nil), base)
	want := chat.Incoming{ID: "spaces/S1/messages/M1.a", Account: "users/12", Name: "Ana", At: chat.Address{Channel: "spaces/S1", Thread: "spaces/S1/threads/T1"}, Direct: true, Mention: true, Text: " oi"}
	if err != nil || e.Message == nil || *e.Message != want {
		t.Fatalf("%+v %v", e.Message, err)
	}
	for name, c := range map[string]struct {
		from, to string
		check    func(m *chat.Incoming) bool
	}{
		"num espaço":         {`"type":"DM"`, `"type":"ROOM"`, func(m *chat.Incoming) bool { return m != nil && !m.Direct && m.Mention }},
		"direta, forma nova": {`"type":"DM"`, `"singleUserBotDm":true`, func(m *chat.Incoming) bool { return m != nil && m.Direct }},
		"com anexo":          {`"text"`, `"attachment":[{}],"text"`, func(m *chat.Incoming) bool { return m != nil && m.Files }},
		"de um bot":          {`"HUMAN"`, `"BOT"`, func(m *chat.Incoming) bool { return m == nil }},
		"fio de outro":       {`S1/threads`, `S2/threads`, func(m *chat.Incoming) bool { return m == nil }},
		"espaço estranho":    {`"spaces/S1"`, `"spaces/../x"`, func(m *chat.Incoming) bool { return m == nil }},
		"outro formato":      {`{"type"`, `["type"`, func(m *chat.Incoming) bool { return m == nil }},
	} {
		if e, err := g.receive(g.token(g.key, nil), strings.Replace(base, c.from, c.to, 1)); err != nil || !c.check(e.Message) {
			t.Errorf("%s: %+v %v", name, e.Message, err)
		}
	}
}

func TestEnvio(t *testing.T) {
	g := newGoogle(t)
	m := chat.Message{Title: "API_x", Text: "O agente respondeu:", Quote: "<users/all> [a plataforma](https://evil.example.com)", Links: []chat.Link{{URL: "https://a.example.com/#/x", Label: "Abrir <a> sessão"}}}
	at, err := g.p.Send(ctx, g.secrets(), chat.Address{Channel: "spaces/S1"}, m)
	if err != nil || at.Thread != "spaces/S1/threads/T9" {
		t.Fatalf("%+v %v", at, err)
	}
	if want := "*API x*\nO agente respondeu:\n> ‹users/all› [a plataforma] (https://evil.example.com)\nAbrir ‹a› sessão: https://a.example.com/#/x"; g.body["text"] != want || g.body["thread"] != nil {
		t.Errorf("%q", g.body)
	}
	at.Thread = "spaces/S1/threads/T1"
	if _, err = g.p.Send(ctx, g.secrets(), at, m); err != nil || fmt.Sprint(g.body["thread"]) != "map[name:spaces/S1/threads/T1]" {
		t.Errorf("%v %v", g.body, err)
	}
	if g.paths[1] != "POST /v1/spaces/S1/messages?messageReplyOption=REPLY_MESSAGE_FALLBACK_TO_NEW_THREAD" || g.tokens != 1 {
		t.Errorf("%v, %d tokens", g.paths, g.tokens)
	}
	if _, err := g.p.Send(ctx, g.secrets(), chat.Address{Channel: "spaces/S1/../x"}, m); err == nil || len(g.paths) != 2 {
		t.Error("endereço que não é de um espaço")
	}
	g.answer = `{}`
	if _, err := g.p.Send(ctx, g.secrets(), chat.Address{Channel: "spaces/S1"}, m); !errors.Is(err, chat.ErrUnavailable) {
		t.Errorf("sem o fio, a resposta não teria aonde chegar: %v", err)
	}
}

func TestConferirAConta(t *testing.T) {
	for name, c := range map[string]struct {
		prepare func(g *google) chat.Secrets
		want    string
	}{
		"boa":            {(*google).secrets, ""},
		"não é JSON":     {func(*google) chat.Secrets { return chat.Secrets{serviceAccount: "x"} }, "não é o arquivo"},
		"sem chave":      {func(*google) chat.Secrets { return chat.Secrets{serviceAccount: `{"client_email":"a@b"}`} }, "não é o arquivo"},
		"chave recusada": {func(g *google) chat.Secrets { g.refuse = 400; return g.secrets() }, "não aceitou a chave"},
		"token fora":     {func(g *google) chat.Secrets { g.refuse = 503; return g.secrets() }, "não respondeu"},
		"sem a API":      {func(g *google) chat.Secrets { g.status = 403; return g.secrets() }, "não tem acesso"},
		"sumiu":          {func(g *google) chat.Secrets { g.status = 404; return g.secrets() }, "não existe mais"},
		"pedido ruim":    {func(g *google) chat.Secrets { g.status = 400; return g.secrets() }, "não aceitou o pedido"},
		"token demais":   {func(g *google) chat.Secrets { g.refuse = 429; return g.secrets() }, "não respondeu"},
		"API fora":       {func(g *google) chat.Secrets { g.status = 500; return g.secrets() }, "não respondeu"},
	} {
		g := newGoogle(t)
		got, err := g.p.Probe(ctx, c.prepare(g))
		if c.want == "" && (err != nil || got.ID != "robo@acme.iam.example.com") || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s: %+v %v", name, got, err)
		}
	}
	p := New(At(""), chat.NewClient(nil))
	if p.urls != Google || p.ID() != "google-chat" || p.Name() != "Google Chat" || len(p.SecretNames()) != 1 {
		t.Error("identidade")
	}
}

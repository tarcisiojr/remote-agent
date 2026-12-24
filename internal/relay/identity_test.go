package relay

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"remote-agents/internal/agenttoken"
	"remote-agents/internal/protocol"
)

// accessRelay é um Relay com relógio controlado e um control plane de mentira.
type accessRelay struct {
	srv *Server
	ts  *httptest.Server

	mu     sync.Mutex
	now    time.Time
	issued string   // o que veio na última pergunta sobre o token do ambiente
	boot   int      // resposta sobre o token do ambiente
	renews []string // sandbox e corpo de cada renovação que chegou
}

func (a *accessRelay) clock() time.Time {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.now
}

func (a *accessRelay) advance(d time.Duration) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.now = a.now.Add(d)
}

func newAccessRelay(t *testing.T, keys agenttoken.Keys) *accessRelay {
	t.Helper()
	// Os tokens vencem em segundos inteiros: o meio do segundo deixa a conta exata.
	a := &accessRelay{now: time.Now().Truncate(time.Second).Add(500 * time.Millisecond), boot: http.StatusNoContent}
	platform := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		a.mu.Lock()
		defer a.mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer interno" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case protocol.PlatformBootPath:
			a.issued = r.URL.Query().Get(protocol.BootIssuedParam)
			w.WriteHeader(a.boot)
		case protocol.PlatformRenewPath:
			a.renews = append(a.renews, r.Header.Get(protocol.SandboxHeader)+" "+string(body))
			_, _ = io.WriteString(w, "renovado")
		default:
			_, _ = io.WriteString(w, "ok")
		}
	}))
	t.Cleanup(platform.Close)
	srv, err := NewServer(Config{AgentKeys: keys, APIToken: "interno", PlatformURL: platform.URL, Now: a.clock}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	a.srv, a.ts = srv, httptest.NewServer(srv.Handler())
	t.Cleanup(a.ts.Close)
	return a
}

func (a *accessRelay) issue(t *testing.T, keys agenttoken.Keys, kind agenttoken.Kind, id string, ttl time.Duration) string {
	t.Helper()
	token, err := keys.Issue(kind, id, ttl, a.clock())
	if err != nil {
		t.Fatal(err)
	}
	return token
}

// status é a resposta às ferramentas e ao git com este token.
func (a *accessRelay) status(t *testing.T, token string) (tools, git int) {
	t.Helper()
	tools, _ = callPlatform(t, a.ts, token)
	req, _ := http.NewRequest(http.MethodGet, a.ts.URL+protocol.AgentGitPath+"github.com/a/b.git/info/refs", nil)
	req.SetBasicAuth("sandbox", token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return tools, resp.StatusCode
}

func (a *accessRelay) connect(t *testing.T, token, id string) *websocket.Conn {
	t.Helper()
	conn, _, err := websocket.Dial(testCtx(t), wsURL(a.ts, "/v1/agent/connect"), authHeader(token))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.CloseNow() })
	if err := wsjson.Write(testCtx(t), conn, protocol.NewHello(id, "teste")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return a.srv.Hub().Has(id) })
	go func() { // responde aos pings
		for {
			if _, _, err := conn.Read(context.Background()); err != nil {
				return
			}
		}
	}()
	return conn
}

func (a *accessRelay) revoke(t *testing.T, id, body string) int {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, a.ts.URL+"/v1/sandboxes/"+id+"/revoke", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer interno")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func (a *accessRelay) renew(t *testing.T, body string) int {
	t.Helper()
	resp, err := http.Post(a.ts.URL+protocol.AgentRenewPath, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

var oneKey = agenttoken.Keys{Current: testKey}

func TestRevogarFechaTudoERecusaOsTokensDeAntes(t *testing.T) {
	a := newAccessRelay(t, oneKey)
	token, other := a.issue(t, oneKey, agenttoken.Access, "sbx-a", time.Hour), a.issue(t, oneKey, agenttoken.Access, "sbx-b", time.Hour)
	a.connect(t, token, "sbx-a")
	a.connect(t, other, "sbx-b")
	if tools, git := a.status(t, token); tools != http.StatusOK || git != http.StatusOK {
		t.Fatalf("antes: %d %d", tools, git)
	}
	if got := a.revoke(t, "sbx-a", fmt.Sprintf(`{"before":%d}`, a.clock().UnixMilli())); got != http.StatusNoContent {
		t.Fatalf("revogar: %d", got)
	}
	waitFor(t, func() bool { return !a.srv.Hub().Has("sbx-a") })
	if tools, git := a.status(t, token); tools != http.StatusUnauthorized || git != http.StatusUnauthorized {
		t.Errorf("depois: ferramentas %d, git %d", tools, git)
	}
	if _, _, err := websocket.Dial(testCtx(t), wsURL(a.ts, "/v1/agent/connect"), authHeader(token)); err == nil {
		t.Error("não pode reconectar")
	}
	if tools, _ := a.status(t, other); tools != http.StatusOK || !a.srv.Hub().Has("sbx-b") {
		t.Error("a outra sandbox não tem nada com isso")
	}
	// Retomada, ela recebe um token emitido depois.
	a.advance(time.Second)
	if tools, _ := a.status(t, a.issue(t, oneKey, agenttoken.Access, "sbx-a", time.Hour)); tools != http.StatusOK {
		t.Errorf("token novo: %d", tools)
	}
	// Uma revogação atrasada não desfaz a mais recente.
	_ = a.revoke(t, "sbx-a", `{"before":1}`)
	if tools, _ := a.status(t, token); tools != http.StatusUnauthorized {
		t.Error("a revogação foi desfeita")
	}
	for id, body := range map[string]string{"sbx-a": `{}`, "sbx-b": `{`, "Sbx_A": `{"before":5}`} {
		if got := a.revoke(t, id, body); got != http.StatusBadRequest {
			t.Errorf("%s %s: %d", id, body, got)
		}
	}
}

// Com reserva, o mesmo corte chega de novo a cada renovação da vez, e a sandbox já pode ter
// voltado com um token novo.
func TestCorteRepetidoNaoDerrubaDeNovo(t *testing.T) {
	a := newAccessRelay(t, oneKey)
	cut := a.clock()
	a.srv.Revoke("sbx-a", cut)
	a.advance(time.Second)
	a.connect(t, a.issue(t, oneKey, agenttoken.Access, "sbx-a", time.Hour), "sbx-a")
	agent, err := a.srv.Hub().agent("sbx-a")
	if err != nil {
		t.Fatal(err)
	}
	a.srv.Revoke("sbx-a", cut)
	if err := agent.conn.Write(testCtx(t), websocket.MessageText, []byte("{}")); err != nil {
		t.Errorf("o corte repetido derrubou a sandbox retomada: %v", err)
	}
	a.srv.Revoke("sbx-a", a.clock())
	waitFor(t, func() bool { return !a.srv.Hub().Has("sbx-a") })
}

func TestRevogacoesVelhasSaemDaMemoria(t *testing.T) {
	var v revocations
	now := time.Now()
	v.add("sbx-a", now, now)
	v.add("sbx-b", now.Add(48*time.Hour), now.Add(48*time.Hour))
	if len(v.before) != 1 {
		t.Errorf("guardadas: %v", v.before)
	}
}

func TestTokenDoAmbienteDependeDoControlPlane(t *testing.T) {
	a := newAccessRelay(t, oneKey)
	boot := a.issue(t, oneKey, agenttoken.Boot, "sbx-a", 30*24*time.Hour)
	for status, want := range map[int]int{
		http.StatusNoContent: http.StatusOK, http.StatusForbidden: http.StatusUnauthorized,
		http.StatusNotFound: http.StatusOK, http.StatusInternalServerError: http.StatusUnauthorized,
	} {
		a.mu.Lock()
		a.boot = status
		a.mu.Unlock()
		if tools, git := a.status(t, boot); tools != want || git != want {
			t.Errorf("resposta %d: %d %d", status, tools, git)
		}
	}
	a.mu.Lock()
	if claims, _ := oneKey.Verify(boot, a.now); a.issued != strconv.FormatInt(claims.IssuedAt.UnixMilli(), 10) {
		t.Errorf("o control plane precisa saber de quando ele é: %q", a.issued)
	}
	a.mu.Unlock()
	// Uma conexão aberta com ele não tem prazo: o agentd antigo não renova.
	a.mu.Lock()
	a.boot = http.StatusNoContent
	a.mu.Unlock()
	a.connect(t, a.issue(t, oneKey, agenttoken.Boot, "sbx-a", 10*time.Millisecond), "sbx-a")
	time.Sleep(50 * time.Millisecond)
	if !a.srv.Hub().Has("sbx-a") {
		t.Error("a conexão do agentd antigo deveria continuar")
	}
	down := newAccessRelay(t, oneKey)
	down.srv.boot = down.srv.bootChecker("http://127.0.0.1:1")
	if tools, _ := down.status(t, boot); tools != http.StatusUnauthorized {
		t.Errorf("sem control plane não dá para saber: %d", tools)
	}
	down.srv.boot = down.srv.bootChecker("://")
	if tools, _ := down.status(t, boot); tools != http.StatusUnauthorized {
		t.Errorf("endereço inválido: %d", tools)
	}
}

func TestConexaoDuraEnquantoOTokenERenovado(t *testing.T) {
	a := newAccessRelay(t, oneKey)
	short := func() string { // vence em meio segundo, contando a tolerância
		token, _ := oneKey.Issue(agenttoken.Access, "sbx-a", time.Second, a.clock().Add(-agenttoken.Leeway-500*time.Millisecond))
		return token
	}
	a.connect(t, short(), "sbx-a")
	waitFor(t, func() bool { return !a.srv.Hub().Has("sbx-a") })

	conn := a.connect(t, short(), "sbx-a")
	for _, token := range []string{
		"inventado", a.issue(t, oneKey, agenttoken.Access, "sbx-b", time.Hour), a.issue(t, oneKey, agenttoken.Boot, "sbx-a", time.Hour),
	} {
		_ = wsjson.Write(testCtx(t), conn, protocol.NewToken(token))
	}
	waitFor(t, func() bool { return !a.srv.Hub().Has("sbx-a") })

	conn = a.connect(t, short(), "sbx-a")
	_ = wsjson.Write(testCtx(t), conn, protocol.NewToken(short()))
	_ = wsjson.Write(testCtx(t), conn, protocol.NewToken(a.issue(t, oneKey, agenttoken.Access, "sbx-a", time.Hour)))
	time.Sleep(700 * time.Millisecond)
	if !a.srv.Hub().Has("sbx-a") {
		t.Error("renovada, a conexão continua")
	}
}

func TestRenovacaoPassaPeloRelay(t *testing.T) {
	next := agenttoken.Keys{Current: []byte(strings.Repeat("n", 32))}
	a := newAccessRelay(t, oneKey)
	real, _ := oneKey.NewCredential("sbx-a", 3)
	outdated, _ := next.NewCredential("sbx-a", 2) // de uma chave que não é mais aceita
	body := func(c string) string {
		data, _ := json.Marshal(protocol.RenewRequest{Credential: c})
		return string(data)
	}
	if got := a.renew(t, body(real)); got != http.StatusOK || a.renews[0] != "sbx-a "+body(real) {
		t.Fatalf("%d %v", got, a.renews)
	}
	// A inventada tem limite próprio: não gasta as tentativas da sandbox.
	limited := 0
	for range 30 {
		if a.renew(t, body(outdated)) == http.StatusTooManyRequests {
			limited++
		}
	}
	if limited != 30-renewBurst {
		t.Errorf("recusas: %d", limited)
	}
	if got := a.renew(t, body(real)); got != http.StatusOK {
		t.Errorf("a verdadeira: %d", got)
	}
	for range renewBurst {
		_ = a.renew(t, body(real))
	}
	if got := a.renew(t, body(real)); got != http.StatusTooManyRequests {
		t.Errorf("em laço: %d", got)
	}
	a.advance(renewEvery)
	if got := a.renew(t, body(real)); got != http.StatusOK {
		t.Errorf("depois da espera: %d", got)
	}
	for what, b := range map[string]string{"não é JSON": "{", "grande demais": body(strings.Repeat("x", protocol.MaxRenewBody))} {
		if got := a.renew(t, b); got != http.StatusBadRequest {
			t.Errorf("%s: %d", what, got)
		}
	}
	if got := a.renew(t, body("x")); got != http.StatusUnauthorized {
		t.Errorf("sem formato: %d", got)
	}
	_, alone := newTestServer(t, time.Second)
	resp, err := http.Post(alone.URL+protocol.AgentRenewPath, "application/json", strings.NewReader(body(real)))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("sem control plane: %d", resp.StatusCode)
	}
}

// Quem só conhece o nome da sandbox, ou tem uma credencial velha dela, gasta as
// próprias tentativas, e não as dela.
func TestPedidosDeOutroNaoGastamAsTentativasDaSandbox(t *testing.T) {
	other := agenttoken.Keys{Current: []byte(strings.Repeat("n", 32))}
	a := newAccessRelay(t, oneKey)
	from := func(ip, credential string) int {
		data, _ := json.Marshal(protocol.RenewRequest{Credential: credential})
		req := httptest.NewRequest(http.MethodPost, protocol.AgentRenewPath, strings.NewReader(string(data)))
		req.RemoteAddr = ip
		req.Header.Set("X-Forwarded-For", "10.0.0.2") // não muda de quem é a conta
		rec := httptest.NewRecorder()
		a.srv.Handler().ServeHTTP(rec, req)
		return rec.Code
	}
	const sandbox, attacker = "10.0.0.2:1000", "10.0.0.9:2000"
	outdated, _ := other.NewCredential("sbx-a", 4) // suspensa durante a troca da chave
	for i := range renewTracked + 100 {
		forged, _ := other.NewCredential("sbx-"+strconv.Itoa(i), 1)
		_ = from(attacker, forged)
	}
	for range 3 * renewBurst {
		_ = from(attacker, outdated)
	}
	if got := from(attacker, outdated); got != http.StatusTooManyRequests {
		t.Errorf("quem insiste: %d", got)
	}
	if got := from(sandbox, outdated); got != http.StatusOK {
		t.Errorf("a verdadeira, de antes da troca da chave: %d", got)
	}
	old, _ := oneKey.NewCredential("sbx-a", 1)
	current, _ := oneKey.NewCredential("sbx-a", 5)
	for range 3 * renewBurst {
		_ = from(attacker, old)
	}
	if got := from(sandbox, current); got != http.StatusOK {
		t.Errorf("a verdadeira: %d", got)
	}
	if got := from("sem-porta", current); got != http.StatusOK {
		t.Errorf("endereço sem porta: %d", got)
	}
}

func TestLimiteDeRenovacaoNaoEncheAMemoria(t *testing.T) {
	var l renewLimiter
	now := time.Now()
	for i := range renewTracked {
		l.allow(fmt.Sprint(i), now)
	}
	if l.allow("mais-uma", now) || !l.allow("0", now) {
		t.Error("cheio, só quem já estava continua")
	}
	if !l.allow("mais-uma", now.Add(time.Hour)) || len(l.full) != 1 {
		t.Error("depois do prazo, ninguém mais está nela")
	}
}

func TestTrocaDaChaveComSandboxLigada(t *testing.T) {
	next := []byte(strings.Repeat("n", 32))
	during := agenttoken.Keys{Current: next, Previous: testKey}
	a := newAccessRelay(t, during)
	for name, keys := range map[string]agenttoken.Keys{"anterior": oneKey, "atual": {Current: next}} {
		if tools, git := a.status(t, a.issue(t, keys, agenttoken.Access, "sbx-a", time.Hour)); tools != http.StatusOK || git != http.StatusOK {
			t.Errorf("chave %s: %d %d", name, tools, git)
		}
	}
	after := newAccessRelay(t, agenttoken.Keys{Current: next})
	if tools, _ := after.status(t, after.issue(t, oneKey, agenttoken.Access, "sbx-a", time.Hour)); tools != http.StatusUnauthorized {
		t.Errorf("a anterior saiu: %d", tools)
	}
}

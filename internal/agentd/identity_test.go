package agentd

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"remote-agents/internal/agenttoken"
	"remote-agents/internal/protocol"
	"remote-agents/internal/relay"
)

// renewals é a plataforma que renova: aceita a última credencial usada e a que
// entregou depois dela, como o control plane.
type renewals struct {
	mu            sync.Mutex
	current, next string
	made          int
	refused       int
	ttl           time.Duration
	status        int    // recusa toda renovação
	raw           string // resposta no lugar da certa
	lose          bool   // troca, mas a resposta não chega
	then          http.Handler
}

func (p *renewals) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != protocol.PlatformRenewPath && r.URL.Path != protocol.AgentRenewPath {
		if p.then != nil {
			p.then.ServeHTTP(w, r)
		}
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	var req protocol.RenewRequest
	_ = json.NewDecoder(r.Body).Decode(&req)
	switch {
	case p.status != 0:
		w.WriteHeader(p.status)
		return
	case p.raw != "":
		_, _ = w.Write([]byte(p.raw))
		return
	case req.Credential != p.current && req.Credential != p.next:
		p.refused++
		w.WriteHeader(http.StatusForbidden)
		return
	}
	p.made++
	p.current, p.next = req.Credential, credentialFor("sbx-1", int64(p.made+1))
	if p.lose {
		panic(http.ErrAbortHandler)
	}
	token, _ := agenttoken.Keys{Current: testKey}.Issue(agenttoken.Access, "sbx-1", p.ttl, time.Now())
	_ = json.NewEncoder(w).Encode(protocol.RenewReply{Token: token, Credential: p.next, ExpiresIn: max(1, int64(p.ttl/time.Second))})
}

func (p *renewals) set(change func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	change()
}

func (p *renewals) counts() (made, refused int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.made, p.refused
}

func credentialFor(id string, generation int64) string {
	c, err := agenttoken.Keys{Current: testKey}.NewCredential(id, generation)
	if err != nil {
		panic(err)
	}
	return c
}

func newRenewals(t *testing.T) (*renewals, *httptest.Server) {
	t.Helper()
	p := &renewals{ttl: time.Hour}
	p.current = credentialFor("sbx-1", 1)
	ts := httptest.NewServer(p)
	t.Cleanup(ts.Close)
	return p, ts
}

// boot é o agentd subindo num container com esta credencial.
func boot(url, dir, credential string) *Identity {
	return &Identity{
		RelayURL: "ws" + strings.TrimPrefix(url, "http"), SandboxID: "sbx-1", BootToken: "do-ambiente", Credential: credential,
		Path: filepath.Join(dir, "agentd", "credencial"), Log: discardLog,
		Backoff: Backoff{Min: time.Millisecond, Max: 5 * time.Millisecond},
	}
}

func start(t *testing.T, i *Identity) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() {
		cancel()
		i.loop.Wait() // uma gravação no meio impediria apagar a pasta do teste
	})
	i.Start(ctx)
}

func TestIdentidadeRenovaEVoltaComACredencialGuardada(t *testing.T) {
	p, ts := newRenewals(t)
	home, env := t.TempDir(), p.current
	first := boot(ts.URL, home, env)
	start(t, first)
	if first.Token() == "do-ambiente" || p.made != 1 {
		t.Fatalf("deveria ter renovado: %d", p.made)
	}
	// Suspensa e retomada: o ambiente é o mesmo, com a credencial já usada.
	start(t, boot(ts.URL, home, env))
	start(t, boot(ts.URL, home, env))
	if made, refused := p.counts(); made != 3 || refused != 0 {
		t.Errorf("renovações: %d, recusas: %d", made, refused)
	}
	data, err := os.ReadFile(first.Path)
	info, _ := os.Stat(first.Path)
	if err != nil || info.Mode().Perm() != 0o600 || bytes.Contains(data, []byte("r1.")) {
		t.Errorf("arquivo: %v %v", err, info.Mode())
	}
	if left, _ := os.ReadDir(filepath.Dir(first.Path)); len(left) != 1 {
		t.Errorf("sobrou arquivo: %v", left)
	}
}

// Copiar a home não copia a identidade: o arquivo só abre com a credencial do
// ambiente em que foi escrito.
func TestHomeCopiadaNaoLevaAIdentidade(t *testing.T) {
	p, ts := newRenewals(t)
	home := t.TempDir()
	start(t, boot(ts.URL, home, p.current))
	stolen := boot(ts.URL, home, credentialFor("sbx-2", 1))
	stolen.SandboxID = "sbx-2"
	if stolen.Token(); stolen.current != stolen.Credential {
		t.Error("a outra sandbox abriu a credencial desta")
	}
	// Nem com a credencial do ambiente, em nome de outra.
	other := boot(ts.URL, home, p.current)
	other.SandboxID = "sbx-2"
	if _, err := other.load(); err == nil {
		t.Error("o arquivo é de uma sandbox só")
	}
}

func TestQuedaEmCadaPassoDaTroca(t *testing.T) {
	t.Run("a resposta não chega", func(t *testing.T) {
		p, ts := newRenewals(t)
		home, env := t.TempDir(), p.current
		p.lose = true
		lost := boot(ts.URL, home, env)
		lost.Patience = 50 * time.Millisecond
		start(t, lost)
		p.set(func() { p.lose = false })
		i := boot(ts.URL, home, env)
		start(t, i)
		if _, refused := p.counts(); refused != 0 || i.Token() == "do-ambiente" {
			t.Errorf("recusas: %d", refused)
		}
	})
	t.Run("a nova não é gravada", func(t *testing.T) {
		p, ts := newRenewals(t)
		home := filepath.Join(t.TempDir(), "arquivo")
		_ = os.WriteFile(home, nil, 0o600)
		i := boot(ts.URL, home, p.current)
		i.init()
		for range 3 {
			if _, err := i.renew(context.Background()); err != nil {
				t.Fatal(err)
			}
		}
		if _, refused := p.counts(); i.current != i.Credential || refused != 0 || i.Token() == "do-ambiente" {
			t.Errorf("deveria seguir com a do ambiente: %d recusas", refused)
		}
	})
	t.Run("gravada pela metade", func(t *testing.T) {
		p, ts := newRenewals(t)
		home, env := t.TempDir(), p.current
		_ = os.MkdirAll(filepath.Join(home, "agentd"), 0o700)
		_ = os.WriteFile(filepath.Join(home, "agentd", ".nova-1"), []byte("meta"), 0o600)
		_ = os.WriteFile(filepath.Join(home, "agentd", "credencial"), []byte("meta"), 0o600)
		start(t, boot(ts.URL, home, env))
		if made, refused := p.counts(); made != 1 || refused != 0 {
			t.Errorf("%d %d", made, refused)
		}
	})
}

func TestIdentidadeInsisteSemSegurarAPartida(t *testing.T) {
	p, ts := newRenewals(t)
	var log bytes.Buffer
	p.status = http.StatusServiceUnavailable
	i := boot(ts.URL, t.TempDir(), p.current)
	i.Log = slog.New(slog.NewTextHandler(&lockedWriter{w: &log}, nil))
	i.Patience = 50 * time.Millisecond
	start(t, i)
	if i.Token() != "do-ambiente" {
		t.Error("sem renovação, vale o do ambiente")
	}
	p.set(func() { p.status, p.raw = 0, `{"token":"x"}` })
	time.Sleep(20 * time.Millisecond)
	p.set(func() { p.raw = "" })
	waitFor(t, func() bool { return i.Token() != "do-ambiente" })
	if strings.Contains(log.String(), "r1.") || strings.Contains(log.String(), "v2.") {
		t.Errorf("credencial no log: %s", log.String())
	}
	// Recusado antes do prazo, como numa troca de chave: renova na hora.
	before, _ := p.counts()
	i.Refused()
	i.Refused()
	waitFor(t, func() bool { made, _ := p.counts(); return made > before })
}

type lockedWriter struct {
	mu sync.Mutex
	w  *bytes.Buffer
}

func (l *lockedWriter) Write(b []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(b)
}

func TestIdentidadeComEnderecoOuCAInvalidos(t *testing.T) {
	for name, i := range map[string]*Identity{
		"endereço": {RelayURL: "http://relay"},
		"CA":       {RelayURL: "wss://relay", RelayCA: "não é PEM"},
		"fora":     {RelayURL: "ws://127.0.0.1:1"},
	} {
		if _, err := i.exchange(context.Background()); err == nil {
			t.Errorf("%s: deveria falhar", name)
		}
	}
	fixed := fixedIdentity("só-este")
	fixed.Start(context.Background()) // sem credencial, não há o que renovar
	if fixed.Token() != "só-este" {
		t.Error("o token do ambiente continua valendo")
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	(&Identity{RelayURL: "ws://127.0.0.1:1", Credential: "x", Path: filepath.Join(t.TempDir(), "c"), Log: discardLog}).Start(canceled)
}

// Com um Relay de verdade: o token vence e é trocado sem derrubar a conexão nem o
// terminal aberto antes.
func TestTerminalAtravessaARenovacao(t *testing.T) {
	p := &renewals{ttl: 2 * time.Second}
	p.current = credentialFor("sbx-1", 1)
	platform := httptest.NewServer(p)
	t.Cleanup(platform.Close)
	srv, err := relay.NewServer(relay.Config{AgentKeys: agenttoken.Keys{Current: testKey}, APIToken: "interno", PlatformURL: platform.URL}, discardLog)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	cfg := testConfig(t, ts)
	cfg.Identity = boot(ts.URL, t.TempDir(), p.current)
	start(t, cfg.Identity)
	spawner := newFakeSpawner()
	startAgentWith(t, srv, cfg, newFakeSessions("s1"), spawner)
	ctx := testCtx(t)
	conn, _, err := websocket.Dial(ctx, wsBase(ts)+"/v1/agent/connect", &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer do-ambiente"}}})
	if err == nil {
		conn.CloseNow()
		t.Fatal("o Relay deveria recusar um token inventado")
	}
	term, _, err := websocket.Dial(ctx, wsBase(ts)+"/v1/sandboxes/sbx-1/sessions/s1/terminal?cols=100&rows=30", &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer interno"}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { term.CloseNow() })
	first := cfg.Identity.Token()
	waitFor(t, func() bool { made, _ := p.counts(); return made >= 2 && cfg.Identity.Token() != first })
	if err := term.Ping(term.CloseRead(ctx)); err != nil {
		t.Errorf("o terminal caiu na renovação: %v", err)
	}
	if !srv.Hub().Has("sbx-1") {
		t.Error("a conexão caiu na renovação")
	}
}

func TestRecusaDoRelayPedeRenovacao(t *testing.T) {
	_, ts := startRelay(t)
	cfg := testConfig(t, ts)
	cfg.Identity = fixedIdentity("recusado")
	a, err := New(cfg, newFakeSessions(), newFakeSpawner(), discardLog)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.dial(context.Background(), "/v1/agent/connect", time.Second); err == nil || strings.Contains(err.Error(), "recusado") {
		t.Fatalf("dial: %v", err)
	}
	select {
	case <-cfg.Identity.refused:
	default:
		t.Error("a identidade deveria saber da recusa")
	}
}

// localTo abre o acesso local contra esta plataforma.
func localTo(t *testing.T, relayURL, ca string, identity *Identity) *LocalAccess {
	t.Helper()
	dir, err := os.MkdirTemp("", "ra") // o caminho de um socket é curto
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	l := &LocalAccess{RelayURL: "ws" + strings.TrimPrefix(relayURL, "http"), RelayCA: ca, Identity: identity, Socket: filepath.Join(dir, "a", "agentd.sock"), Log: discardLog}
	if err := l.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(l.Close)
	return l
}

func TestFerramentasUsamOTokenDeAgora(t *testing.T) {
	var mu sync.Mutex
	var seen []string
	status := http.StatusOK
	relay := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		seen = append(seen, strings.Join([]string{r.Method, r.URL.String(), r.Header.Get("Authorization"), r.Header.Get(protocol.SessionHeader), r.Header.Get(LocalHeader)}, "|"))
		w.WriteHeader(status)
	}))
	t.Cleanup(relay.Close)
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: relay.Certificate().Raw}))
	identity := fixedIdentity("primeiro")
	l := localTo(t, relay.URL, ca, identity)
	url, headers := l.MCP()
	call := func(change func(*http.Request)) int {
		t.Helper()
		req, _ := http.NewRequest(http.MethodPost, url+"?x=1", strings.NewReader("{}"))
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		req.Header.Set(protocol.SessionHeader, "s1")
		change(req)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.Header.Get("Access-Control-Allow-Origin") != "" {
			t.Error("nenhuma página pode ler isto")
		}
		return resp.StatusCode
	}
	same := func(*http.Request) {}
	call(same)
	identity.mu.Lock()
	identity.token = "segundo"
	identity.mu.Unlock()
	status = http.StatusUnauthorized
	if got := call(func(r *http.Request) { r.Header.Set("Authorization", "Bearer do-agente") }); got != http.StatusUnauthorized {
		t.Errorf("a resposta do Relay passa: %d", got)
	}
	want := "POST /v1/agent/mcp|Bearer primeiro|s1| POST /v1/agent/mcp|Bearer segundo|s1|"
	if got := strings.ReplaceAll(strings.Join(seen, " "), "POST|", "POST "); got != want {
		t.Errorf("chamadas: %s", got)
	}
	select {
	case <-identity.refused:
	default:
		t.Error("a recusa deveria apressar a renovação")
	}

	for name, change := range map[string]func(*http.Request){
		"sem a chave":            func(r *http.Request) { r.Header.Del(LocalHeader) },
		"chave errada":           func(r *http.Request) { r.Header.Set(LocalHeader, "x") },
		"outro nome":             func(r *http.Request) { r.Host = "site.example.com" },
		"localhost de outro":     func(r *http.Request) { r.Host = fmt.Sprintf("localhost:%d", l.Port()) },
		"de uma página":          func(r *http.Request) { r.Header.Set("Origin", "https://site.example.com") },
		"consulta de permissões": func(r *http.Request) { r.Method = http.MethodOptions; r.Header.Del(LocalHeader) },
	} {
		if got := call(change); got != http.StatusForbidden {
			t.Errorf("%s: %d", name, got)
		}
	}
	if got := call(func(r *http.Request) { r.URL.Path = "/v1/agent/git/x" }); got != http.StatusNotFound {
		t.Errorf("só há as ferramentas: %d", got)
	}
	if len(seen) != 2 {
		t.Errorf("nada disso chega ao Relay: %v", seen)
	}
	status = http.StatusOK
	if got := call(func(r *http.Request) { r.URL.Path += "/mcp-1" }); got != http.StatusOK || !strings.Contains(seen[2], "/v1/agent/mcp/mcp-1|Bearer segundo|s1|") {
		t.Errorf("servidor do cadastro: %d %v", got, seen)
	}
	for _, path := range []string{"/", "/a/b", "/..", "/../git", "/%2e%2e%2fgit"} {
		if got := call(func(r *http.Request) { r.URL.Path += path }); got == http.StatusOK || len(seen) != 3 {
			t.Errorf("%s: %d %v", path, got, seen)
		}
	}
	relay.Close()
	if got := call(same); got != http.StatusBadGateway {
		t.Errorf("Relay fora: %d", got)
	}
}

func TestGitPedeOTokenDeAgora(t *testing.T) {
	identity := fixedIdentity("primeiro")
	l := localTo(t, "http://127.0.0.1:1", "", identity)
	if info, err := os.Stat(l.Socket); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("socket: %v %v", info, err)
	}
	session := ""
	ask := func(op string) string {
		t.Helper()
		var out bytes.Buffer
		if err := RunCredential(l.Socket, op, session, &out); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	if got := ask("get"); got != "username=sandbox\npassword=primeiro\n" {
		t.Errorf("get: %q", got)
	}
	// O usuário diz a sessão, para o registro do push.
	for name, want := range map[string]string{"s1": "session.s1", "a\nb": "sandbox"} {
		if session = name; ask("get") != "username="+want+"\npassword=primeiro\n" {
			t.Errorf("sessão %q: %q", name, ask("get"))
		}
	}
	session = ""
	identity.mu.Lock()
	identity.token = "segundo"
	identity.mu.Unlock()
	if got := ask("get") + ask("store") + ask("erase"); got != "username=sandbox\npassword=segundo\n" {
		t.Errorf("depois da troca: %q", got)
	}
	// O agentd reiniciou e o socket de antes ficou.
	again := &LocalAccess{RelayURL: "ws://127.0.0.1:1", Identity: fixedIdentity("terceiro"), Socket: l.Socket, Log: discardLog}
	if err := again.Start(); err != nil {
		t.Fatal(err)
	}
	if got := ask("get"); !strings.Contains(got, "terceiro") {
		t.Errorf("depois de reiniciar: %q", got)
	}
	again.Close()
	if err := RunCredential(l.Socket, "get", "", &bytes.Buffer{}); err == nil {
		t.Error("sem agentd, o git precisa saber")
	}
	if got := CredentialHelper("/opt/agentd", l.Socket); !strings.HasPrefix(got, "!") || !strings.Contains(got, "/opt/agentd") || !strings.Contains(got, " credential ") {
		t.Errorf("helper: %q", got)
	}
}

func TestAcessoLocalImpossivel(t *testing.T) {
	file := filepath.Join(t.TempDir(), "arquivo")
	_ = os.WriteFile(file, nil, 0o600)
	full := filepath.Join(t.TempDir(), "cheia")
	_ = os.MkdirAll(filepath.Join(full, "x"), 0o700)
	for name, l := range map[string]*LocalAccess{
		"endereço":             {RelayURL: "x"},
		"CA":                   {RelayURL: "wss://relay", RelayCA: "x"},
		"pasta é arquivo":      {RelayURL: "ws://relay", Socket: filepath.Join(file, "a", "s")},
		"socket é uma pasta":   {RelayURL: "ws://relay", Socket: full},
		"caminho longo demais": {RelayURL: "ws://relay", Socket: filepath.Join(t.TempDir(), strings.Repeat("x", 150))},
	} {
		l.Identity, l.Log = fixedIdentity("t"), discardLog
		if err := l.Start(); err == nil {
			t.Errorf("%s: deveria falhar", name)
		}
		l.Close()
	}
}

func TestPreviewNaoAbreAPortaDoAgentd(t *testing.T) {
	srv, ts := startRelay(t)
	cfg := testConfig(t, ts)
	identity := fixedIdentity(testToken)
	cfg.LocalPort = localTo(t, ts.URL, "", identity).Port()
	startAgentWith(t, srv, cfg, newFakeSessions(), newFakeSpawner())
	conn, _, err := websocket.Dial(testCtx(t), fmt.Sprintf("%s/v1/sandboxes/sbx-1/ports/%d", wsBase(ts), cfg.LocalPort), nil)
	if err == nil {
		_, _, err = conn.Read(testCtx(t))
		conn.CloseNow()
	}
	if websocket.CloseStatus(err) != websocket.StatusNormalClosure {
		t.Errorf("a porta deveria parecer fechada: %v", err)
	}
}

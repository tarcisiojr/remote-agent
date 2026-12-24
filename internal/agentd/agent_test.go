package agentd

import (
	"context"
	"encoding/pem"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/creack/pty"

	"remote-agents/internal/agenttoken"
	"remote-agents/internal/protocol"
	"remote-agents/internal/relay"
)

var testKey = []byte(strings.Repeat("k", agenttoken.MinKeySize))

// testToken é um token de agente válido para a sandbox "sbx-1".
var testToken = func() string {
	t, err := agenttoken.Keys{Current: testKey}.Issue(agenttoken.Access, "sbx-1", time.Hour, time.Now())
	if err != nil {
		panic(err)
	}
	return t
}()

// fixedIdentity é a de uma plataforma que não renova.
func fixedIdentity(token string) *Identity { return &Identity{BootToken: token, Log: discardLog} }

var discardLog = slog.New(slog.NewTextHandler(io.Discard, nil))

// startRelay sobe um Relay real em memória.
func startRelay(t *testing.T) (*relay.Server, *httptest.Server) {
	t.Helper()
	srv, err := relay.NewServer(relay.Config{AgentKeys: agenttoken.Keys{Current: testKey}}, discardLog)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return srv, ts
}

func wsBase(ts *httptest.Server) string { return "ws" + strings.TrimPrefix(ts.URL, "http") }

func testConfig(t *testing.T, ts *httptest.Server) Config {
	t.Helper()
	return Config{
		RelayURL:       wsBase(ts),
		Identity:       fixedIdentity(testToken),
		SandboxID:      "sbx-1",
		Version:        "teste",
		AttachmentsDir: t.TempDir(),
		ReportInterval: 20 * time.Millisecond,
	}
}

// startAgent roda o agentd até o fim do teste e espera ele se registrar.
func startAgent(t *testing.T, srv *relay.Server, ts *httptest.Server, spawner Spawner) *fakeSessions {
	t.Helper()
	sessions := newFakeSessions("s1")
	startAgentWith(t, srv, testConfig(t, ts), sessions, spawner)
	return sessions
}

func startAgentWith(t *testing.T, srv *relay.Server, cfg Config, sessions SessionManager, spawner Spawner) {
	t.Helper()
	agent, err := New(cfg, sessions, spawner, discardLog)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- agent.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Run devolveu erro: %v", err)
		}
	})
	waitFor(t, func() bool { return srv.Hub().Has("sbx-1") })
}

func openTerminal(t *testing.T, ctx context.Context, ts *httptest.Server) *websocket.Conn {
	t.Helper()
	conn, _, err := websocket.Dial(ctx, wsBase(ts)+"/v1/sandboxes/sbx-1/sessions/s1/terminal?cols=100&rows=30", nil)
	if err != nil {
		t.Fatalf("abrindo terminal: %v", err)
	}
	t.Cleanup(func() { conn.CloseNow() })
	return conn
}

func testCtx(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condição não satisfeita a tempo")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// readUntil lê frames até a saída acumulada conter want.
func readUntil(t *testing.T, ctx context.Context, c *websocket.Conn, want string) {
	t.Helper()
	var out strings.Builder
	for !strings.Contains(out.String(), want) {
		_, data, err := c.Read(ctx)
		if err != nil {
			t.Fatalf("lendo saída (recebido até agora %q): %v", out.String(), err)
		}
		out.Write(data)
	}
}

func TestTerminalRealComPTY(t *testing.T) {
	srv, ts := startRelay(t)
	startAgentCommand(t, srv, ts, "cat")
	ctx := testCtx(t)
	browser := openTerminal(t, ctx, ts)

	if err := browser.Write(ctx, websocket.MessageBinary, []byte("ola-remote-agents\n")); err != nil {
		t.Fatal(err)
	}
	readUntil(t, ctx, browser, "ola-remote-agents")
}

// O processo só termina depois de a saída chegar ao navegador. Com um "echo"
// sozinho, o teste dependia de o agentd ler em até 600 ms: passado esse tempo do
// fim do processo, o macOS descarta o que ninguém leu (o Linux guarda; ver
// TestPTYGuardaASaidaDoProcessoQueJaTerminou).
func TestProcessoQueTerminaFechaOTerminal(t *testing.T) {
	srv, ts := startRelay(t)
	startAgentCommand(t, srv, ts, "sh", "-c", "echo tchau; read -r _")
	ctx := testCtx(t)
	browser := openTerminal(t, ctx, ts)

	readUntil(t, ctx, browser, "tchau")
	if err := browser.Write(ctx, websocket.MessageBinary, []byte("\n")); err != nil {
		t.Fatal(err)
	}
	readUntilClosed(t, ctx, browser)
}

// A última saída chega antes do aviso de fim, mesmo que o navegador só comece a
// ler depois de o processo ter terminado e de o agentd ter visto o fim dele.
func TestUltimaSaidaChegaAntesDoFim(t *testing.T) {
	srv, ts := startRelay(t)
	want := strings.Repeat("linha\r\n", readBufferSize/4) + "erro: a última linha"
	term := &endedTerminal{output: strings.NewReader(want), ended: make(chan struct{})}
	startAgent(t, srv, ts, term)
	ctx := testCtx(t)
	browser := openTerminal(t, ctx, ts)

	select {
	case <-term.ended:
	case <-ctx.Done():
		t.Fatal("o agentd não leu a saída até o fim")
	}
	if got := readUntilClosed(t, ctx, browser); got != want {
		t.Fatalf("chegaram %d de %d bytes, terminando em %q", len(got), len(want), got[max(0, len(got)-30):])
	}
}

// readUntilClosed devolve a saída até o terminal fechar, o que deve ser normal.
func readUntilClosed(t *testing.T, ctx context.Context, c *websocket.Conn) string {
	t.Helper()
	var out strings.Builder
	for {
		_, data, err := c.Read(ctx)
		if err == nil {
			out.Write(data)
			continue
		}
		if websocket.CloseStatus(err) != websocket.StatusNormalClosure {
			t.Fatalf("esperava fechamento normal, recebeu %v", err)
		}
		return out.String()
	}
}

func TestRedimensionamento(t *testing.T) {
	srv, ts := startRelay(t)
	fake := newFakeSpawner()
	startAgent(t, srv, ts, fake)
	ctx := testCtx(t)
	browser := openTerminal(t, ctx, ts)

	term := <-fake.spawned
	if term.initial != [2]uint16{100, 30} {
		t.Fatalf("tamanho inicial = %v", term.initial)
	}
	msgs := []string{
		`{"type":"resize","cols":0,"rows":10}`, // inválido: ignorado
		`não é json`,                           // malformado: ignorado
		`{"type":"resize","cols":120,"rows":40}`,
	}
	for _, m := range msgs {
		if err := browser.Write(ctx, websocket.MessageText, []byte(m)); err != nil {
			t.Fatal(err)
		}
	}
	waitFor(t, func() bool { return term.lastSize() == [2]uint16{120, 40} })
	if n := term.resizeCount(); n != 1 {
		t.Errorf("esperava 1 redimensionamento válido, houve %d", n)
	}
}

func TestFalhaAoIniciarTerminal(t *testing.T) {
	srv, ts := startRelay(t)
	startAgentCommand(t, srv, ts) // sem comando: Spawn falha
	ctx := testCtx(t)
	browser := openTerminal(t, ctx, ts)

	_, _, err := browser.Read(ctx)
	if err == nil {
		t.Fatal("esperava o fechamento do terminal")
	}
}

func TestRunTerminaQuandoContextoCancela(t *testing.T) {
	// Relay inexistente: o agente fica tentando reconectar até o cancelamento.
	cfg := Config{RelayURL: "ws://127.0.0.1:1", Identity: fixedIdentity("x"), SandboxID: "sbx-1", AttachmentsDir: t.TempDir()}
	agent, err := New(cfg, newFakeSessions(), newFakeSpawner(), discardLog)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if err := agent.Run(ctx); err != nil {
		t.Fatalf("Run deveria terminar sem erro, recebeu %v", err)
	}
}

func TestHandleControlIgnoraMensagensInvalidas(t *testing.T) {
	fake := newFakeSpawner()
	agent := &Agent{spawner: fake, log: discardLog}
	agent.handleControl(context.Background(), nil, protocol.ControlMessage{Type: "desconhecido"})
	agent.handleControl(context.Background(), nil, protocol.NewHello("sbx-1", "x"))
	select {
	case <-fake.spawned:
		t.Fatal("nenhum terminal deveria ser aberto")
	case <-time.After(50 * time.Millisecond):
	}
}

func TestConfigValidate(t *testing.T) {
	valid := Config{RelayURL: "ws://relay:8080", Identity: fixedIdentity("t"), SandboxID: "sbx-1", AttachmentsDir: "/tmp/anexos"}
	tests := []struct {
		name    string
		mutate  func(*Config)
		wantErr bool
	}{
		{"válida", func(*Config) {}, false},
		{"wss", func(c *Config) { c.RelayURL = "wss://relay" }, false},
		{"esquema http", func(c *Config) { c.RelayURL = "http://relay" }, true},
		{"sem host", func(c *Config) { c.RelayURL = "ws://" }, true},
		{"sem token nem credencial", func(c *Config) { c.Identity = fixedIdentity("") }, true},
		{"só a credencial", func(c *Config) { c.Identity = &Identity{Credential: "r1"} }, false},
		{"sem identidade", func(c *Config) { c.Identity = nil }, true},
		{"id inválido", func(c *Config) { c.SandboxID = "Sandbox_1" }, true},
		{"sem pasta de anexos", func(c *Config) { c.AttachmentsDir = "" }, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := valid
			tt.mutate(&cfg)
			if err := cfg.Validate(); (err != nil) != tt.wantErr {
				t.Fatalf("Validate() erro = %v, esperava erro = %v", err, tt.wantErr)
			}
		})
	}
}

func TestIsExpectedEnd(t *testing.T) {
	if !isExpectedEnd(nil) || !isExpectedEnd(context.Canceled) {
		t.Fatal("nil e context.Canceled são fins esperados")
	}
	if isExpectedEnd(errors.New("falha")) {
		t.Fatal("erro genérico não é fim esperado")
	}
}

// fakeSpawner cria terminais em memória que registram redimensionamentos.
type fakeSpawner struct{ spawned chan *fakeTerminal }

func newFakeSpawner() *fakeSpawner { return &fakeSpawner{spawned: make(chan *fakeTerminal, 4)} }

func (f *fakeSpawner) Spawn(_ []string, cols, rows uint16) (Terminal, error) {
	term := &fakeTerminal{initial: [2]uint16{cols, rows}, closed: make(chan struct{})}
	f.spawned <- term
	return term, nil
}

type fakeTerminal struct {
	mu      sync.Mutex
	initial [2]uint16
	sizes   [][2]uint16
	once    sync.Once
	closed  chan struct{}
}

func (f *fakeTerminal) Read([]byte) (int, error)    { <-f.closed; return 0, io.EOF }
func (f *fakeTerminal) Write(p []byte) (int, error) { return len(p), nil }
func (f *fakeTerminal) Close() error                { f.once.Do(func() { close(f.closed) }); return nil }

func (f *fakeTerminal) Resize(cols, rows uint16) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sizes = append(f.sizes, [2]uint16{cols, rows})
	return nil
}

func (f *fakeTerminal) lastSize() [2]uint16 {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.sizes) == 0 {
		return [2]uint16{}
	}
	return f.sizes[len(f.sizes)-1]
}

func (f *fakeTerminal) resizeCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.sizes)
}

// endedTerminal é o terminal de um processo que já terminou e deixou saída por
// ler. É o próprio Spawner e só serve para um terminal.
type endedTerminal struct {
	output *strings.Reader
	ended  chan struct{} // fechado quando o agentd lê o fim
}

func (e *endedTerminal) Spawn([]string, uint16, uint16) (Terminal, error) { return e, nil }

func (e *endedTerminal) Read(p []byte) (int, error) {
	n, err := e.output.Read(p)
	if err != nil {
		close(e.ended)
	}
	return n, err
}

func (e *endedTerminal) Write(p []byte) (int, error) { return len(p), nil }
func (e *endedTerminal) Resize(uint16, uint16) error { return nil }
func (e *endedTerminal) Close() error                { return nil }

func TestNewRecusaConfigInvalida(t *testing.T) {
	if _, err := New(Config{}, newFakeSessions(), newFakeSpawner(), discardLog); err == nil {
		t.Fatal("esperava erro com configuração vazia")
	}
}

func TestPTYRedimensionaEFecha(t *testing.T) {
	term, err := PTYSpawner{}.Spawn([]string{"cat"}, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	if err := term.Resize(132, 50); err != nil {
		t.Fatalf("Resize: %v", err)
	}
	pt := term.(*ptyTerminal)
	size, err := pty.GetsizeFull(pt.file)
	if err != nil {
		t.Fatal(err)
	}
	if size.Cols != 132 || size.Rows != 50 {
		t.Fatalf("tamanho = %dx%d", size.Cols, size.Rows)
	}
	if err := term.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	select {
	case <-pt.exited:
	default:
		t.Fatal("o processo deveria ter terminado após Close")
	}
}

// O agentd pode demorar a ler (CPU ocupada) um comando que morre logo. Na
// sandbox, que é Linux, a mensagem dele continua lá.
func TestPTYGuardaASaidaDoProcessoQueJaTerminou(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("só o Linux guarda a saída de um processo que terminou; o agentd roda nele")
	}
	term, err := PTYSpawner{}.Spawn([]string{"echo", "tchau"}, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	<-term.(*ptyTerminal).exited
	time.Sleep(time.Second) // mais que os 600 ms em que o macOS a descarta
	// O Linux encerra a leitura com EIO, não com EOF.
	if out, err := io.ReadAll(term); string(out) != "tchau\r\n" {
		t.Fatalf("saída = %q (%v)", out, err)
	}
}

func TestPTYMataProcessoQueIgnoraSIGHUP(t *testing.T) {
	// O shell ignora SIGHUP; Close precisa recorrer ao SIGKILL.
	term, err := PTYSpawner{}.Spawn([]string{"sh", "-c", "trap '' HUP; echo pronto; sleep 30"}, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	// O texto só sai depois de o trap ser instalado.
	if _, err := term.Read(make([]byte, 64)); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	_ = term.Close()
	if elapsed := time.Since(start); elapsed < processExitGrace {
		t.Fatalf("Close retornou cedo demais (%v): o processo deveria ignorar SIGHUP", elapsed)
	}
}

// startAgentCommand roda o agentd com sessões falsas cujo terminal executa command.
func startAgentCommand(t *testing.T, srv *relay.Server, ts *httptest.Server, command ...string) {
	t.Helper()
	sessions := newFakeSessions("s1")
	sessions.attach = command
	startAgentWith(t, srv, testConfig(t, ts), sessions, PTYSpawner{})
}

// fakeSessions é um SessionManager em memória.
type fakeSessions struct {
	mu       sync.Mutex
	names    []string
	attach   []string
	listErr  error
	inputs   []string
	suggests []Suggestion
	// suggest responde a Suggest.
	suggest  func() (string, error)
	commands []string
	createFn func(name string) (string, error)
	grown    int // linhas que a tela ganhou
}

func newFakeSessions(names ...string) *fakeSessions {
	return &fakeSessions{names: names, attach: []string{"cat"}}
}

func (f *fakeSessions) List(context.Context) ([]protocol.SessionInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.listErr != nil {
		return nil, f.listErr
	}
	out := make([]protocol.SessionInfo, 0, len(f.names))
	for _, n := range f.names {
		out = append(out, protocol.SessionInfo{Name: n, Preview: []string{}})
	}
	return out, nil
}

func (f *fakeSessions) SendInput(_ context.Context, name, text string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, n := range f.names {
		if n == name {
			f.inputs = append(f.inputs, name+":"+text)
			return nil
		}
	}
	return ErrSessionNotFound
}

func (f *fakeSessions) Suggest(_ context.Context, s Suggestion) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.suggests = append(f.suggests, s)
	return f.suggest()
}

func (f *fakeSessions) Create(_ context.Context, name, command string, _ *protocol.SessionAgent) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.createFn != nil {
		return f.createFn(name)
	}
	for _, n := range f.names {
		if n == name {
			return "", ErrSessionExists
		}
	}
	if name == "" {
		name = nextSessionName(nil)
	}
	f.names = append(f.names, name)
	f.commands = append(f.commands, command)
	return name, nil
}

func (f *fakeSessions) Kill(_ context.Context, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, n := range f.names {
		if n == name {
			f.names = append(f.names[:i], f.names[i+1:]...)
			return nil
		}
	}
	return ErrSessionNotFound
}

func (f *fakeSessions) AttachCommand(string) []string { return f.attach }

func (f *fakeSessions) Drive(ctx context.Context, name string) (Visit, error) {
	return f.Watch(ctx, name)
}

func (f *fakeSessions) Watch(_ context.Context, name string) (Visit, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !slices.Contains(f.names, name) {
		return Visit{}, ErrSessionNotFound
	}
	return Visit{Command: f.attach, Cols: 120, Rows: 40, Entered: func() {}, Left: func() {}}, nil
}

func (f *fakeSessions) ScreenSize(context.Context, string) (cols, rows uint16, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return 120, 40 + uint16(f.grown), nil
}

func TestConexaoTLSComRelay(t *testing.T) {
	srv, err := relay.NewServer(relay.Config{AgentKeys: agenttoken.Keys{Current: testKey}}, discardLog)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewTLSServer(srv.Handler())
	t.Cleanup(ts.Close)
	cfg := testConfig(t, ts)

	untrusted, err := New(cfg, newFakeSessions(), newFakeSpawner(), discardLog)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := untrusted.dial(context.Background(), "/v1/agent", time.Second); err == nil || !strings.Contains(err.Error(), "certificate") {
		t.Fatalf("sem a CA o token não pode ser enviado: %v", err)
	}
	cfg.RelayCA = "não é PEM"
	if _, err := New(cfg, newFakeSessions(), newFakeSpawner(), discardLog); err == nil {
		t.Fatal("CA inválida deveria falhar")
	}
	cfg.RelayCA = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ts.Certificate().Raw}))
	startAgentWith(t, srv, cfg, newFakeSessions("s1"), newFakeSpawner())
}

// Um nó que cai não fecha a conexão: quem percebe é o ping.
func TestRelayQueNaoRespondeECortado(t *testing.T) {
	accepted := make(chan struct{}, 10)
	hung := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		accepted <- struct{}{}
		<-r.Context().Done() // sem ler, o ping nunca volta
	}))
	defer hung.Close()
	cfg := testConfig(t, hung)
	cfg.PingInterval = 10 * time.Millisecond
	agent, err := New(cfg, newFakeSessions(), newFakeSpawner(), discardLog)
	if err != nil {
		t.Fatal(err)
	}
	agent.pingTimeout = 10 * time.Millisecond
	ctx, cancel := context.WithCancel(testCtx(t))
	done := make(chan error, 1)
	go func() { done <- agent.Run(ctx) }()
	for range 2 {
		select {
		case <-accepted:
		case <-testCtx(t).Done():
			t.Fatal("o agentd ficou preso ao Relay que não responde")
		}
	}
	cancel()
	<-done
}

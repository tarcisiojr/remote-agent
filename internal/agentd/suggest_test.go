package agentd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"remote-agents/internal/protocol"
)

const (
	line   = "Sugestão de Bia: rode os testes; e pare;"
	bash   = `{"tool_name":"Bash","tool_input":{"command":"rm x"}}`
	fakeAt = 1700000000 // quando nascem as sessões do tmux simulado
)

// promptScene é uma sessão do Claude Code num tmux simulado, com o agente parado.
type promptScene struct {
	*testing.T
	tmux  *fakeTmux
	hooks *ClaudeHooks
	mu    sync.Mutex
	// before roda antes de cada comando do tmux, sem a trava dele.
	before func(command string)
}

func newPromptScene(t *testing.T, events ...string) *promptScene {
	t.Helper()
	fake, sessions := newFakeTmux()
	s := &promptScene{T: t, tmux: fake}
	run := sessions.Run
	sessions.Run = func(ctx context.Context, args ...string) ([]byte, error) {
		s.mu.Lock()
		before := s.before
		s.mu.Unlock()
		if before != nil {
			before(args[2])
		}
		return run(ctx, args...)
	}
	s.hooks = &ClaudeHooks{SessionManager: sessions, InitCommand: "claude", Dir: filepath.Join(t.TempDir(), "avisos"), Agentd: "agentd", Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	s.hooks.Reset()
	if _, err := s.hooks.Create(context.Background(), "s1", "", nil); err != nil {
		t.Fatal(err)
	}
	s.event(events...)
	return s
}

// event entrega ao agentd o que o client avisaria.
func (s *promptScene) event(events ...string) {
	s.Helper()
	for _, e := range events {
		name, input, ok := strings.Cut(e, " ")
		if !ok {
			input = "{}"
		}
		body := strings.Replace(strings.Replace(input, "{", `{"hook_event_name":"`+name+`",`, 1), ",}", "}", 1)
		if err := RunHook(s.hooks.files["s1"], strings.NewReader(body)); err != nil {
			s.Error(err)
		}
	}
}

// on faz fn uma vez, logo antes do comando do tmux.
func (s *promptScene) on(command string, fn func()) {
	var once sync.Once
	s.mu.Lock()
	defer s.mu.Unlock()
	s.before = func(got string) {
		if got == command {
			once.Do(fn)
		}
	}
}

// starts faz o agente começar assim que o Enter chega.
func (s *promptScene) starts() { s.on("send-keys", func() { s.event("UserPromptSubmit") }) }

func (s *promptScene) suggest(lineEmpty bool) (string, error) {
	return s.hooks.Suggest(context.Background(), Suggestion{Session: "s1", Born: time.Unix(fakeAt, 0).UTC(), Text: line, LineEmpty: lineEmpty})
}

func (s *promptScene) typed() bool   { return strings.Contains(s.tmux.log(), "paste-buffer") }
func (s *promptScene) entered() bool { return strings.Contains(s.tmux.log(), "send-keys") }

// Só o agente parado à espera de uma instrução recebe o texto.
func TestSugestaoSoComOAgenteParado(t *testing.T) {
	ask := `PreToolUse {"tool_name":"AskUserQuestion","tool_input":{"questions":[{"question":"Qual?"}]}}`
	turn := func(event string, id int) string { return fmt.Sprintf(`%s {"prompt_id":"%d"}`, event, id) }
	for name, c := range map[string]struct {
		events []string
		keys   string
		want   error
		state  string
	}{
		"parado":                     {[]string{"UserPromptSubmit", "Stop"}, "", nil, "ready"},
		"perguntou e parou":          {[]string{`PostToolUse {"tool_name":"mcp__remote-agents__ask_human","tool_input":{"question":"Qual?"}}`, "Stop"}, "", nil, "ready"},
		"trabalhando":                {[]string{"UserPromptSubmit"}, "", ErrAgentBusy, "busy"},
		"com mensagem na fila":       {[]string{turn("UserPromptSubmit", 1), turn("UserPromptSubmit", 1), turn("Stop", 1)}, "", ErrAgentBusy, "busy"},
		"fila terminada":             {[]string{turn("UserPromptSubmit", 1), turn("UserPromptSubmit", 1), turn("Stop", 1), turn("Stop", 2)}, "", nil, "ready"},
		"fila no mesmo turno":        {[]string{turn("UserPromptSubmit", 1), turn("UserPromptSubmit", 1), turn("PostToolBatch", 1), turn("Stop", 1)}, "", nil, "ready"},
		"lote de um subagente":       {[]string{turn("UserPromptSubmit", 1), turn("UserPromptSubmit", 1), `PostToolBatch {"agent_id":"a"}`, turn("Stop", 1)}, "", ErrAgentBusy, "busy"},
		"outra instrução":            {[]string{turn("UserPromptSubmit", 1), turn("Stop", 1), turn("UserPromptSubmit", 2), turn("Stop", 2)}, "", nil, "ready"},
		"em segundo plano":           {[]string{"UserPromptSubmit", `Stop {"background_tasks":[{}]}`}, "", ErrAgentBusy, "busy"},
		"voltou sozinho":             {[]string{"Stop", "PostToolUse " + bash}, "", ErrAgentBusy, "busy"},
		"permissão que acaba de vir": {[]string{"UserPromptSubmit", "PermissionRequest " + bash}, "", ErrAgentWaiting, "waiting"},
		"permissão de um subagente":  {[]string{"Stop", `PermissionRequest {"agent_id":"a","tool_name":"Bash"}`}, "", ErrAgentWaiting, "waiting"},
		"pergunta":                   {[]string{"UserPromptSubmit", ask}, "", ErrAgentWaiting, "waiting"},
		"plano":                      {[]string{"UserPromptSubmit", `PreToolUse {"tool_name":"ExitPlanMode"}`}, "", ErrAgentWaiting, "waiting"},
		"formulário":                 {[]string{"UserPromptSubmit", `Elicitation {"message":"Qual?"}`}, "", ErrAgentWaiting, "waiting"},
		"menu com uma seta do dono":  {[]string{"UserPromptSubmit", "PermissionRequest " + bash}, "\x1b[B", ErrAgentWaiting, "waiting"},
		"menu com letras do dono":    {[]string{"UserPromptSubmit", "PermissionRequest " + bash}, "abc", ErrAgentWaiting, "waiting"},
		"menu respondido":            {[]string{"UserPromptSubmit", "PermissionRequest " + bash}, "1", ErrAgentBusy, "busy"},
		"recém-aberto":               {[]string{`SessionStart {"session_id":"x"}`}, "", ErrAgentUnknown, ""},
		"sem nenhum aviso":           {nil, "", ErrAgentUnknown, ""},
		"interrompido":               {[]string{"UserPromptSubmit", "Interrupt"}, "", ErrAgentUnknown, ""},
		"conversa trocada":           {[]string{"Stop", "SessionStart"}, "", ErrAgentUnknown, ""},
		"parado por um erro":         {[]string{"UserPromptSubmit", `StopFailure {"error":"rate_limit"}`}, "", ErrAgentUnknown, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newPromptScene(t, c.events...)
			s.hooks.Input("s1", []byte(c.keys))
			if list, err := s.hooks.List(context.Background()); err != nil || list[0].Input != c.state {
				t.Errorf("na lista: %+v %v, esperado %q", list, err, c.state)
			}
			s.starts()
			got, err := s.suggest(true)
			if !errors.Is(err, c.want) || err == nil && got != protocol.DeliverySent {
				t.Errorf("%q %v, esperado %v", got, err, c.want)
			}
			if s.typed() != (c.want == nil) || s.entered() != (c.want == nil) {
				t.Errorf("no terminal: %s", s.tmux.log())
			}
		})
	}
}

// O texto inteiro vai por uma colagem protegida, ao terminal da sessão, e só depois
// a tecla.
func TestSugestaoEhColadaInteira(t *testing.T) {
	s := newPromptScene(t, "Stop")
	s.starts()
	if got, err := s.suggest(false); got != protocol.DeliverySent || err != nil {
		t.Fatalf("%q %v", got, err)
	}
	var calls []string
	for _, c := range s.tmux.calls {
		if c[0] == "set-buffer" || c[0] == "paste-buffer" || c[0] == "send-keys" {
			calls = append(calls, strings.Join(c, " "))
		}
	}
	// O tmux come um ";" no fim do argumento.
	want := []string{"set-buffer -b sugestao-s1 -- " + strings.TrimSuffix(line, ";") + `\;`, "paste-buffer -p -d -b sugestao-s1 -t %1", "send-keys -t %1 Enter"}
	if !slices.Equal(calls, want) {
		t.Errorf("%q\nesperado %q", calls, want)
	}
}

// O que o dono pode ter deixado na linha impede o texto, até ele dizer que ela está
// vazia.
func TestSugestaoNaoSeMisturaComORascunho(t *testing.T) {
	during := func(keys ...string) func(*promptScene) {
		return func(s *promptScene) {
			for _, k := range keys {
				s.hooks.Input("s1", []byte(k))
			}
		}
	}
	for name, c := range map[string]struct {
		working, stopped func(*promptScene)
		draft            bool
	}{
		"nada":                           {nil, nil, false},
		"letras":                         {nil, during("a"), true},
		"seta":                           {nil, during("\x1b[A"), true},
		"colagem":                        {nil, during("\x1b[200~texto\x1b[201~"), true},
		"Enter":                          {nil, during("\r"), true},
		"Esc":                            {nil, during("\x1b"), true},
		"escrito enquanto trabalhava":    {during("depois faça isto"), nil, true},
		"foco e posição do cursor":       {nil, during("\x1b[I", "\x1b[O", "\x1b[12;40R", "\x1b[?12;40R", "\x1b[0n"), false},
		"identificação do terminal":      {nil, during("\x1b[?1;2c", "\x1b[>0;276;0c", "\x1bP>|xterm.js(5.5.0)\x1b\\", "\x1b[?2026;2$y"), false},
		"cores e tamanho":                {nil, during("\x1b]11;rgb:1a1a/1b1b/1c1c\x07\x1b]10;rgb:ffff/ffff/ffff\x1b\\", "\x1b]4;1;rgb:ff/00/00\x07", "\x1b[8;40;120t"), false},
		"resposta do terminal com texto": {nil, during("\x1b[Ia"), true},
		"resposta a um menu": {func(s *promptScene) {
			s.event("PermissionRequest " + bash)
			during("\x1b[B", "\x1b[A\r")(s)
			s.event("PostToolUse " + bash)
		}, nil, false},
		"texto depois de responder": {func(s *promptScene) {
			s.event("PermissionRequest " + bash)
			during("1", "2")(s)
			s.event("PostToolUse " + bash)
		}, nil, true},
		"rascunho com mensagem na fila": {func(s *promptScene) {
			during("segunda", "\r")(s)
			s.event(`UserPromptSubmit {"prompt_id":"1"}`)
			during("rascunho")(s)
		}, nil, true},
		"rascunho, e a fila anda": {func(s *promptScene) { during("segunda", "\r", "!rm x")(s) }, func(s *promptScene) { s.event("UserPromptSubmit", "Stop") }, true},
		"Enter com o agente trabalhando": {func(s *promptScene) {
			during("segunda", "\r")(s)
			s.event("UserPromptSubmit")
		}, nil, true},
		"rascunho, e o agente desperta sozinho": {nil, func(s *promptScene) {
			during("rascunho")(s)
			s.event("UserPromptSubmit", "Stop")
		}, true},
		"só desperta sozinho": {nil, func(s *promptScene) { s.event("UserPromptSubmit", "Stop") }, false},
		"instrução escrita antes de ele parar": {during("depois faça isto"), func(s *promptScene) {
			during("\r")(s)
			s.event("UserPromptSubmit", "Stop")
		}, false},
		"Enter depois de um erro": {nil, func(s *promptScene) {
			s.event("StopFailure")
			during("\r")(s)
			s.event("UserPromptSubmit", "Stop")
		}, true},
		"texto e Enter de uma vez": {nil, func(s *promptScene) {
			during("continue\r")(s)
			s.event("UserPromptSubmit", "Stop")
		}, true},
		"texto no menu": {func(s *promptScene) {
			s.event("PermissionRequest " + bash)
			during("não")(s)
			s.event("PostToolUse " + bash)
		}, nil, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newPromptScene(t)
			during("roda os testes", "\r")(s)
			s.event("UserPromptSubmit")
			if c.working != nil {
				c.working(s)
			}
			s.event("Stop")
			if c.stopped != nil {
				c.stopped(s)
			}
			s.starts()
			got, err := s.suggest(false)
			if c.draft != errors.Is(err, ErrDraft) || c.draft == s.typed() {
				t.Fatalf("%q %v", got, err)
			}
			if !c.draft {
				return
			}
			if got, err := s.suggest(true); got != protocol.DeliverySent || err != nil {
				t.Fatalf("com a linha vazia: %q %v", got, err)
			}
			// O Enter levou a linha inteira: a próxima não pergunta de novo.
			s.event("Stop")
			s.starts()
			if got, err := s.suggest(false); got != protocol.DeliverySent || err != nil {
				t.Errorf("a seguinte: %q %v", got, err)
			}
		})
	}
}

// Só o aviso que vem logo depois do Enter é a resposta a ele.
func TestEnterSemRespostaNaoEsvaziaALinha(t *testing.T) {
	enter := time.Unix(100, 0)
	for after, draft := range map[time.Duration]bool{-time.Second: true, 0: true, time.Second: false, submitWait: true, time.Hour: true} {
		l := &lineState{typed: enter, enter: true}
		l.settle(hookState{Started: enter.Add(after)})
		if l.draft() != draft {
			t.Errorf("aviso %s depois: rascunho %v", after, l.draft())
		}
	}
}

// O que o dono digita depois do Enter da sugestão continua sendo um rascunho.
func TestRascunhoDepoisDoEnterDaSugestao(t *testing.T) {
	s := newPromptScene(t, "Stop")
	s.on("send-keys", func() {
		s.hooks.Input("s1", []byte("x"))
		s.event("UserPromptSubmit", "Stop")
	})
	if got, err := s.suggest(true); got != protocol.DeliverySent || err != nil {
		t.Fatalf("%q %v", got, err)
	}
	if _, err := s.suggest(false); !errors.Is(err, ErrDraft) {
		t.Errorf("a seguinte: %v", err)
	}
}

// O agente que caiu deixa um aviso na tela, em que o Enter fecha a sessão.
func TestSugestaoComOAgenteTerminado(t *testing.T) {
	s := newPromptScene(t, "Stop")
	s.tmux.below = failureText + " (código 137). Pressione Enter para fechar a sessão.]\n"
	if list, err := s.hooks.List(context.Background()); err != nil || list[0].Input != "" {
		t.Errorf("na lista: %+v %v", list, err)
	}
	if got, err := s.suggest(true); !errors.Is(err, ErrAgentUnknown) || s.typed() || s.entered() {
		t.Errorf("%q %v", got, err)
	}
}

// Um tmux lento não segura o que a pessoa digita, nem faz esquecer as sessões que abrem
// durante a lista, inclusive com o nome de uma que fechou.
func TestListaLentaNaoSeguraODigitado(t *testing.T) {
	s := newPromptScene(t, "Stop")
	ctx := context.Background()
	if _, err := s.hooks.Create(ctx, "s2", "", nil); err != nil {
		t.Fatal(err)
	}
	if err := s.hooks.Kill(ctx, "s2"); err != nil {
		t.Fatal(err)
	}
	listing, release := make(chan struct{}), make(chan struct{})
	s.on("capture-pane", func() { close(listing); <-release })
	done := make(chan error)
	go func() { _, err := s.hooks.List(ctx); done <- err }()
	<-listing
	typed := make(chan struct{})
	go func() { s.hooks.Input("s1", []byte("a")); close(typed) }()
	select {
	case <-typed:
	case <-time.After(5 * time.Second):
		t.Error("a tecla esperou o tmux")
	}
	s.on("nenhum", nil) // Create também lista: só a primeira fica presa
	for _, name := range []string{"s2", "s3"} {
		if _, err := s.hooks.Create(ctx, name, "", nil); err != nil {
			t.Error(err)
		}
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	s.hooks.mu.Lock()
	defer s.hooks.mu.Unlock()
	if len(s.hooks.files) != 3 {
		t.Errorf("esquecida: %v", s.hooks.files)
	}
}

// O que muda entre colar e o Enter segura o Enter.
func TestSugestaoSemEnterSeAlgoMuda(t *testing.T) {
	for name, change := range map[string]func(*promptScene){
		"permissão": func(s *promptScene) { s.event(`PermissionRequest {"agent_id":"a","tool_name":"Bash"}`) },
		"tecla":     func(s *promptScene) { s.hooks.Input("s1", []byte("x")) },
		"colagem":   func(s *promptScene) { s.hooks.Input("s1", []byte("\x1b[200~x\x1b[201~")) },
		"instrução": func(s *promptScene) { s.event("UserPromptSubmit") },
		"outro fim": func(s *promptScene) { s.event("UserPromptSubmit", "Stop") },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newPromptScene(t, "Stop")
			s.on("paste-buffer", func() { change(s) })
			if got, err := s.suggest(true); got != protocol.DeliveryUnsent || err != nil || s.entered() {
				t.Errorf("%q %v: %s", got, err, s.tmux.log())
			}
		})
		t.Run(name+" antes de colar", func(t *testing.T) {
			t.Parallel()
			s := newPromptScene(t, "Stop")
			s.on("set-buffer", func() { change(s) })
			if got, err := s.suggest(false); err == nil || s.typed() || !strings.Contains(s.tmux.log(), "delete-buffer") {
				t.Errorf("%q %v: %s", got, err, s.tmux.log())
			}
		})
	}
}

// Depois de colar, nenhuma falha diz que nada foi digitado, e o que ficou na linha
// impede a próxima.
func TestSugestaoQueFicaNoMeio(t *testing.T) {
	for command, c := range map[string]struct {
		want  string
		clean bool
	}{"paste-buffer": {protocol.DeliveryUnknown, false}, "send-keys": {protocol.DeliveryUnknown, false}, "set-buffer": {"", true}, "list-sessions": {"", true}} {
		t.Run(command, func(t *testing.T) {
			t.Parallel()
			s := newPromptScene(t, "Stop")
			s.tmux.fail[command] = "travou"
			got, err := s.suggest(false)
			if got != c.want || (err != nil) != c.clean {
				t.Errorf("%q %v", got, err)
			}
			s.tmux.fail = map[string]string{}
			if _, err := s.suggest(false); errors.Is(err, ErrDraft) == c.clean {
				t.Errorf("a seguinte: %v", err)
			}
		})
	}
	t.Run("ninguém espera a resposta", func(t *testing.T) {
		t.Parallel()
		s := newPromptScene(t, "Stop")
		ctx, cancel := context.WithCancel(context.Background())
		s.on("paste-buffer", cancel)
		got, err := s.hooks.Suggest(ctx, Suggestion{Session: "s1", Born: time.Unix(fakeAt, 0), Text: line})
		if got != protocol.DeliveryUnsent || err != nil || s.entered() {
			t.Errorf("%q %v", got, err)
		}
	})
	t.Run("o agente não começa", func(t *testing.T) {
		t.Parallel()
		s := newPromptScene(t, "Stop")
		if got, err := s.suggest(false); got != protocol.DeliveryUnknown || err != nil {
			t.Errorf("%q %v", got, err)
		}
	})
	t.Run("a instrução da automação que falha", func(t *testing.T) {
		t.Parallel()
		s := newPromptScene(t, "Stop")
		s.tmux.fail["send-keys"] = "travou"
		if err := s.hooks.SendInput(context.Background(), "s1", "x"); err == nil {
			t.Fatal("deveria falhar")
		}
		s.tmux.fail = map[string]string{}
		if _, err := s.suggest(false); !errors.Is(err, ErrDraft) {
			t.Errorf("com o texto dela na linha: %v", err)
		}
	})
}

func TestSugestaoParaASessaoErrada(t *testing.T) {
	s := newPromptScene(t, "Stop")
	ctx := context.Background()
	for name, c := range map[string]Suggestion{
		"não existe":          {Session: "s2", Born: time.Unix(fakeAt, 0)},
		"outra de mesmo nome": {Session: "s1", Born: time.Unix(fakeAt+1, 0)},
	} {
		c.Text, c.Prompt = line, func() Prompt { return Prompt{Input: protocol.InputReady} }
		if got, err := s.hooks.Suggest(ctx, c); !errors.Is(err, ErrSessionNotFound) || got != "" {
			t.Errorf("%s: %q %v", name, got, err)
		}
	}
	// Um client que a plataforma não sabe ler.
	if _, err := s.hooks.Create(ctx, "eco", "eco", nil); err != nil {
		t.Fatal(err)
	}
	s.hooks.Input("eco", []byte("x"))
	if got, err := s.hooks.Suggest(ctx, Suggestion{Session: "eco", Born: time.Unix(fakeAt, 0), Text: line}); !errors.Is(err, ErrAgentUnknown) || got != "" {
		t.Errorf("sem adaptador: %q %v", got, err)
	}
	if s.typed() {
		t.Error("digitou numa delas")
	}
}

// Dois aceites ao mesmo tempo: o segundo encontra o agente trabalhando.
func TestDuasSugestoesAoMesmoTempo(t *testing.T) {
	s := newPromptScene(t, "Stop")
	s.starts()
	var wg sync.WaitGroup
	var mu sync.Mutex
	results := map[string]int{}
	for range 5 {
		wg.Go(func() {
			got, err := s.suggest(false)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				got = err.Error()
			}
			results[got]++
		})
	}
	wg.Wait()
	if results[protocol.DeliverySent] != 1 || results[ErrAgentBusy.Error()] != 4 {
		t.Errorf("%v", results)
	}
}

func TestSugestaoPeloRelay(t *testing.T) {
	srv, ts := startRelay(t)
	sessions := startAgent(t, srv, ts, newFakeSpawner())
	url := ts.URL + "/v1/sandboxes/sbx-1/sessions/s1/suggest"
	body := `{"createdAt":"2026-01-02T03:04:05Z","text":"Sugestão de Bia: x","lineEmpty":true}`
	for code, c := range map[string]struct {
		delivery string
		err      error
		status   int
	}{
		`"delivery":"unsent"`:   {protocol.DeliveryUnsent, nil, http.StatusOK},
		`"agent_busy"`:          {"", ErrAgentBusy, http.StatusConflict},
		`"agent_waiting"`:       {"", ErrAgentWaiting, http.StatusConflict},
		`"draft"`:               {"", ErrDraft, http.StatusConflict},
		`"session_not_found"`:   {"", ErrSessionNotFound, http.StatusNotFound},
		`"agent_unknown"`:       {"", ErrAgentUnknown, http.StatusConflict},
		`"code":"agent_unknown`: {"", errors.New("tmux set-buffer Sugestão de Bia: x"), http.StatusConflict},
	} {
		sessions.mu.Lock()
		sessions.suggest = func() (string, error) { return c.delivery, c.err }
		sessions.mu.Unlock()
		status, got := postJSON(t, url, body)
		if status != c.status || !strings.Contains(got, code) || strings.Contains(got, "Bia") {
			t.Errorf("%s: %d %s", code, status, got)
		}
	}
	sessions.mu.Lock()
	defer sessions.mu.Unlock()
	want := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	if got := sessions.suggests[0]; got.Session != "s1" || got.Text != "Sugestão de Bia: x" || !got.LineEmpty || !got.Born.Equal(want) {
		t.Errorf("no agentd: %+v", got)
	}
}

// noted é um terminal que registra a ordem em que as teclas chegam.
type noted struct {
	Terminal
	note func(string)
}

func (n noted) Write(p []byte) (int, error) { n.note("escrita "); return n.Terminal.Write(p) }

func (n noted) Spawn(command []string, cols, rows uint16) (Terminal, error) {
	term, err := PTYSpawner{}.Spawn(command, cols, rows)
	return noted{term, n.note}, err
}

// A tecla do dono é anotada antes de chegar ao terminal: quem confere a linha não a
// perde.
func TestEntradaEhAnotadaAntesDeChegarAoTerminal(t *testing.T) {
	srv, ts := startRelay(t)
	var mu sync.Mutex
	var log strings.Builder
	note := func(what string) { mu.Lock(); defer mu.Unlock(); log.WriteString(what) }
	cfg := testConfig(t, ts)
	cfg.OnInput = func(string, []byte) { note("anotada ") }
	startAgentWith(t, srv, cfg, newFakeSessions("s1"), noted{note: note})
	ctx := testCtx(t)
	browser := openTerminal(t, ctx, ts)
	if err := browser.Write(ctx, websocket.MessageBinary, []byte("x\n")); err != nil {
		t.Fatal(err)
	}
	readUntil(t, ctx, browser, "x")
	mu.Lock()
	defer mu.Unlock()
	if !strings.HasPrefix(log.String(), "anotada escrita ") {
		t.Errorf("ordem: %q", log.String())
	}
}

// O texto chega ao programa como o dono o viu, no tmux da sandbox.
func TestSugerirNoTmuxDeVerdade(t *testing.T) {
	tmux := realTmux(t)
	ctx := context.Background()
	out := t.TempDir()
	for name, c := range map[string]struct {
		init, text, want string
	}{
		"protegida":  {`printf '\033[?2004h'; `, "Sugestão de Bia: a; b;", "\x1b[200~Sugestão de Bia: a; b;\x1b[201~\r"},
		"pura":       {"", `Sugestão de Bia: $(id) #{pid} \;`, `Sugestão de Bia: $(id) #{pid} \;` + "\r"},
		"de-oito-kb": {"", "Sugestão de Bia: " + strings.Repeat("é", 4000), "Sugestão de Bia: " + strings.Repeat("é", 4000) + "\r"},
	} {
		file := filepath.Join(out, name)
		session, err := tmux.Create(ctx, name, "stty raw -echo; "+c.init+"echo pronto; cat > "+file, nil)
		if err != nil {
			t.Fatal(err)
		}
		var born time.Time
		waitFor(t, func() bool {
			list, _ := tmux.List(ctx)
			i := slices.IndexFunc(list, func(o protocol.SessionInfo) bool { return o.Name == session })
			if i < 0 || !strings.Contains(strings.Join(list[i].Preview, " "), "pronto") {
				return false
			}
			born = list[i].CreatedAt
			return true
		})
		// O agente começa quando o Enter chega.
		read := func() string { data, _ := os.ReadFile(file); return string(data) }
		prompt := func() Prompt {
			if strings.HasSuffix(read(), "\r") {
				return Prompt{Input: protocol.InputBusy}
			}
			return Prompt{Input: protocol.InputReady}
		}
		if got, err := tmux.Suggest(ctx, Suggestion{Session: session, Born: born, Text: c.text, Prompt: prompt}); got != protocol.DeliverySent || err != nil {
			t.Errorf("%s: %q %v", name, got, err)
		}
		if got := read(); got != c.want {
			t.Errorf("%s: chegou %.80q, esperado %.80q", name, got, c.want)
		}
	}
	if list, err := tmux.run(ctx, "list-buffers"); err != nil || len(list) > 0 {
		t.Errorf("sobrou o texto no tmux: %s %v", list, err)
	}
}

package editor

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/coder/websocket"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
)

var errDown = errors.New("banco fora")

// platform é o serviço de sandboxes, com as recusas que o teste escolhe.
type platform struct {
	mu     sync.Mutex
	err    error // a resposta de CheckEditor e do login
	lasts  time.Duration
	checks int
	team   string // o time da sandbox agora
	audit  []string
}

func (p *platform) Get(_ context.Context, user cp.User, action cp.Action, id string) (cp.Sandbox, error) {
	if action != cp.ConnectEditor || user.ID != "ana" {
		return cp.Sandbox{}, cp.ErrNotFound
	}
	return cp.Sandbox{ID: id, OwnerID: "ana"}, nil
}

func (p *platform) CheckEditor(context.Context, string, string) (cp.EditorTerms, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.checks++
	return cp.EditorTerms{TeamID: p.team, Lasts: p.lasts}, p.err
}

func (p *platform) Audit(_ context.Context, user cp.User, action, target, detail string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.audit = append(p.audit, strings.Join([]string{user.ID, action, target, detail}, "|"))
}

func (p *platform) set(err error, lasts time.Duration) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.err, p.lasts = err, lasts
}

func (p *platform) log() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return strings.Join(p.audit, "\n")
}

type dialer struct {
	url string
	err error
}

func (d dialer) Editor(ctx context.Context, _ string) (*websocket.Conn, error) {
	if d.err != nil {
		return nil, d.err
	}
	conn, _, err := websocket.Dial(ctx, d.url, nil)
	return conn, err
}

var ana = cp.User{ID: "ana"}

func newService(d Dialer) (*Service, *platform) {
	p := &platform{lasts: time.Hour}
	return New(p, d, func(context.Context, string, string) error { return nil }, cptest.QuietLog()), p
}

func opened(t *testing.T, s *Service, sandbox string) Credential {
	t.Helper()
	code, err := s.NewCode(t.Context(), ana, "lgn-1", sandbox)
	if err != nil {
		t.Fatal(err)
	}
	c, err := s.Exchange(t.Context(), code.Code, "darwin/arm64")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func (s *Service) has(token string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.byToken(token)
	return err == nil
}

func TestCodigoServeUmaVez(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, p := newService(nil)
		defer s.Close()
		if _, err := s.NewCode(t.Context(), cp.User{ID: "bia"}, "lgn-2", "sbx-1"); !errors.Is(err, cp.ErrNotFound) {
			t.Errorf("outra pessoa: %v", err)
		}
		first, _ := s.NewCode(t.Context(), ana, "lgn-1", "sbx-1")
		second, err := s.NewCode(t.Context(), ana, "lgn-1", "sbx-1")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.Exchange(t.Context(), first.Code, ""); !errors.Is(err, ErrRejected) {
			t.Errorf("o código novo substitui o que esperava: %v", err)
		}
		if list, _ := s.List(t.Context(), ana, "sbx-1"); len(list) != 0 {
			t.Errorf("um código não é um acesso: %+v", list)
		}
		c, err := s.Exchange(t.Context(), " "+second.Code+"\n", "windows; rm -rf")
		if err != nil || c.SandboxID != "sbx-1" || !c.ExpiresAt.Equal(time.Now().Add(time.Hour)) {
			t.Fatalf("%+v %v", c, err)
		}
		if _, err := s.Exchange(t.Context(), second.Code, ""); !errors.Is(err, ErrRejected) {
			t.Errorf("de novo: %v", err)
		}
		if _, err := s.Exchange(t.Context(), c.Token, ""); !errors.Is(err, ErrRejected) {
			t.Errorf("a credencial não é um código: %v", err)
		}
		list, err := s.List(t.Context(), ana, "sbx-1")
		if err != nil || len(list) != 1 || list[0].Device != "" || list[0].LastUsedAt != nil {
			t.Errorf("o que o programa diz da máquina é conferido: %+v %v", list, err)
		}
		if p.log() != "ana|sandbox.editor_open|sbx-1|" {
			t.Errorf("auditoria: %s", p.log())
		}

		late, _ := s.NewCode(t.Context(), ana, "lgn-1", "sbx-2")
		time.Sleep(CodeTTL)
		if _, err := s.Exchange(t.Context(), late.Code, ""); !errors.Is(err, ErrRejected) {
			t.Errorf("vencido: %v", err)
		}
	})
}

// Dois programas com o mesmo código: um só entra, mesmo que os dois passem da conferência.
func TestCodigoDisputado(t *testing.T) {
	s, _ := newService(nil)
	defer s.Close()
	code, _ := s.NewCode(t.Context(), ana, "lgn-1", "sbx-1")
	var both, done sync.WaitGroup
	both.Add(2)
	s.login = func(context.Context, string, string) error { both.Done(); both.Wait(); return nil }
	won := make(chan error, 2)
	for range 2 {
		done.Go(func() { _, err := s.Exchange(t.Context(), code.Code, ""); won <- err })
	}
	done.Wait()
	if a, b := <-won, <-won; (a == nil) == (b == nil) {
		t.Errorf("um só: %v e %v", a, b)
	}
}

func TestLimiteDeAcessos(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, _ := newService(nil)
		defer s.Close()
		for range MaxAccesses {
			opened(t, s, "sbx-1")
			time.Sleep(time.Second)
		}
		if _, err := s.NewCode(t.Context(), ana, "lgn-1", "sbx-1"); !errors.Is(err, cp.ErrConflict) {
			t.Fatalf("a mais: %v", err)
		}
		opened(t, s, "sbx-2") // cada sandbox tem os seus
		list, _ := s.List(t.Context(), ana, "sbx-1")
		if len(list) != MaxAccesses || !list[0].StartedAt.Before(list[1].StartedAt) {
			t.Fatalf("%+v", list)
		}
		if err := s.End(t.Context(), ana, "sbx-2", list[0].ID); !errors.Is(err, cp.ErrNotFound) {
			t.Errorf("de outra sandbox: %v", err)
		}
		if err := s.End(t.Context(), cp.User{ID: "bia"}, "sbx-1", list[0].ID); !errors.Is(err, cp.ErrNotFound) {
			t.Errorf("de outra pessoa: %v", err)
		}
		if err := s.End(t.Context(), ana, "sbx-1", list[0].ID); err != nil {
			t.Fatal(err)
		}
		opened(t, s, "sbx-1")
	})
}

// O acesso acaba com o que o sustenta, mesmo sem ninguém conectado, e não volta depois.
func TestAcessoAcabaComOQueOSustenta(t *testing.T) {
	for name, c := range map[string]struct {
		err  error
		why  string
		wait time.Duration
	}{
		"o login acabou":         {cp.ErrLoginEnded, "o seu login na plataforma acabou", 0},
		"saiu do time":           {cp.ErrNotFound, "você não tem mais acesso a esta sandbox", 0},
		"a regra desligou":       {&cp.EditorOffError{Origin: cp.FromTeam}, "o time não deixa abrir as sandboxes no editor", 0},
		"a sandbox foi suspensa": {cp.ErrConflict, "a sandbox não está mais ligada", 0},
		"sem ninguém avisar":     {cp.ErrLoginEnded, "o seu login na plataforma acabou", checkEvery},
		"o banco não responde":   {errDown, "não foi possível conferir se ele ainda vale", checkPatience},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, p := newService(nil)
				defer s.Close()
				token := opened(t, s, "sbx-1").Token
				p.set(c.err, 0)
				if c.wait == 0 {
					s.Recheck()
				}
				time.Sleep(c.wait)
				synctest.Wait()
				if s.has(token) {
					t.Fatal("a credencial ainda vale")
				}
				p.set(nil, time.Hour)
				if _, err := s.Open(t.Context(), token); !errors.Is(err, ErrRejected) {
					t.Errorf("ela não volta: %v", err)
				}
				if !strings.HasSuffix(p.log(), "ana|sandbox.editor_end|sbx-1|"+c.why) {
					t.Errorf("auditoria: %s", p.log())
				}
			})
		})
	}
}

// Quem sai do time leva a sandbox, que volta a ser pessoal: o acesso de antes não segue.
func TestAcessoNaoMudaDeTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, p := newService(nil)
		defer s.Close()
		token := opened(t, s, "sbx-1").Token
		p.mu.Lock()
		p.team = "web"
		p.mu.Unlock()
		if _, err := s.Open(t.Context(), token); !errors.Is(err, cp.ErrNotFound) {
			t.Errorf("antes do aviso: %v", err)
		}
		s.Recheck()
		synctest.Wait()
		if s.has(token) {
			t.Error("a credencial ainda vale")
		}
	})
}

func TestAcessoEsperaOBancoVoltar(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, p := newService(nil)
		defer s.Close()
		token := opened(t, s, "sbx-1").Token
		p.set(errDown, 0)
		time.Sleep(checkEvery + time.Second)
		p.set(nil, time.Hour)
		time.Sleep(checkPatience)
		if !s.has(token) {
			t.Error("uma falha passageira não derruba o editor")
		}
		// Com o banco fora, o prazo continua valendo.
		time.Sleep(time.Hour - 2*checkEvery - checkPatience)
		p.set(errDown, 0)
		time.Sleep(checkEvery)
		if s.has(token) {
			t.Error("o prazo passou")
		}
	})
}

// Um editor esquecido não segura a sandbox para sempre, e encurtar a regra vale na hora.
func TestPrazoDoAcesso(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, p := newService(nil)
		defer s.Close()
		long, short := opened(t, s, "sbx-1").Token, opened(t, s, "sbx-2").Token
		if err := s.Leave(short); err != nil {
			t.Fatal(err)
		}
		if err := s.Leave(short); !errors.Is(err, ErrRejected) {
			t.Errorf("já saiu: %v", err)
		}
		p.set(nil, 3*time.Hour) // aumentar não estica o que existe
		time.Sleep(time.Hour - time.Second)
		if !s.has(long) {
			t.Fatal("cedo demais")
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if s.has(long) || !strings.Contains(p.log(), "o prazo dele acabou") {
			t.Fatalf("depois do prazo: %s", p.log())
		}
		again := opened(t, s, "sbx-1").Token
		time.Sleep(time.Hour)
		p.set(nil, 30*time.Minute)
		s.Recheck()
		synctest.Wait()
		if s.has(again) {
			t.Error("a regra encurtou")
		}
	})
}

func TestSemConferenciaNadaAbre(t *testing.T) {
	s, p := newService(dialer{err: cp.ErrEditorOutdated})
	code, _ := s.NewCode(t.Context(), ana, "lgn-1", "sbx-1")
	token := opened(t, s, "sbx-2").Token
	if _, err := s.Open(t.Context(), token); !errors.Is(err, cp.ErrEditorOutdated) {
		t.Errorf("o motivo do Relay: %v", err)
	}
	p.set(errDown, 0)
	if _, err := s.NewCode(t.Context(), ana, "lgn-1", "sbx-1"); !errors.Is(err, errDown) {
		t.Errorf("código: %v", err)
	}
	if _, err := s.Exchange(t.Context(), code.Code, ""); !errors.Is(err, errDown) {
		t.Errorf("troca: %v", err)
	}
	if _, err := s.Open(t.Context(), token); !errors.Is(err, errDown) {
		t.Errorf("conexão: %v", err)
	}
	if list, _ := s.List(t.Context(), ana, "sbx-2"); list[0].Connections != 0 || list[0].LastUsedAt == nil {
		t.Errorf("as que falharam não contam: %+v", list)
	}
	if _, err := s.List(t.Context(), cp.User{ID: "bia"}, "sbx-2"); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("lista: %v", err)
	}
	p.set(nil, time.Hour)
	if _, err := s.Exchange(t.Context(), code.Code, ""); err != nil {
		t.Errorf("a falha não gasta o código: %v", err)
	}
	s.login = func(context.Context, string, string) error { return cp.ErrLoginEnded }
	if _, err := s.Open(t.Context(), token); !errors.Is(err, cp.ErrLoginEnded) {
		t.Errorf("o login é conferido a cada conexão: %v", err)
	}
	s.Close()
	s.login = func(context.Context, string, string) error { return nil }
	if _, err := s.NewCode(t.Context(), ana, "lgn-1", "sbx-1"); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("a plataforma está parando: %v", err)
	}
}

// bridge é o caminho inteiro: o programa, este serviço e a sandbox, que devolve o que recebe.
type bridge struct {
	s     *Service
	p     *platform
	front string
	token string
	left  chan struct{} // fecha quando a sandbox perde a conexão
}

func newBridge(t *testing.T, setup ...func(*Service)) *bridge {
	t.Helper()
	b := &bridge{left: make(chan struct{})}
	once := sync.OnceFunc(func() { close(b.left) })
	sandbox := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		c.SetReadLimit(2 * maxFrame) // quem limita é o serviço
		for {
			typ, data, err := c.Read(context.Background())
			if err != nil {
				once()
				return
			}
			if n, ok := strings.CutPrefix(string(data), "manda "); ok {
				size, _ := strconv.Atoi(n)
				_ = c.Write(context.Background(), typ, make([]byte, size))
				continue
			}
			if string(data) == "sai" {
				c.Close(websocket.StatusNormalClosure, "")
				return
			}
			_ = c.Write(context.Background(), typ, append([]byte("eco "), data...))
		}
	}))
	t.Cleanup(sandbox.Close)
	b.s, b.p = newService(dialer{url: "ws" + strings.TrimPrefix(sandbox.URL, "http")})
	for _, set := range setup {
		set(b.s)
	}
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		session, err := b.s.Open(r.Context(), b.token)
		if err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			session.Drop()
			return
		}
		session.Carry(r.Context(), c)
	}))
	t.Cleanup(front.Close)
	b.front = "ws" + strings.TrimPrefix(front.URL, "http")
	b.token = opened(t, b.s, "sbx-1").Token
	t.Cleanup(b.s.Close)
	return b
}

func (b *bridge) dial(t *testing.T) *websocket.Conn {
	t.Helper()
	c, _, err := websocket.Dial(t.Context(), b.front, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.CloseNow() })
	if err := c.Write(t.Context(), websocket.MessageBinary, []byte("oi")); err != nil {
		t.Fatal(err)
	}
	if _, got, err := c.Read(t.Context()); err != nil || string(got) != "eco oi" {
		t.Fatalf("%q %v", got, err)
	}
	return c
}

func (b *bridge) connections(t *testing.T) int {
	t.Helper()
	list, err := b.s.List(t.Context(), ana, "sbx-1")
	if err != nil || len(list) != 1 {
		t.Fatalf("%+v %v", list, err)
	}
	return list[0].Connections
}

// Cortar o acesso derruba a conexão aberta na hora, e quem está no editor sabe por quê.
func TestCortarDerrubaAConexaoAberta(t *testing.T) {
	for name, c := range map[string]struct {
		do  func(b *bridge)
		why string
	}{
		"o dono corta": {func(b *bridge) {
			list, _ := b.s.List(context.Background(), ana, "sbx-1")
			_ = b.s.End(context.Background(), ana, "sbx-1", list[0].ID)
		}, "encerrado na plataforma"},
		"o login acaba":         {func(b *bridge) { b.p.set(cp.ErrLoginEnded, 0); b.s.Recheck() }, "o seu login na plataforma acabou"},
		"a plataforma reinicia": {func(b *bridge) { go b.s.Close() }, "a plataforma reiniciou"},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBridge(t)
			conn := b.dial(t)
			if b.connections(t) != 1 {
				t.Error("a conexão aparece para o dono")
			}
			c.do(b)
			_, _, err := conn.Read(t.Context())
			closed, ok := errors.AsType[websocket.CloseError](err)
			if !ok || closed.Code != websocket.StatusPolicyViolation || closed.Reason != "o acesso acabou: "+c.why {
				t.Errorf("fechamento: %v", err)
			}
			<-b.left
		})
	}
}

func TestConexaoAcabaComQuemSai(t *testing.T) {
	b := newBridge(t)
	first := b.dial(t)
	for range maxConnections - 1 {
		b.dial(t)
	}
	_, resp, err := websocket.Dial(t.Context(), b.front, nil)
	if err == nil || resp == nil || resp.StatusCode != http.StatusConflict {
		t.Errorf("conexão a mais: %v", err)
	}
	if err := first.Write(t.Context(), websocket.MessageBinary, []byte("sai")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := first.Read(t.Context()); websocket.CloseStatus(err) != websocket.StatusNormalClosure {
		t.Errorf("a sandbox saiu: %v", err)
	}
	for b.connections(t) == maxConnections { // o lugar vaga logo depois da despedida
		time.Sleep(time.Millisecond)
	}
	b.dial(t)
}

func TestConexaoSoLevaBytes(t *testing.T) {
	b := newBridge(t)
	c := b.dial(t)
	if err := c.Write(t.Context(), websocket.MessageText, []byte("texto")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.Read(t.Context()); err == nil {
		t.Error("um quadro de texto encerra a conexão")
	}
	<-b.left
	c = b.dial(t)
	if err := c.Write(t.Context(), websocket.MessageBinary, make([]byte, maxFrame+1)); err == nil {
		_, _, err = c.Read(t.Context())
		if err == nil {
			t.Error("um quadro grande demais encerra a conexão")
		}
	}
}

// O quadro da sandbox tem o mesmo limite: ela é hostil e não enche a memória da plataforma.
func TestQuadroDaSandboxTemLimite(t *testing.T) {
	b := newBridge(t)
	for size, passes := range map[int]bool{maxFrame: true, maxFrame + 1: false} {
		c := b.dial(t)
		c.SetReadLimit(4 * maxFrame)
		if err := c.Write(t.Context(), websocket.MessageBinary, []byte("manda "+strconv.Itoa(size))); err != nil {
			t.Fatal(err)
		}
		if _, data, err := c.Read(t.Context()); (err == nil && len(data) == size) != passes {
			t.Errorf("%d bytes: chegaram %d, %v", size, len(data), err)
		}
	}
}

// Quem fecha a tampa do notebook não segura a sandbox ligada: sem resposta, a conexão cai.
func TestConexaoCaiQuandoAMaquinaSome(t *testing.T) {
	tick := make(chan time.Time)
	b := newBridge(t, func(s *Service) {
		s.patience = 10 * time.Millisecond
		s.after = func(d time.Duration) <-chan time.Time {
			if d == pingEvery {
				return tick
			}
			return nil
		}
	})
	b.dial(t) // ninguém lê daqui em diante, e o WebSocket só responde a quem lê
	tick <- time.Time{}
	<-b.left
}

// A conexão leva a folga de uma vez e, depois, espera a vez de cada quadro.
func TestConexaoRespeitaABanda(t *testing.T) {
	waits := make(chan time.Duration, 1)
	b := newBridge(t, func(s *Service) {
		still := time.Now()
		s.now = func() time.Time { return still }
		s.after = func(d time.Duration) <-chan time.Time {
			if d == pingEvery || d >= checkEvery {
				return nil
			}
			select {
			case waits <- d:
			default:
			}
			return nil // a vez não chega
		}
	})
	c := b.dial(t)
	c.SetReadLimit(maxFrame)
	half := make([]byte, maxFrame/2) // a sandbox devolve um pouco mais do que recebe
	go func() {
		for range 2*burst/maxFrame + 1 {
			_ = c.Write(context.Background(), websocket.MessageBinary, half)
		}
	}()
	go func() {
		for {
			if _, _, err := c.Read(context.Background()); err != nil {
				return
			}
		}
	}()
	select {
	case wait := <-waits: // passou da folga
		if want := (&pace{rate: bytesPerSecond}).cost(len(half)); wait <= 0 || wait > want+time.Millisecond {
			t.Errorf("esperou %v, e não até %v", wait, want)
		}
	case <-time.After(10 * time.Second):
		t.Error("nada esperou a vez")
	}
}

func TestRitmo(t *testing.T) {
	now := time.Unix(1000, 0)
	p := pace{rate: 100, burst: 50}
	if p.take(now, 50) > 0 {
		t.Error("o que cabe na folga passa logo")
	}
	if got := p.take(now, 100); got != time.Second {
		t.Errorf("depois, no ritmo: %v", got)
	}
	if got := p.take(now.Add(time.Hour), 150); got != time.Second {
		t.Errorf("parado, só a folga volta: %v", got)
	}
}

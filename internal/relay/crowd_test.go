package relay

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"remote-agents/internal/agenttoken"
	"remote-agents/internal/protocol"
)

func TestMuitasSandboxesEsperamAVez(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newCrowd(2, 1, 1, 20*time.Second)
		var now, most, served atomic.Int64
		var all sync.WaitGroup
		for i := range 10 {
			all.Go(func() {
				leave, err := c.enter(t.Context(), string(rune('a'+i)))
				if err != nil {
					t.Error(err)
					return
				}
				defer leave()
				most.Store(max(most.Load(), now.Add(1)))
				time.Sleep(time.Second)
				now.Add(-1)
				served.Add(1)
			})
		}
		all.Wait()
		if served.Load() != 10 || most.Load() > 2 {
			t.Errorf("%d atendidas, %d ao mesmo tempo", served.Load(), most.Load())
		}
		if len(c.now) != 0 {
			t.Errorf("ficaram contas: %v", c.now)
		}
	})
}

func TestUmaSandboxNaoOcupaOLugarDasOutras(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newCrowd(2, 1, 1, 20*time.Second)
		leave, err := c.enter(t.Context(), "a")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.enter(t.Context(), "a"); !errors.Is(err, errCrowded) {
			t.Errorf("%v", err)
		}
		other, err := c.enter(t.Context(), "b")
		if err != nil {
			t.Fatal(err)
		}
		began := time.Now()
		if _, err := c.enter(t.Context(), "c"); !errors.Is(err, errCrowded) || time.Since(began) != 20*time.Second {
			t.Errorf("%v em %s", err, time.Since(began))
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := c.enter(ctx, "c"); !errors.Is(err, context.Canceled) {
			t.Errorf("%v", err)
		}
		other()
		leave()
		if leave, err = c.enter(t.Context(), "a"); err != nil {
			t.Fatalf("o lugar não voltou: %v", err)
		}
		leave()
	})
}

func TestVariaveisEPerfilTemLimite(t *testing.T) {
	platform := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") }))
	defer platform.Close()
	a := newAccessRelay(t, oneKey)
	a.srv.asking = newCrowd(1, 1, 1, time.Millisecond)
	get := func(path string) int {
		req, _ := http.NewRequest(http.MethodGet, a.ts.URL+path, nil)
		req.Header.Set("Authorization", "Bearer "+tok("sbx-a"))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		return resp.StatusCode
	}
	leave, err := a.srv.asking.enter(t.Context(), "sbx-outra")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{protocol.AgentVariablesPath, protocol.AgentProfilePath} {
		if code := get(path); code != http.StatusServiceUnavailable {
			t.Errorf("%s com tudo ocupado: %d", path, code)
		}
	}
	leave()
	for _, path := range []string{protocol.AgentVariablesPath, protocol.AgentProfilePath} {
		if code := get(path); code != http.StatusOK {
			t.Errorf("%s: %d", path, code)
		}
	}
}

// O token do ambiente, que o agentd antigo mostra ao voltar, também é perguntado.
func TestTokenDoAmbienteTemLimite(t *testing.T) {
	a := newAccessRelay(t, oneKey)
	a.srv.asking = newCrowd(1, 1, 1, time.Millisecond)
	boot := a.issue(t, oneKey, agenttoken.Boot, "sbx-a", time.Hour)
	leave, err := a.srv.asking.enter(t.Context(), "sbx-outra")
	if err != nil {
		t.Fatal(err)
	}
	// Um 401 diria ao agentd que o token não vale mais, e ao git, que a senha está errada.
	if tools, git := a.status(t, boot); tools != http.StatusServiceUnavailable || git != http.StatusServiceUnavailable {
		t.Errorf("com tudo ocupado: %d %d", tools, git)
	}
	a.mu.Lock()
	if a.issued != "" {
		t.Error("perguntou ao control plane sem lugar")
	}
	a.mu.Unlock()
	leave()
	if tools, _ := a.status(t, boot); tools != http.StatusOK {
		t.Errorf("com lugar: %d", tools)
	}
}

// Uma página de preview abre muitos fluxos juntos, e cada um confere o token do ambiente.
func TestPedidosJuntosDeUmaSandboxEsperam(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newCrowd(crowdMax, crowdEach, crowdLine, crowdWait)
		var all sync.WaitGroup
		var now, most atomic.Int64
		for range crowdLine {
			all.Go(func() {
				leave, err := c.enter(t.Context(), "a")
				if err != nil {
					t.Error(err)
					return
				}
				most.Store(max(most.Load(), now.Add(1)))
				time.Sleep(100 * time.Millisecond)
				now.Add(-1)
				leave()
				leave() // repetir não devolve o lugar de outro
			})
		}
		synctest.Wait()
		if _, err := c.enter(t.Context(), "a"); !errors.Is(err, errCrowded) {
			t.Errorf("a fila de uma sandbox não tem fim: %v", err)
		}
		if leave, err := c.enter(t.Context(), "b"); err != nil {
			t.Errorf("a fila de uma prende as outras: %v", err)
		} else {
			leave()
		}
		all.Wait()
		if most.Load() > crowdEach || len(c.now) != 0 || len(c.slots) != 0 {
			t.Errorf("%d juntos; sobraram %d contas e %d lugares", most.Load(), len(c.now), len(c.slots))
		}
	})
}

// raw manda um pedido escrito à mão, que pode ficar pela metade, e deixa a conexão aberta.
func raw(t *testing.T, ts *httptest.Server, request string) net.Conn {
	t.Helper()
	conn, err := net.Dial("tcp", strings.TrimPrefix(ts.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	if _, err := io.WriteString(conn, request); err != nil {
		t.Fatal(err)
	}
	return conn
}

// slowPlatform é um control plane que espera o corpo inteiro e devolve um perfil que não cabe
// nos buffers da conexão. asked avisa que um pedido chegou a ele.
func slowPlatform(t *testing.T) (a *accessRelay, asked chan struct{}) {
	t.Helper()
	asked = make(chan struct{}, 100)
	platform := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked <- struct{}{}
		_, _ = io.Copy(io.Discard, r.Body)
		if r.URL.Path == protocol.PlatformProfilePath && r.Method == http.MethodGet {
			_, _ = w.Write(make([]byte, 32<<20))
			return
		}
		_, _ = io.WriteString(w, "ok")
	}))
	t.Cleanup(platform.Close)
	a = newAccessRelay(t, oneKey)
	proxy, err := a.srv.newPlatformProxy(platform.URL)
	if err != nil {
		t.Fatal(err)
	}
	a.srv.platform = proxy
	a.srv.asking = newCrowd(1, 1, 1, 20*time.Second)
	return a, asked
}

// O lugar é de todas: uma sandbox que não termina de enviar, ou não lê a resposta, não o segura.
func TestSandboxHostilNaoSeguraOLugar(t *testing.T) {
	for name, tt := range map[string]struct {
		line    string // a primeira do pedido
		body    string
		arrives bool // o pedido chega ao control plane
	}{
		"GET com corpo que não termina":  {"GET " + protocol.AgentVariablesPath, "Content-Length: 100\r\n\r\nx", true},
		"GET em pedaços sem fim":         {"GET " + protocol.AgentVariablesPath, "Transfer-Encoding: chunked\r\n\r\n1\r\nx\r\n", true},
		"POST com corpo que não termina": {"POST " + protocol.AgentProfilePath, "Content-Length: 100\r\n\r\n{", false},
		"resposta que ninguém lê":        {"GET " + protocol.AgentProfilePath, "\r\n", true},
	} {
		t.Run(name, func(t *testing.T) {
			a, asked := slowPlatform(t)
			raw(t, a.ts, tt.line+" HTTP/1.1\r\nHost: relay\r\nAuthorization: Bearer "+tok("sbx-hostil")+"\r\n"+tt.body)
			if tt.arrives {
				<-asked
			}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			req, _ := http.NewRequestWithContext(ctx, http.MethodGet, a.ts.URL+protocol.AgentVariablesPath, nil)
			req.Header.Set("Authorization", "Bearer "+tok("sbx-a"))
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatalf("a outra sandbox não foi atendida: %v", err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				t.Errorf("a outra sandbox recebeu %d", resp.StatusCode)
			}
		})
	}
}

// Um control plane que não responde também não prende o lugar para sempre.
func TestPedidoSemRespostaTemPrazo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &Server{asking: newCrowd(1, 1, 1, 20*time.Second), log: slog.New(slog.DiscardHandler)}
		s.platform = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			<-r.Context().Done()
			w.WriteHeader(http.StatusBadGateway)
		})
		began := time.Now()
		rec := httptest.NewRecorder()
		s.ask(rec, httptest.NewRequest(http.MethodGet, protocol.AgentVariablesPath, nil), agenttoken.Claims{SandboxID: "a"})
		if rec.Code != http.StatusBadGateway || time.Since(began) != askLimit || len(s.asking.slots) != 0 {
			t.Errorf("%d em %s, %d lugares presos", rec.Code, time.Since(began), len(s.asking.slots))
		}
	})
}

func TestResultadoDePerfilChegaInteiro(t *testing.T) {
	a := newAccessRelay(t, oneKey)
	got := make(chan string, 1)
	a.srv.platform = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got <- string(body)
		w.WriteHeader(http.StatusNoContent)
	})
	post := func(body string) int {
		req, _ := http.NewRequest(http.MethodPost, a.ts.URL+protocol.AgentProfilePath, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+tok("sbx-a"))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if code := post(`{"hash":"x"}`); code != http.StatusNoContent || <-got != `{"hash":"x"}` {
		t.Errorf("%d", code)
	}
	if code := post(strings.Repeat("x", maxAskBody+1)); code != http.StatusBadRequest {
		t.Errorf("corpo grande demais: %d", code)
	}
}

// A espera pode durar segundos, e o acesso acabar no meio dela.
func TestCorteDuranteAEsperaVale(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, kind := range []agenttoken.Kind{agenttoken.Access, agenttoken.Boot} {
			s := &Server{asking: newCrowd(1, 1, 1, 20*time.Second), log: slog.New(slog.DiscardHandler)}
			s.platform = http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Errorf("%v: atendida depois do corte", kind) })
			leave, err := s.asking.enter(t.Context(), "outra")
			if err != nil {
				t.Fatal(err)
			}
			rec, done := httptest.NewRecorder(), make(chan struct{})
			go func() {
				defer close(done)
				s.ask(rec, httptest.NewRequest(http.MethodGet, protocol.AgentVariablesPath, nil), agenttoken.Claims{SandboxID: "a", Kind: kind, IssuedAt: time.Now()})
			}()
			synctest.Wait()
			s.revoked.add("a", time.Now(), time.Now())
			leave()
			<-done
			if rec.Code != http.StatusUnauthorized {
				t.Errorf("%v: %d", kind, rec.Code)
			}
		}
	})
}

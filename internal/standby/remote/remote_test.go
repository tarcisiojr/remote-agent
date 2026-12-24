package remote

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"remote-agents/internal/standby"
)

const token = "token-interno"

var (
	quiet  = slog.New(slog.DiscardHandler)
	relayA = Holder("relay-a", "10.0.0.1", "x")
	relayB = Holder("relay-b", "10.0.0.2", "y")
)

// books é o registro em memória.
type books struct {
	mu   sync.Mutex
	turn standby.Turn
	cuts map[string]time.Time
	err  error
	all  int // vezes em que se pediram todos os cortes
}

func (b *books) Watch(context.Context, string, bool) (standby.Turn, int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.turn, 1, b.err
}

func (b *books) Take(_ context.Context, seen standby.Turn, id string) (standby.Turn, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.err != nil {
		return standby.Turn{}, b.err
	}
	if b.turn.Epoch == seen.Epoch+1 && b.turn.Holder == id {
		return b.turn, nil
	}
	if b.turn.Epoch != seen.Epoch {
		return standby.Turn{}, standby.ErrLost
	}
	b.turn = standby.Turn{Epoch: seen.Epoch + 1, Holder: id}
	return b.turn, nil
}

func (b *books) Renew(_ context.Context, mine standby.Turn) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.err == nil && b.turn.Epoch != mine.Epoch {
		return 0, standby.ErrLost
	}
	b.turn.Beat++
	return 1, b.err
}

func (b *books) Release(context.Context, standby.Turn) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.turn.Released = true
	return b.err
}

func (b *books) Cuts(_ context.Context, recent bool) (map[string]time.Time, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !recent {
		b.all++
	}
	return maps.Clone(b.cuts), nil
}

// now é a vez e quantas vezes se pediram todos os cortes. A réplica mais lenta ainda pode
// estar atendendo o pedido que a outra já respondeu.
func (b *books) now() (standby.Turn, int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.turn, b.all
}

func handler(b *books) *Handler {
	return &Handler{Books: b, Token: token, Clear: func(context.Context) error { return nil }, Log: quiet}
}

// memory liga o cliente a réplicas em memória. nil é uma que aceita e nunca responde.
type memory map[string]http.Handler

func (m memory) RoundTrip(r *http.Request) (*http.Response, error) {
	h := m[r.URL.Hostname()]
	if h == nil {
		<-r.Context().Done()
		return nil, r.Context().Err()
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	return rec.Result(), nil
}

// taps são os cortes que o Relay recebeu.
type taps struct {
	mu  sync.Mutex
	got map[string]time.Time
}

func (c *taps) cut(id string, before time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.got == nil {
		c.got = map[string]time.Time{}
	}
	c.got[id] = before
}

func newClient(t *testing.T, replicas memory) (*Client, *taps) {
	t.Helper()
	seen := &taps{}
	c, err := NewClient("http://controlplane-turn:8090", token, seen.cut)
	if err != nil {
		t.Fatal(err)
	}
	c.http.Transport = replicas
	c.resolve = func(context.Context, string) ([]string, error) {
		var hosts []string
		for host := range replicas {
			hosts = append(hosts, host)
		}
		return hosts, nil
	}
	return c, seen
}

func TestAVezPassaPorQualquerReplica(t *testing.T) {
	now := time.UnixMilli(1700000000000).UTC()
	b := &books{cuts: map[string]time.Time{"sbx-1": now}}
	c, seen := newClient(t, memory{"10.0.0.8": handler(b), "10.0.0.9": handler(b)})
	turn, ahead, err := c.Watch(t.Context(), relayA, true)
	if err != nil || ahead != 1 {
		t.Fatalf("%+v %d %v", turn, ahead, err)
	}
	mine, err := c.Take(t.Context(), turn, relayA)
	if err != nil || mine.Epoch != 1 || mine.Holder != relayA {
		t.Fatalf("%+v %v", mine, err)
	}
	if _, all := b.now(); !seen.got["sbx-1"].Equal(now) || all == 0 {
		t.Errorf("assumiu sem os acessos cortados: %v", seen.got)
	}
	b.mu.Lock()
	b.cuts["sbx-2"] = now
	b.mu.Unlock()
	if n, err := c.Renew(t.Context(), mine); err != nil || n != 1 || seen.got["sbx-2"].IsZero() {
		t.Errorf("%d %v %v", n, err, seen.got)
	}
	if _, err := c.Take(t.Context(), turn, relayB); !errors.Is(err, standby.ErrLost) {
		t.Errorf("dois na vez: %v", err)
	}
	if err := c.Release(t.Context(), mine); err != nil {
		t.Error(err)
	}
	if turn, _ := b.now(); !turn.Released {
		t.Error("a vez não foi entregue")
	}
}

func TestUmaReplicaTravadaNaoAtrasaARenovacao(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := &books{turn: standby.Turn{Epoch: 3, Holder: relayA}}
		broken := &books{err: errors.New("banco fora")}
		c, _ := newClient(t, memory{"10.0.0.7": nil, "10.0.0.8": handler(broken), "10.0.0.9": handler(b)})
		began := time.Now()
		if _, err := c.Renew(t.Context(), standby.Turn{Epoch: 3, Holder: relayA}); err != nil {
			t.Fatal(err)
		}
		if spent := time.Since(began); spent != 0 {
			t.Errorf("esperou %s pela réplica travada", spent)
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		c, _ = newClient(t, memory{"10.0.0.7": nil, "10.0.0.8": handler(broken)})
		_, err := c.Renew(ctx, standby.Turn{Epoch: 3, Holder: relayA})
		if err == nil || errors.Is(err, standby.ErrLost) || !strings.Contains(err.Error(), "registro da vez não respondeu") {
			t.Errorf("sem resposta não é vez perdida: %v", err)
		}
		time.Sleep(time.Minute) // os pedidos à travada desistem sozinhos
	})
}

// O DNS do cluster pode estar no nó que caiu.
func TestSemDNSValemOsUltimosEnderecos(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := &books{turn: standby.Turn{Epoch: 3}}
		c, _ := newClient(t, memory{"10.0.0.9": handler(b)})
		mine := standby.Turn{Epoch: 3, Holder: relayA}
		if _, err := c.Renew(t.Context(), mine); err != nil {
			t.Fatal(err)
		}
		synctest.Wait() // a consulta de antes já leu resolve
		c.resolve = func(ctx context.Context, _ string) ([]string, error) { <-ctx.Done(); return nil, ctx.Err() }
		began := time.Now()
		if _, err := c.Renew(t.Context(), mine); err != nil || time.Since(began) > time.Second {
			t.Errorf("%v em %s", err, time.Since(began))
		}
		synctest.Wait()
		c.mu.Lock()
		c.known = nil
		c.mu.Unlock()
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if _, err := c.Renew(ctx, mine); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("%v", err)
		}
		synctest.Wait()
		c.resolve = func(context.Context, string) ([]string, error) { return nil, nil }
		if _, err := c.Renew(t.Context(), mine); !errors.Is(err, errNobody) {
			t.Errorf("%v", err)
		}
		synctest.Wait()
		time.Sleep(time.Minute) // as consultas presas terminam sozinhas
	})
}

// slow demora a chegar ao banco, e conta as consultas cortadas no meio.
type slow struct {
	books
	cut, done atomic.Int32
}

func (s *slow) Renew(ctx context.Context, mine standby.Turn) (int, error) {
	select {
	case <-ctx.Done():
		s.cut.Add(1)
		return 0, ctx.Err()
	case <-time.After(time.Second):
	}
	s.done.Add(1)
	return s.books.Renew(ctx, mine)
}

// Cortar a consulta da réplica mais lenta derrubaria a conexão dela com o banco a cada volta.
func TestAReplicaMaisLentaTerminaOQueRecebeu(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		turn := standby.Turn{Epoch: 3, Holder: relayA}
		late := &slow{books: books{turn: turn}}
		h := handler(&late.books)
		h.Books = late
		c, _ := newClient(t, memory{"10.0.0.8": h, "10.0.0.9": handler(&books{turn: turn})})
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		if _, err := c.Renew(ctx, turn); err != nil {
			t.Fatal(err)
		}
		cancel()
		time.Sleep(time.Minute)
		if late.cut.Load() != 0 || late.done.Load() != 1 {
			t.Errorf("%d cortadas, %d terminadas", late.cut.Load(), late.done.Load())
		}
		gone, cancel := context.WithCancel(t.Context())
		time.AfterFunc(100*time.Millisecond, cancel)
		c, _ = newClient(t, memory{"10.0.0.7": nil})
		if _, err := c.Renew(gone, turn); !errors.Is(err, context.Canceled) {
			t.Errorf("quem para não espera a resposta: %v", err)
		}
		time.Sleep(time.Minute)
	})
}

func TestPedidosRecusados(t *testing.T) {
	good := `{"op":"watch","id":"` + relayA + `"}`
	for name, tt := range map[string]struct {
		method, auth, body string
		want               int
	}{
		"sem token":             {"POST", "", good, http.StatusUnauthorized},
		"token errado":          {"POST", "Bearer outro", good, http.StatusUnauthorized},
		"GET":                   {"GET", "Bearer " + token, good, http.StatusBadRequest},
		"não é JSON":            {"POST", "Bearer " + token, "oi", http.StatusBadRequest},
		"operação desconhecida": {"POST", "Bearer " + token, `{"op":"x","id":"` + relayA + `"}`, http.StatusBadRequest},
		"sem id":                {"POST", "Bearer " + token, `{"op":"take"}`, http.StatusBadRequest},
		"endereço inventado":    {"POST", "Bearer " + token, `{"op":"take","id":"relay-a/fora.example.com/x"}`, http.StatusBadRequest},
		"renovar sem dono":      {"POST", "Bearer " + token, `{"op":"renew","id":"` + relayA + `"}`, http.StatusBadRequest},
		"grande demais":         {"POST", "Bearer " + token, `{"op":"watch","id":"` + strings.Repeat("a", maxBody) + `"}`, http.StatusBadRequest},
		"certo":                 {"POST", "Bearer " + token, good, http.StatusOK},
	} {
		req := httptest.NewRequest(tt.method, Path, strings.NewReader(tt.body))
		if tt.auth != "" {
			req.Header.Set("Authorization", tt.auth)
		}
		rec := httptest.NewRecorder()
		handler(&books{}).ServeHTTP(rec, req)
		if rec.Code != tt.want {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
	open := handler(&books{})
	open.Token = ""
	req := httptest.NewRequest("POST", Path, strings.NewReader(good))
	req.Header.Set("Authorization", "Bearer ")
	rec := httptest.NewRecorder()
	if open.ServeHTTP(rec, req); rec.Code != http.StatusUnauthorized {
		t.Errorf("sem token configurado, qualquer um entra: %d", rec.Code)
	}
}

func TestNinguemAssumeComUmRelaySemReservaNoAr(t *testing.T) {
	b := &books{}
	h := handler(b)
	h.Clear = func(context.Context) error { return errors.New("o pod relay-velho ainda está no ar") }
	c, _ := newClient(t, memory{"10.0.0.9": h})
	if _, err := c.Take(t.Context(), standby.Turn{}, relayA); err == nil || !strings.Contains(err.Error(), "relay-velho") || b.turn.Epoch != 0 {
		t.Errorf("%v %+v", err, b.turn)
	}
}

func TestOErroDoBancoNaoSaiNaResposta(t *testing.T) {
	b := &books{err: errors.New("postgres://usuario:senha@banco")}
	c, _ := newClient(t, memory{"10.0.0.9": handler(b)})
	if _, _, err := c.Watch(t.Context(), relayA, true); err == nil || strings.Contains(err.Error(), "senha") {
		t.Errorf("%v", err)
	}
}

// A resposta de outra coisa que atenda no endereço não vale como vez.
func TestRespostaQueNaoEDaVez(t *testing.T) {
	for name, h := range map[string]http.HandlerFunc{
		"página":        func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "<html>") },
		"conflito seco": func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusConflict) },
	} {
		c, _ := newClient(t, memory{"10.0.0.9": h})
		if _, err := c.Renew(t.Context(), standby.Turn{Holder: relayA}); err == nil || errors.Is(err, standby.ErrLost) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Com TLS, a conexão vai ao IP e o certificado é conferido pelo nome; o cliente não segue
// redirecionamento, que levaria o token embora.
func TestClienteFalaComARede(t *testing.T) {
	h := http.Handler(handler(&books{turn: standby.Turn{Epoch: 5}}))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { h.ServeHTTP(w, r) }))
	defer srv.Close()
	_, port, _ := net.SplitHostPort(srv.Listener.Addr().String())
	c, err := NewClient("http://localhost:"+port, token, nil)
	if err != nil {
		t.Fatal(err)
	}
	c.resolve = func(context.Context, string) ([]string, error) { return []string{"127.0.0.1", "127.0.0.1"}, nil }
	if turn, _, err := c.Watch(t.Context(), relayA, false); err != nil || turn.Epoch != 5 {
		t.Errorf("%+v %v", turn, err)
	}
	h = http.RedirectHandler("http://example.com/", http.StatusTemporaryRedirect)
	if _, _, err := c.Watch(t.Context(), relayA, false); err == nil || !strings.Contains(err.Error(), "307") {
		t.Errorf("%v", err)
	}
	if tr := c.http.Transport.(*http.Transport); tr.TLSClientConfig.ServerName != "localhost" || tr.Proxy != nil {
		t.Error("o certificado seria conferido pelo IP, ou o pedido iria por um proxy")
	}
}

func TestConfiguracaoDoCliente(t *testing.T) {
	for _, base := range []string{"", "controlplane", "ftp://x", "http://", "http://[::1"} {
		if _, err := NewClient(base, token, nil); err == nil {
			t.Errorf("aceitou %q", base)
		}
	}
	if _, err := NewClient("http://x", "", nil); err == nil {
		t.Error("aceitou sem token")
	}
}

func TestIdDizOPodEOEndereco(t *testing.T) {
	pod, ip, ok := ParseHolder(Holder("relay-a", "fd00::1", "z"))
	if !ok || pod != "relay-a" || ip.String() != "fd00::1" {
		t.Errorf("%q %s %v", pod, ip, ok)
	}
	for _, id := range []string{"", "relay-a", "relay-a/10.0.0.1", "relay-a/nome/x", "Relay_A/10.0.0.1/x", "/10.0.0.1/x", "relay-a/fe80::1%eth0/x", "a/10.0.0.1/x/y"} {
		if _, _, ok := ParseHolder(id); ok {
			t.Errorf("aceitou %q", id)
		}
	}
}

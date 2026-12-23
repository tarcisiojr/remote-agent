package egress

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"remote-agents/internal/protocol"
)

// controlPlane finge o control plane inteiro: a política e de quem é cada endereço.
type controlPlane struct {
	mu       sync.Mutex
	policy   protocol.EgressPolicy
	callers  map[string]protocol.EgressCaller
	down     bool // sem resposta sobre endereços
	old      bool // o anterior: recusa os campos que não conhece
	asked    []string
	received []map[string]any
}

func (c *controlPlane) change(f func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	f()
}

func (c *controlPlane) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	if r.URL.Path == protocol.EgressCallerPath {
		ip, _ := body["ip"].(string)
		c.asked = append(c.asked, ip)
		if c.down {
			http.Error(w, "fora", http.StatusServiceUnavailable)
			return
		}
		got, ok := c.callers[ip]
		if !ok {
			got = protocol.EgressCaller{Kind: protocol.CallerUnknown}
		}
		_ = json.NewEncoder(w).Encode(got)
		return
	}
	if _, isNew := body["identifies"]; c.old && isNew {
		http.Error(w, "campo desconhecido", http.StatusBadRequest)
		return
	}
	c.received = append(c.received, body)
	_ = json.NewEncoder(w).Encode(c.policy)
}

// sandboxCaller é a sandbox com estas listas: a da organização, a do blueprint e o limite.
func sandboxCaller(id string, org, list, limit []string) protocol.EgressCaller {
	c := protocol.EgressCaller{Kind: protocol.CallerSandbox, Sandbox: id, Allow: org,
		Layers: []protocol.EgressLayer{{Cause: protocol.CauseOrganization, Allow: org}}}
	for _, l := range []protocol.EgressLayer{{Cause: protocol.CauseBlueprint, Allow: list}, {Cause: protocol.CauseLimit, Allow: limit}} {
		if l.Allow != nil {
			c.Allow = slices.DeleteFunc(slices.Clone(c.Allow), func(h string) bool { return !slices.Contains(l.Allow, h) })
			c.Layers = append(c.Layers, l)
		}
	}
	return c
}

// follower é um proxy que segue o control plane falso, sem o relógio das sincronias.
type follower struct {
	*Proxy
	t   *testing.T
	src PolicySource

	mu                      sync.Mutex
	decisions, looked, cuts []string
}

func newFollower(t *testing.T, cp *controlPlane, internet string) *follower {
	t.Helper()
	ts := httptest.NewServer(cp)
	t.Cleanup(ts.Close)
	f := &follower{Proxy: New(Allowlist{}, quiet), t: t, src: PolicySource{URL: ts.URL, Token: "segredo", Interval: time.Hour}}
	keep := func(to *[]string) func(string) {
		return func(v string) {
			f.mu.Lock()
			defer f.mu.Unlock()
			*to = append(*to, v)
		}
	}
	f.Decided, f.LookedUp, f.Cut = keep(&f.decisions), keep(&f.looked), keep(&f.cuts)
	f.Dial = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, internet)
	}
	stopped, cancel := context.WithCancel(context.Background())
	cancel()
	f.FollowPolicy(stopped, f.src) // liga as perguntas; a sincronia fica com o teste
	f.sync()
	return f
}

func (f *follower) sync() {
	f.t.Helper()
	if err := f.syncOnce(context.Background(), f.src); err != nil {
		f.t.Fatal(err)
	}
}

func (f *follower) seen(of *[]string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(*of)
}

// get pede uma página como se viesse do endereço.
func (f *follower) get(ip, host string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "http://"+host+"/", nil)
	req.RemoteAddr = net.JoinHostPort(ip, "40000")
	req.Header.Set("X-Forwarded-For", "10.0.0.1") // nenhum cabeçalho conta
	f.ServeHTTP(rec, req)
	return rec
}

func internet(t *testing.T) string {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "conteúdo") }))
	t.Cleanup(ts.Close)
	return ts.Listener.Addr().String()
}

var orgHosts = []string{"pypi.org", "ghcr.io", "registry.npmjs.org"}

func TestCadaSandboxComASuaLista(t *testing.T) {
	cp := &controlPlane{policy: protocol.EgressPolicy{Allow: orgHosts, Narrowed: true}, callers: map[string]protocol.EgressCaller{
		"10.0.0.1": sandboxCaller("sbx-livre", orgHosts, nil, nil),
		"10.0.0.2": sandboxCaller("sbx-lista", orgHosts, []string{"pypi.org"}, nil),
		"10.0.0.3": sandboxCaller("sbx-limite", orgHosts, []string{"pypi.org", "ghcr.io"}, []string{"pypi.org"}),
		"10.0.0.4": {Kind: protocol.CallerBuild, Allow: orgHosts},
		"10.0.0.5": {Kind: protocol.CallerAmbiguous},
	}}
	f := newFollower(t, cp, internet(t))
	for _, c := range []struct {
		ip, host string
		code     int
		says     string
	}{
		{"10.0.0.1", "ghcr.io", 200, "conteúdo"},
		{"10.0.0.1", "evil.example", 403, "não está liberado pela organização"},
		{"10.0.0.2", "pypi.org", 200, "conteúdo"},
		{"::ffff:10.0.0.2", "pypi.org", 200, "conteúdo"}, // o mesmo endereço, escrito em IPv6
		{"10.0.0.2", "ghcr.io", 403, "ghcr.io está fora da lista do blueprint"},
		{"10.0.0.2", "evil.example", 403, "não está liberado pela organização"},
		{"10.0.0.3", "ghcr.io", 403, "blueprint mais restrito"},
		{"10.0.0.4", "ghcr.io", 200, "conteúdo"},
		{"10.0.0.5", "pypi.org", 403, "não reconheceu esta conexão"},
		{"10.0.0.9", "pypi.org", 403, "não reconheceu esta conexão"},
		{"10.0.0.2", "1.2.3.4", 403, "só deixa sair por nome"},
	} {
		if rec := f.get(c.ip, c.host); rec.Code != c.code || !strings.Contains(rec.Body.String(), c.says) {
			t.Errorf("%s → %s: %d %s", c.ip, c.host, rec.Code, rec.Body)
		}
	}
	if got := f.seen(&f.decisions); !slices.Contains(got, DecisionDeniedBlueprint) || !slices.Contains(got, DecisionDeniedCaller) || !slices.Contains(got, DecisionDeniedHost) {
		t.Fatalf("decisões: %v", got)
	}

	// A sincronia leva cada recusa com a sandbox e a causa, e os endereços vistos.
	f.sync()
	sent := cp.received[len(cp.received)-1]
	blocks := map[string]string{}
	for _, b := range sent["blocked"].([]any) {
		m := b.(map[string]any)
		blocks[fmt.Sprint(m["sandbox"], " ", m["host"])] = fmt.Sprint(m["cause"])
	}
	if len(blocks) != 4 || blocks["sbx-lista ghcr.io"] != protocol.CauseBlueprint || blocks["sbx-limite ghcr.io"] != protocol.CauseLimit || blocks["sbx-livre evil.example"] != protocol.CauseOrganization {
		t.Fatalf("bloqueios: %v", blocks)
	}
	if sources := sent["sources"].([]any); len(sources) != 6 {
		t.Fatalf("endereços: %v", sources)
	}
}

func TestSemListasNaoPergunta(t *testing.T) {
	cp := &controlPlane{policy: protocol.EgressPolicy{Allow: orgHosts}, callers: map[string]protocol.EgressCaller{"10.0.0.1": sandboxCaller("sbx-a", orgHosts, nil, nil)}}
	f := newFollower(t, cp, internet(t))
	if rec := f.get("10.0.0.1", "pypi.org"); rec.Code != 200 || len(cp.asked) != 0 {
		t.Fatalf("%d, perguntas %v", rec.Code, cp.asked)
	}
	// A recusa pergunta, para a pessoa vê-la na sandbox certa; sem resposta, recusa igual.
	f.get("10.0.0.1", "evil.example")
	cp.change(func() { cp.down = true })
	if rec := f.get("10.0.0.2", "outro.example"); rec.Code != 403 || !strings.Contains(rec.Body.String(), "organização") {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	got := f.blocked.take()
	if len(got) != 2 || got[0].Sandbox != "sbx-a" || got[1].Sandbox != "" {
		t.Fatalf("bloqueios: %+v", got)
	}
}

func TestEspelhoGoSegueAListaDeQuemPede(t *testing.T) {
	hosts := []string{"proxy.golang.org", "pypi.org"}
	cp := &controlPlane{policy: protocol.EgressPolicy{Allow: hosts, Narrowed: true}, callers: map[string]protocol.EgressCaller{
		"10.0.0.2": sandboxCaller("sbx-lista", hosts, []string{"pypi.org"}, nil)}}
	f := newFollower(t, cp, internet(t))
	req := httptest.NewRequest(http.MethodGet, "/go/a.b/c/@v/list", nil)
	req.RemoteAddr = "10.0.0.2:40000"
	rec := httptest.NewRecorder()
	f.ServeHTTP(rec, req)
	if rec.Code != 403 || !strings.Contains(rec.Body.String(), "lista do blueprint") {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if got := f.blocked.take(); len(got) != 1 || got[0].Host != "proxy.golang.org" || got[0].Sandbox != "sbx-lista" {
		t.Fatalf("a recusa do espelho aparece na sandbox: %+v", got)
	}
}

func TestRespostaGuardada(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int32
		var fail atomic.Bool
		var results []string
		c := &callers{looked: func(r string) { results = append(results, r) }, ask: func(_ context.Context, ip string) (protocol.EgressCaller, error) {
			calls.Add(1)
			time.Sleep(10 * time.Millisecond)
			if fail.Load() {
				return protocol.EgressCaller{}, errors.New("fora")
			}
			return protocol.EgressCaller{Kind: protocol.CallerSandbox, Sandbox: "sbx-" + ip}, nil
		}}
		find := func(ip string) error {
			got, err := c.find(t.Context(), ip, callerAge, callerWait)
			if err == nil && got.Sandbox != "sbx-"+ip {
				t.Fatalf("resposta de outro endereço: %+v", got)
			}
			return err
		}
		var all sync.WaitGroup
		for range 100 {
			all.Go(func() { _ = find("a") })
		}
		all.Wait()
		if calls.Load() != 1 {
			t.Fatalf("%d perguntas para cem conexões", calls.Load())
		}
		time.Sleep(callerAge)
		_ = find("a")
		if calls.Load() != 2 {
			t.Fatal("a resposta velha não foi renovada")
		}

		// Com o control plane fora, a última vale por um tempo; quem nunca teve resposta
		// não passa. A falha também é guardada, para não perguntar a cada conexão.
		fail.Store(true)
		time.Sleep(callerAge)
		if err := errors.Join(find("a"), find("a")); err != nil || calls.Load() != 3 {
			t.Fatalf("%v, %d perguntas", err, calls.Load())
		}
		if err := find("novo"); !errors.Is(err, errNoAnswer) {
			t.Fatalf("sem nenhuma resposta: %v", err)
		}
		time.Sleep(callerStale)
		if err := find("a"); !errors.Is(err, errNoAnswer) {
			t.Fatalf("resposta velha demais: %v", err)
		}
		if want := []string{"sandbox", "sandbox", LookupStale, LookupError, LookupError}; !slices.Equal(results, want) {
			t.Fatalf("medidas: %v", results)
		}

		// Quem desiste não derruba a pergunta dos outros.
		gone, cancel := context.WithCancel(t.Context())
		cancel()
		c.entry("a").turn <- struct{}{}
		if _, err := c.find(gone, "a", callerAge, callerWait); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}

		// Os endereços parados são esquecidos.
		for i := range maxCallers {
			c.entry(fmt.Sprint(i))
		}
		time.Sleep(callerStale + time.Second)
		c.entry("outro")
		if len(c.byIP) != 1 {
			t.Fatalf("%d endereços guardados", len(c.byIP))
		}
	})
}

// Sem listas, perguntar só serve para dizer de quem foi a recusa: um control plane travado
// não a atrasa.
func TestRecusaSemListasNaoEsperaMuito(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := New(ParseAllowlist("pypi.org"), quiet)
		p.callers.Store(&callers{ask: func(ctx context.Context, _ string) (protocol.EgressCaller, error) {
			<-ctx.Done()
			return protocol.EgressCaller{}, ctx.Err()
		}})
		refused := func() time.Duration {
			start := time.Now()
			if v := p.decide(t.Context(), "10.0.0.1:1", "evil.example:443", "443"); v.denied != DecisionDeniedHost {
				t.Fatalf("%+v", v)
			}
			return time.Since(start)
		}
		if took := refused(); took > reportWait {
			t.Fatalf("a recusa demorou %v", took)
		}
		p.policy.Store(&policy{narrowed: true})
		time.Sleep(callerAge)
		start := time.Now()
		if v := p.decide(t.Context(), "10.0.0.1:1", "evil.example:443", "443"); v.denied != DecisionDeniedCaller || time.Since(start) != callerWait {
			t.Fatalf("com listas, espera a resposta: %+v em %v", v, time.Since(start))
		}
	})
}

func TestEnderecoDeQuemSeConecta(t *testing.T) {
	for in, want := range map[string]string{"10.0.0.1:80": "10.0.0.1", "[fd00::1%eth0]:80": "fd00::1", "[::ffff:10.0.0.1]:80": "10.0.0.1", "10.0.0.1": "10.0.0.1", "@": "", "": ""} {
		if got := sourceIP(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
	var s sourceLog
	for i := range maxSources + 50 {
		s.add(fmt.Sprint(i), "")
	}
	if got := s.take(); len(got) != maxSources || len(s.take()) != 0 {
		t.Fatalf("%d endereços", len(got))
	}
}

func TestControlPlaneAnterior(t *testing.T) {
	cp := &controlPlane{old: true, policy: protocol.EgressPolicy{Allow: orgHosts}}
	f := newFollower(t, cp, internet(t))
	f.get("10.0.0.1", "evil.example")
	f.sync()
	if rec := f.get("10.0.0.1", "pypi.org"); rec.Code != 200 {
		t.Fatalf("a rede para durante a atualização: %d", rec.Code)
	}
	sent := cp.received[len(cp.received)-1]
	if len(sent) != 1 && len(sent) != 2 || sent["blocked"].([]any)[0].(map[string]any)["host"] != "evil.example" {
		t.Fatalf("enviado: %v", sent)
	}
}

// echo é um destino com TLS que devolve o que recebe.
func echo(t *testing.T) string {
	t.Helper()
	donor := httptest.NewTLSServer(nil)
	cert := donor.TLS.Certificates
	donor.Close()
	l, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: cert}) //nolint:gosec // certificado de teste
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() { defer c.Close(); _, _ = io.Copy(c, c) }()
		}
	}()
	return l.Addr().String()
}

// says manda uma linha pelo túnel e diz se ela volta.
func says(c net.Conn) bool {
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.WriteString(c, "oi\n"); err != nil {
		return false
	}
	_, err := io.ReadFull(c, make([]byte, 3))
	return err == nil
}

func TestCortaSoQuemPerdeuODestino(t *testing.T) {
	// 127.0.0.1 é a origem de todas as conexões deste teste.
	const me = "127.0.0.1"
	all := []string{"a.example", "b.example"}
	cp := &controlPlane{policy: protocol.EgressPolicy{Allow: all}, callers: map[string]protocol.EgressCaller{me: sandboxCaller("sbx-a", all, nil, nil)}}
	f := newFollower(t, cp, echo(t))
	proxy := httptest.NewServer(f)
	defer proxy.Close()
	open := func(host string) net.Conn {
		t.Helper()
		raw, status := connect(t, proxy, host+":443")
		c := tls.Client(raw, &tls.Config{ServerName: host, InsecureSkipVerify: true}) //nolint:gosec // certificado de teste
		if status != 200 || !says(c) {
			t.Fatalf("túnel para %s: %d", host, status)
		}
		t.Cleanup(func() { _ = c.Close() })
		return c
	}
	state := func(step string, conns map[net.Conn]bool) {
		t.Helper()
		f.sync()
		for c, want := range conns {
			if says(c) != want {
				t.Fatalf("%s: túnel aberto = %v, esperado %v", step, !want, want)
			}
		}
	}
	a, b := open("a.example"), open("b.example")
	cp.change(func() { cp.policy.Narrowed = true })
	state("primeira lista, sem mudar o alcance", map[net.Conn]bool{a: true, b: true})

	cp.change(func() { cp.down = true })
	state("control plane sem responder", map[net.Conn]bool{a: true, b: true})

	cp.change(func() {
		cp.down = false
		cp.callers[me] = sandboxCaller("sbx-a", all, []string{"b.example"}, nil)
	})
	state("a lista apertou", map[net.Conn]bool{a: false, b: true})

	cp.change(func() { cp.callers[me] = sandboxCaller("sbx-outra", all, nil, nil) })
	state("o endereço mudou de dono", map[net.Conn]bool{b: false})

	c := open("b.example")
	cp.change(func() { delete(cp.callers, me) })
	state("o endereço ficou sem dono", map[net.Conn]bool{c: false})

	cp.change(func() { cp.policy = protocol.EgressPolicy{Allow: all} })
	f.sync()
	d, e := open("a.example"), open("b.example")
	cp.change(func() { cp.policy = protocol.EgressPolicy{Allow: []string{"b.example"}} })
	state("a organização desligou o destino", map[net.Conn]bool{d: false, e: true})

	if want := []string{CutList, CutCaller, CutCaller, CutList}; !slices.Equal(f.seen(&f.cuts), want) {
		t.Fatalf("cortes: %v", f.cuts)
	}
}

func TestDownloadCortadoNaoPareceCompleto(t *testing.T) {
	more := make(chan struct{})
	defer close(more)
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, strings.Repeat("começo", 20<<10)) // mais que os buffers do caminho
		w.(http.Flusher).Flush()
		<-more
	}))
	defer slow.CloseClientConnections()
	cp := &controlPlane{policy: protocol.EgressPolicy{Allow: orgHosts}}
	f := newFollower(t, cp, slow.Listener.Addr().String())
	proxy := httptest.NewServer(f)
	defer proxy.Close()
	conn, err := net.Dial("tcp", proxy.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	fmt.Fprint(conn, "GET http://pypi.org/x HTTP/1.1\r\nHost: pypi.org\r\n\r\n")
	head := make([]byte, 12)
	if _, err := io.ReadFull(conn, head); err != nil || !strings.HasSuffix(string(head), "200") {
		t.Fatalf("%q %v", head, err)
	}
	cp.change(func() { cp.policy.Allow = nil })
	f.sync()
	rest, err := io.ReadAll(conn)
	if err != nil || strings.HasSuffix(string(rest), "0\r\n\r\n") {
		t.Fatalf("quem baixa acha que terminou: %d bytes, %v", len(rest), err)
	}
}

// A lista pode apertar entre a decisão e o registro da conexão.
func TestPoliticaMudaDuranteAAbertura(t *testing.T) {
	cp := &controlPlane{policy: protocol.EgressPolicy{Allow: orgHosts}}
	f := newFollower(t, cp, internet(t))
	v := f.decide(t.Context(), "10.0.0.1:1", "pypi.org:443", "443")
	cp.change(func() { cp.policy.Allow = nil })
	f.sync()
	flow, done := f.start(t.Context(), v)
	defer done()
	stopped := false
	flow.onCut(func() { stopped = true })
	if !stopped || !flow.wasCut() {
		t.Fatal("a conexão ficou aberta num destino fechado")
	}
}

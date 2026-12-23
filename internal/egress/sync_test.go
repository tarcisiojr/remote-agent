package egress

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"remote-agents/internal/protocol"
)

// fakePolicy finge ser o control plane e guarda o que o proxy enviou.
type fakePolicy struct {
	mu       sync.Mutex
	allow    []string
	fail     bool
	received []protocol.EgressSync
}

func (f *fakePolicy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.URL.Path != protocol.EgressPolicyPath || r.Header.Get("Authorization") != "Bearer segredo" {
		http.Error(w, "não", http.StatusUnauthorized)
		return
	}
	var body protocol.EgressSync
	_ = json.NewDecoder(r.Body).Decode(&body)
	f.received = append(f.received, body)
	if f.fail {
		http.Error(w, "fora", http.StatusServiceUnavailable)
		return
	}
	_ = json.NewEncoder(w).Encode(protocol.EgressPolicy{Allow: f.allow})
}

func (f *fakePolicy) set(fail bool, allow ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fail, f.allow = fail, allow
}

func (f *fakePolicy) last() protocol.EgressSync {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.received[len(f.received)-1]
}

func TestSincroniaDaPolitica(t *testing.T) {
	fake := &fakePolicy{}
	ts := httptest.NewServer(fake)
	defer ts.Close()
	p := New(ParseAllowlist("pypi.org"), quiet)
	src := PolicySource{URL: ts.URL + "/", Token: "segredo", Base: []string{"pypi.org"}}

	fake.set(true)
	p.decide(t.Context(), "10.0.0.7:1234", "evil.example:443", "443")
	p.decide(t.Context(), "10.0.0.7:1234", "evil.example:443", "443")
	p.decide(t.Context(), "10.0.0.7:1234", "10.0.0.1:443", "443") // IP não vira bloqueio para liberar
	p.decide(t.Context(), "10.0.0.7:1234", "pypi.org:22", "443")  // nem porta
	if err := p.syncOnce(context.Background(), src); err == nil {
		t.Fatal("control plane fora do ar deveria falhar")
	}
	fake.set(false, "pypi.org", ".exemplo.com")
	if err := p.syncOnce(context.Background(), src); err != nil {
		t.Fatal(err)
	}
	got := fake.last()
	if len(got.Base) != 1 || len(got.Blocked) != 1 || got.Blocked[0].Host != "evil.example" || got.Blocked[0].Count != 2 {
		t.Fatalf("bloqueios reenviados depois da falha: %+v", got)
	}
	if !p.allowlist().Allowed("api.exemplo.com") || p.allowlist().Allowed("evil.example") {
		t.Fatal("allowlist não foi trocada")
	}
	if err := p.syncOnce(context.Background(), src); err != nil || len(fake.last().Blocked) != 0 {
		t.Fatalf("bloqueios enviados uma vez só: %+v %v", fake.last(), err)
	}
	if err := p.syncOnce(context.Background(), PolicySource{URL: ts.URL, Token: "errado"}); err == nil {
		t.Fatal("token errado deveria falhar")
	}
}

func TestSegueAPoliticaEMantemAUltima(t *testing.T) {
	fake := &fakePolicy{}
	fake.set(true)
	ts := httptest.NewServer(fake)
	defer ts.Close()
	p := New(ParseAllowlist("pypi.org"), quiet)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		p.FollowPolicy(ctx, PolicySource{URL: ts.URL, Token: "segredo", Interval: 20 * time.Millisecond})
		close(done)
	}()
	waitFor(t, func() bool { return !p.allowlist().Allowed("pypi.org") }, "nada passa antes da primeira resposta")
	fake.set(false, "pypi.org")
	waitFor(t, func() bool { return p.allowlist().Allowed("pypi.org") }, "lista recebida")
	fake.set(true)
	time.Sleep(60 * time.Millisecond)
	if !p.allowlist().Allowed("pypi.org") {
		t.Fatal("a última lista deveria continuar valendo")
	}
	cancel()
	<-done
}

func waitFor(t *testing.T, ok func() bool, what string) {
	t.Helper()
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal("esperando: " + what)
}

func TestBloqueiosTemTeto(t *testing.T) {
	var b blockLog
	at := time.Now()
	for i := range maxBlocked + 50 {
		b.add(fmt.Sprintf("h%d.example", i), "", protocol.CauseOrganization, at)
	}
	b.add("H0.Example.", "", protocol.CauseOrganization, at.Add(time.Second))
	got := b.take()
	if len(got) != maxBlocked {
		t.Fatalf("teto: %d", len(got))
	}
	for _, g := range got {
		if g.Host == "h0.example" && (g.Count != 2 || !g.LastAt.Equal(at.Add(time.Second))) {
			t.Fatalf("contagem: %+v", g)
		}
	}
	if len(b.take()) != 0 {
		t.Fatal("take deveria recomeçar")
	}
}

func TestMensagemDeRecusaCitaATela(t *testing.T) {
	p := New(ParseAllowlist("pypi.org"), quiet)
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, httptest.NewRequest(http.MethodConnect, "evil.example:443", nil))
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "Peça na sandbox") {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

func TestUmaSandboxNaoEsgotaOsBloqueios(t *testing.T) {
	var b blockLog
	at := time.Now()
	for i := range maxBlockedEach * 3 {
		b.add(fmt.Sprintf("h%d.example", i), "sbx-a", protocol.CauseBlueprint, at)
	}
	b.add("h1.example", "sbx-a", protocol.CauseOrganization, at.Add(time.Second)) // o que já está continua contando
	b.add("h1.example", "sbx-b", protocol.CauseBlueprint, at)
	of := map[string]int{}
	for _, g := range b.take() {
		of[g.Sandbox]++
		if g.Host == "h1.example" && g.Sandbox == "sbx-a" && (g.Count != 2 || g.Cause != protocol.CauseOrganization) {
			t.Fatalf("vale a causa mais recente: %+v", g)
		}
	}
	if of["sbx-a"] != maxBlockedEach || of["sbx-b"] != 1 {
		t.Fatalf("por sandbox: %v", of)
	}
}

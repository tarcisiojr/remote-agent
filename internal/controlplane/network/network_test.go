package network

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/memstore"
	"remote-agents/internal/controlplane/storetest"
	"remote-agents/internal/protocol"
)

type auditLog []string

func (a *auditLog) Audit(_ context.Context, _ cp.User, action, target, _ string) {
	*a = append(*a, action+" "+target)
}

var (
	admin = cp.User{ID: "usr-ana", Name: "Ana", Role: cp.RoleAdmin}
	dev   = cp.User{ID: "usr-bia", Name: "Bia", Role: cp.RoleDev}
	now   = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
)

func newService(t *testing.T, store Store) (*Service, *auditLog) {
	t.Helper()
	audit := &auditLog{}
	s := New(store, audit, cptest.QuietLog())
	s.now = func() time.Time { return now }
	if _, err := s.Sync(context.Background(), protocol.EgressSync{Base: []string{"pypi.org", ".github.com", "pypi.org", " "}}); err != nil {
		t.Fatal(err)
	}
	return s, audit
}

func hosts(t *testing.T, s *Service) map[string]Host {
	t.Helper()
	list, err := s.Hosts(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]Host{}
	for _, h := range list {
		out[h.Host] = h
	}
	return out
}

func TestLiberarEDesligar(t *testing.T) {
	ctx := context.Background()
	s, audit := newService(t, memstore.New())

	added, err := s.Allow(ctx, admin, "https://*.Exemplo.com/x")
	if err != nil || added.Host != ".exemplo.com" || added.Source != SourceAdmin || added.CreatedBy != "Ana" || !added.CreatedAt.Equal(now) {
		t.Fatalf("Allow: %+v %v", added, err)
	}
	if err := s.Remove(ctx, admin, "pypi.org"); err != nil {
		t.Fatal(err)
	}
	got := hosts(t, s)
	if len(got) != 3 || got["pypi.org"].Allowed || got["pypi.org"].Source != SourceInstallation || !got["pypi.org"].AcceptsUploads ||
		!got[".github.com"].Allowed || !got[".exemplo.com"].Allowed {
		t.Fatalf("Hosts: %+v", got)
	}
	policy, err := s.Sync(ctx, protocol.EgressSync{Base: []string{"pypi.org", ".github.com"}})
	if err != nil || policy.Narrowed || !slices.Equal(policy.Allow, []string{".github.com", ".exemplo.com"}) {
		t.Fatalf("allowlist sem o desligado: %+v %v", policy, err)
	}

	if h, err := s.Allow(ctx, admin, "PyPI.org"); err != nil || h.Source != SourceInstallation || !h.Allowed {
		t.Fatalf("religar: %+v %v", h, err)
	}
	if err := s.Remove(ctx, admin, ".exemplo.com"); err != nil {
		t.Fatal(err)
	}
	if err := s.Remove(ctx, admin, ".exemplo.com"); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("remover de novo: %v", err)
	}
	if got := hosts(t, s); len(got) != 2 || !got["pypi.org"].Allowed {
		t.Fatalf("depois de religar e remover: %+v", got)
	}
	want := []string{"network.allow .exemplo.com", "network.block pypi.org", "network.allow pypi.org", "network.remove .exemplo.com"}
	if !slices.Equal(*audit, want) {
		t.Fatalf("auditoria: %v", *audit)
	}
}

func TestSoAdministrador(t *testing.T) {
	ctx := context.Background()
	s, _ := newService(t, memstore.New())
	if _, err := s.Allow(ctx, dev, "exemplo.com"); !errors.Is(err, cp.ErrForbidden) {
		t.Fatalf("Allow: %v", err)
	}
	if err := s.Remove(ctx, dev, "pypi.org"); !errors.Is(err, cp.ErrForbidden) {
		t.Fatalf("Remove: %v", err)
	}
	if _, err := s.Allow(ctx, admin, "com.br"); !errors.Is(err, cp.ErrInvalidInput) {
		t.Fatalf("sufixo público: %v", err)
	}
}

func TestBloqueios(t *testing.T) {
	ctx := context.Background()
	s, _ := newService(t, memstore.New())
	blocked := []protocol.EgressBlock{
		{Host: "evil.example", Count: 1, LastAt: now.Add(-time.Hour), Sandbox: "sbx-a"},
		{Host: "evil.example", Count: 2, LastAt: now, Sandbox: "sbx-b", Cause: protocol.CauseOrganization},
		{Host: "fechado.example", Count: 1, LastAt: now, Sandbox: "sbx-b", Cause: protocol.CauseBlueprint},
		{Host: "files.exemplo.com", Count: 1, LastAt: now.Add(-time.Minute)},
		{Host: "api.github.com", Count: 1, LastAt: now}, // já liberado por .github.com
	}
	if _, err := s.Sync(ctx, protocol.EgressSync{Base: []string{"pypi.org", ".github.com"}, Blocked: blocked}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Allow(ctx, admin, "*.exemplo.com"); err != nil {
		t.Fatal(err)
	}
	list, err := s.Blocks(ctx)
	if err != nil || len(list) != 1 || list[0].Host != "evil.example" || list[0].Count != 3 || !list[0].LastAt.Equal(now) {
		t.Fatalf("Blocks esconde os liberados: %+v %v", list, err)
	}
}

func TestFalhasDoBanco(t *testing.T) {
	ctx := context.Background()
	store := storetest.NewFaulty(memstore.New())
	s, _ := newService(t, store)
	store.Fail("RecordNetworkBlocks")
	// Os bloqueios são só informativos: a política sai mesmo sem guardá-los.
	if p, err := s.Sync(ctx, protocol.EgressSync{Base: []string{"pypi.org"}, Blocked: []protocol.EgressBlock{{Host: "x.example", Count: 1, LastAt: now}}}); err != nil || len(p.Allow) != 1 {
		t.Fatalf("Sync sem guardar bloqueios: %+v %v", p, err)
	}
	store.Fail("ListNetworkRules", "ListNetworkBlocks", "PutNetworkRule", "DeleteNetworkRule", "CloseNetworkHost", "RecordNetworkBlocks")
	if _, err := s.Hosts(ctx); err == nil {
		t.Fatal("Hosts sem banco")
	}
	if _, err := s.Blocks(ctx); err == nil {
		t.Fatal("Blocks sem banco")
	}
	if _, err := s.Allow(ctx, admin, "exemplo.com"); err == nil {
		t.Fatal("Allow sem banco")
	}
	if err := s.Remove(ctx, admin, "pypi.org"); err == nil {
		t.Fatal("Remove sem banco")
	}
	// Sem banco o proxy não recebe política nova e mantém a que tem.
	if _, err := s.Sync(ctx, protocol.EgressSync{}); err == nil {
		t.Fatal("Sync sem banco")
	}
}

func TestDestinosDosAgentesHomologados(t *testing.T) {
	ctx := context.Background()
	s, _ := newService(t, memstore.New())
	agents := []string{"opencode.ai", "pypi.org"}
	var agentsErr error
	s.Agents = func(context.Context) (cp.AgentHosts, error) { return cp.AgentHosts{Running: agents}, agentsErr }

	got := hosts(t, s)
	if got["opencode.ai"].Source != SourceAgent || !got["opencode.ai"].Allowed || got["pypi.org"].Source != SourceInstallation {
		t.Fatalf("o agente soma o que a instalação não traz: %+v", got)
	}
	if allow, _ := s.allowlist(ctx); !slices.Contains(allow, "opencode.ai") {
		t.Fatalf("allowlist: %v", allow)
	}
	if err := s.Remove(ctx, admin, "opencode.ai"); err != nil {
		t.Fatal(err)
	}
	if allow, _ := s.allowlist(ctx); slices.Contains(allow, "opencode.ai") {
		t.Fatal("o administrador desliga o destino de um agente como o da instalação")
	}
	if h, err := s.Allow(ctx, admin, "opencode.ai"); err != nil || h.Source != SourceAgent {
		t.Fatalf("religado: %+v %v", h, err)
	}

	agents = nil
	if _, ok := hosts(t, s)["opencode.ai"]; ok {
		t.Fatal("agente desligado leva os destinos dele")
	}
	agentsErr = errors.New("banco fora")
	if _, err := s.Hosts(ctx); err == nil {
		t.Fatal("Hosts")
	}
	if _, err := s.Allow(ctx, admin, "x.com"); err == nil {
		t.Fatal("Allow")
	}
	if err := s.Remove(ctx, admin, "x.com"); err == nil {
		t.Fatal("Remove")
	}
	if _, err := s.allowlist(ctx); err == nil {
		t.Fatal("allowlist")
	}
}

func TestEsperaAProximaSincronizacaoDoProxy(t *testing.T) {
	s, _ := newService(t, memstore.New())
	ctx := context.Background()

	expired, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	if err := s.WaitSync(expired); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a sincronização de antes não conta: %v", err)
	}

	done := make(chan error, 1)
	waiting := s.started
	go func() { done <- s.WaitSync(ctx) }()
	// Só sincroniza depois que a espera anotou de onde parte.
	for range 200 {
		s.mu.RLock()
		parked := s.applied == waiting
		s.mu.RUnlock()
		if parked {
			break
		}
		time.Sleep(time.Millisecond)
	}
	time.Sleep(10 * time.Millisecond)
	if _, err := s.Sync(ctx, protocol.EgressSync{Base: []string{"pypi.org"}}); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("a espera não voltou depois da sincronização")
	}
}

package network

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/memstore"
	"remote-agents/internal/controlplane/provider"
	"remote-agents/internal/controlplane/storetest"
	"remote-agents/internal/protocol"
)

// world é uma instalação com dois blueprints da Bia, e quem está de pé na rede.
type world struct {
	*Service
	store    *storetest.Faulty
	audit    *auditDetails
	up       []provider.Endpoint
	listings int
	down     error
	agents   cp.AgentHosts
}

// auditDetails guarda também o detalhe.
type auditDetails []string

func (a *auditDetails) Audit(_ context.Context, _ cp.User, action, target, detail string) {
	*a = append(*a, action+" "+target+": "+detail)
}

func (a *auditDetails) last() string {
	if len(*a) == 0 {
		return ""
	}
	return (*a)[len(*a)-1]
}

var (
	base   = []string{"pypi.org", ".github.com", "proxy.golang.org", "sum.golang.org", "ghcr.io"}
	viewer = cp.User{ID: "usr-caio", Name: "Caio", Role: cp.RoleDev}
)

func newWorld(t *testing.T) *world {
	t.Helper()
	w := &world{store: storetest.NewFaulty(memstore.New()), audit: &auditDetails{}, agents: cp.AgentHosts{Running: []string{"api.modelo.example"}}}
	w.Service = New(w.store, w.audit, quiet)
	w.Agents = func(context.Context) (cp.AgentHosts, error) { return w.agents, nil }
	w.GitHosts = []string{"github.com", "git.fora.example"}
	w.Blueprints = func(_ context.Context, user cp.User, id string) (cp.Blueprint, error) {
		b := cp.Blueprint{ID: id, Name: id, Source: cp.BlueprintSnapshot, CreatedBy: dev.ID, Private: id == "bp-privado", Docker: id == "bp-docker"}
		if id == "bp-nenhum" || !b.UsableBy(user) {
			return cp.Blueprint{}, cp.ErrInvalidInput
		}
		return b, nil
	}
	w.Identify(func(context.Context) ([]provider.Endpoint, error) { w.listings++; return w.up, w.down })
	if err := w.store.SetNetworkIdentity(t.Context(), cp.NetworkIdentity{State: cp.IdentityOK, CheckedAt: now}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"bp-a", "bp-b", "bp-menor", "bp-docker", "bp-privado", "bp-api", "bp-web"} {
		if err := w.store.CreateBlueprint(t.Context(), cp.Blueprint{ID: id, Name: id, Source: cp.BlueprintSnapshot, CreatedBy: dev.ID}); err != nil {
			t.Fatal(err)
		}
	}
	w.sync(t)
	return w
}

func (w *world) sync(t *testing.T, sources ...string) protocol.EgressPolicy {
	t.Helper()
	p, err := w.Sync(t.Context(), protocol.EgressSync{Base: base, Identifies: true, Sources: sources})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// sandbox cria uma sandbox ligada, de pé no endereço.
func (w *world) sandbox(t *testing.T, id, blueprint, ip string, limit []string) cp.Sandbox {
	t.Helper()
	sb := cp.Sandbox{ID: id, OwnerID: dev.ID, Blueprint: blueprint, State: cp.StateRunning, NetworkLimit: limit}
	if err := w.store.CreateSandbox(t.Context(), sb, cp.Quota{}); err != nil {
		t.Fatal(err)
	}
	w.up = append(w.up, provider.Endpoint{IPs: []string{ip}, Sandbox: id})
	return sb
}

func (w *world) restrict(t *testing.T, blueprint string, hosts ...string) BlueprintNetwork {
	t.Helper()
	view, err := w.List(t.Context(), dev, blueprint)
	if err == nil {
		view, err = w.SetList(t.Context(), dev, blueprint, ListRequest{Hosts: append([]string{}, hosts...), Revision: view.Revision})
	}
	if err != nil {
		t.Fatal(err)
	}
	return view
}

func (w *world) allows(t *testing.T, ip string, want ...string) protocol.EgressCaller {
	t.Helper()
	got, err := w.Caller(t.Context(), ip)
	if err != nil || !slices.Equal(got.Allow, want) {
		t.Fatalf("%s alcança %v (%v), esperado %v", ip, got.Allow, err, want)
	}
	return got
}

func TestListaSoReduz(t *testing.T) {
	w := newWorld(t)
	w.sandbox(t, "sbx-a", "bp-a", "10.0.0.1", nil)
	w.sandbox(t, "sbx-b", "bp-b", "10.0.0.2", nil)
	w.agents.Installing = []string{"instalar.example"}

	free := w.allows(t, "10.0.0.2", "api.modelo.example", "ghcr.io", ".github.com", "instalar.example", "proxy.golang.org", "pypi.org", "sum.golang.org")
	if free.Kind != protocol.CallerSandbox || free.Sandbox != "sbx-b" || len(free.Layers) != 1 {
		t.Fatalf("sem lista: %+v", free)
	}

	// A lista fica dentro do teto; o agente continua, e a instalação de outro agente, não.
	view := w.restrict(t, "bp-a", "https://PyPI.org/simple", "api.github.com", "repo.example.com", "pypi.org")
	got := w.allows(t, "10.0.0.1", "api.github.com", "api.modelo.example", "pypi.org")
	if len(got.Layers) != 2 || got.Layers[0].Cause != protocol.CauseOrganization || slices.Contains(got.Layers[0].Allow, "instalar.example") || got.Layers[1].Cause != protocol.CauseBlueprint {
		t.Fatalf("camadas: %+v", got.Layers)
	}
	status := map[string]string{}
	for _, h := range view.Hosts {
		status[h.Host] = h.Status
	}
	if !view.Restricted || len(status) != 3 || status["repo.example.com"] != StatusOutside || status["pypi.org"] != StatusActive || view.Revision != 1 || view.UpdatedBy != "Bia" {
		t.Fatalf("a tela: %+v", view)
	}
	w.allows(t, "10.0.0.2", free.Allow...) // o outro blueprint não muda

	// O que já estava na lista passa a valer quando a organização o libera.
	if _, err := w.Allow(t.Context(), admin, "repo.example.com"); err != nil {
		t.Fatal(err)
	}
	w.allows(t, "10.0.0.1", "api.github.com", "api.modelo.example", "pypi.org", "repo.example.com")

	// Vazia é só o agente, até ele também ser desligado.
	w.restrict(t, "bp-a")
	w.allows(t, "10.0.0.1", "api.modelo.example")
	if err := w.Remove(t.Context(), admin, "api.modelo.example"); err != nil {
		t.Fatal(err)
	}
	w.allows(t, "10.0.0.1")

	if err := w.ClearList(t.Context(), dev, "bp-a", 2); err != nil {
		t.Fatal(err)
	}
	if view, err := w.List(t.Context(), dev, "bp-a"); err != nil || view.Restricted || len(view.Hosts) != 0 || view.Revision != 0 {
		t.Fatalf("sem lista outra vez: %+v %v", view, err)
	}
}

func TestLimiteDaSandbox(t *testing.T) {
	w := newWorld(t)
	w.sandbox(t, "sbx-a", "bp-a", "10.0.0.1", []string{"pypi.org", "fora.example"})
	got := w.allows(t, "10.0.0.1", "api.modelo.example", "pypi.org")
	if len(got.Layers) != 2 || got.Layers[1].Cause != protocol.CauseLimit {
		t.Fatalf("camadas: %+v", got.Layers)
	}
	w.restrict(t, "bp-a", "ghcr.io")
	w.allows(t, "10.0.0.1", "api.modelo.example")
	if hosts, err := w.SandboxHosts(t.Context(), cp.Sandbox{Blueprint: "bp-a"}); err != nil || !slices.Equal(hosts, []string{"api.modelo.example", "ghcr.io"}) {
		t.Fatalf("o que o agente lê: %v %v", hosts, err)
	}
}

func TestTrocaDeBlueprintNaoAmplia(t *testing.T) {
	w := newWorld(t)
	w.restrict(t, "bp-a", "pypi.org", "ghcr.io")
	w.restrict(t, "bp-menor", "pypi.org")
	sb := cp.Sandbox{Blueprint: "bp-a"}
	move := func(sb cp.Sandbox, to string, widens bool, want []string) {
		t.Helper()
		limit, wide, err := w.MoveLimit(t.Context(), sb, to)
		if err != nil || wide != widens || (limit.Hosts == nil) != (want == nil) || !slices.Equal(limit.Hosts, want) {
			t.Fatalf("de %s para %s: %#v %v %v", sb.Blueprint, to, limit, wide, err)
		}
	}
	move(sb, "bp-livre", true, []string{"ghcr.io", "pypi.org"})
	move(sb, "bp-menor", false, nil)
	move(cp.Sandbox{Blueprint: "bp-livre"}, "bp-a", false, nil)
	// O limite que já existia acompanha as trocas, mesmo para um que não amplia.
	limited := cp.Sandbox{Blueprint: "bp-livre", NetworkLimit: []string{"pypi.org"}}
	move(limited, "bp-menor", false, []string{"pypi.org"})
	move(limited, "bp-a", true, []string{"pypi.org"})
	// Um limite vazio continua vazio: não vira "sem limite".
	move(cp.Sandbox{Blueprint: "bp-a", NetworkLimit: []string{}}, "bp-livre", true, []string{})

	copied := func(id string, limit, want []string) {
		t.Helper()
		got, err := w.CopyList(t.Context(), id, limit)
		if err != nil || (got == nil) != (want == nil) || !slices.Equal(got, want) {
			t.Fatalf("cópia de %s com %#v: %#v %v", id, limit, got, err)
		}
	}
	copied("bp-livre", nil, nil)
	copied("bp-livre", []string{"pypi.org"}, []string{"pypi.org"})
	copied("bp-a", nil, []string{"ghcr.io", "pypi.org"})
	copied("bp-a", []string{"ghcr.io"}, []string{"ghcr.io"})
	copied("bp-a", []string{}, []string{})
}

func TestQuemMudaALista(t *testing.T) {
	w := newWorld(t)
	ctx := t.Context()
	set := func(user cp.User, id string, req ListRequest) error {
		_, err := w.SetList(ctx, user, id, req)
		return err
	}
	some := ListRequest{Hosts: []string{"pypi.org"}}
	token := dev
	token.Token = &cp.TokenUse{ID: "tok", Scopes: []cp.Scope{cp.BlueprintsRead, cp.BlueprintsWrite}}
	for name, c := range map[string]struct {
		err  error
		want error
	}{
		"quem só usa":            {set(viewer, "bp-a", some), cp.ErrNotFound},
		"quem não vê":            {set(viewer, "bp-privado", some), cp.ErrNotFound},
		"blueprint que não há":   {set(dev, "bp-nenhum", some), cp.ErrNotFound},
		"token de API":           {set(token, "bp-a", some), cp.ErrTokenForbidden},
		"token de API, voltando": {w.ClearList(ctx, token, "bp-a", 0), cp.ErrTokenForbidden},
		"quem só usa, voltando":  {w.ClearList(ctx, viewer, "bp-a", 0), cp.ErrNotFound},
		"voltar o que não há":    {w.ClearList(ctx, dev, "bp-nenhum", 0), cp.ErrNotFound},
		"sem dizer os destinos":  {set(dev, "bp-a", ListRequest{}), cp.ErrInvalidInput},
		"sufixo público":         {set(dev, "bp-a", ListRequest{Hosts: []string{"com.br"}}), cp.ErrInvalidInput},
		"IP":                     {set(dev, "bp-a", ListRequest{Hosts: []string{"10.0.0.1"}}), cp.ErrInvalidInput},
		"destinos demais":        {set(dev, "bp-a", ListRequest{Hosts: many(cp.MaxNetworkHosts + 1)}), cp.ErrInvalidInput},
		"revisão velha":          {set(dev, "bp-a", ListRequest{Hosts: []string{}, Revision: 3}), ErrListChanged},
		"voltar da lista velha":  {w.ClearList(ctx, dev, "bp-a", 3), ErrListChanged},
	} {
		if !errors.Is(c.err, c.want) {
			t.Errorf("%s: %v", name, c.err)
		}
	}
	if len(*w.audit) != 0 {
		t.Fatalf("nada mudou: %v", *w.audit)
	}
	if err := set(admin, "bp-a", ListRequest{Hosts: many(cp.MaxNetworkHosts)}); err != nil {
		t.Fatalf("quem administra, no limite: %v", err)
	}
	// Quem só usa vê a lista, sem saber quem a mudou nem o que a organização libera.
	view, err := w.List(ctx, viewer, "bp-a")
	if err != nil || view.Editable || view.UpdatedBy != "" || view.Available != nil || len(view.Hosts) != cp.MaxNetworkHosts {
		t.Fatalf("quem só usa: %+v %v", view, err)
	}
	if _, err := w.List(ctx, viewer, "bp-privado"); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("o que não vê: %v", err)
	}
	if view, err := w.List(ctx, token, "bp-a"); err != nil || view.Editable {
		t.Fatalf("o token lê: %+v %v", view, err)
	}
}

func many(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("d%03d.example.com", i)
	}
	return out
}

func TestAuditoriaDizSeAfrouxou(t *testing.T) {
	w := newWorld(t)
	step := func(want string, hosts ...string) {
		t.Helper()
		w.restrict(t, "bp-a", hosts...)
		if got := w.audit.last(); got != "blueprint.network bp-a: "+want {
			t.Fatalf("veio %q, esperado %q", got, want)
		}
	}
	step("passou a ter lista própria; entrou: pypi.org", "pypi.org")
	step("entrou: ghcr.io (afrouxou)", "pypi.org", "ghcr.io")
	step("entrou: fora.example", "pypi.org", "ghcr.io", "fora.example") // não alcança nada novo
	step("saiu: fora.example, pypi.org", "ghcr.io")
	step("sem mudança", "ghcr.io")
	if err := w.ClearList(t.Context(), dev, "bp-a", 5); err != nil {
		t.Fatal(err)
	}
	if got := w.audit.last(); got != "blueprint.network bp-a: voltou aos destinos da organização; saiu: ghcr.io (afrouxou)" {
		t.Fatal(got)
	}
}

func TestAvisosAoSalvar(t *testing.T) {
	w := newWorld(t)
	warns := func(blueprint string, hosts []string, want ...string) {
		t.Helper()
		got := w.restrict(t, blueprint, hosts...).Warnings
		if len(got) != len(want) {
			t.Fatalf("%v: %v", hosts, got)
		}
		for i := range want {
			if !strings.Contains(got[i], want[i]) {
				t.Fatalf("%v: %v", hosts, got)
			}
		}
	}
	warns("bp-a", []string{"github.com", "sum.golang.org", "proxy.golang.org"})
	warns("bp-a", []string{".github.com", "proxy.golang.org"}, "sum.golang.org")
	warns("bp-a", []string{"github.com", "sum.golang.org"}, "proxy.golang.org")
	// O servidor que a organização não libera já não funcionava.
	warns("bp-a", nil, "não vão clonar de github.com")
	warns("bp-docker", []string{"github.com"}, "docker pull")
	warns("bp-docker", []string{"github.com", "ghcr.io"})
}

func TestPrimeiraListaPedeIdentificacao(t *testing.T) {
	w := newWorld(t)
	ctx := t.Context()
	state := func(s string) {
		t.Helper()
		if err := w.store.SetNetworkIdentity(ctx, cp.NetworkIdentity{State: s, CheckedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	set := func(id string) error {
		_, err := w.SetList(ctx, dev, id, ListRequest{Hosts: []string{}})
		return err
	}
	state(cp.IdentityFailing)
	if err := set("bp-a"); !errors.Is(err, ErrNotIdentified) || !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("falhando: %v", err)
	}
	state(cp.IdentityUnknown)
	w.sandbox(t, "sbx-a", "bp-a", "10.0.0.1", nil)
	if err := set("bp-a"); !errors.Is(err, ErrNotChecked) {
		t.Fatalf("sem tráfego, com uma ligada: %v", err)
	}
	if err := w.store.UpdateSandbox(ctx, "sbx-a", cp.StateRunning, cp.StateSuspending, "", ""); err != nil {
		t.Fatal(err)
	}
	if err := set("bp-a"); err != nil {
		t.Fatalf("sem tráfego e sem nenhuma ligada: %v", err)
	}
	// Com listas em uso, a falha já fecha tudo: apertar mais não derruba ninguém.
	state(cp.IdentityFailing)
	if err := set("bp-b"); err != nil {
		t.Fatalf("a segunda: %v", err)
	}

	bare := New(memstore.New(), w.audit, quiet)
	bare.Blueprints = w.Blueprints
	if _, err := bare.SetList(ctx, dev, "bp-a", ListRequest{Hosts: []string{}}); !errors.Is(err, ErrNotIdentified) {
		t.Fatalf("ambiente que não diz de quem é o endereço: %v", err)
	}
	if _, err := bare.Caller(ctx, "10.0.0.1"); err == nil {
		t.Fatal("e o proxy não recebe resposta")
	}
}

func TestListaComOBancoFora(t *testing.T) {
	w := newWorld(t)
	ctx := t.Context()
	w.sandbox(t, "sbx-a", "bp-a", "10.0.0.1", nil)
	w.restrict(t, "bp-a", "pypi.org")
	for method, ops := range map[string]map[string]func() error{
		"NetworkList": {
			"List": func() error { _, err := w.List(ctx, dev, "bp-a"); return err },
			"SetList": func() error {
				_, err := w.SetList(ctx, dev, "bp-a", ListRequest{Hosts: []string{}, Revision: 1})
				return err
			},
			"ClearList":    func() error { return w.ClearList(ctx, dev, "bp-a", 1) },
			"Caller":       func() error { _, err := w.Caller(ctx, "10.0.0.1"); return err },
			"MoveLimit":    func() error { _, _, err := w.MoveLimit(ctx, cp.Sandbox{}, "bp-a"); return err },
			"CopyList":     func() error { _, err := w.CopyList(ctx, "bp-a", nil); return err },
			"SandboxHosts": func() error { _, err := w.SandboxHosts(ctx, cp.Sandbox{}); return err },
		},
		"ListNetworkRules": {
			"List": func() error { _, err := w.List(ctx, dev, "bp-a"); return err },
			"SetList": func() error {
				_, err := w.SetList(ctx, dev, "bp-a", ListRequest{Hosts: []string{}, Revision: 1})
				return err
			},
			"ClearList":    func() error { return w.ClearList(ctx, dev, "bp-a", 1) },
			"Caller":       func() error { _, err := w.Caller(ctx, "10.0.0.1"); return err },
			"MoveLimit":    func() error { _, _, err := w.MoveLimit(ctx, cp.Sandbox{}, "bp-a"); return err },
			"SandboxHosts": func() error { _, err := w.SandboxHosts(ctx, cp.Sandbox{}); return err },
			"Sync":         func() error { _, err := w.Sync(ctx, protocol.EgressSync{Identifies: true}); return err },
		},
		"NetworkNarrowed": {
			"SetList": func() error {
				_, err := w.SetList(ctx, dev, "bp-a", ListRequest{Hosts: []string{}, Revision: 1})
				return err
			},
			"Sync": func() error { _, err := w.Sync(ctx, protocol.EgressSync{Identifies: true}); return err },
		},
		"PutNetworkList": {"SetList": func() error {
			_, err := w.SetList(ctx, dev, "bp-a", ListRequest{Hosts: []string{}, Revision: 1})
			return err
		}},
		"DeleteNetworkList": {"ClearList": func() error { return w.ClearList(ctx, dev, "bp-a", 1) }},
		"GetSandbox":        {"Caller": func() error { _, err := w.Caller(ctx, "10.0.0.1"); return err }},
	} {
		for name, op := range ops {
			w.store.Fail(method)
			if err := op(); !errors.Is(err, storetest.ErrInjected) {
				t.Errorf("%s sem %s: %v", name, method, err)
			}
		}
	}
}

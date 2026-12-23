package network

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/provider"
	"remote-agents/internal/protocol"
)

const why = "pacotes internos do projeto"

// office é um mundo com gente de verdade no banco: Ana cuida dos blueprints, Bia os usa e
// Caio administra.
type office struct {
	*world
	ana, bia, caio cp.User
	clock          time.Time
	notices        []string
}

func newOffice(t *testing.T) *office {
	t.Helper()
	o := &office{world: newWorld(t), clock: now}
	person := func(name string, role cp.Role) cp.User {
		u, err := o.store.UpsertUser(t.Context(), cp.User{Subject: name, Email: strings.ToLower(name) + "@example.com", Name: name, Role: role})
		if err != nil {
			t.Fatal(err)
		}
		if err := o.store.SetUserAccess(t.Context(), u.ID, role, false); err != nil {
			t.Fatal(err)
		}
		u.Role = role
		return u
	}
	o.caio = person("Caio", cp.RoleAdmin)
	o.ana, o.bia = person("Ana", cp.RoleDev), person("Bia", cp.RoleDev)
	names := map[string]string{"bp-api": "API", "bp-web": "Web", "bp-privado": "Só da Ana"}
	blueprint := func(id string) cp.Blueprint {
		return cp.Blueprint{ID: id, Name: names[id], Source: cp.BlueprintSnapshot, CreatedBy: o.ana.ID, Private: id == "bp-privado"}
	}
	o.Blueprints = func(_ context.Context, user cp.User, id string) (cp.Blueprint, error) {
		b := blueprint(id)
		if b.Name == "" || !b.UsableBy(user) {
			return cp.Blueprint{}, cp.ErrInvalidInput
		}
		return b, nil
	}
	o.AllBlueprints = func(context.Context) ([]cp.Blueprint, error) {
		return []cp.Blueprint{blueprint("bp-api"), blueprint("bp-web"), blueprint("bp-privado")}, nil
	}
	o.now = func() time.Time { return o.clock }
	people := map[string]string{o.ana.ID: "Ana", o.bia.ID: "Bia", o.caio.ID: "Caio"}
	o.Notify = func(id, text string) { o.notices = append(o.notices, people[id]+": "+text) }
	return o
}

func (o *office) ask(t *testing.T, who cp.User, blueprint, host string) Request {
	t.Helper()
	r, err := o.Request(t.Context(), who, NewRequest{BlueprintID: blueprint, Host: host, Reason: why})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func (o *office) approve(t *testing.T, id string, a Approval) Request {
	t.Helper()
	r, err := o.Approve(t.Context(), o.caio, id, a)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// box põe de pé uma sandbox da pessoa.
func (o *office) box(t *testing.T, owner cp.User, id, blueprint, ip string, limit []string) {
	t.Helper()
	sb := cp.Sandbox{ID: id, OwnerID: owner.ID, Blueprint: blueprint, State: cp.StateRunning, NetworkLimit: limit}
	if err := o.store.CreateSandbox(t.Context(), sb, cp.Quota{}); err != nil {
		t.Fatal(err)
	}
	o.up = append(o.up, endpoint(id, ip))
}

func (o *office) reaches(t *testing.T, ip, host string, want bool) {
	t.Helper()
	got, err := o.Caller(t.Context(), ip)
	if err != nil || cp.HostWithin(got.Allow, host) != want {
		t.Fatalf("%s alcança %s? %v (%v), esperado %v", ip, host, got.Allow, err, want)
	}
}

func (o *office) told(t *testing.T, want ...string) {
	t.Helper()
	if !slices.Equal(o.notices, want) {
		t.Fatalf("avisos:\n%s\nesperado:\n%s", strings.Join(o.notices, "\n"), strings.Join(want, "\n"))
	}
	o.notices = nil
}

func TestPedirAprovarEEncerrar(t *testing.T) {
	o := newOffice(t)
	o.box(t, o.bia, "sbx-api", "bp-api", "10.0.0.1", nil)
	o.box(t, o.bia, "sbx-web", "bp-web", "10.0.0.2", nil)

	r := o.ask(t, o.bia, "bp-api", "https://Repo.example.com/x")
	if r.Host != "repo.example.com" || r.Blueprint != "API" || !r.Mine || r.Status != cp.RequestPending || !r.ExpiresAt.Equal(now.Add(requestLife)) {
		t.Fatalf("pedido: %+v", r)
	}
	o.told(t, "Caio: *Bia* pediu acesso a repo.example.com no blueprint API. Responda em Configurações > Rede.")
	o.reaches(t, "10.0.0.1", "repo.example.com", false)

	got := o.approve(t, r.ID, Approval{Note: " use com cuidado "})
	if got.Status != cp.RequestApproved || got.DecidedBy != "Caio" || got.OutsideList {
		t.Fatalf("aprovado: %+v", got)
	}
	o.told(t, "Bia: repo.example.com foi liberado no blueprint API, até 20/03/2027.\nRecado: use com cuidado")
	if !o.sync(t).Narrowed {
		t.Fatal("com uma liberação, o proxy precisa perguntar de quem é a conexão")
	}
	// Vale só para o blueprint do pedido.
	o.reaches(t, "10.0.0.1", "repo.example.com", true)
	o.reaches(t, "10.0.0.2", "repo.example.com", false)
	// O proxy precisa saber que foi pelo nome exato, mesmo que um curinga o cubra depois.
	if who, err := o.Caller(t.Context(), "10.0.0.1"); err != nil || !slices.Equal(who.Granted, []string{"repo.example.com"}) {
		t.Fatalf("liberados ao blueprint: %v %v", who.Granted, err)
	}
	grants, err := o.Grants(t.Context(), o.caio)
	if err != nil || len(grants) != 1 || grants[0].Blueprint != "API" || grants[0].Reason != why || !grants[0].ExpiresAt.Equal(now.AddDate(0, 0, 90)) {
		t.Fatalf("liberações: %+v %v", grants, err)
	}

	if err := o.Revoke(t.Context(), o.caio, cp.NetworkTarget{BlueprintID: "bp-api"}, "repo.example.com"); err != nil {
		t.Fatal(err)
	}
	o.reaches(t, "10.0.0.1", "repo.example.com", false)
	if err := o.Revoke(t.Context(), o.caio, cp.NetworkTarget{BlueprintID: "bp-api"}, "repo.example.com"); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("encerrar de novo: %v", err)
	}
	want := []string{"network.request repo.example.com: blueprint API", "network.approve repo.example.com: blueprint API, até 20/03/2027", "network.grant_revoke repo.example.com: blueprint API"}
	if !slices.Equal(*o.audit, want) {
		t.Fatalf("auditoria: %q", *o.audit)
	}
}

func TestQuemPodePedir(t *testing.T) {
	o := newOffice(t)
	ctx := t.Context()
	auditor := cp.User{ID: "usr-aud", Name: "Aud", Role: cp.RoleAuditor}
	token := o.bia
	token.Token = &cp.TokenUse{ID: "tok", Scopes: []cp.Scope{cp.BlueprintsRead, cp.BlueprintsWrite, cp.SandboxesWrite}}
	for name, c := range map[string]struct {
		who             cp.User
		blueprint, host string
		reason          string
		want            error
	}{
		"blueprint que não vê":     {o.bia, "bp-privado", "a.example.com", why, cp.ErrNotFound},
		"blueprint que não existe": {o.bia, "bp-nada", "a.example.com", why, cp.ErrNotFound},
		"quem audita":              {auditor, "bp-api", "a.example.com", why, cp.ErrNotFound},
		"token de API":             {token, "bp-api", "a.example.com", why, cp.ErrTokenForbidden},
		"endereço IP":              {o.bia, "bp-api", "10.1.2.3", why, cp.ErrInvalidInput},
		"sufixo público":           {o.bia, "bp-api", "*.com.br", why, cp.ErrInvalidInput},
		"motivo curto":             {o.bia, "bp-api", "a.example.com", "  preciso   ", cp.ErrInvalidInput},
		"motivo longo":             {o.bia, "bp-api", "a.example.com", strings.Repeat("é", 501), cp.ErrInvalidInput},
		"já liberado":              {o.bia, "bp-api", "pypi.org", why, ErrAlreadyOpen},
	} {
		if _, err := o.Request(ctx, c.who, NewRequest{BlueprintID: c.blueprint, Host: c.host, Reason: c.reason}); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if len(o.notices) != 0 || len(*o.audit) != 0 {
		t.Fatalf("nada foi pedido: %q %q", o.notices, *o.audit)
	}

	// Se a lista exclui o destino, liberar não basta: só quem a edita pede.
	if _, err := o.SetList(ctx, o.ana, "bp-api", ListRequest{Hosts: []string{"pypi.org", "novo.example.com"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := o.Request(ctx, o.bia, NewRequest{BlueprintID: "bp-api", Host: "a.example.com", Reason: why}); !errors.Is(err, ErrOutsideList) {
		t.Fatalf("fora da lista: %v", err)
	}
	if r := o.ask(t, o.ana, "bp-api", "a.example.com"); !r.OutsideList {
		t.Fatalf("quem edita pede, e fica sabendo: %+v", r)
	}
	o.ask(t, o.bia, "bp-api", "novo.example.com")
}

func TestPedidoRepetidoELimite(t *testing.T) {
	o := newOffice(t)
	first := o.ask(t, o.ana, "bp-api", "a.example.com")
	o.notices = nil
	again := o.ask(t, o.bia, "bp-api", "a.example.com")
	if again.ID != first.ID || again.Mine || again.Reason != "" || again.RequestedBy != "" {
		t.Fatalf("o de outra pessoa vem sem o que ela escreveu: %+v", again)
	}
	if r := o.ask(t, o.caio, "bp-api", "a.example.com"); r.Reason != why || r.RequestedBy != "Ana" {
		t.Fatalf("quem decide vê tudo: %+v", r)
	}
	o.told(t)
	for i := range maxPending {
		o.ask(t, o.bia, "bp-api", fmt.Sprintf("h%d.example.com", i))
	}
	if _, err := o.Request(t.Context(), o.bia, NewRequest{BlueprintID: "bp-api", Host: "mais.example.com", Reason: why}); !errors.Is(err, ErrRequestsFull) {
		t.Fatalf("acima do limite: %v", err)
	}

	// Cada um vê e retira os seus; quem administra vê todos.
	mine, err := o.Requests(t.Context(), o.bia)
	if err != nil || len(mine) != maxPending {
		t.Fatalf("os de Bia: %d %v", len(mine), err)
	}
	if all, err := o.Requests(t.Context(), o.caio); err != nil || len(all) != maxPending+1 {
		t.Fatalf("todos: %d %v", len(all), err)
	}
	if err := o.Withdraw(t.Context(), o.bia, first.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("retirar o de Ana: %v", err)
	}
	if err := o.Withdraw(t.Context(), o.bia, mine[0].ID); err != nil {
		t.Fatal(err)
	}
	o.ask(t, o.bia, "bp-api", "mais.example.com")
}

func TestResponderUmPedido(t *testing.T) {
	o := newOffice(t)
	ctx := t.Context()
	r := o.ask(t, o.bia, "bp-api", "a.example.com")
	if _, err := o.Approve(ctx, o.ana, r.ID, Approval{}); !errors.Is(err, cp.ErrForbidden) {
		t.Fatalf("quem cuida do blueprint não decide: %v", err)
	}
	if _, err := o.Reject(ctx, o.bia, r.ID, Rejection{}); !errors.Is(err, cp.ErrForbidden) {
		t.Fatalf("quem pediu não decide: %v", err)
	}
	for name, a := range map[string]Approval{"prazo de fora": {Days: 365}, "negativo": {Days: -7}, "prazo e sem prazo": {Days: 7, Forever: true}, "recado longo": {Note: strings.Repeat("x", 501)}} {
		if _, err := o.Approve(ctx, o.caio, r.ID, a); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := o.Reject(ctx, o.caio, r.ID, Rejection{Note: strings.Repeat("x", 501)}); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("recado longo na recusa: %v", err)
	}
	if _, err := o.Approve(ctx, o.caio, "nrq-nada", Approval{}); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("o que não existe: %v", err)
	}
	o.notices = nil
	if got, err := o.Reject(ctx, o.caio, r.ID, Rejection{Note: "use o pypi.org"}); err != nil || got.Status != cp.RequestRejected || got.Note != "use o pypi.org" {
		t.Fatalf("recusar: %+v %v", got, err)
	}
	o.told(t, "Bia: O pedido de a.example.com no blueprint API foi recusado.\nRecado: use o pypi.org")
	if _, err := o.Approve(ctx, o.caio, r.ID, Approval{}); !errors.Is(err, ErrAnswered) {
		t.Fatalf("já respondido: %v", err)
	}

	// Recusado, pode ser pedido de novo; quem administra aprova o próprio.
	own := o.ask(t, o.caio, "bp-api", "a.example.com")
	if got := o.approve(t, own.ID, Approval{Forever: true}); !got.Mine {
		t.Fatalf("o próprio: %+v", got)
	}
	if g, err := o.Grants(ctx, o.caio); err != nil || len(g) != 1 || !g[0].ExpiresAt.IsZero() {
		t.Fatalf("sem prazo: %+v %v", g, err)
	}
	if !strings.HasSuffix(o.audit.last(), "sem prazo") {
		t.Fatalf("auditoria: %q", o.audit.last())
	}

	// Vencido e ainda não varrido também não se aprova.
	late := o.ask(t, o.bia, "bp-api", "b.example.com")
	o.clock = o.clock.Add(requestLife)
	if _, err := o.Approve(ctx, o.caio, late.ID, Approval{}); !errors.Is(err, ErrAnswered) {
		t.Fatalf("vencido: %v", err)
	}
}

func TestLiberacaoNaoIgnoraALista(t *testing.T) {
	o := newOffice(t)
	ctx := t.Context()
	o.box(t, o.bia, "sbx-api", "bp-api", "10.0.0.1", nil)
	r := o.ask(t, o.bia, "bp-api", "a.example.com")
	if _, err := o.SetList(ctx, o.ana, "bp-api", ListRequest{Hosts: []string{"pypi.org"}}); err != nil {
		t.Fatal(err)
	}
	o.notices = nil
	if got := o.approve(t, r.ID, Approval{Days: 7}); !got.OutsideList {
		t.Fatalf("aprovado, mas fora da lista: %+v", got)
	}
	o.told(t, "Bia: a.example.com foi liberado no blueprint API, até 27/12/2026. Falta quem cuida do blueprint incluir o destino na lista dele.")
	o.reaches(t, "10.0.0.1", "a.example.com", false)

	view, err := o.SetList(ctx, o.ana, "bp-api", ListRequest{Hosts: []string{"pypi.org", "a.example.com", "b.example.com", "c.example.com"}, Revision: 1})
	if err != nil {
		t.Fatal(err)
	}
	o.ask(t, o.ana, "bp-api", "b.example.com")
	if view, err = o.List(ctx, o.bia, "bp-api"); err != nil {
		t.Fatal(err)
	}
	status := map[string]ListedHost{}
	for _, h := range view.Hosts {
		status[h.Host] = h
	}
	if h := status["a.example.com"]; h.Status != StatusActive || !h.Granted || !h.ExpiresAt.Equal(now.AddDate(0, 0, 7)) {
		t.Errorf("liberado só aqui: %+v", h)
	}
	if h := status["pypi.org"]; h.Status != StatusActive || h.Granted {
		t.Errorf("da organização: %+v", h)
	}
	if status["b.example.com"].Status != StatusPending || status["c.example.com"].Status != StatusOutside {
		t.Errorf("pendente e fora: %+v", status)
	}
	if len(view.Granted) != 1 || view.Granted[0].Host != "a.example.com" {
		t.Errorf("liberados do blueprint: %+v", view.Granted)
	}
	o.reaches(t, "10.0.0.1", "a.example.com", true)
}

func TestLiberarParaTodosRespondeOsPedidos(t *testing.T) {
	o := newOffice(t)
	o.ask(t, o.bia, "bp-api", "a.example.com")
	kept := o.ask(t, o.bia, "bp-web", "outro.example.net")
	o.notices = nil
	if _, err := o.Allow(t.Context(), o.caio, "*.example.com"); err != nil {
		t.Fatal(err)
	}
	o.told(t, "Bia: a.example.com foi liberado para toda a organização.")
	list, err := o.Requests(t.Context(), o.bia)
	if err != nil || len(list) != 2 {
		t.Fatal(list, err)
	}
	for _, r := range list {
		if want := map[bool]string{true: cp.RequestPending, false: cp.RequestApproved}[r.ID == kept.ID]; r.Status != want {
			t.Errorf("%s: %s, esperado %s", r.Host, r.Status, want)
		}
	}
	if g, err := o.Grants(t.Context(), o.caio); err != nil || len(g) != 0 {
		t.Fatalf("não vira liberação por blueprint: %+v %v", g, err)
	}

	// O destino de um agente novo também resolve: a rotina responde. Aprovar antes dela não
	// cria uma liberação que ninguém precisa.
	o.agents.Running = append(o.agents.Running, "outro.example.net")
	o.approve(t, kept.ID, Approval{})
	if g, err := o.Grants(t.Context(), o.caio); err != nil || len(g) != 0 {
		t.Fatalf("já alcançava: %+v %v", g, err)
	}
	o.agents.Running = nil
	o.ask(t, o.bia, "bp-web", "outro.example.net")
	o.agents.Running = []string{"outro.example.net"}
	o.notices = nil
	if err := o.Maintain(t.Context()); err != nil {
		t.Fatal(err)
	}
	o.told(t, "Bia: outro.example.net foi liberado para toda a organização.")
}

func TestFecharParaAOrganizacaoEncerraAsLiberacoes(t *testing.T) {
	o := newOffice(t)
	ctx := t.Context()
	o.box(t, o.bia, "sbx-api", "bp-api", "10.0.0.1", nil)
	o.approve(t, o.ask(t, o.bia, "bp-api", "a.example.com").ID, Approval{})
	o.approve(t, o.ask(t, o.bia, "bp-api", "b.example.net").ID, Approval{})
	if _, err := o.Allow(ctx, o.caio, ".example.com"); err != nil {
		t.Fatal(err)
	}
	o.notices = nil
	if err := o.Remove(ctx, o.caio, ".example.com"); err != nil {
		t.Fatal(err)
	}
	o.told(t, "Bia: a.example.com foi fechado para toda a organização, inclusive no blueprint API.")
	o.reaches(t, "10.0.0.1", "a.example.com", false)
	o.reaches(t, "10.0.0.1", "b.example.net", true)

	// Aprovar depois de desligar um destino da instalação é exceção consciente.
	if err := o.Remove(ctx, o.caio, "pypi.org"); err != nil {
		t.Fatal(err)
	}
	o.approve(t, o.ask(t, o.bia, "bp-api", "pypi.org").ID, Approval{})
	o.reaches(t, "10.0.0.1", "pypi.org", true)
}

func TestPrazos(t *testing.T) {
	o := newOffice(t)
	o.box(t, o.bia, "sbx-api", "bp-api", "10.0.0.1", nil)
	o.approve(t, o.ask(t, o.bia, "bp-api", "a.example.com").ID, Approval{Days: 30})
	o.approve(t, o.ask(t, o.caio, "bp-api", "sempre.example.com").ID, Approval{Forever: true})
	o.ask(t, o.bia, "bp-web", "parado.example.com")
	run := func(at time.Time, want ...string) {
		t.Helper()
		o.clock, o.notices = at, nil
		if err := o.Maintain(t.Context()); err != nil {
			t.Fatal(err)
		}
		o.told(t, want...)
	}
	run(now.AddDate(0, 0, 22))
	run(now.AddDate(0, 0, 23),
		"Bia: O acesso a a.example.com no blueprint API vence em 19/01/2027.",
		"Caio: O acesso a a.example.com no blueprint API vence em 19/01/2027.")
	run(now.AddDate(0, 0, 24)) // uma vez só

	// Vencida, para de valer na hora, antes de a rotina passar.
	o.clock = now.AddDate(0, 0, 30)
	o.reaches(t, "10.0.0.1", "a.example.com", false)
	o.reaches(t, "10.0.0.1", "sempre.example.com", true)
	if g, err := o.Grants(t.Context(), o.caio); err != nil || len(g) != 1 {
		t.Fatalf("só a que vale: %+v %v", g, err)
	}
	run(o.clock, "Bia: O pedido de parado.example.com venceu sem resposta. Se ainda precisa, peça de novo.")
	if o.audit.last() != "network.grant_expire a.example.com: blueprint API" {
		t.Fatalf("auditoria: %q", o.audit.last())
	}
	// A resposta fica 30 dias para quem pediu, e some.
	run(now.AddDate(0, 0, 61))
	if list, err := o.Requests(t.Context(), o.bia); err != nil || len(list) != 0 {
		t.Fatalf("antigos: %+v %v", list, err)
	}
}

func TestPrimeiraLiberacaoPedeIdentificacao(t *testing.T) {
	o := newOffice(t)
	r := o.ask(t, o.bia, "bp-api", "a.example.com")
	if err := o.store.SetNetworkIdentity(t.Context(), cp.NetworkIdentity{State: cp.IdentityFailing, CheckedAt: now}); err != nil {
		t.Fatal(err)
	}
	if _, err := o.Approve(t.Context(), o.caio, r.ID, Approval{}); !errors.Is(err, ErrNotIdentified) {
		t.Fatalf("sem saber de quem é o tráfego: %v", err)
	}
}

func TestRecusadosDaSandbox(t *testing.T) {
	o := newOffice(t)
	ctx := t.Context()
	o.box(t, o.bia, "sbx-livre", "bp-web", "10.0.0.1", nil)
	o.box(t, o.bia, "sbx-lista", "bp-api", "10.0.0.2", nil)
	o.box(t, o.ana, "sbx-ana", "bp-api", "10.0.0.3", []string{"a.example.com", "ghcr.io", "novo.example.com"})
	if _, err := o.SetList(ctx, o.ana, "bp-api", ListRequest{Hosts: []string{"pypi.org", "novo.example.com"}}); err != nil {
		t.Fatal(err)
	}
	var blocked []protocol.EgressBlock
	for _, b := range [][3]string{
		{"sbx-livre", "a.example.com", ""}, {"sbx-livre", "b.example.com", ""},
		// Liberado, mas aponta para dentro; e o que deixou de estar liberado depois.
		{"sbx-livre", "pypi.org", protocol.CauseAddress}, {"sbx-livre", "z.example.com", protocol.CauseAddress},
		// Só um curinga o libera; e o que já tem o nome completo.
		{"sbx-livre", "git.github.com", protocol.CauseWildcard}, {"sbx-livre", "ghcr.io", protocol.CauseWildcard},
		{"sbx-lista", "ghcr.io", protocol.CauseBlueprint}, {"sbx-lista", "novo.example.com", ""},
		{"sbx-ana", "ghcr.io", protocol.CauseBlueprint}, {"sbx-ana", "github.com", protocol.CauseLimit}, {"sbx-ana", "a.example.com", ""},
		{"", "sem-dono.example.com", ""}, {"sbx-apagada", "c.example.com", ""},
	} {
		blocked = append(blocked, protocol.EgressBlock{Sandbox: b[0], Host: b[1], Cause: b[2], Count: 2, LastAt: now})
	}
	if _, err := o.Sync(ctx, protocol.EgressSync{Base: base, Identifies: true, Blocked: blocked}); err != nil {
		t.Fatal(err)
	}
	o.ask(t, o.bia, "bp-web", "b.example.com")

	see := func(who cp.User, id string, want ...string) {
		t.Helper()
		view, err := o.Sandbox(ctx, who, id)
		if err != nil {
			t.Fatal(err)
		}
		got := []string{}
		for _, b := range view.Blocks {
			if b.Count != 2 {
				t.Errorf("tentativas de %s: %d", b.Host, b.Count)
			}
			got = append(got, b.Host+" "+b.Cause+" "+b.Next)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: %q, esperado %q", id, got, want)
		}
	}
	see(o.bia, "sbx-livre", "a.example.com organization request", "b.example.com organization pending", "git.github.com wildcard request", "pypi.org address none", "z.example.com organization request")
	see(o.bia, "sbx-lista", "ghcr.io blueprint ask", "novo.example.com organization request")
	see(o.ana, "sbx-ana", "a.example.com organization request", "ghcr.io blueprint include", "github.com limit none")
	for _, who := range []cp.User{o.ana, o.caio} {
		if _, err := o.Sandbox(ctx, who, "sbx-livre"); !errors.Is(err, cp.ErrNotFound) {
			t.Errorf("%s vê o que a sandbox de Bia tentou: %v", who.Name, err)
		}
	}
	if _, err := o.Sandbox(ctx, o.bia, "sbx-nada"); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("sandbox que não existe: %v", err)
	}

	// Quem administra vê o blueprint, nunca a pessoa, e só o que a organização recusou.
	all, err := o.Blocks(ctx)
	got := map[string][]string{}
	for _, b := range all {
		got[b.Host] = b.Blueprints
	}
	if err != nil || len(got) != 5 || !slices.Equal(got["a.example.com"], []string{"API", "Web"}) || got["sem-dono.example.com"] == nil || len(got["sem-dono.example.com"]) != 0 {
		t.Fatalf("recusados da organização: %v %v", got, err)
	}

	// Liberado, some da tela; menos o que aponta para dentro, que a liberação não resolve.
	if _, err := o.Allow(ctx, o.caio, ".example.com"); err != nil {
		t.Fatal(err)
	}
	see(o.bia, "sbx-livre", "git.github.com wildcard request", "pypi.org address none", "z.example.com address none")
	// Quem perdeu o acesso ao blueprint não pede por ele.
	o.Blueprints = func(context.Context, cp.User, string) (cp.Blueprint, error) {
		return cp.Blueprint{}, cp.ErrInvalidInput
	}
	if _, err := o.CloseNetworkHost(ctx, ".example.com"); err != nil {
		t.Fatal(err)
	}
	see(o.bia, "sbx-livre", "a.example.com organization none", "b.example.com organization none", "git.github.com wildcard none", "pypi.org address none", "z.example.com organization none")
}

// CloseNetworkHost fecha direto no banco, sem o que o serviço faz em volta.
func (o *office) CloseNetworkHost(ctx context.Context, host string) ([]cp.NetworkGrant, error) {
	return o.store.CloseNetworkHost(ctx, host, nil)
}

func TestPedidosComOBancoFora(t *testing.T) {
	o := newOffice(t)
	ctx := t.Context()
	o.box(t, o.bia, "sbx-1", "bp-api", "10.0.0.1", nil)
	r := o.ask(t, o.bia, "bp-api", "a.example.com")
	o.approve(t, o.ask(t, o.bia, "bp-api", "b.example.com").ID, Approval{Days: 7})
	o.recordBlocks(ctx, []protocol.EgressBlock{{Sandbox: "sbx-1", Host: "x.example.com", Count: 1, LastAt: now}})
	calls := map[string]func() error{
		"pedir": func() error {
			_, err := o.Request(ctx, o.bia, NewRequest{BlueprintID: "bp-api", Host: "z.example.com", Reason: why})
			return err
		},
		"listar":    func() error { _, err := o.Requests(ctx, o.bia); return err },
		"retirar":   func() error { return o.Withdraw(ctx, o.bia, r.ID) },
		"aprovar":   func() error { _, err := o.Approve(ctx, o.caio, r.ID, Approval{}); return err },
		"recusar":   func() error { _, err := o.Reject(ctx, o.caio, r.ID, Rejection{}); return err },
		"liberados": func() error { _, err := o.Grants(ctx, o.caio); return err },
		"encerrar":  func() error { return o.Revoke(ctx, o.caio, cp.NetworkTarget{BlueprintID: "bp-api"}, "b.example.com") },
		"sandbox":   func() error { _, err := o.Sandbox(ctx, o.bia, "sbx-1"); return err },
		"blueprint": func() error { _, err := o.List(ctx, o.bia, "bp-api"); return err },
		"origem":    func() error { _, err := o.Caller(ctx, "10.0.0.1"); return err },
		"bloqueios": func() error { _, err := o.Blocks(ctx); return err },
		"prazos":    func() error { return o.Maintain(ctx) },
	}
	for method, names := range map[string][]string{
		"NetworkList":          {"pedir", "aprovar", "recusar", "sandbox", "blueprint", "origem"},
		"NetworkLists":         {"listar", "liberados"},
		"NetworkGrants":        {"pedir", "aprovar", "liberados", "sandbox", "blueprint", "origem", "prazos"},
		"NetworkRequests":      {"listar", "retirar", "aprovar", "recusar", "sandbox", "prazos"},
		"ListNetworkRules":     {"pedir", "aprovar", "sandbox", "blueprint", "origem", "bloqueios", "prazos"},
		"CreateNetworkRequest": {"pedir"},
		"DeleteNetworkRequest": {"retirar"},
		"DecideNetworkRequest": {"aprovar", "recusar"},
		"DeleteNetworkGrant":   {"encerrar"},
		"SandboxBlocks":        {"sandbox"},
		"GetSandbox":           {"sandbox", "origem"},
		"BlockedBlueprints":    {"bloqueios"},
		"ListNetworkBlocks":    {"bloqueios"},
		"SweepNetworkRequests": {"prazos"},
		"SweepNetworkGrants":   {"prazos"},
	} {
		o.store.Fail(method)
		for _, name := range names {
			if err := calls[name](); err == nil {
				t.Errorf("%s com %s fora: sem erro", name, method)
			}
		}
	}
	o.store.Fail()

	// Sem os nomes dos blueprints, nada é decidido às cegas.
	all := o.AllBlueprints
	o.AllBlueprints = func(context.Context) ([]cp.Blueprint, error) { return nil, errors.New("fora") }
	for _, name := range []string{"listar", "aprovar", "liberados", "encerrar", "sandbox", "bloqueios"} {
		if err := calls[name](); err == nil {
			t.Errorf("%s sem os blueprints: sem erro", name)
		}
	}
	o.clock = now.AddDate(0, 0, 5)
	if err := o.Maintain(ctx); err == nil {
		t.Error("aviso sem os blueprints: sem erro")
	}
	o.AllBlueprints = all
	o.store.Fail("NoticeNetworkGrant")
	if err := o.Maintain(ctx); err == nil {
		t.Error("aviso sem marcar: sem erro")
	}

	// O blueprint saiu do catálogo: o pedido dele não se aprova mais.
	o.store.Fail()
	o.AllBlueprints = func(context.Context) ([]cp.Blueprint, error) { return nil, nil }
	if err := calls["aprovar"](); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("blueprint que não existe mais: %v", err)
	}
	// Avisar é um extra: sem saber quem administra, o pedido entra do mesmo jeito.
	o.AllBlueprints = all
	o.store.Fail("ListUsers", "RecordSandboxBlocks", "RecordNetworkBlocks")
	if err := calls["pedir"](); err != nil {
		t.Errorf("pedir sem avisar: %v", err)
	}
	o.sync(t)
	o.recordBlocks(ctx, []protocol.EgressBlock{{Sandbox: "sbx-1", Host: "x.example.com", Count: 1, LastAt: now}})
}

type rounds chan error

func (r rounds) Routine(_ string, err error) { r <- err }

func TestRotinaDosPrazos(t *testing.T) {
	o := newOffice(t)
	done := make(rounds)
	o.Meter = done
	ctx, stop := context.WithCancel(t.Context())
	ended := make(chan struct{})
	go func() { o.Watch(ctx, time.Millisecond); close(ended) }()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	o.store.Fail("SweepNetworkGrants")
	for err := range done {
		if err != nil {
			break
		}
	}
	stop()
	for {
		select {
		case <-done:
		case <-ended:
			return
		}
	}
}

func endpoint(sandbox, ip string) provider.Endpoint {
	return provider.Endpoint{IPs: []string{ip}, Sandbox: sandbox}
}

// A resposta some da tela em 30 dias, e o pedido fica pelo prazo da auditoria.
func TestPedidoRespondidoFicaPeloPrazoDaAuditoria(t *testing.T) {
	ctx := context.Background()
	o := newOffice(t)
	q := o.ask(t, o.bia, "bp-api", "resposta.example.com")
	o.approve(t, q.ID, Approval{})
	shown := func() int {
		t.Helper()
		if err := o.Maintain(ctx); err != nil {
			t.Fatal(err)
		}
		list, err := o.Requests(ctx, o.bia)
		if err != nil {
			t.Fatal(err)
		}
		return len(list)
	}
	o.clock = o.clock.Add(requestKept - time.Hour)
	if n := shown(); n != 1 {
		t.Fatalf("antes de 30 dias: %d", n)
	}
	o.clock = o.clock.Add(2 * time.Hour)
	if n := shown(); n != 0 {
		t.Fatalf("depois de 30 dias: %d", n)
	}
	kept := map[cp.ExpiredKind]time.Time{cp.ExpiredAudit: o.clock}
	before, err := o.store.CountExpired(ctx, kept)
	if err != nil {
		t.Fatal(err)
	}
	if list, err := o.store.NetworkRequests(ctx, cp.NetworkRequestFilter{ID: q.ID}); err != nil || len(list) != 1 || before[cp.ExpiredAudit] == 0 {
		t.Fatalf("guardado: %+v %v %v", list, before, err)
	}
}

package network

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/protocol"
)

const platformTeam, dataTeam = "team-plataforma", "team-dados"

// withTeams põe Ana e Bia em Plataforma, e só Ana em Dados.
func withTeams(t *testing.T) *office {
	t.Helper()
	o := newOffice(t)
	for id, name := range map[string]string{platformTeam: "Plataforma", dataTeam: "Dados"} {
		if err := o.store.CreateTeam(t.Context(), cp.Team{ID: id, Name: name}); err != nil {
			t.Fatal(err)
		}
	}
	o.join(t, platformTeam, &o.ana)
	o.join(t, platformTeam, &o.bia)
	o.join(t, dataTeam, &o.ana)
	return o
}

func (o *office) join(t *testing.T, team string, who *cp.User) {
	t.Helper()
	if err := o.store.AddMember(t.Context(), team, who.ID, cp.TeamMember); err != nil {
		t.Fatal(err)
	}
	o.reload(t, who)
}

func (o *office) leave(t *testing.T, team string, who *cp.User) {
	t.Helper()
	if err := o.store.RemoveMember(t.Context(), team, who.ID); err != nil {
		t.Fatal(err)
	}
	o.reload(t, who)
}

// reload lê a pessoa como a sessão dela faz a cada pedido.
func (o *office) reload(t *testing.T, who *cp.User) {
	t.Helper()
	u, err := o.store.GetUser(t.Context(), who.ID)
	if err != nil {
		t.Fatal(err)
	}
	*who = u
}

// grant libera o destino ao alvo, pelo pedido de sempre.
func (o *office) grant(t *testing.T, who cp.User, of cp.NetworkTarget, host string) {
	t.Helper()
	r, err := o.Request(t.Context(), who, NewRequest{BlueprintID: of.BlueprintID, TeamID: of.TeamID, Host: host, Reason: why})
	if err != nil {
		t.Fatal(err)
	}
	o.approve(t, r.ID, Approval{Forever: true})
}

// onlyTo restringe o blueprint, que é da Ana.
func (o *office) onlyTo(t *testing.T, blueprint string, hosts ...string) {
	t.Helper()
	if _, err := o.SetList(t.Context(), o.ana, blueprint, ListRequest{Hosts: hosts}); err != nil {
		t.Fatal(err)
	}
}

// teamBox põe de pé uma sandbox do time.
func (o *office) teamBox(t *testing.T, owner cp.User, id, team, blueprint, ip string, limit []string, exact ...string) {
	t.Helper()
	sb := cp.Sandbox{ID: id, OwnerID: owner.ID, TeamID: team, Blueprint: blueprint, State: cp.StateRunning, NetworkLimit: limit, NetworkLimitExact: exact}
	if err := o.store.CreateSandbox(t.Context(), sb, cp.Quota{}); err != nil {
		t.Fatal(err)
	}
	o.up = append(o.up, endpoint(id, ip))
}

var (
	ofPlatform = cp.NetworkTarget{TeamID: platformTeam}
	ofData     = cp.NetworkTarget{TeamID: dataTeam}
	ofAPI      = cp.NetworkTarget{BlueprintID: "bp-api"}
	ofWeb      = cp.NetworkTarget{BlueprintID: "bp-web"}
)

// A tabela do ADR 0037: a organização libera pypi.org e .github.com; o blueprint API tem
// api.example.com, e o time Plataforma, time.example.com e git.github.com pelo nome completo.
func TestComposicaoDoAlcance(t *testing.T) {
	const org, api, team, full = "pypi.org", "api.example.com", "time.example.com", "git.github.com"
	for name, c := range map[string]struct {
		team, blueprint string
		list, limit     []string
		kept            []string // os nomes do limite que quem administra liberou
		want, exact     []string
	}{
		"pessoal":                                {"", "bp-web", nil, nil, nil, []string{org, full}, nil},
		"pessoal, com o blueprint":               {"", "bp-api", nil, nil, nil, []string{org, full, api}, []string{api}},
		"do time":                                {platformTeam, "bp-web", nil, nil, nil, []string{org, full, team}, []string{full, team}},
		"do time, com o blueprint":               {platformTeam, "bp-api", nil, nil, nil, []string{org, full, api, team}, []string{full, api, team}},
		"de outro time":                          {dataTeam, "bp-api", nil, nil, nil, []string{org, full, api}, []string{api}},
		"a lista fecha o do time":                {platformTeam, "bp-api", []string{org}, nil, nil, []string{org}, []string{full, api, team}},
		"a lista inclui o do time":               {platformTeam, "bp-api", []string{org, team}, nil, nil, []string{org, team}, []string{full, api, team}},
		"a lista inclui, e não é do time":        {"", "bp-api", []string{org, team}, nil, nil, []string{org}, []string{api}},
		"o limite fecha o do time":               {platformTeam, "bp-api", nil, []string{org}, nil, []string{org}, nil},
		"o limite guarda o do time":              {platformTeam, "bp-api", nil, []string{org, team}, []string{team}, []string{org, team}, []string{team}},
		"o limite guarda, e saiu do time":        {"", "bp-api", nil, []string{org, team}, []string{team}, []string{org}, nil},
		"o do revisor fecha tudo":                {platformTeam, "bp-api", []string{org, team}, []string{}, nil, nil, nil},
		"o limite só tem o curinga":              {platformTeam, "bp-web", nil, []string{".github.com"}, nil, []string{full}, nil},
		"o limite tem o nome completo":           {platformTeam, "bp-web", nil, []string{".github.com", full}, []string{full}, []string{full}, []string{full}},
		"o limite só tem o nome por uma lista":   {platformTeam, "bp-web", nil, []string{org, full}, nil, []string{org, full}, nil},
		"o curinga e o nome guardado":            {platformTeam, "bp-web", nil, []string{".github.com"}, []string{full}, []string{full}, []string{full}},
		"lista e limite: só o que está nos dois": {platformTeam, "bp-api", []string{org, team}, []string{team, api}, []string{team, api}, []string{team}, []string{api, team}},
	} {
		t.Run(name, func(t *testing.T) {
			o := withTeams(t)
			o.box(t, o.ana, "sbx-prova", "bp-web", "10.0.0.8", nil)
			o.grant(t, o.ana, ofAPI, api)
			o.grant(t, o.ana, ofPlatform, team)
			o.teamBox(t, o.ana, "sbx-interna", platformTeam, "bp-web", "10.0.0.9", nil)
			o.askFullName(t, o.ana, ofPlatform, "sbx-interna", full)
			if c.list != nil {
				o.onlyTo(t, c.blueprint, c.list...)
			}
			o.teamBox(t, o.ana, "sbx-1", c.team, c.blueprint, "10.0.0.1", c.limit, c.kept...)
			got, err := o.Caller(t.Context(), "10.0.0.1")
			if err != nil {
				t.Fatal(err)
			}
			for _, h := range []string{org, full, api, team} {
				if cp.HostWithin(got.Allow, h) != slices.Contains(c.want, h) {
					t.Errorf("%s: alcança %v, esperado %v", h, got.Allow, c.want)
				}
			}
			slices.Sort(got.Granted)
			want := slices.Sorted(slices.Values(c.exact))
			if !slices.Equal(got.Granted, want) {
				t.Errorf("pelo nome completo: %v, esperado %v", got.Granted, want)
			}
		})
	}
}

// askFullName pede e aprova o nome completo que o proxy recusou na sandbox.
func (o *office) askFullName(t *testing.T, who cp.User, of cp.NetworkTarget, sandbox, host string) Request {
	t.Helper()
	o.recordBlocks(t.Context(), []protocol.EgressBlock{{Sandbox: sandbox, Host: host, Cause: protocol.CauseWildcard, Count: 1, LastAt: now}})
	r, err := o.Request(t.Context(), who, NewRequest{BlueprintID: of.BlueprintID, TeamID: of.TeamID, Host: host, Reason: why, SandboxID: sandbox})
	if err != nil {
		t.Fatal(err)
	}
	return o.approve(t, r.ID, Approval{Forever: true})
}

func TestMudarDeTimeValeNaHora(t *testing.T) {
	o := withTeams(t)
	o.grant(t, o.bia, ofPlatform, "time.example.com")
	o.teamBox(t, o.bia, "sbx-1", platformTeam, "bp-web", "10.0.0.1", nil)
	o.box(t, o.bia, "sbx-2", "bp-web", "10.0.0.2", nil)
	o.reaches(t, "10.0.0.1", "time.example.com", true)
	o.reaches(t, "10.0.0.2", "time.example.com", false) // a pessoal de quem é do time

	// Quem perde o acesso à plataforma leva junto o alcance do time, mesmo sem sair dele.
	for _, block := range []struct {
		role     cp.Role
		disabled bool
	}{{cp.RoleDev, true}, {cp.RoleAuditor, false}} {
		if err := o.store.SetUserAccess(t.Context(), o.bia.ID, block.role, block.disabled); err != nil {
			t.Fatal(err)
		}
		o.reaches(t, "10.0.0.1", "time.example.com", false)
	}
	if err := o.store.SetUserAccess(t.Context(), o.bia.ID, cp.RoleDev, false); err != nil {
		t.Fatal(err)
	}
	o.reaches(t, "10.0.0.1", "time.example.com", true)
	o.leave(t, platformTeam, &o.bia)
	o.reaches(t, "10.0.0.1", "time.example.com", false)
}

func TestQuemPedePeloTime(t *testing.T) {
	o := withTeams(t)
	ctx := t.Context()
	in := NewRequest{TeamID: platformTeam, Host: "a.example.com", Reason: why}
	r, err := o.Request(ctx, o.bia, in)
	if err != nil || r.Team != "Plataforma" || r.TeamID != platformTeam || r.Blueprint != "" || r.OutsideList {
		t.Fatalf("pedido do time: %+v %v", r, err)
	}
	o.told(t, "Caio: *Bia* pediu acesso a a.example.com no time Plataforma. Responda em Configurações > Rede.")
	if same, err := o.Request(ctx, o.ana, in); err != nil || same.ID != r.ID || same.Reason != "" || same.RequestedBy != "" {
		t.Fatalf("o pedido de outra pessoa: %+v %v", same, err)
	}
	if view, err := o.Team(ctx, o.ana, platformTeam); err != nil || !slices.Equal(view.Waiting, []string{"a.example.com"}) || len(view.Hosts) != 0 {
		t.Fatalf("à espera: %+v %v", view, err)
	}
	for name, c := range map[string]struct {
		who cp.User
		in  NewRequest
	}{
		"de fora":            {o.bia, NewRequest{TeamID: dataTeam, Host: "a.example.com", Reason: why}},
		"quem administra":    {o.caio, in},
		"time inexistente":   {o.bia, NewRequest{TeamID: "team-nada", Host: "a.example.com", Reason: why}},
		"nem um nem outro":   {o.bia, NewRequest{Host: "a.example.com", Reason: why}},
		"os dois":            {o.bia, NewRequest{TeamID: platformTeam, BlueprintID: "bp-api", Host: "a.example.com", Reason: why}},
		"sandbox que não há": {o.bia, NewRequest{TeamID: platformTeam, Host: "a.example.com", Reason: why, SandboxID: "sbx-nada"}},
	} {
		if got, err := o.Request(ctx, c.who, c.in); err == nil {
			t.Errorf("%s pediu: %+v", name, got)
		}
	}
	auditor := o.ana
	auditor.Role = cp.RoleAuditor
	for _, who := range []cp.User{auditor, viewer} {
		if _, err := o.Team(ctx, who, platformTeam); err == nil {
			t.Errorf("%s vê os destinos do time", who.Name)
		}
	}
	if _, err := o.Team(ctx, o.caio, "team-nada"); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("time que não existe: %v", err)
	}

	o.notices = nil
	if got := o.approve(t, r.ID, Approval{Days: 7}); got.Team != "Plataforma" {
		t.Fatalf("aprovado: %+v", got)
	}
	o.told(t, "Bia: a.example.com foi liberado no time Plataforma, até 27/12/2026.")
	if o.audit.last() != "network.approve a.example.com: time Plataforma, até 27/12/2026" {
		t.Fatalf("auditoria: %q", o.audit.last())
	}
	if view, err := o.Team(ctx, o.caio, platformTeam); err != nil || len(view.Hosts) != 1 || view.Hosts[0].Host != "a.example.com" || view.Hosts[0].ExpiresAt.IsZero() {
		t.Fatalf("destinos: %+v %v", view, err)
	}
	if g, err := o.Grants(ctx, o.caio); err != nil || len(g) != 1 || g[0].Team != "Plataforma" || g[0].Blueprint != "" || g[0].OutsideList {
		t.Fatalf("liberados: %+v %v", g, err)
	}

	// Quem saiu não vê, não pede e não ouve mais do time; a liberação é do time e fica.
	pending, err := o.Request(ctx, o.bia, NewRequest{TeamID: platformTeam, Host: "b.example.com", Reason: why})
	if err != nil {
		t.Fatal(err)
	}
	o.leave(t, platformTeam, &o.bia)
	if _, err := o.Team(ctx, o.bia, platformTeam); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("quem saiu vê: %v", err)
	}
	if list, err := o.Requests(ctx, o.bia); err != nil || len(list) != 0 {
		t.Errorf("os pedidos de quem saiu: %+v %v", list, err)
	}
	if _, err := o.Approve(ctx, o.caio, pending.ID, Approval{}); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("aprovar o de quem saiu: %v", err)
	}
	o.notices, o.clock = nil, now.AddDate(0, 0, 5)
	if err := o.Maintain(ctx); err != nil {
		t.Fatal(err)
	}
	o.told(t, "Caio: O acesso a a.example.com no time Plataforma vence em 27/12/2026.")

	if err := o.Revoke(ctx, o.ana, ofPlatform, "a.example.com"); !errors.Is(err, cp.ErrForbidden) {
		t.Errorf("quem é do time encerra: %v", err)
	}
	if err := o.Revoke(ctx, o.caio, ofPlatform, "a.example.com"); err != nil || o.audit.last() != "network.grant_revoke a.example.com: time Plataforma" {
		t.Fatalf("encerrar: %v %q", err, o.audit.last())
	}
}

// Um auditor continua no time, e não vê nem os pedidos que fez para ele.
func TestAuditorNaoVePedidosDoTime(t *testing.T) {
	o := withTeams(t)
	if _, err := o.Request(t.Context(), o.bia, NewRequest{TeamID: platformTeam, Host: "a.example.com", Reason: why}); err != nil {
		t.Fatal(err)
	}
	o.bia.Role = cp.RoleAuditor
	if list, err := o.Requests(t.Context(), o.bia); err != nil || len(list) != 0 {
		t.Fatalf("pedidos: %+v %v", list, err)
	}
}

func TestPedirONomeCompleto(t *testing.T) {
	o := withTeams(t)
	ctx := t.Context()
	const host = "git.github.com"
	o.box(t, o.bia, "sbx-1", "bp-api", "10.0.0.1", nil)
	o.box(t, o.ana, "sbx-ana", "bp-api", "10.0.0.2", nil)
	in := NewRequest{BlueprintID: "bp-api", Host: host, Reason: why, SandboxID: "sbx-1"}

	// Sem a recusa do proxy, o curinga já basta: ninguém se declara da rede interna.
	if _, err := o.Request(ctx, o.bia, in); !errors.Is(err, ErrAlreadyOpen) {
		t.Fatalf("sem prova: %v", err)
	}
	o.recordBlocks(ctx, []protocol.EgressBlock{{Sandbox: "sbx-1", Host: host, Cause: protocol.CauseWildcard, Count: 1, LastAt: now}})
	for name, c := range map[string]struct {
		who cp.User
		in  NewRequest
	}{
		"a sandbox de outra":     {o.ana, in},
		"quem não foi recusada":  {o.ana, NewRequest{BlueprintID: "bp-api", Host: host, Reason: why, SandboxID: "sbx-ana"}},
		"outro blueprint":        {o.bia, NewRequest{BlueprintID: "bp-web", Host: host, Reason: why, SandboxID: "sbx-1"}},
		"um time que não é dela": {o.bia, NewRequest{TeamID: platformTeam, Host: host, Reason: why, SandboxID: "sbx-1"}},
	} {
		if got, err := o.Request(ctx, c.who, c.in); err == nil {
			t.Errorf("%s: %+v", name, got)
		}
	}

	r, err := o.Request(ctx, o.bia, in)
	if err != nil || !r.Internal {
		t.Fatalf("pedido: %+v %v", r, err)
	}
	o.told(t, "Caio: *Bia* pediu o nome completo git.github.com, que leva à rede interna, no blueprint API. Responda em Configurações > Rede.")
	if err := o.Maintain(ctx); err != nil {
		t.Fatal(err)
	}
	if list, err := o.Requests(ctx, o.caio); err != nil || list[0].Status != cp.RequestPending || !list[0].Internal {
		t.Fatalf("o curinga não responde este pedido: %+v %v", list, err)
	}
	if got, err := o.Caller(ctx, "10.0.0.1"); err != nil || len(got.Granted) != 0 {
		t.Fatalf("antes: %+v %v", got, err)
	}
	o.approve(t, r.ID, Approval{Days: 7})
	if !strings.HasSuffix(o.audit.last(), "blueprint API, até 27/12/2026 (rede interna)") {
		t.Fatalf("auditoria: %q", o.audit.last())
	}
	if got, err := o.Caller(ctx, "10.0.0.1"); err != nil || !slices.Equal(got.Granted, []string{host}) {
		t.Fatalf("depois: %+v %v", got, err)
	}
	if view, err := o.Sandbox(ctx, o.bia, "sbx-1"); err != nil || len(view.Blocks) != 0 {
		t.Fatalf("resolvido, some: %+v %v", view, err)
	}
	if _, err := o.Request(ctx, o.bia, in); !errors.Is(err, ErrAlreadyOpen) {
		t.Fatalf("de novo: %v", err)
	}

	// Liberar o nome para todos responde o pedido.
	o.recordBlocks(ctx, []protocol.EgressBlock{{Sandbox: "sbx-1", Host: "ci.github.com", Cause: protocol.CauseWildcard, Count: 1, LastAt: now}})
	in.Host = "ci.github.com"
	if _, err := o.Request(ctx, o.bia, in); err != nil {
		t.Fatal(err)
	}
	o.notices = nil
	if _, err := o.Allow(ctx, o.caio, "ci.github.com"); err != nil {
		t.Fatal(err)
	}
	o.told(t, "Bia: ci.github.com foi liberado para toda a organização.")
}

// Na tela do time não há sandbox: a prova está nas recusas de qualquer uma da pessoa.
func TestPedirPeloTimeUmNomeInterno(t *testing.T) {
	o := withTeams(t)
	ctx := t.Context()
	const host = "git.github.com"
	in := NewRequest{TeamID: platformTeam, Host: host, Reason: why}
	o.box(t, o.ana, "sbx-ana", "bp-web", "10.0.0.1", nil)
	o.box(t, o.bia, "sbx-bia", "bp-web", "10.0.0.2", nil)
	o.recordBlocks(ctx, []protocol.EgressBlock{{Sandbox: "sbx-ana", Host: host, Cause: protocol.CauseWildcard, Count: 1, LastAt: now}})

	_, err := o.Request(ctx, o.bia, in)
	if !errors.Is(err, ErrOpenToTeam) || strings.Contains(err.Error(), "lista") || !strings.Contains(err.Error(), "Destinos recusados") {
		t.Fatalf("a recusa foi de outra pessoa: %v", err)
	}
	r, err := o.Request(ctx, o.ana, in)
	if err != nil || !r.Internal {
		t.Fatalf("pedido pelo time: %+v %v", r, err)
	}
	if list, err := o.Requests(ctx, o.caio); err != nil || len(list) != 1 || !list[0].Internal {
		t.Fatalf("quem aprova: %+v %v", list, err)
	}
}

// Quem pediu saiu do time e administra a rede: não soube pelo time, e precisa saber por aqui.
func TestAvisoDeVencimentoChegaAAlguem(t *testing.T) {
	o := withTeams(t)
	o.join(t, platformTeam, &o.caio)
	r, err := o.Request(t.Context(), o.caio, NewRequest{TeamID: platformTeam, Host: "time.example.com", Reason: why})
	if err != nil {
		t.Fatal(err)
	}
	o.approve(t, r.ID, Approval{Days: 30})
	o.leave(t, platformTeam, &o.caio)
	o.clock, o.notices = now.AddDate(0, 0, 23), nil
	if err := o.Maintain(t.Context()); err != nil {
		t.Fatal(err)
	}
	o.told(t, "Caio: O acesso a time.example.com no time Plataforma vence em 19/01/2027.")
}

// Só o que o blueprint ou um time alcança conta como afrouxar.
func TestAuditoriaIgnoraOutrosBlueprints(t *testing.T) {
	o := withTeams(t)
	o.grant(t, o.ana, ofWeb, "web.example.com")
	o.grant(t, o.ana, ofPlatform, "time.example.com")
	revision := 0
	for _, step := range []struct{ host, want string }{
		{"pypi.org", "passou a ter lista própria; entrou: pypi.org"},
		{"web.example.com", "entrou: web.example.com"},
		{"time.example.com", "entrou: time.example.com (afrouxou)"},
	} {
		view, err := o.List(t.Context(), o.ana, "bp-api")
		if err != nil {
			t.Fatal(err)
		}
		hosts := []string{step.host}
		for _, h := range view.Hosts {
			hosts = append(hosts, h.Host)
		}
		saved, err := o.SetList(t.Context(), o.ana, "bp-api", ListRequest{Hosts: hosts, Revision: revision})
		if err != nil {
			t.Fatal(err)
		}
		revision = saved.Revision
		if got := o.audit.last(); got != "blueprint.network bp-api: "+step.want {
			t.Fatalf("veio %q, esperado %q", got, step.want)
		}
	}
}

func TestRecusaConsideraOTime(t *testing.T) {
	o := withTeams(t)
	ctx := t.Context()
	o.grant(t, o.ana, ofPlatform, "time.example.com")
	o.grant(t, o.ana, ofData, "dados.example.com")
	o.teamBox(t, o.bia, "sbx-time", platformTeam, "bp-web", "10.0.0.1", nil)
	o.box(t, o.bia, "sbx-pessoal", "bp-web", "10.0.0.2", nil)
	o.box(t, o.bia, "sbx-limite", "bp-web", "10.0.0.3", []string{".github.com"})
	for _, id := range []string{"sbx-time", "sbx-pessoal", "sbx-limite"} {
		o.recordBlocks(ctx, []protocol.EgressBlock{
			{Sandbox: id, Host: "time.example.com", Count: 1, LastAt: now}, {Sandbox: id, Host: "dados.example.com", Count: 1, LastAt: now},
			{Sandbox: id, Host: "git.github.com", Cause: protocol.CauseWildcard, Count: 1, LastAt: now},
		})
	}
	see := func(id, team string, targets []string, want ...string) {
		t.Helper()
		view, err := o.Sandbox(ctx, o.bia, id)
		if err != nil || view.Team != team || !slices.Equal(view.For, targets) {
			t.Fatalf("%s: %+v %v", id, view, err)
		}
		got := []string{}
		for _, b := range view.Blocks {
			got = append(got, strings.TrimSpace(b.Host+" "+b.Cause+" "+b.Next+" "+strings.Join(b.Teams, ",")))
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: %q, esperado %q", id, got, want)
		}
	}
	both, only := []string{ForTeam, ForBlueprint}, []string{ForBlueprint}
	see("sbx-time", "Plataforma", both, "dados.example.com organization request", "git.github.com wildcard request")
	// Na pessoal, a tela diz qual time da pessoa tem o destino; o de um time alheio, não.
	see("sbx-pessoal", "", only, "dados.example.com organization request", "git.github.com wildcard request", "time.example.com organization request Plataforma")
	see("sbx-limite", "", only, "dados.example.com limit none", "git.github.com limit none", "time.example.com limit none")

	if _, err := o.Request(ctx, o.bia, NewRequest{TeamID: platformTeam, Host: "git.github.com", Reason: why, SandboxID: "sbx-time"}); err != nil {
		t.Fatal(err)
	}
	see("sbx-time", "Plataforma", both, "dados.example.com organization request", "git.github.com wildcard pending")
	o.Blueprints = func(context.Context, cp.User, string) (cp.Blueprint, error) {
		return cp.Blueprint{}, cp.ErrInvalidInput
	}
	see("sbx-pessoal", "", []string{}, "dados.example.com organization none", "git.github.com wildcard none", "time.example.com organization none Plataforma")
}

func TestListaMostraODestinoDoTime(t *testing.T) {
	o := withTeams(t)
	ctx := t.Context()
	o.grant(t, o.bia, ofPlatform, "time.example.com")
	o.grant(t, o.ana, ofData, "dados.example.com")
	view, err := o.List(ctx, o.ana, "bp-api")
	if err != nil || slices.Contains(view.Available, "time.example.com") ||
		!slices.Contains(view.TeamHosts, SharedHost{"time.example.com", "Plataforma"}) || !slices.Contains(view.TeamHosts, SharedHost{"dados.example.com", "Dados"}) {
		t.Fatalf("quem edita escolhe entre os dos times dela: %+v %v", view, err)
	}
	if _, err := o.SetList(ctx, o.ana, "bp-api", ListRequest{Hosts: []string{"pypi.org", "time.example.com", "dados.example.com"}}); err != nil {
		t.Fatal(err)
	}
	status := func(who cp.User, want ...string) {
		t.Helper()
		view, err := o.List(ctx, who, "bp-api")
		if err != nil {
			t.Fatal(err)
		}
		got := []string{}
		for _, h := range view.Hosts {
			got = append(got, strings.TrimSpace(h.Host+" "+h.Status+" "+strings.Join(h.Teams, ",")))
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("%s vê %q, esperado %q", who.Name, got, want)
		}
	}
	status(o.ana, "dados.example.com team Dados", "pypi.org active", "time.example.com team Plataforma")
	status(o.bia, "dados.example.com outside", "pypi.org active", "time.example.com team Plataforma")

	// Tirar a restrição abre mais a quem é de um time: a auditoria diz que afrouxou.
	if _, err := o.SetList(ctx, o.ana, "bp-api", ListRequest{Hosts: []string{"pypi.org"}, Revision: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := o.SetList(ctx, o.ana, "bp-api", ListRequest{Hosts: []string{"pypi.org", "time.example.com"}, Revision: 2}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(o.audit.last(), "afrouxou") {
		t.Errorf("auditoria: %q", o.audit.last())
	}
}

// O agente troca de blueprint sozinho: a troca não pode dar à sandbox, nem às próximas, o
// que o blueprint de agora não alcança.
func TestTrocarDeBlueprintNaoAmpliaOTime(t *testing.T) {
	const host, full, agent = "time.example.com", "git.github.com", "api.modelo.example"
	move := func(t *testing.T, o *office, team string, widens bool, want ...string) cp.NetworkLimit {
		t.Helper()
		limit, wide, err := o.MoveLimit(t.Context(), cp.Sandbox{OwnerID: o.ana.ID, TeamID: team, Blueprint: "bp-api"}, "bp-web")
		slices.Sort(limit.Hosts)
		if err != nil || wide != widens || !slices.Equal(limit.Hosts, want) {
			t.Fatalf("no time %q: %#v %v %v, esperado %#v %v", team, limit, wide, err, want, widens)
		}
		return limit
	}
	t.Run("a lista de agora não tem o do time", func(t *testing.T) {
		o := withTeams(t)
		o.grant(t, o.ana, ofPlatform, host)
		all := slices.Concat(base)
		o.onlyTo(t, "bp-api", all...)
		o.onlyTo(t, "bp-web", append(all, host)...)
		move(t, o, platformTeam, true, slices.Sorted(slices.Values(base))...)
		move(t, o, "", true) // esta não ganha nada; as próximas, no time, ganhariam
	})
	t.Run("o time esconde o que só o outro blueprint tem", func(t *testing.T) {
		o := withTeams(t)
		o.grant(t, o.ana, ofPlatform, host)
		o.grant(t, o.ana, ofWeb, host)
		move(t, o, platformTeam, true)
	})
	t.Run("o nome completo atrás do curinga", func(t *testing.T) {
		o := withTeams(t)
		o.box(t, o.ana, "sbx-prova", "bp-web", "10.0.0.9", nil)
		o.askFullName(t, o.ana, ofWeb, "sbx-prova", full)
		move(t, o, "", true, slices.Sorted(slices.Values(append([]string{agent}, base...)))...)
		// O limite guardado segura o nome completo na sandbox nova.
		o.box(t, o.ana, "sbx-nova", "bp-web", "10.0.0.1", base)
		if got, err := o.Caller(t.Context(), "10.0.0.1"); err != nil || len(got.Granted) != 0 || !cp.HostWithin(got.Allow, full) {
			t.Fatalf("na sandbox nova: %+v %v", got, err)
		}
	})
	t.Run("o limite leva o nome completo que ela já tinha", func(t *testing.T) {
		o := withTeams(t)
		o.box(t, o.ana, "sbx-prova", "bp-api", "10.0.0.9", nil)
		o.askFullName(t, o.ana, ofAPI, "sbx-prova", full)
		o.grant(t, o.ana, ofWeb, host)
		limit := move(t, o, "", true, slices.Sorted(slices.Values(append([]string{agent}, base...)))...)
		if !slices.Equal(limit.Exact, []string{full}) {
			t.Fatalf("nomes completos: %v", limit.Exact)
		}
		// De volta ao blueprint que o tem, ela segue com ele.
		o.teamBox(t, o.ana, "sbx-volta", "", "bp-api", "10.0.0.2", limit.Hosts, limit.Exact...)
		if got, err := o.Caller(t.Context(), "10.0.0.2"); err != nil || !slices.Equal(got.Granted, []string{full}) {
			t.Fatalf("de volta: %+v %v", got, err)
		}
	})
	// A lista do blueprint de agora tem o nome completo, mas quem administra só o liberou ao outro.
	t.Run("o nome completo que só está na lista", func(t *testing.T) {
		o := withTeams(t)
		o.box(t, o.ana, "sbx-prova", "bp-web", "10.0.0.9", nil)
		o.askFullName(t, o.ana, ofWeb, "sbx-prova", full)
		o.onlyTo(t, "bp-api", full, "pypi.org")
		limit := move(t, o, "", true, full, "pypi.org")
		if len(limit.Exact) != 0 {
			t.Fatalf("a lista não libera nome completo: %v", limit.Exact)
		}
		o.teamBox(t, o.ana, "sbx-nova", "", "bp-web", "10.0.0.1", limit.Hosts, limit.Exact...)
		if got, err := o.Caller(t.Context(), "10.0.0.1"); err != nil || len(got.Granted) != 0 || !cp.HostWithin(got.Allow, full) {
			t.Fatalf("na sandbox nova: %+v %v", got, err)
		}
	})
	t.Run("nada de novo", func(t *testing.T) {
		o := withTeams(t)
		o.grant(t, o.ana, ofPlatform, host)
		move(t, o, platformTeam, false)
	})
}

// O blueprint salvo de uma sandbox é visto por mais gente que o time.
func TestCopiaDaListaNaoLevaODoTime(t *testing.T) {
	o := withTeams(t)
	ctx := t.Context()
	o.grant(t, o.ana, ofPlatform, "time.example.com")
	limit := []string{"pypi.org", "time.example.com", "encerrado.example.com"} // o último, o time já não tem
	if got, err := o.CopyList(ctx, "bp-web", limit); err != nil || !slices.Equal(got, []string{"pypi.org"}) {
		t.Fatalf("cópia: %v %v", got, err)
	}
	if _, err := o.Allow(ctx, o.caio, "time.example.com"); err != nil {
		t.Fatal(err)
	}
	if got, err := o.CopyList(ctx, "bp-web", limit); err != nil || !slices.Equal(got, limit[:2]) {
		t.Fatalf("a organização também o libera: %v %v", got, err)
	}
}

func TestTimesComOBancoFora(t *testing.T) {
	o := withTeams(t)
	ctx := t.Context()
	o.grant(t, o.ana, ofPlatform, "a.example.com")
	o.teamBox(t, o.bia, "sbx-1", platformTeam, "bp-web", "10.0.0.1", nil)
	o.recordBlocks(ctx, []protocol.EgressBlock{{Sandbox: "sbx-1", Host: "x.example.com", Count: 1, LastAt: now}})
	sb, err := o.store.GetSandbox(ctx, "sbx-1")
	if err != nil {
		t.Fatal(err)
	}
	calls := map[string]func() error{
		"time": func() error { _, err := o.Team(ctx, o.bia, platformTeam); return err },
		"pedir": func() error {
			_, err := o.Request(ctx, o.bia, NewRequest{TeamID: platformTeam, Host: "z.example.com", Reason: why})
			return err
		},
		"provar": func() error {
			_, err := o.Request(ctx, o.bia, NewRequest{TeamID: platformTeam, Host: "w.example.com", Reason: why, SandboxID: "sbx-1"})
			return err
		},
		"lista":   func() error { _, err := o.List(ctx, o.ana, "bp-api"); return err },
		"origem":  func() error { _, err := o.Caller(ctx, "10.0.0.1"); return err },
		"sandbox": func() error { _, err := o.Sandbox(ctx, o.bia, "sbx-1"); return err },
		"trocar":  func() error { _, _, err := o.MoveLimit(ctx, sb, "bp-api"); return err },
		"copiar":  func() error { _, err := o.CopyList(ctx, "bp-web", []string{"pypi.org"}); return err },
		"agente":  func() error { _, err := o.SandboxHosts(ctx, sb); return err },
		"soltar":  func() error { return o.ClearList(ctx, o.ana, "bp-api", 1) },
	}
	for method, names := range map[string][]string{
		"GetUser":          {"origem", "sandbox", "trocar", "agente"},
		"GetTeam":          {"time", "pedir"},
		"ListTeams":        {"lista", "sandbox"},
		"NetworkGrants":    {"time", "lista", "origem", "sandbox", "trocar", "copiar", "soltar"},
		"NetworkRequests":  {"time"},
		"SandboxBlocks":    {"provar"},
		"ListNetworkRules": {"copiar", "trocar"},
		"NetworkList":      {"trocar"},
	} {
		o.store.Fail(method)
		for _, name := range names {
			if err := calls[name](); err == nil {
				t.Errorf("%s com %s fora: sem erro", name, method)
			}
		}
	}
	o.store.Fail()
	// Sem saber se a pessoa ainda é do time, ela não é avisada.
	r, err := o.Request(ctx, o.bia, NewRequest{TeamID: platformTeam, Host: "y.example.com", Reason: why})
	if err != nil {
		t.Fatal(err)
	}
	o.notices = nil
	o.store.Fail("GetUser")
	o.approve(t, r.ID, Approval{})
	o.told(t)
}

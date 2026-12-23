package storetest

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
)

func testNetworkLists(t *testing.T, s cp.Store) {
	t.Helper()
	ctx := context.Background()
	at := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	ana, err := s.UpsertUser(ctx, cp.User{Subject: "a", Email: "ana@x.com", Name: "Ana"})
	if err != nil {
		t.Fatal(err)
	}
	narrowed := func(want bool) {
		t.Helper()
		if got, err := s.NetworkNarrowed(ctx, at); err != nil || got != want {
			t.Fatalf("NetworkNarrowed = %v %v, esperado %v", got, err, want)
		}
	}
	narrowed(false)
	if l, err := s.NetworkList(ctx, "linux"); err != nil || l != nil {
		t.Fatalf("sem lista: %+v %v", l, err)
	}

	// Uma lista vazia existe: é nenhum destino, e não os da organização.
	saved, err := s.PutNetworkList(ctx, cp.NetworkList{BlueprintID: "linux", Catalog: true, UpdatedBy: "Ana", UpdatedAt: at})
	if err != nil || saved.Revision == 0 || saved.Hosts == nil {
		t.Fatalf("criar: %+v %v", saved, err)
	}
	narrowed(true)
	if l, err := s.NetworkList(ctx, "linux"); err != nil || l == nil || l.Hosts == nil || len(l.Hosts) != 0 || l.UpdatedBy != "Ana" || !l.UpdatedAt.Equal(at) {
		t.Fatalf("vazia: %+v %v", l, err)
	}
	if _, err := s.PutNetworkList(ctx, cp.NetworkList{BlueprintID: "linux", Catalog: true}); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("criar a que já existe: %v", err)
	}
	first := saved.Revision
	saved.Hosts = []string{"pypi.org", ".exemplo.com"}
	if saved, err = s.PutNetworkList(ctx, saved); err != nil || saved.Revision == first || len(saved.Hosts) != 2 {
		t.Fatalf("mudar: %+v %v", saved, err)
	}
	if _, err := s.PutNetworkList(ctx, cp.NetworkList{BlueprintID: "linux", Revision: first}); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("revisão velha: %v", err)
	}
	if err := s.DeleteNetworkList(ctx, "linux", first); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("apagar a revisão velha: %v", err)
	}
	// De várias gravações sobre a mesma revisão, só uma vale.
	var won sync.Map
	var all sync.WaitGroup
	for i := range 8 {
		all.Go(func() {
			if _, err := s.PutNetworkList(ctx, saved); err == nil {
				won.Store(i, true)
			} else if !errors.Is(err, cp.ErrConflict) {
				t.Errorf("gravar junto: %v", err)
			}
		})
	}
	all.Wait()
	winners := 0
	won.Range(func(any, any) bool { winners++; return true })
	if winners != 1 {
		t.Fatalf("%d gravações valeram", winners)
	}
	lists, err := s.NetworkLists(ctx)
	if err != nil || len(lists) != 1 || lists[0].BlueprintID != "linux" || len(lists[0].Hosts) != 2 {
		t.Fatalf("todas as listas: %+v %v", lists, err)
	}
	if err := s.DeleteNetworkList(ctx, "linux", lists[0].Revision); err != nil {
		t.Fatal(err)
	}
	narrowed(false)
	// Refeita, a lista não repete uma revisão: quem ainda edita a antiga é recusado.
	again, err := s.PutNetworkList(ctx, cp.NetworkList{BlueprintID: "linux", Catalog: true})
	if err != nil || again.Revision == first || again.Revision == saved.Revision || again.Revision == lists[0].Revision {
		t.Fatalf("refeita: %+v %v", again, err)
	}
	if err := s.DeleteNetworkList(ctx, "linux", again.Revision); err != nil {
		t.Fatal(err)
	}
	// Só o do catálogo não está no banco: a lista de um apagado não teria quem a tirasse.
	if _, err := s.PutNetworkList(ctx, cp.NetworkList{BlueprintID: "bp-apagado"}); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("lista sem blueprint: %v", err)
	}
	narrowed(false)

	testNetworkIdentity(t, s, at)
	testNetworkLimit(t, s, ana.ID)
	testNetworkRequests(t, s, ana, at)
	testSandboxBlocks(t, s, ana.ID, at)
}

func testNetworkIdentity(t *testing.T, s cp.Store, at time.Time) {
	t.Helper()
	ctx := context.Background()
	if i, err := s.NetworkIdentity(ctx); err != nil || i.State != cp.IdentityUnknown {
		t.Fatalf("antes de qualquer tráfego: %+v %v", i, err)
	}
	for _, state := range []string{cp.IdentityFailing, cp.IdentityOK} {
		if err := s.SetNetworkIdentity(ctx, cp.NetworkIdentity{State: state, CheckedAt: at}); err != nil {
			t.Fatal(err)
		}
		if i, err := s.NetworkIdentity(ctx); err != nil || i.State != state || !i.CheckedAt.Equal(at) {
			t.Fatalf("%s: %+v %v", state, i, err)
		}
	}
}

// testNetworkLimit confere o limite das sandboxes e o que sobra delas quando o
// blueprint é apagado.
func testNetworkLimit(t *testing.T, s cp.Store, owner string) {
	t.Helper()
	ctx := context.Background()
	create := func(id, blueprint string, limit []string) {
		t.Helper()
		if err := s.CreateSandbox(ctx, cp.Sandbox{ID: id, OwnerID: owner, Blueprint: blueprint, State: cp.StateRunning, NetworkLimit: limit}, cp.Quota{}); err != nil {
			t.Fatal(err)
		}
	}
	limit := func(id string, want []string) {
		t.Helper()
		sb, err := s.GetSandbox(ctx, id)
		if err != nil || (sb.NetworkLimit == nil) != (want == nil) || !slices.Equal(sb.NetworkLimit, want) {
			t.Fatalf("limite de %s: %#v %v, esperado %#v", id, sb.NetworkLimit, err, want)
		}
	}
	for _, b := range []cp.Blueprint{
		{ID: "bp-lista", Name: "a", CreatedBy: owner, Network: []string{".exemplo.com"}},
		{ID: "bp-vazia", Name: "b", CreatedBy: owner, Network: []string{}},
		{ID: "bp-livre", Name: "c", CreatedBy: owner},
	} {
		if err := s.CreateBlueprint(ctx, b); err != nil {
			t.Fatal(err)
		}
	}
	if l, err := s.NetworkList(ctx, "bp-lista"); err != nil || l == nil || l.Revision == 0 || !slices.Equal(l.Hosts, []string{".exemplo.com"}) {
		t.Fatalf("o blueprint nasce com a lista: %+v %v", l, err)
	}
	if l, err := s.NetworkList(ctx, "bp-vazia"); err != nil || l == nil || len(l.Hosts) != 0 {
		t.Fatalf("e com a vazia: %+v %v", l, err)
	}
	if l, err := s.NetworkList(ctx, "bp-livre"); err != nil || l != nil {
		t.Fatalf("ou sem nenhuma: %+v %v", l, err)
	}

	// Copiada do limite de uma sandbox, a lista pode ter mais do que se edita na tela.
	long := make([]string, 3*cp.MaxNetworkHosts)
	for i := range long {
		long[i] = fmt.Sprintf("d%d.exemplo.com", i)
	}
	if err := s.CreateBlueprint(ctx, cp.Blueprint{ID: "bp-longa", Name: "d", CreatedBy: owner, Network: long}); err != nil {
		t.Fatalf("lista longa: %v", err)
	}
	if l, err := s.NetworkList(ctx, "bp-longa"); err != nil || l == nil || !slices.Equal(l.Hosts, long) {
		t.Fatalf("lista longa: %+v %v", l, err)
	}
	if err := s.DeleteBlueprint(ctx, "bp-longa"); err != nil {
		t.Fatal(err)
	}

	create("sbx-rede-1", "bp-lista", nil)
	create("sbx-rede-2", "bp-lista", []string{"api.exemplo.com", "pypi.org"})
	create("sbx-rede-3", "bp-lista", []string{})
	create("sbx-rede-4", "bp-livre", nil)
	testExactLimit(t, s, owner)
	limit("sbx-rede-1", nil)
	limit("sbx-rede-3", []string{})
	for _, id := range []string{"bp-lista", "bp-vazia", "bp-livre"} {
		if err := s.DeleteBlueprint(ctx, id); err != nil {
			t.Fatal(err)
		}
		if l, err := s.NetworkList(ctx, id); err != nil || l != nil {
			t.Fatalf("a lista vai junto: %+v %v", l, err)
		}
	}
	// Quem ficou sem blueprint não passa a alcançar mais.
	limit("sbx-rede-1", []string{".exemplo.com"})
	limit("sbx-rede-2", []string{"api.exemplo.com"})
	limit("sbx-rede-3", []string{})
	limit("sbx-rede-4", nil)
	if on, err := s.NetworkNarrowed(ctx, time.Now()); err != nil || !on {
		t.Fatalf("um limite também restringe: %v %v", on, err)
	}
	if err := s.DeleteBlueprint(ctx, "bp-lista"); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("apagar de novo: %v", err)
	}
}

// testExactLimit confere os nomes completos do limite: os da sandbox, e os que ficam quando o
// blueprint dela é apagado. Só contam os que quem administra liberou ao time dela.
func testExactLimit(t *testing.T, s cp.Store, owner string) {
	t.Helper()
	ctx := context.Background()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	at := time.Now().UTC()
	check(s.CreateBlueprint(ctx, cp.Blueprint{ID: "bp-exato", Name: "e", CreatedBy: owner, Network: []string{".corp.example", "lista.corp.example"}}))
	for team, host := range map[string]string{"team-exato": "git.corp.example", "team-alheio": "alheio.corp.example"} {
		check(s.CreateTeam(ctx, cp.Team{ID: team, Name: team}))
		check(s.AddMember(ctx, team, owner, cp.TeamMember))
		for _, h := range []string{host, "fora.example", ".corp.example"} {
			q, err := s.CreateNetworkRequest(ctx, cp.NetworkRequest{ID: "nrq-" + team + h, TeamID: team, Host: h, Reason: "r", RequestedBy: owner, CreatedAt: at, ExpiresAt: at.Add(time.Hour)}, 9)
			check(err)
			_, err = s.DecideNetworkRequest(ctx, q.ID, cp.NetworkDecision{Status: cp.RequestApproved, At: at, Grant: &cp.NetworkGrant{TeamID: team, Host: h, Reason: "r", RequestedBy: owner, CreatedAt: at}})
			check(err)
		}
	}
	for id, c := range map[string]struct {
		team         string
		limit, exact []string
		want         []string
	}{
		"sbx-exato-time":    {"team-exato", nil, nil, []string{"git.corp.example"}},
		"sbx-exato-pessoal": {"", nil, nil, nil},
		"sbx-exato-guarda":  {"team-exato", []string{".corp.example"}, []string{"git.corp.example"}, []string{"git.corp.example"}},
		"sbx-exato-antigo":  {"team-exato", []string{"git.corp.example"}, nil, nil}, // de antes da marca
	} {
		check(s.CreateSandbox(ctx, cp.Sandbox{ID: id, OwnerID: owner, TeamID: c.team, Blueprint: "bp-exato", State: cp.StateRunning, NetworkLimit: c.limit, NetworkLimitExact: c.exact}, cp.Quota{}))
		if sb, err := s.GetSandbox(ctx, id); err != nil || !slices.Equal(sb.NetworkLimitExact, c.exact) {
			t.Fatalf("%s ao criar: %v %v", id, sb.NetworkLimitExact, err)
		}
		defer func() {
			if sb, err := s.GetSandbox(ctx, id); err != nil || sb.NetworkLimit == nil || !slices.Equal(sb.NetworkLimitExact, c.want) {
				t.Errorf("%s sem o blueprint: %v %v %v, esperado %v", id, sb.NetworkLimit, sb.NetworkLimitExact, err, c.want)
			}
			check(s.DeleteSandbox(ctx, id))
		}()
	}
	defer func() {
		for _, team := range []string{"team-exato", "team-alheio"} {
			check(s.DeleteTeam(ctx, team))
		}
	}()
	check(s.DeleteBlueprint(ctx, "bp-exato"))
}

func testNetworkRequests(t *testing.T, s cp.Store, ana cp.User, at time.Time) {
	t.Helper()
	ctx := context.Background()
	bia, err := s.UpsertUser(ctx, cp.User{Subject: "b", Email: "bia@x.com", Name: "Bia"})
	if err != nil {
		t.Fatal(err)
	}
	ask := func(id, blueprint, host, who string) (cp.NetworkRequest, error) {
		return s.CreateNetworkRequest(ctx, cp.NetworkRequest{ID: id, BlueprintID: blueprint, Host: host, Reason: "preciso", RequestedBy: who, CreatedAt: at, ExpiresAt: at.Add(time.Hour)}, 2)
	}
	must := func(r cp.NetworkRequest, err error) cp.NetworkRequest {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	first := must(ask("nrq-1", "bp", "a.example", bia.ID))
	if first.ID != "nrq-1" || first.Status != cp.RequestPending || first.RequestedByName != "Bia" || !first.DecidedAt.IsZero() || !first.ExpiresAt.Equal(at.Add(time.Hour)) {
		t.Fatalf("pedido: %+v", first)
	}
	if again := must(ask("nrq-x", "bp", "a.example", ana.ID)); again.ID != "nrq-1" {
		t.Fatalf("o mesmo destino já espera: %+v", again)
	}
	must(ask("nrq-2", "outro", "a.example", bia.ID))
	if _, err := ask("nrq-3", "bp", "b.example", bia.ID); !errors.Is(err, cp.ErrTooManyRequests) {
		t.Fatalf("acima do limite: %v", err)
	}
	if again := must(ask("nrq-3", "bp", "a.example", bia.ID)); again.ID != "nrq-1" {
		t.Fatalf("no limite, o que já existe ainda é devolvido: %+v", again)
	}
	if _, err := ask("nrq-3", "bp", "b.example", "00000000-0000-4000-8000-00000000dead"); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("quem não existe: %v", err)
	}
	count := func(f cp.NetworkRequestFilter, want int) {
		t.Helper()
		if got, err := s.NetworkRequests(ctx, f); err != nil || len(got) != want {
			t.Fatalf("%+v: %+v %v", f, got, err)
		}
	}
	count(cp.NetworkRequestFilter{}, 2)
	count(cp.NetworkRequestFilter{RequestedBy: ana.ID}, 0)
	count(cp.NetworkRequestFilter{BlueprintID: "outro", Status: cp.RequestPending}, 1)

	// Muitos pedidos iguais ao mesmo tempo viram um.
	var together sync.WaitGroup
	for i := range 20 {
		together.Go(func() {
			if r, err := ask(fmt.Sprintf("nrq-junto-%d", i), "junto", "a.example", ana.ID); err != nil || r.Host != "a.example" {
				t.Errorf("pedir junto: %+v %v", r, err)
			}
		})
	}
	together.Wait()
	same := cp.NetworkRequestFilter{BlueprintID: "junto"}
	count(same, 1)
	if list, err := s.NetworkRequests(ctx, same); err != nil || s.DeleteNetworkRequest(ctx, list[0].ID, ana.ID) != nil {
		t.Fatalf("retirar: %+v %v", list, err)
	}

	// Só uma resposta vale, e a liberação entra com ela.
	grant := cp.NetworkGrant{BlueprintID: "bp", Host: "a.example", Reason: "preciso", RequestedBy: bia.ID, CreatedBy: "Ana", CreatedAt: at, ExpiresAt: at.Add(time.Hour)}
	yes := cp.NetworkDecision{Status: cp.RequestApproved, By: "Ana", At: at, Note: "ok", Grant: &grant}
	if got := must(s.DecideNetworkRequest(ctx, "nrq-1", yes)); got.Status != cp.RequestApproved || got.DecidedBy != "Ana" || got.Note != "ok" || !got.DecidedAt.Equal(at) {
		t.Fatalf("aprovado: %+v", got)
	}
	if _, err := s.DecideNetworkRequest(ctx, "nrq-1", cp.NetworkDecision{Status: cp.RequestRejected, At: at}); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("a segunda resposta: %v", err)
	}
	if _, err := s.DecideNetworkRequest(ctx, "nrq-nada", yes); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("o que não existe: %v", err)
	}
	if err := s.DeleteNetworkRequest(ctx, "nrq-1", bia.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("retirar um já respondido: %v", err)
	}
	if err := s.DeleteNetworkRequest(ctx, "nrq-2", ana.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("retirar o de outra pessoa: %v", err)
	}
	if err := s.DeleteNetworkRequest(ctx, "nrq-2", bia.ID); err != nil {
		t.Fatal(err)
	}
	testNetworkGrants(t, s, grant, at)
	testTeamNetwork(t, s, ana, bia, at)

	// O pedido vence, e o respondido fica: quem o apaga é o prazo da auditoria.
	must(ask("nrq-4", "bp", "c.example", bia.ID))
	if got, err := s.SweepNetworkRequests(ctx, at); err != nil || len(got) != 0 {
		t.Fatalf("cedo demais: %+v %v", got, err)
	}
	if got, err := s.SweepNetworkRequests(ctx, at.Add(time.Hour)); err != nil || len(got) != 1 || got[0].ID != "nrq-4" || got[0].Status != cp.RequestExpired {
		t.Fatalf("vencidos: %+v %v", got, err)
	}
	count(cp.NetworkRequestFilter{ID: "nrq-1"}, 1)
	count(cp.NetworkRequestFilter{ID: "nrq-1", Since: at.Add(time.Minute)}, 0) // guardado, e fora da tela
	count(cp.NetworkRequestFilter{ID: "nrq-1", Since: at}, 1)
	count(cp.NetworkRequestFilter{Status: cp.RequestExpired}, 1)
	// O de quem foi desativado não espera mais ninguém.
	must(ask("nrq-5", "bp", "d.example", bia.ID))
	if err := s.SetUserAccess(ctx, bia.ID, cp.RoleDev, true); err != nil {
		t.Fatal(err)
	}
	if got, err := s.SweepNetworkRequests(ctx, at); err != nil || len(got) != 0 {
		t.Fatalf("%+v %v", got, err)
	}
	count(cp.NetworkRequestFilter{Status: cp.RequestPending}, 0)

	// Apagar o blueprint leva os pedidos e as liberações dele.
	if err := s.CreateBlueprint(ctx, cp.Blueprint{ID: "bp-pedidos", Name: "p", CreatedBy: ana.ID}); err != nil {
		t.Fatal(err)
	}
	must(ask("nrq-6", "bp-pedidos", "e.example", ana.ID))
	grant.BlueprintID, grant.Host = "bp-pedidos", "e.example"
	must(s.DecideNetworkRequest(ctx, "nrq-6", yes))
	must(ask("nrq-7", "bp-pedidos", "f.example", ana.ID))
	if err := s.DeleteBlueprint(ctx, "bp-pedidos"); err != nil {
		t.Fatal(err)
	}
	count(cp.NetworkRequestFilter{BlueprintID: "bp-pedidos"}, 0)
	if g, err := s.NetworkGrants(ctx, cp.NetworkTarget{BlueprintID: "bp-pedidos"}); err != nil || len(g) != 0 {
		t.Fatalf("liberações do apagado: %+v %v", g, err)
	}
}

// testTeamNetwork: o pedido e a liberação de um time não se misturam com os de um blueprint,
// e quem sai do time leva os pedidos dele.
func testTeamNetwork(t *testing.T, s cp.Store, ana, bia cp.User, at time.Time) {
	t.Helper()
	ctx := context.Background()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"team-rede", "team-outro"} {
		check(s.CreateTeam(ctx, cp.Team{ID: id, Name: id}))
		check(s.AddMember(ctx, id, ana.ID, cp.TeamMember))
	}
	check(s.AddMember(ctx, "team-rede", bia.ID, cp.TeamMember))
	ask := func(id string, of cp.NetworkTarget, host, who string, internal bool) (cp.NetworkRequest, error) {
		return s.CreateNetworkRequest(ctx, cp.NetworkRequest{ID: id, BlueprintID: of.BlueprintID, TeamID: of.TeamID, Host: host, Internal: internal, Reason: "r", RequestedBy: who, CreatedAt: at, ExpiresAt: at.Add(time.Hour)}, 9)
	}
	team, other, blueprint := cp.NetworkTarget{TeamID: "team-rede"}, cp.NetworkTarget{TeamID: "team-outro"}, cp.NetworkTarget{BlueprintID: "bp-time"}
	for i, of := range []cp.NetworkTarget{team, other, blueprint} {
		if r, err := ask(fmt.Sprintf("nrq-t%d", i), of, "t.example", ana.ID, false); err != nil || r.Target() != of || r.ID != fmt.Sprintf("nrq-t%d", i) || r.Internal {
			t.Fatalf("um pedido por alvo: %+v %v", r, err)
		}
	}
	// O segundo a pedir recebe o que existe, que guarda que o nome é interno.
	for _, internal := range []bool{true, false} {
		if r, err := ask("nrq-de-novo", team, "t.example", bia.ID, internal); err != nil || r.ID != "nrq-t0" || !r.Internal {
			t.Fatalf("o mesmo pedido: %+v %v", r, err)
		}
	}
	// Quem já está no limite também completa o pedido que existe.
	if r, err := s.CreateNetworkRequest(ctx, cp.NetworkRequest{ID: "nrq-cheio", TeamID: other.TeamID, Host: "t.example", Internal: true, Reason: "r", RequestedBy: ana.ID, CreatedAt: at, ExpiresAt: at.Add(time.Hour)}, 1); err != nil || r.ID != "nrq-t1" || !r.Internal {
		t.Fatalf("no limite de pedidos: %+v %v", r, err)
	}
	if _, err := ask("nrq-fora", other, "x.example", bia.ID, false); !errors.Is(err, cp.ErrNotInTeam) {
		t.Fatalf("quem não é do time: %v", err)
	}
	ids := func(f cp.NetworkRequestFilter, want ...string) {
		t.Helper()
		list, err := s.NetworkRequests(ctx, f)
		var got []string
		for _, r := range list {
			got = append(got, r.ID)
		}
		slices.Sort(got)
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("%+v: %v %v, esperado %v", f, got, err, want)
		}
	}
	grant := func(id string, of cp.NetworkTarget) {
		t.Helper()
		g := cp.NetworkGrant{BlueprintID: of.BlueprintID, TeamID: of.TeamID, Host: "t.example", Reason: "r", RequestedBy: ana.ID, CreatedAt: at}
		_, err := s.DecideNetworkRequest(ctx, id, cp.NetworkDecision{Status: cp.RequestApproved, At: at, Grant: &g})
		check(err)
	}
	granted := func(of cp.NetworkTarget, want ...cp.NetworkTarget) {
		t.Helper()
		list, err := s.NetworkGrants(ctx, of)
		var got []cp.NetworkTarget
		for _, g := range list {
			if g.Host == "t.example" {
				got = append(got, g.Target())
			}
		}
		if err != nil || len(got) != len(want) || slices.ContainsFunc(want, func(w cp.NetworkTarget) bool { return !slices.Contains(got, w) }) {
			t.Fatalf("liberações de %+v: %+v %v", of, got, err)
		}
	}
	for i, of := range []cp.NetworkTarget{team, other, blueprint} {
		grant(fmt.Sprintf("nrq-t%d", i), of)
	}
	granted(team, team)
	granted(cp.NetworkTarget{BlueprintID: "bp-time", TeamID: "team-rede"}, team, blueprint)
	granted(cp.NetworkTarget{}, team, other, blueprint)
	for _, want := range []bool{true, false} {
		if first, err := s.NoticeNetworkGrant(ctx, team, "t.example"); err != nil || first != want {
			t.Fatalf("aviso do time: %v %v", first, err)
		}
	}
	// Aprovar de novo renova a mesma liberação.
	_, err := ask("nrq-renova", team, "t.example", ana.ID, false)
	check(err)
	grant("nrq-renova", team)
	granted(team, team)
	check(s.DeleteNetworkGrant(ctx, blueprint, "t.example"))
	granted(cp.NetworkTarget{}, team, other)

	// Mudar de papel não apaga nada; sair apaga os pedidos da pessoa naquele time, e só eles.
	_, err = ask("nrq-bia", team, "b.example", bia.ID, false)
	check(err)
	check(s.SetMemberRole(ctx, "team-rede", ana.ID, cp.TeamMaintainer))
	ids(cp.NetworkRequestFilter{TeamID: "team-rede"}, "nrq-bia", "nrq-renova", "nrq-t0")
	check(s.RemoveMember(ctx, "team-rede", ana.ID))
	ids(cp.NetworkRequestFilter{TeamID: "team-rede"}, "nrq-bia")
	ids(cp.NetworkRequestFilter{TeamID: "team-outro"}, "nrq-t1")
	granted(team, team)

	check(s.DeleteTeam(ctx, "team-rede"))
	ids(cp.NetworkRequestFilter{TeamID: "team-rede"})
	granted(cp.NetworkTarget{}, other)
	check(s.DeleteTeam(ctx, "team-outro"))
}

func testNetworkGrants(t *testing.T, s cp.Store, grant cp.NetworkGrant, at time.Time) {
	t.Helper()
	ctx := context.Background()
	list, err := s.NetworkGrants(ctx, cp.NetworkTarget{BlueprintID: "bp"})
	if err != nil || len(list) != 1 || !list[0].ExpiresAt.Equal(grant.ExpiresAt) || list[0].RequestedBy != grant.RequestedBy || list[0].CreatedBy != "Ana" || list[0].Noticed {
		t.Fatalf("liberação: %+v %v", list, err)
	}
	if other, err := s.NetworkGrants(ctx, cp.NetworkTarget{BlueprintID: "outro"}); err != nil || len(other) != 0 {
		t.Fatalf("de outro blueprint: %+v %v", other, err)
	}
	for _, want := range []bool{true, false} {
		if first, err := s.NoticeNetworkGrant(ctx, cp.NetworkTarget{BlueprintID: "bp"}, "a.example"); err != nil || first != want {
			t.Fatalf("aviso: %v %v", first, err)
		}
	}
	if over, err := s.SweepNetworkGrants(ctx, at); err != nil || len(over) != 0 {
		t.Fatalf("ainda vale: %+v %v", over, err)
	}
	if over, err := s.SweepNetworkGrants(ctx, grant.ExpiresAt); err != nil || len(over) != 1 || over[0].Host != "a.example" {
		t.Fatalf("vencidas: %+v %v", over, err)
	}

	// Sem prazo, ela fica até alguém encerrar, e pesa na conta de quem tem rede própria.
	forever := cp.NetworkRequest{ID: "nrq-sempre", BlueprintID: "bp", Host: "z.example", Reason: "r", RequestedBy: grant.RequestedBy, CreatedAt: at, ExpiresAt: at.Add(time.Hour)}
	if _, err := s.CreateNetworkRequest(ctx, forever, 9); err != nil {
		t.Fatal(err)
	}
	grant.Host, grant.ExpiresAt = "z.example", time.Time{}
	if _, err := s.DecideNetworkRequest(ctx, forever.ID, cp.NetworkDecision{Status: cp.RequestApproved, At: at, Grant: &grant}); err != nil {
		t.Fatal(err)
	}
	if over, err := s.SweepNetworkGrants(ctx, at.AddDate(50, 0, 0)); err != nil || len(over) != 0 {
		t.Fatalf("sem prazo: %+v %v", over, err)
	}
	if list, err := s.NetworkGrants(ctx, cp.NetworkTarget{}); err != nil || len(list) != 1 || !list[0].ExpiresAt.IsZero() {
		t.Fatalf("todas: %+v %v", list, err)
	}
	testCloseHost(t, s, at)
	if err := s.DeleteNetworkGrant(ctx, cp.NetworkTarget{BlueprintID: "bp"}, "z.example"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteNetworkGrant(ctx, cp.NetworkTarget{BlueprintID: "bp"}, "z.example"); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("encerrar de novo: %v", err)
	}
}

func testSandboxBlocks(t *testing.T, s cp.Store, owner string, at time.Time) {
	t.Helper()
	ctx := context.Background()
	for _, id := range []string{"sbx-rec-1", "sbx-rec-2"} {
		if err := s.CreateSandbox(ctx, cp.Sandbox{ID: id, OwnerID: owner, Blueprint: "bp-" + id, State: cp.StateRunning}, cp.Quota{}); err != nil {
			t.Fatal(err)
		}
	}
	record := func(blocks ...cp.SandboxBlock) {
		t.Helper()
		if err := s.RecordSandboxBlocks(ctx, blocks, at.Add(-time.Hour), 2); err != nil {
			t.Fatal(err)
		}
	}
	hosts := func(id string, want ...string) []cp.SandboxBlock {
		t.Helper()
		list, err := s.SandboxBlocks(ctx, id)
		var got []string
		for _, b := range list {
			got = append(got, b.Host)
		}
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("recusados de %s: %v %v, esperado %v", id, got, err, want)
		}
		return list
	}
	record(cp.SandboxBlock{SandboxID: "sbx-rec-1", Host: "a.example", Cause: "blueprint", Count: 2, LastAt: at},
		cp.SandboxBlock{SandboxID: "sbx-rec-2", Host: "a.example", Cause: "organization", Count: 1, LastAt: at},
		cp.SandboxBlock{SandboxID: "sbx-apagada", Host: "a.example", Cause: "organization", Count: 1, LastAt: at})
	record(cp.SandboxBlock{SandboxID: "sbx-rec-1", Host: "a.example", Cause: "organization", Count: 1, LastAt: at.Add(time.Minute)})
	record(cp.SandboxBlock{SandboxID: "sbx-rec-1", Host: "a.example", Cause: "limit", Count: 1, LastAt: at.Add(-time.Minute)})
	if b := hosts("sbx-rec-1", "a.example")[0]; b.Count != 4 || b.Cause != "organization" || !b.LastAt.Equal(at.Add(time.Minute)) {
		t.Fatalf("vale a causa mais recente: %+v", b)
	}
	if got, err := s.BlockedBlueprints(ctx); err != nil || !slices.Equal(got["a.example"], []string{"bp-sbx-rec-1", "bp-sbx-rec-2"}) {
		t.Fatalf("por blueprint: %v %v", got, err)
	}
	// Ficam as mais recentes de cada sandbox, sem mexer nas da outra.
	record(cp.SandboxBlock{SandboxID: "sbx-rec-1", Host: "b.example", Cause: "blueprint", Count: 1, LastAt: at.Add(2 * time.Minute)},
		cp.SandboxBlock{SandboxID: "sbx-rec-1", Host: "c.example", Cause: "blueprint", Count: 1, LastAt: at.Add(3 * time.Minute)},
		cp.SandboxBlock{SandboxID: "sbx-rec-1", Host: "velho.example", Cause: "blueprint", Count: 1, LastAt: at.Add(-2 * time.Hour)})
	hosts("sbx-rec-1", "c.example", "b.example")
	hosts("sbx-rec-2", "a.example")
	if err := s.RecordSandboxBlocks(ctx, nil, at.Add(time.Hour), 2); err != nil {
		t.Fatal(err)
	}
	hosts("sbx-rec-2")
}

// testCloseHost: fechar para a organização encerra as liberações do destino, e só elas.
func testCloseHost(t *testing.T, s cp.Store, at time.Time) {
	t.Helper()
	ctx := context.Background()
	if ended, err := s.CloseNetworkHost(ctx, "z.example", nil); !errors.Is(err, cp.ErrNotFound) || len(ended) != 0 {
		t.Fatalf("sem regra não há o que fechar: %+v %v", ended, err)
	}
	ana, err := s.UpsertUser(ctx, cp.User{Subject: "a", Email: "ana@x.com", Name: "Ana"})
	if err != nil {
		t.Fatal(err)
	}
	for _, host := range []string{"api.fechado.example", "aberto.example"} {
		q := cp.NetworkRequest{ID: "nrq-" + host, BlueprintID: "bp", Host: host, Reason: "r", RequestedBy: ana.ID, CreatedAt: at, ExpiresAt: at.Add(time.Hour)}
		if _, err := s.CreateNetworkRequest(ctx, q, 9); err != nil {
			t.Fatal(err)
		}
		g := cp.NetworkGrant{BlueprintID: "bp", Host: host, Reason: "r", RequestedBy: ana.ID, CreatedAt: at}
		if _, err := s.DecideNetworkRequest(ctx, q.ID, cp.NetworkDecision{Status: cp.RequestApproved, At: at, Grant: &g}); err != nil {
			t.Fatal(err)
		}
	}
	rule := cp.NetworkRule{Host: ".fechado.example", CreatedBy: "Ana", CreatedAt: at}
	if ended, err := s.CloseNetworkHost(ctx, rule.Host, &rule); err != nil || len(ended) != 1 || ended[0].Host != "api.fechado.example" {
		t.Fatalf("fechar com regra: %+v %v", ended, err)
	}
	if rules, err := s.ListNetworkRules(ctx); err != nil || len(rules) != 1 || rules[0].Allowed {
		t.Fatalf("a regra fica: %+v %v", rules, err)
	}
	if ended, err := s.CloseNetworkHost(ctx, rule.Host, nil); err != nil || len(ended) != 0 {
		t.Fatalf("apagar a regra: %+v %v", ended, err)
	}
	if rules, err := s.ListNetworkRules(ctx); err != nil || len(rules) != 0 {
		t.Fatalf("a regra some: %+v %v", rules, err)
	}
	if err := s.DeleteNetworkGrant(ctx, cp.NetworkTarget{BlueprintID: "bp"}, "aberto.example"); err != nil {
		t.Fatalf("a de outro destino continua: %v", err)
	}
}

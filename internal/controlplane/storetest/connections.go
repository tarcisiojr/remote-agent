package storetest

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
)

// account é uma conta da pessoa num servidor de código.
func account(id, ownerID, base string) cp.Connection {
	return cp.Connection{ID: id, OwnerID: ownerID, Provider: cp.ProviderGitLab, Name: "Conta " + id, BaseURL: base, Username: "ana", Repositories: cp.AllRepos}
}

func testConnections(t *testing.T, s cp.Store) {
	ana, _ := s.UpsertUser(ctx, cp.User{Subject: "ana", Email: "ana@x.com", Name: "Ana"})
	bia, _ := s.UpsertUser(ctx, cp.User{Subject: "bia", Email: "bia@x.com", Name: "Bia"})
	const lab, hub = "https://gitlab.com", "https://github.com"
	// defaults são as contas padrão da pessoa, por nome.
	defaults := func(ownerID string) string {
		t.Helper()
		list, err := s.ListConnections(ctx, ownerID)
		if err != nil {
			t.Fatal(err)
		}
		out := []string{}
		for _, c := range list {
			if c.Default {
				out = append(out, c.ID)
			}
		}
		return strings.Join(out, ",")
	}
	get := func(id string) cp.Connection {
		t.Helper()
		c, err := s.GetConnection(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	if list, err := s.ListConnections(ctx, ana.ID); err != nil || list == nil || len(list) != 0 {
		t.Fatalf("sem contas: %+v %v", list, err)
	}
	first := account("a", ana.ID, lab)
	first.Scopes = []string{"acme", "acme/web"}
	for _, c := range []cp.Connection{first, account("b", ana.ID, lab), account("c", ana.ID, hub), account("d", bia.ID, lab)} {
		if err := s.CreateConnection(ctx, c, 3); err != nil {
			t.Fatal(err)
		}
	}
	got := get("a")
	if !got.Default || got.OwnerID != ana.ID || got.BaseURL != lab || got.Username != "ana" || !slices.Equal(got.Scopes, first.Scopes) || !got.Repositories.All || got.CreatedAt.IsZero() || got.UpdatedAt.IsZero() {
		t.Fatalf("conta: %+v", got)
	}
	if b := get("b"); b.Default || b.Scopes == nil {
		t.Fatalf("segunda conta: %+v", b)
	}
	if defaults(ana.ID) != "a,c" || defaults(bia.ID) != "d" {
		t.Fatalf("a primeira de cada servidor é a padrão: %s %s", defaults(ana.ID), defaults(bia.ID))
	}
	full, taken := account("e", ana.ID, lab), account("e", ana.ID, lab)
	taken.Name = "CONTA A"
	for name, err := range map[string]error{
		"limite":        s.CreateConnection(ctx, full, 3),
		"nome repetido": s.CreateConnection(ctx, taken, 0),
		"id repetido":   s.CreateConnection(ctx, account("a", bia.ID, hub), 0),
	} {
		if !errors.Is(err, cp.ErrConflict) {
			t.Errorf("%s: %v", name, err)
		}
	}

	// Uma padrão nova tira o lugar da anterior, só no servidor dela.
	old := get("b")
	next := old
	next.Default, next.Name = true, "Pessoal"
	if err := s.UpdateConnection(ctx, old, next); err != nil {
		t.Fatal(err)
	}
	if defaults(ana.ID) != "c,b" || defaults(bia.ID) != "d" || get("b").Name != "Pessoal" {
		t.Fatalf("padrões: %s", defaults(ana.ID))
	}
	if err := s.UpdateConnection(ctx, old, next); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("a conta mudou desde a leitura: %v", err)
	}
	// A lista de repositórios vai e volta; vazia, não vira "todos".
	for _, rule := range []cp.RepoRule{{Only: []string{"gitlab.com/acme"}}, {Only: []string{}}, cp.AllRepos} {
		old := get("b")
		next := old
		next.Repositories = rule
		if err := s.UpdateConnection(ctx, old, next); err != nil || !get("b").Repositories.Equal(rule) {
			t.Errorf("repositórios %+v: %+v %v", rule, get("b").Repositories, err)
		}
	}
	old = get("b")
	next = old
	next.Name = "conta a"
	if err := s.UpdateConnection(ctx, old, next); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("nome de outra conta: %v", err)
	}
	// Ao mudar de servidor, não toma o lugar da padrão que já há lá.
	next = old
	next.BaseURL = hub
	if err := s.UpdateConnection(ctx, old, next); err != nil || defaults(ana.ID) != "c" {
		t.Errorf("mudança de servidor: %v %s", err, defaults(ana.ID))
	}
	missing := account("x", ana.ID, lab)
	if err := s.UpdateConnection(ctx, missing, missing); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("alterar a que não existe: %v", err)
	}
	if err := s.DeleteConnection(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetConnection(ctx, "a"); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("apagada: %v", err)
	}
	if err := s.DeleteConnection(ctx, "a"); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("apagar de novo: %v", err)
	}

	// Criadas ao mesmo tempo, nem passam do limite nem ficam com duas padrões.
	errs := make([]error, 6)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Go(func() {
			c := account(fmt.Sprintf("n%d", i), bia.ID, hub)
			c.Default = true
			errs[i] = s.CreateConnection(ctx, c, 4)
		})
	}
	wg.Wait()
	list, _ := s.ListConnections(ctx, bia.ID)
	if n := strings.Count(defaults(bia.ID), "n"); len(list) != 4 || n != 1 {
		t.Errorf("%d contas, %d padrões no servidor: %v", len(list), n, errors.Join(errs...))
	}

	if pending, err := s.PendingImports(ctx); err != nil || len(pending) != 0 {
		t.Errorf("quem chega agora não tem o que importar: %v %v", pending, err)
	}
	if err := s.FinishImport(ctx, ana.ID); err != nil {
		t.Errorf("terminar de novo: %v", err)
	}
	if err := s.FinishImport(ctx, "ninguém"); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("pessoa que não existe: %v", err)
	}
}

func testTeamConnections(t *testing.T, s cp.Store) {
	const lab, hub = "https://gitlab.com", "https://github.com"
	ana, _ := s.UpsertUser(ctx, cp.User{Subject: "ana", Email: "ana@x.com", Name: "Ana"})
	if err := errors.Join(s.CreateTeam(ctx, cp.Team{ID: "leitura", Name: "Leitura", Policy: cp.Unrestricted}), s.AddMember(ctx, "leitura", ana.ID, cp.TeamMember)); err != nil {
		t.Fatal(err)
	}
	robot := func(id, team, base string) cp.Connection {
		c := account(id, "", base)
		c.TeamID, c.CreatedBy, c.Username = team, ana.ID, "Acme-Bot"
		return c
	}
	err := errors.Join(
		s.CreateTeam(ctx, cp.Team{ID: "web", Name: "Web", Policy: cp.Unrestricted}), s.CreateTeam(ctx, cp.Team{ID: "dados", Name: "Dados", Policy: cp.Unrestricted}),
		s.CreateConnection(ctx, account("minha", ana.ID, lab), 0),
		s.CreateConnection(ctx, robot("a", "web", lab), 3), s.CreateConnection(ctx, robot("b", "web", lab), 3), s.CreateConnection(ctx, robot("c", "web", hub), 3),
		s.CreateConnection(ctx, robot("d", "dados", lab), 3),
	)
	if err != nil {
		t.Fatal(err)
	}
	// ids são as contas do time, por nome; as padrões com um asterisco.
	ids := func(team string) string {
		t.Helper()
		list, err := s.TeamConnections(ctx, team)
		if err != nil || list == nil {
			t.Fatalf("%v %v", list, err)
		}
		out := []string{}
		for _, c := range list {
			mark := ""
			if c.Default {
				mark = "*"
			}
			out = append(out, c.ID+mark)
		}
		return strings.Join(out, " ")
	}
	if ids("web") != "a* b c*" || ids("dados") != "d*" || ids("outro") != "" {
		t.Errorf("contas: %q %q %q", ids("web"), ids("dados"), ids("outro"))
	}
	got, err := s.GetConnection(ctx, "a")
	if err != nil || got.TeamID != "web" || got.OwnerID != "" || got.CreatedBy != ana.ID {
		t.Errorf("%+v %v", got, err)
	}
	if list, err := s.ListConnections(ctx, ana.ID); err != nil || len(list) != 1 || list[0].ID != "minha" || list[0].TeamID != "" || !list[0].Default {
		t.Errorf("a pessoal não se mistura: %+v %v", list, err)
	}
	taken := robot("e", "web", lab)
	taken.Name = "CONTA A"
	for name, c := range map[string]struct{ got, want error }{
		"limite do time":      {s.CreateConnection(ctx, robot("e", "web", lab), 3), cp.ErrConflict},
		"nome repetido":       {s.CreateConnection(ctx, taken, 0), cp.ErrConflict},
		"time que não existe": {s.CreateConnection(ctx, robot("e", "outro", lab), 3), cp.ErrNotFound},
	} {
		if !errors.Is(c.got, c.want) {
			t.Errorf("%s: %v", name, c.got)
		}
	}
	old, err := s.GetConnection(ctx, "b")
	next := old
	next.Default = true
	if err := errors.Join(err, s.UpdateConnection(ctx, old, next)); err != nil || ids("web") != "a b* c*" || ids("dados") != "d*" {
		t.Errorf("a padrão nova: %q %q %v", ids("web"), ids("dados"), err)
	}
	for username, want := range map[string]bool{"ANA": true, "acme-bot": false} {
		if found, err := s.PersonalConnectionExists(ctx, lab, username); err != nil || found != want {
			t.Errorf("%s como pessoal: %v %v", username, found, err)
		}
	}
	if found, err := s.PersonalConnectionExists(ctx, hub, "ana"); err != nil || found {
		t.Errorf("em outro servidor: %v %v", found, err)
	}

	// Criadas ao mesmo tempo, não passam do limite.
	var wg sync.WaitGroup
	for i := range 6 {
		wg.Go(func() { _ = s.CreateConnection(ctx, robot(fmt.Sprintf("n%d", i), "dados", hub), 4) })
	}
	wg.Wait()
	if list, err := s.TeamConnections(ctx, "dados"); err != nil || len(list) != 4 {
		t.Errorf("%d contas: %v", len(list), err)
	}
	if err := s.DeleteTeam(ctx, "web"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetConnection(ctx, "a"); !errors.Is(err, cp.ErrNotFound) || ids("dados") == "" {
		t.Errorf("a conta sai com o time: %v", err)
	}
	base := cp.RepoBase{Volume: "v", OwnerID: ana.ID, Repo: "g/p", BlueprintID: "x", CreatedAt: time.Now(), UsedAt: time.Now(), TeamConnectionID: "d"}
	if err := s.SaveRepoBase(ctx, base); err != nil {
		t.Fatal(err)
	}
	if list, err := s.ListRepoBases(ctx); err != nil || len(list) != 1 || list[0].TeamConnectionID != "d" {
		t.Errorf("cópia do repositório: %+v %v", list, err)
	}

	// O que a conta de um time leu continua dele, com que conta a sandbox estiver.
	err = errors.Join(
		s.CreateConnection(ctx, cp.Connection{ID: "leitor", TeamID: "leitura", Provider: cp.ProviderGitLab, Name: "Leitor", BaseURL: lab, Username: "bot", Repositories: cp.AllRepos}, 0),
		s.CreateSandbox(ctx, cp.Sandbox{ID: "sbx-lida", OwnerID: ana.ID, Blueprint: "linux", State: cp.StateRunning}, cp.Quota{}),
		s.CreateSandbox(ctx, cp.Sandbox{ID: "sbx-duas", OwnerID: ana.ID, Blueprint: "linux", State: cp.StateRunning, OriginTeam: "x", AccountTeam: "x"}, cp.Quota{}),
		s.SetSandboxConnection(ctx, "sbx-lida", "", "leitor"),
		s.SetSandboxConnection(ctx, "sbx-lida", "leitor", "pessoal-qualquer"),
		s.SetSandboxConnection(ctx, "sbx-duas", "", "leitor"),
		s.CreateBlueprint(ctx, cp.Blueprint{ID: "bp-lido", CreatedBy: ana.ID, TeamID: "leitura", OriginTeam: "leitura", AccountTeam: "leitura", Private: true, Source: cp.BlueprintSnapshot}),
		s.CreateBlueprint(ctx, cp.Blueprint{ID: "bp-dela", CreatedBy: ana.ID, TeamID: "leitura", OriginTeam: "leitura", Private: true, Source: cp.BlueprintSnapshot}),
	)
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{"sbx-lida": "leitura", "sbx-duas": cp.ManyTeams} {
		if sb, err := s.GetSandbox(ctx, id); err != nil || sb.AccountTeam != want || sb.OriginTeam != want {
			t.Errorf("%s: %+v %v", id, sb, err)
		}
	}
	// Quem sai leva o blueprint que é dela, e deixa o que a conta do time leu.
	if err := s.RemoveMember(ctx, "leitura", ana.ID); err != nil {
		t.Fatal(err)
	}
	saved, err := s.ListBlueprints(ctx)
	if err != nil {
		t.Fatal(err)
	}
	teams := map[string]string{}
	for _, b := range saved {
		teams[b.ID] = b.TeamID + "/" + b.AccountTeam
	}
	if teams["bp-lido"] != "leitura/leitura" || teams["bp-dela"] != "/" {
		t.Errorf("blueprints de quem saiu: %v", teams)
	}
}

// testFollowTeamAccount: a sandbox da tarefa que passa à conta de um time leva a
// origem do conteúdo; a reserva, em que o time dono do conteúdo mudaria, fica.
func testFollowTeamAccount(t *testing.T, s cp.Store) {
	const repo = "https://gitlab.com/acme/api"
	ana, _ := s.UpsertUser(ctx, cp.User{Subject: "ana", Email: "ana@x.com", Name: "Ana"})
	robot := func(id, team string) cp.Connection {
		return cp.Connection{ID: id, TeamID: team, Provider: cp.ProviderGitLab, Name: id, BaseURL: "https://gitlab.com", Username: id, Repositories: cp.AllRepos}
	}
	sandbox := func(id, pool, team string) cp.Sandbox {
		return cp.Sandbox{ID: id, OwnerID: ana.ID, Blueprint: "linux", RepoURL: repo, State: cp.StateRunning, ConnectionID: "con-1", Pool: pool, OriginTeam: team, AccountTeam: team}
	}
	err := errors.Join(
		s.CreateTeam(ctx, cp.Team{ID: "web", Name: "Web"}), s.CreateTeam(ctx, cp.Team{ID: "dados", Name: "Dados"}),
		s.CreateConnection(ctx, robot("bot", "web"), 0), s.CreateConnection(ctx, robot("bot-dados", "dados"), 0),
		s.CreateTrigger(ctx, cp.Trigger{ID: "trg", Provider: cp.ProviderGitLab, OwnerID: ana.ID, Blueprint: "linux", RepoURL: repo, ConnectionID: "con-1"}),
		s.CreateSandbox(ctx, sandbox("tarefa", "", ""), cp.Quota{}),
		s.CreateSandbox(ctx, sandbox("de-outro", "", "dados"), cp.Quota{}),
		s.CreateSandbox(ctx, sandbox("reserva", "trg", ""), cp.Quota{}),
		s.CreateSandbox(ctx, sandbox("reserva-lida", "trg", "web"), cp.Quota{}),
	)
	for _, id := range []string{"tarefa", "de-outro"} {
		err = errors.Join(err,
			s.CreateTask(ctx, cp.Task{ID: "t-" + id, TriggerID: "trg", OwnerID: ana.ID, Branch: id, State: cp.TaskRunning, RequestedBy: "bia"}),
			s.UpdateTask(ctx, "t-"+id, id, "", cp.TaskRunning, ""))
	}
	if err != nil {
		t.Fatal(err)
	}
	check := func(when string, want map[string]string) {
		t.Helper()
		for id, w := range want {
			sb, err := s.GetSandbox(ctx, id)
			if got := sb.ConnectionID + " " + sb.AccountTeam + " " + sb.OriginTeam; err != nil || got != w {
				t.Errorf("%s, %s: %q, esperado %q (%v)", when, id, got, w, err)
			}
		}
	}
	if err := s.SetTriggerConnection(ctx, "trg", "con-1", "bot"); err != nil {
		t.Fatal(err)
	}
	check("para o robô", map[string]string{"tarefa": "bot web web", "de-outro": "bot * *", "reserva": "con-1  ", "reserva-lida": "con-1 web web"})
	if err := errors.Join(s.SetTriggerConnection(ctx, "trg", "bot", "con-1"), s.SetTriggerConnection(ctx, "trg", "con-1", "con-2")); err != nil {
		t.Fatal(err)
	}
	check("de volta à pessoal", map[string]string{"tarefa": "con-2 web web", "reserva": "con-2  ", "reserva-lida": "con-1 web web"})

	// Quem acionou por último.
	if by, err := s.TaskRequester(ctx, "t-tarefa"); err != nil || by != "bia" {
		t.Errorf("quem abriu: %q %v", by, err)
	}
	if err := s.SetTaskAsk(ctx, "t-tarefa", cp.TaskAsk{By: "caio"}); err != nil {
		t.Fatal(err)
	}
	if by, err := s.TaskRequester(ctx, "t-tarefa"); err != nil || by != "caio" {
		t.Errorf("quem comentou depois: %q %v", by, err)
	}
	if task, err := s.FindTaskByBranch(ctx, "trg", "tarefa"); err != nil || task.RequestedBy != "caio" {
		t.Errorf("na tarefa: %+v %v", task, err)
	}
	if _, err := s.TaskRequester(ctx, "x"); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("tarefa que não há: %v", err)
	}
	if err := s.SetTaskAsk(ctx, "x", cp.TaskAsk{By: "bia"}); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("tarefa que não há: %v", err)
	}
}

func testBoundConnections(t *testing.T, s cp.Store) {
	const repo = "https://gitlab.com/acme/api"
	ana, _ := s.UpsertUser(ctx, cp.User{Subject: "ana", Email: "ana@x.com", Name: "Ana"})
	sandbox := func(id, conn, pool, repoURL string) cp.Sandbox {
		return cp.Sandbox{ID: id, OwnerID: ana.ID, Blueprint: "linux", RepoURL: repoURL, State: cp.StateRunning, ConnectionID: conn, Pool: pool}
	}
	schedule := cp.Trigger{ID: "sch", Provider: cp.ProviderSchedule, OwnerID: ana.ID, Blueprint: "linux", RepoURL: repo, ConnectionID: "con-1", Cron: "0 9 * * *", TimeZone: "UTC"}
	err := errors.Join(
		s.CreateTrigger(ctx, cp.Trigger{ID: "trg", Provider: cp.ProviderGitLab, OwnerID: ana.ID, Blueprint: "linux", RepoURL: repo, ConnectionID: "con-1"}),
		s.CreateTrigger(ctx, schedule),
		s.CreateSandbox(ctx, sandbox("tarefa", "con-1", "", repo), cp.Quota{}),
		s.CreateSandbox(ctx, sandbox("trocada", "con-9", "", repo), cp.Quota{}),
		s.CreateSandbox(ctx, sandbox("outro-repo", "con-1", "", repo+"-2"), cp.Quota{}),
		s.CreateSandbox(ctx, sandbox("reserva", "con-1", "trg", repo), cp.Quota{}),
		s.CreateSandbox(ctx, sandbox("reserva-antiga", "", "trg", repo), cp.Quota{}),
		s.CreateSandbox(ctx, sandbox("solta", "con-1", "", repo), cp.Quota{}),
		s.CreateSandbox(ctx, sandbox("execucao", "con-1", "", repo), cp.Quota{}),
	)
	for id, trigger := range map[string]string{"tarefa": "trg", "trocada": "trg", "outro-repo": "trg", "execucao": "sch"} {
		err = errors.Join(err,
			s.CreateTask(ctx, cp.Task{ID: "t-" + id, TriggerID: trigger, OwnerID: ana.ID, Branch: id, State: cp.TaskRunning}),
			s.UpdateTask(ctx, "t-"+id, id, "", cp.TaskRunning, ""))
	}
	if err != nil {
		t.Fatal(err)
	}
	check := func(want map[string]string) {
		t.Helper()
		for id, conn := range want {
			if sb, err := s.GetSandbox(ctx, id); err != nil || sb.ConnectionID != conn {
				t.Errorf("%s com %q, esperado %q (%v)", id, sb.ConnectionID, conn, err)
			}
		}
	}
	before := map[string]time.Time{}
	for _, id := range []string{"tarefa", "reserva", "solta", "execucao"} {
		sb, _ := s.GetSandbox(ctx, id)
		before[id] = sb.UpdatedAt
	}
	time.Sleep(2 * time.Millisecond)
	if err := s.SetTriggerConnection(ctx, "trg", "con-1", "con-2"); err != nil {
		t.Fatal(err)
	}
	if tr, _ := s.GetTrigger(ctx, "trg"); tr.ConnectionID != "con-2" {
		t.Errorf("gatilho: %+v", tr)
	}
	check(map[string]string{"tarefa": "con-2", "reserva": "con-2", "reserva-antiga": "", "trocada": "con-9", "outro-repo": "con-1", "solta": "con-1", "execucao": "con-1"})

	next := schedule
	next.ConnectionID = "con-3"
	if err := s.UpdateSchedule(ctx, schedule, next); err != nil {
		t.Fatal(err)
	}
	if tr, _ := s.GetTrigger(ctx, "sch"); tr.ConnectionID != "con-3" {
		t.Errorf("agendamento: %+v", tr)
	}
	check(map[string]string{"execucao": "con-3", "tarefa": "con-2"})
	if err := s.UpdateSchedule(ctx, schedule, next); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("a conta do agendamento já era outra: %v", err)
	}

	if err := s.SetSandboxConnection(ctx, "solta", "con-1", "con-4"); err != nil {
		t.Fatal(err)
	}
	check(map[string]string{"solta": "con-4"})
	// Trocar a conta não é atividade: adiaria a suspensão e a limpeza.
	for id, at := range before {
		if sb, err := s.GetSandbox(ctx, id); err != nil || !sb.UpdatedAt.Equal(at) {
			t.Errorf("%s: UpdatedAt foi de %v a %v (%v)", id, at, sb.UpdatedAt, err)
		}
	}

	// O gatilho que ainda não tinha conta leva as sandboxes das tarefas, mas não
	// as reservas.
	err = errors.Join(
		s.CreateTrigger(ctx, cp.Trigger{ID: "novo", Provider: cp.ProviderGitLab, OwnerID: ana.ID, Blueprint: "linux", RepoURL: repo}),
		s.CreateSandbox(ctx, sandbox("reserva-sem-conta", "", "novo", repo), cp.Quota{}),
		s.CreateSandbox(ctx, sandbox("tarefa-sem-conta", "", "", repo), cp.Quota{}),
		s.CreateTask(ctx, cp.Task{ID: "t-novo", TriggerID: "novo", OwnerID: ana.ID, Branch: "novo", State: cp.TaskRunning}),
		s.UpdateTask(ctx, "t-novo", "tarefa-sem-conta", "", cp.TaskRunning, ""),
		s.SetTriggerConnection(ctx, "novo", "", "con-1"),
	)
	if err != nil {
		t.Fatal(err)
	}
	check(map[string]string{"reserva-sem-conta": "", "tarefa-sem-conta": "con-1"})
	for name, c := range map[string]struct{ got, want error }{
		"sandbox que mudou":      {s.SetSandboxConnection(ctx, "solta", "con-1", "con-5"), cp.ErrConflict},
		"sandbox que não há":     {s.SetSandboxConnection(ctx, "x", "", "con-5"), cp.ErrNotFound},
		"gatilho que mudou":      {s.SetTriggerConnection(ctx, "trg", "con-1", "con-5"), cp.ErrConflict},
		"gatilho que não existe": {s.SetTriggerConnection(ctx, "x", "", "con-5"), cp.ErrNotFound},
	} {
		if !errors.Is(c.got, c.want) {
			t.Errorf("%s: %v", name, c.got)
		}
	}
}

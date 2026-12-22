package automation_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/automation"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/storetest"
)

// tokens tem o token de toda conta.
type tokens struct{}

func (tokens) ConnectionToken(_ context.Context, c cp.Connection) (string, error) {
	return "tok-" + c.ID, nil
}

// withAccounts monta a automação com a escolha de contas de verdade: a Ana tem
// con-1 (padrão) e con-2 no gitlab.com, e con-hub no github.com.
func withAccounts(t *testing.T) (cptest.AutoEnv, *storetest.Faulty) {
	t.Helper()
	a := cptest.SetupAuto(t, cptest.Accounts{})
	db := storetest.NewFaulty(a.Store)
	a.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}, MaxPerUser: 9, SCM: cptest.SCM(a.Commenter)}, db, a.Prov, cptest.LiveAll{Store: a.Store}, nil)
	a.BuildAuto(db, cp.NewAccounts(db, tokens{}, cptest.SCM(a.Commenter)))
	for _, c := range []cp.Connection{
		{ID: "con-1", Provider: cp.ProviderGitLab, BaseURL: "https://gitlab.com"},
		{ID: "con-2", Provider: cp.ProviderGitLab, BaseURL: "https://gitlab.com"},
		{ID: "con-hub", Provider: cp.ProviderGitHub, BaseURL: "https://github.com"},
	} {
		c.OwnerID, c.Name, c.Username, c.Repositories = a.Ana.ID, c.ID, "ana", cp.AllRepos
		if err := a.Store.CreateConnection(context.Background(), c, 0); err != nil {
			t.Fatal(err)
		}
	}
	return a, db
}

func reasonOf(err error) string {
	var missing *cp.AccountMissingError
	if errors.As(err, &missing) {
		return missing.Reason
	}
	return ""
}

func TestSoODonoTrocaAContaDoGatilho(t *testing.T) {
	a, db := withAccounts(t)
	ctx := context.Background()
	// Mesmo com os maintainers editando, a conta é de quem a conectou.
	if err := a.Store.SetOrganization(ctx, cp.Organization{Name: "Acme", Policy: cp.TeamPolicy{MaintainersEdit: true}}); err != nil {
		t.Fatal(err)
	}
	a.Team(t, "web", map[*cp.User]cp.TeamRole{&a.Ana: cp.TeamMember, &a.Bia: cp.TeamMaintainer})
	tr, _, err := a.Auto.CreateTrigger(ctx, a.Ana, automation.CreateTriggerRequest{RepoURL: "https://gitlab.com/grupo/api.git", Blueprint: "linux-claude", TeamID: "web"})
	if err != nil || tr.ConnectionID != "con-1" {
		t.Fatalf("%+v %v", tr, err)
	}
	if _, err := a.Auto.UpdateTrigger(ctx, a.Bia, tr.ID, automation.TriggerPatch{Instructions: new("x")}); err != nil {
		t.Fatalf("a maintainer edita o resto: %v", err)
	}
	for name, c := range map[string]struct {
		user cp.User
		id   string
		ok   func(error) bool
	}{
		"maintainer":        {a.Bia, "con-2", func(err error) bool { return errors.Is(err, cp.ErrNotFound) }},
		"vazia":             {a.Ana, "", func(err error) bool { return errors.Is(err, cp.ErrInvalidInput) }},
		"de outro servidor": {a.Ana, "con-hub", func(err error) bool { return reasonOf(err) == cp.AccountGone }},
		"que não existe":    {a.Ana, "con-x", func(err error) bool { return reasonOf(err) == cp.AccountGone }},
	} {
		if _, err := a.Auto.UpdateTrigger(ctx, c.user, tr.ID, automation.TriggerPatch{ConnectionID: &c.id}); !c.ok(err) {
			t.Errorf("%s: %v", name, err)
		}
	}
	db.Fail("SetTriggerConnection")
	if _, err := a.Auto.UpdateTrigger(ctx, a.Ana, tr.ID, automation.TriggerPatch{ConnectionID: new("con-2")}); !errors.Is(err, storetest.ErrInjected) {
		t.Errorf("banco fora do ar: %v", err)
	}
	db.Fail()
	if got, err := a.Auto.UpdateTrigger(ctx, a.Ana, tr.ID, automation.TriggerPatch{ConnectionID: new("con-2")}); err != nil || got.ConnectionID != "con-2" {
		t.Fatalf("a dona: %+v %v", got, err)
	}
	audit, _ := a.Store.PageAudit(ctx, cp.PageQuery{Limit: 1})
	if audit[0].Action != "trigger.connection" || audit[0].Target != tr.ID || audit[0].Actor != "Ana" {
		t.Errorf("auditoria: %+v", audit)
	}
	// O servidor que manda os eventos é o da conta.
	other, _, err := a.Auto.CreateTrigger(ctx, a.Ana, automation.CreateTriggerRequest{RepoURL: "https://github.com/grupo/api", Blueprint: "linux-claude"})
	if err != nil || other.Provider != cp.ProviderGitHub || other.ConnectionID != "con-hub" {
		t.Errorf("%+v %v", other, err)
	}
	if _, _, err := a.Auto.CreateTrigger(ctx, a.Ana, automation.CreateTriggerRequest{RepoURL: "https://github.com/grupo/api", Blueprint: "linux-claude", ConnectionID: "con-1"}); reasonOf(err) != cp.AccountGone {
		t.Errorf("conta de outro servidor: %v", err)
	}
}

func TestContaDoAgendamento(t *testing.T) {
	a, _ := withAccounts(t)
	ctx := context.Background()
	if err := a.Store.SetOrganization(ctx, cp.Organization{Name: "Acme", Policy: cp.TeamPolicy{MaintainersEdit: true}}); err != nil {
		t.Fatal(err)
	}
	a.Team(t, "web", map[*cp.User]cp.TeamRole{&a.Ana: cp.TeamMember, &a.Bia: cp.TeamMaintainer})
	req := cptest.ScheduleRequest()
	req.TeamID, req.ConnectionID = "web", "con-2"
	s, err := a.Auto.CreateSchedule(ctx, a.Ana, req)
	if err != nil || s.ConnectionID != "con-2" {
		t.Fatalf("%+v %v", s, err)
	}
	update := func(user cp.User, conn, repo string) (string, error) {
		next := req
		next.ConnectionID, next.RepoURL = conn, repo
		got, err := a.Auto.UpdateSchedule(ctx, user, s.ID, next)
		return got.ConnectionID, err
	}
	const github = "https://github.com/grupo/api"
	if _, err := update(a.Bia, "con-1", req.RepoURL); !errors.Is(err, cp.ErrNotFound) && !errors.Is(err, cp.ErrForbidden) {
		t.Errorf("a maintainer trocou a conta: %v", err)
	}
	for _, c := range []struct {
		name       string
		user       cp.User
		conn, repo string
		want       string
	}{
		{"a maintainer edita sem mexer na conta", a.Bia, "", req.RepoURL, "con-2"},
		{"sem dizer, fica a atual", a.Ana, "", req.RepoURL, "con-2"},
		{"outra", a.Ana, "con-1", req.RepoURL, "con-1"},
		{"repositório novo", a.Ana, "", github, "con-hub"},
	} {
		if got, err := update(c.user, c.conn, c.repo); err != nil || got != c.want {
			t.Errorf("%s: %q %v", c.name, got, err)
		}
	}
	if _, err := update(a.Ana, "con-1", github); reasonOf(err) != cp.AccountGone {
		t.Errorf("conta de outro servidor: %v", err)
	}
	// Com a conta apagada, ainda dá para pausar.
	if err := a.Store.DeleteConnection(ctx, "con-hub"); err != nil {
		t.Fatal(err)
	}
	if got, err := update(a.Ana, "", github); err != nil || got != "con-hub" {
		t.Errorf("editar com a conta apagada: %q %v", got, err)
	}
}

// A reserva já está clonada com uma conta: trocada ou apagada a do gatilho, a
// tarefa não pode começar com a antiga.
func TestReservaAcompanhaAContaDoGatilho(t *testing.T) {
	a, db := withAccounts(t)
	ctx := context.Background()
	tr, _ := cptest.NewTrigger(t, a)
	setWarm(t, a, tr.ID, 1)
	keep := func() []cp.Sandbox {
		t.Helper()
		if err := a.Auto.KeepWarm(ctx); err != nil {
			t.Fatal(err)
		}
		return pooled(t, a, tr.ID)
	}
	if got := keep(); len(got) != 1 || got[0].ConnectionID != "con-1" {
		t.Fatalf("reserva: %+v", got)
	}
	if _, err := a.Auto.UpdateTrigger(ctx, a.Ana, tr.ID, automation.TriggerPatch{ConnectionID: new("con-2")}); err != nil {
		t.Fatal(err)
	}
	if got := pooled(t, a, tr.ID); len(got) != 1 || got[0].ConnectionID != "con-2" {
		t.Errorf("a reserva deveria acompanhar: %+v", got)
	}
	db.Fail("ListConnections")
	if err := a.Auto.KeepWarm(ctx); !errors.Is(err, storetest.ErrInjected) || len(pooled(t, a, tr.ID)) != 1 {
		t.Errorf("com o banco fora do ar, a reserva fica: %v", err)
	}
	db.Fail()
	if err := a.Store.DeleteConnection(ctx, "con-2"); err != nil {
		t.Fatal(err)
	}
	if got := keep(); len(got) != 0 {
		t.Errorf("sem a conta, nenhuma reserva serve: %+v", got)
	}
}

// issue abre a tarefa de uma issue e devolve a sandbox dela.
func issue(t *testing.T, a cptest.AutoEnv, tr cp.Trigger, project ...string) cp.Sandbox {
	t.Helper()
	ctx := context.Background()
	if _, err := a.Auto.StartIssueTask(ctx, tr, automation.IssueInput{Project: append(project, "grupo/api")[0], IID: 7, Author: "ana", Title: "x"}); err != nil {
		t.Fatal(err)
	}
	a.Auto.Wait()
	task, err1 := a.Store.FindTaskByIssue(ctx, tr.ID, 7)
	sb, err2 := a.Store.GetSandbox(ctx, task.SandboxID)
	if err := errors.Join(err1, err2); err != nil || task.State != cp.TaskRunning {
		t.Fatalf("tarefa %+v: %v", task, err)
	}
	return sb
}

// A reserva que nasceu sem conta não serve depois que o dono escolhe uma: agiria
// com a padrão, e não com a escolhida.
func TestReservaSemContaNaoServeAoGatilhoComConta(t *testing.T) {
	a, _ := withAccounts(t)
	ctx := context.Background()
	con1, _ := a.Store.GetConnection(ctx, "con-1")
	con2, _ := a.Store.GetConnection(ctx, "con-2")
	if err := errors.Join(a.Store.DeleteConnection(ctx, "con-1"), a.Store.DeleteConnection(ctx, "con-2")); err != nil {
		t.Fatal(err)
	}
	tr, _ := cptest.NewTrigger(t, a)
	setWarm(t, a, tr.ID, 1)
	if err := a.Auto.KeepWarm(ctx); err != nil {
		t.Fatal(err)
	}
	old := pooled(t, a, tr.ID)
	if len(old) != 1 || old[0].ConnectionID != "" {
		t.Fatalf("reserva: %+v", old)
	}
	con1.Default = true
	if err := errors.Join(a.Store.CreateConnection(ctx, con1, 0), a.Store.CreateConnection(ctx, con2, 0)); err != nil {
		t.Fatal(err)
	}
	// Passar por outra conta antes não pode disfarçar a reserva.
	for _, id := range []string{"con-1", "con-2"} {
		if _, err := a.Auto.UpdateTrigger(ctx, a.Ana, tr.ID, automation.TriggerPatch{ConnectionID: &id}); err != nil {
			t.Fatal(err)
		}
	}
	tr, _ = a.Store.GetTrigger(ctx, tr.ID)
	if sb := issue(t, a, tr); sb.ID == old[0].ID || sb.ConnectionID != "con-2" {
		t.Errorf("a tarefa abriu em %s (reserva %s) com %q", sb.ID, old[0].ID, sb.ConnectionID)
	}
	if err := a.Auto.KeepWarm(ctx); err != nil {
		t.Fatal(err)
	}
	if got := pooled(t, a, tr.ID); len(got) != 1 || got[0].ID == old[0].ID || got[0].ConnectionID != "con-2" {
		t.Errorf("a reserva deveria ser refeita: %+v", got)
	}
}

// meddled é um banco em que alguém mexe nas contas no meio da abertura da tarefa.
type meddled struct {
	cp.Store
	claim, assign, follow func()
}

func once(f *func()) {
	if run := *f; run != nil {
		*f = nil
		run()
	}
}

func (m *meddled) ClaimWarmSandbox(ctx context.Context, pool, blueprint, connectionID string, running int) (cp.Sandbox, error) {
	once(&m.claim)
	return m.Store.ClaimWarmSandbox(ctx, pool, blueprint, connectionID, running)
}

func (m *meddled) UpdateTask(ctx context.Context, id, sandboxID, sessionID string, state, detail string) error {
	if sandboxID != "" {
		once(&m.assign)
	}
	return m.Store.UpdateTask(ctx, id, sandboxID, sessionID, state, detail)
}

func (m *meddled) SetSandboxConnection(ctx context.Context, id, from, to string) error {
	once(&m.follow)
	return m.Store.SetSandboxConnection(ctx, id, from, to)
}

func TestTrocarAContaEnquantoATarefaAbre(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		warm    int
		meddle  func(m *meddled, change func(from, to string), pick func(to string))
		want    string
		reserve bool
	}{
		"antes de reivindicar": {1, func(m *meddled, change func(from, to string), _ func(string)) {
			m.claim = func() { change("con-1", "con-2") }
		}, "con-2", false},
		"entre reivindicar e ligar": {1, func(m *meddled, change func(from, to string), _ func(string)) {
			m.assign = func() { change("con-1", "con-2") }
		}, "con-2", true},
		"entre criar e ligar": {0, func(m *meddled, change func(from, to string), _ func(string)) {
			m.assign = func() { change("con-1", "con-2") }
		}, "con-2", false},
		"duas vezes": {1, func(m *meddled, change func(from, to string), _ func(string)) {
			m.assign = func() { change("con-1", "con-2") }
			m.follow = func() { change("con-2", "con-3") }
		}, "con-3", true},
		"e a pessoa escolhe a da sandbox": {1, func(m *meddled, change func(from, to string), pick func(string)) {
			m.assign = func() { change("con-1", "con-2") }
			m.follow = func() { pick("con-3") }
		}, "con-3", true},
	} {
		t.Run(name, func(t *testing.T) {
			a, _ := withAccounts(t)
			if err := a.Store.CreateConnection(ctx, cp.Connection{ID: "con-3", OwnerID: a.Ana.ID, Provider: cp.ProviderGitLab, BaseURL: "https://gitlab.com", Name: "con-3", Username: "ana", Repositories: cp.AllRepos}, 0); err != nil {
				t.Fatal(err)
			}
			tr, _ := cptest.NewTrigger(t, a)
			var reserve string
			if c.warm > 0 {
				setWarm(t, a, tr.ID, c.warm)
				if err := a.Auto.KeepWarm(ctx); err != nil {
					t.Fatal(err)
				}
				reserve = pooled(t, a, tr.ID)[0].ID
			}
			tr, _ = a.Store.GetTrigger(ctx, tr.ID)
			m := &meddled{Store: a.Store}
			a.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}, MaxPerUser: 9, SCM: cptest.SCM(a.Commenter)}, m, a.Prov, cptest.LiveAll{Store: a.Store}, nil)
			a.BuildAuto(m, cp.NewAccounts(m, tokens{}, cptest.SCM(a.Commenter)))
			c.meddle(m, func(from, to string) {
				if err := a.Store.SetTriggerConnection(ctx, tr.ID, from, to); err != nil {
					t.Error(err)
				}
			}, func(to string) {
				all, _ := a.Store.ListSandboxes(ctx, cp.Everything)
				for _, sb := range all {
					if err := a.Store.SetSandboxConnection(ctx, sb.ID, sb.ConnectionID, to); err != nil {
						t.Error(err)
					}
				}
			})
			if sb := issue(t, a, tr); sb.ConnectionID != c.want || (sb.ID == reserve) != c.reserve {
				t.Errorf("sandbox %s (reserva %s) com %q, esperado %q", sb.ID, reserve, sb.ConnectionID, c.want)
			}
			if m.claim != nil || m.assign != nil || m.follow != nil {
				t.Error("a troca não aconteceu no meio da abertura")
			}
		})
	}
}

// Um gatilho de antes, cujo repositório só tem conta em outro tipo de
// servidor, não age com ela.
func TestGatilhoNaoUsaContaDeOutroTipoDeServidor(t *testing.T) {
	a, _ := withAccounts(t)
	ctx := context.Background()
	old := cp.Trigger{ID: "trg-antigo", Provider: cp.ProviderGitLab, OwnerID: a.Ana.ID, Blueprint: "linux-claude", RepoURL: "https://github.com/grupo/api", Label: "agent"}
	if err := a.Store.CreateTrigger(ctx, old); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Auto.StartIssueTask(ctx, old, automation.IssueInput{Project: "grupo/api", IID: 1, Title: "x", Author: "ana"}); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("aceitou a conta errada: %v", err)
	}
}

// O último evento do gatilho aparece para o time: diz o que falta, sem o nome
// que a pessoa deu à conta.
func TestEventoSemTokenNaoDizONomeDaConta(t *testing.T) {
	a, db := withAccounts(t)
	ctx := context.Background()
	old, _ := a.Store.GetConnection(ctx, "con-1")
	named := old
	named.Name = "Cliente Secreto"
	if err := a.Store.UpdateConnection(ctx, old, named); err != nil {
		t.Fatal(err)
	}
	tr, secret := cptest.NewTrigger(t, a)
	a.BuildAuto(db, cp.NewAccounts(db, nil, cptest.SCM(a.Commenter))) // o cofre não tem token
	body := []byte(`{"object_kind":"issue","project":{"path_with_namespace":"grupo/api"},"user":{"username":"ana"},"object_attributes":{"iid":7,"title":"x","action":"open"},"labels":[{"title":"agent"}]}`)
	if _, err := a.Auto.ReceiveRepo(ctx, cp.ProviderGitLab, tr.ID, gitlabHeader(secret), body); err != nil {
		t.Fatal(err)
	}
	got, _ := a.Store.GetTrigger(ctx, tr.ID)
	if !strings.Contains(got.LastEvent, "sem um token válido") || strings.Contains(got.LastEvent, "Cliente Secreto") {
		t.Errorf("último evento: %q", got.LastEvent)
	}
}

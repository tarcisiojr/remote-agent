package automation_test

import (
	"context"
	"errors"
	"strings"
	"testing"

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
	a.Build(cp.Config{AgentKey: cptest.Key, MaxPerUser: 9, SCM: cptest.SCM(a.Commenter)}, db, a.Prov, cptest.LiveAll{Store: a.Store}, nil)
	a.BuildAuto(db, cp.NewAccounts(db, tokens{}, cptest.SCM(a.Commenter)))
	for _, c := range []cp.Connection{
		{ID: "con-1", Provider: cp.ProviderGitLab, BaseURL: "https://gitlab.com"},
		{ID: "con-2", Provider: cp.ProviderGitLab, BaseURL: "https://gitlab.com"},
		{ID: "con-hub", Provider: cp.ProviderGitHub, BaseURL: "https://github.com"},
	} {
		c.OwnerID, c.Name, c.Username = a.Ana.ID, c.ID, "ana"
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

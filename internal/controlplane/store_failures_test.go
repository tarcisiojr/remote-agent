package controlplane_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/storetest"
)

// setupFaulty devolve um ambiente cujo banco falha sob demanda.
func setupFaulty(t *testing.T, secrets cp.UserSecrets) (autoEnv, *storetest.Faulty) {
	t.Helper()
	a := setupAuto(t, fakeAccounts{username: "ana"})
	db := storetest.NewFaulty(a.store)
	// MaxPerUser zerado usa o padrão.
	a.svc = cp.NewService(cp.Config{AgentKey: key}, db, a.prov, liveAll{store: a.store}, secrets, builtin, quietLog())
	a.auto = cp.NewAutomation(a.svc, db, a.sessions, fakeAccounts{username: "ana"}, clients(a.commenter), quietLog())
	a.auto.PollInterval, a.auto.ReadyTimeout = time.Millisecond, 50*time.Millisecond
	return a, db
}

func runningSandbox(t *testing.T, a autoEnv) cp.Sandbox {
	t.Helper()
	sb, err := a.svc.CreateSandbox(context.Background(), a.ana, cp.CreateSandboxRequest{Blueprint: "linux-claude"})
	if err != nil {
		t.Fatal(err)
	}
	return waitState(t, a.env, sb.ID, cp.StateRunning)
}

func TestFalhaDoBancoChegaAQuemPediu(t *testing.T) {
	ctx := context.Background()
	a, db := setupFaulty(t, nil)
	sb := runningSandbox(t, a)
	saved, err := a.svc.SaveBlueprint(ctx, a.ana, sb.ID, cp.SaveBlueprintRequest{Name: "Base"})
	if err != nil {
		t.Fatal(err)
	}
	tr, _ := newTrigger(t, a)
	issue := cp.IssueInput{Project: "g/p", IID: 1, Author: "ana"}
	save := func() error {
		_, err := a.svc.SaveBlueprint(ctx, a.ana, sb.ID, cp.SaveBlueprintRequest{Name: "Outra"})
		return err
	}
	create := func() error {
		_, err := a.svc.CreateSandbox(ctx, a.ana, cp.CreateSandboxRequest{Blueprint: "linux-claude"})
		return err
	}
	start := func() error { _, err := a.auto.StartIssueTask(ctx, tr, issue); return err }
	for _, c := range []struct {
		method string
		op     func() error
	}{
		{"ListBlueprints", create},
		{"ListSandboxes", create},
		{"CreateSandbox", create},
		{"ListSandboxes", func() error { _, err := a.svc.List(ctx, a.ana); return err }},
		{"ListSandboxes", func() error { return a.svc.Reconcile(ctx) }},
		{"UpdateSandbox", func() error { _, err := a.svc.Suspend(ctx, a.ana, sb.ID); return err }},
		{"UpdateSandbox", func() error { return a.svc.Delete(ctx, a.ana, sb.ID) }},
		{"ListBlueprints", func() error { _, err := a.svc.AgentCommand(ctx, sb); return err }},
		{"ListBlueprints", save},
		{"CreateBlueprint", save},
		{"ListBlueprints", func() error { return a.svc.DeleteBlueprint(ctx, a.ana, saved.ID) }},
		{"ListSandboxes", func() error { return a.svc.DeleteBlueprint(ctx, a.ana, saved.ID) }},
		{"ListTriggers", func() error { return a.svc.DeleteBlueprint(ctx, a.ana, saved.ID) }},
		{"DeleteBlueprint", func() error { return a.svc.DeleteBlueprint(ctx, a.ana, saved.ID) }},
		{"GetSandbox", func() error { _, err := a.svc.SuspendIdle(ctx, time.Nanosecond); return err }},
		{"CreateTrigger", func() error {
			_, _, err := a.auto.CreateTrigger(ctx, a.ana, cp.CreateTriggerRequest{RepoURL: "https://gitlab.com/g/p", Blueprint: "linux-claude"})
			return err
		}},
		{"SetTriggerUsers", func() error {
			_, err := a.auto.UpdateTrigger(ctx, a.ana, tr.ID, cp.TriggerPatch{AllowedUsers: new([]string)})
			return err
		}},
		{"SetTriggerInstructions", func() error {
			_, err := a.auto.UpdateTrigger(ctx, a.ana, tr.ID, cp.TriggerPatch{Instructions: new("x")})
			return err
		}},
		{"DeleteTrigger", func() error { return a.auto.DeleteTrigger(ctx, a.ana, tr.ID) }},
		{"GetUser", start},
		{"CreateTask", start},
	} {
		db.Fail(c.method)
		if err := c.op(); !errors.Is(err, storetest.ErrInjected) {
			t.Errorf("%s: a falha deveria chegar a quem pediu: %v", c.method, err)
		}
		db.Fail()
		a.svc.Wait()
	}
	// O volume do blueprint que não foi registrado não pode ficar órfão.
	last := a.prov.calls[len(a.prov.calls)-1]
	if !strings.HasPrefix(last, "delvol ra-tpl-snap-") {
		t.Fatalf("última chamada ao provider: %s", last)
	}
	if got, _ := a.store.GetSandbox(ctx, sb.ID); got.State != cp.StateRunning {
		t.Fatalf("a sandbox não deveria ter mudado: %s", got.State)
	}

	// Uma auditoria que falha é registrada no log, mas não derruba a operação.
	db.Fail("AppendAudit")
	if err := create(); err != nil {
		t.Fatal(err)
	}
	a.svc.Wait()
}

func TestRetomarSandboxQueNuncaExistiu(t *testing.T) {
	ctx := context.Background()
	a, db := setupFaulty(t, nil)
	a.prov.fail["create"] = errors.New("sem recursos")
	sb, _ := a.svc.CreateSandbox(ctx, a.ana, cp.CreateSandboxRequest{Blueprint: "linux-claude"})
	waitState(t, a.env, sb.ID, cp.StateFailed)
	for _, method := range []string{"GetUser", "ListBlueprints", ""} {
		db.Fail(method)
		if _, err := a.svc.Resume(ctx, a.ana, sb.ID); err != nil {
			t.Fatal(err)
		}
		if got := waitState(t, a.env, sb.ID, cp.StateFailed); got.LastError == "" {
			t.Errorf("%s: o motivo da falha deveria aparecer", method)
		}
	}
}

// gitlabError falha só ao ler a credencial do GitLab.
type gitlabError struct{ fakeSecrets }

func (gitlabError) GitLab(context.Context, string) (cp.GitCredential, bool, error) {
	return cp.GitCredential{}, false, errors.New("cofre trancado")
}

func TestCredencialIlegivelNaoCriaSandbox(t *testing.T) {
	a, _ := setupFaulty(t, gitlabError{})
	sb, _ := a.svc.CreateSandbox(context.Background(), a.ana, cp.CreateSandboxRequest{Blueprint: "linux-claude", RepoURL: "https://gitlab.com/a/b"})
	if got := waitState(t, a.env, sb.ID, cp.StateFailed); !strings.Contains(got.LastError, "cofre trancado") {
		t.Fatalf("erro: %q", got.LastError)
	}
}

// githubError falha só ao ler a credencial do GitHub.
type githubError struct{ fakeSecrets }

func (githubError) GitHub(context.Context, string) (cp.GitCredential, bool, error) {
	return cp.GitCredential{}, false, errors.New("cofre trancado")
}

func TestCredencialDoGitHubIlegivelNaoCriaSandbox(t *testing.T) {
	a, _ := setupFaulty(t, githubError{})
	sb, _ := a.svc.CreateSandbox(context.Background(), a.ana, cp.CreateSandboxRequest{Blueprint: "linux-claude", RepoURL: "https://github.com/a/b"})
	if got := waitState(t, a.env, sb.ID, cp.StateFailed); !strings.Contains(got.LastError, "credencial do GitHub") {
		t.Fatalf("erro: %q", got.LastError)
	}
}

func TestParadaQueFalhaNaoImpedeApagar(t *testing.T) {
	ctx := context.Background()
	a, db := setupFaulty(t, nil)
	sb := runningSandbox(t, a)
	a.prov.fail["stop"] = errors.New("não respondeu")
	db.Fail("DeleteSandbox")
	if err := a.svc.Delete(ctx, a.ana, sb.ID); err != nil {
		t.Fatal(err)
	}
	waitState(t, a.env, sb.ID, cp.StateDeleting)
	// Ao reiniciar, a remoção interrompida é concluída.
	db.Fail()
	if err := a.svc.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := a.store.GetSandbox(ctx, sb.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("a sandbox deveria ter sido apagada: %v", err)
	}
}

func TestTarefaRegistraPorQueFalhou(t *testing.T) {
	ctx := context.Background()
	for what, c := range map[string]struct {
		prepare func(autoEnv, *storetest.Faulty)
		want    string
	}{
		"sandbox não criada":  {func(_ autoEnv, db *storetest.Faulty) { db.Fail("CreateSandbox") }, "criando a sandbox"},
		"banco cai na espera": {func(_ autoEnv, db *storetest.Faulty) { db.Fail("UpdateSandbox") }, "não ficou pronta a tempo"},
	} {
		a, db := setupFaulty(t, nil)
		tr, _ := newTrigger(t, a)
		c.prepare(a, db)
		if _, err := a.auto.StartIssueTask(ctx, tr, cp.IssueInput{Project: "g/p", IID: 1, Author: "ana"}); err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		a.auto.Wait()
		a.svc.Wait()
		task, _ := a.store.FindTaskByIssue(ctx, tr.ID, 1)
		if task.State != cp.TaskFailed || !strings.Contains(task.Detail, c.want) {
			t.Errorf("%s: %+v", what, task)
		}
	}
}

func TestInstrucaoQueNaoPodeSerEntregue(t *testing.T) {
	ctx := context.Background()
	a, db := setupFaulty(t, nil)
	tr := startedTask(t, a)
	note := cp.NoteInput{Project: "grupo/api", SourceBranch: "agent/issue-7", Author: "ana", Body: "/agent continue"}
	a.sessions.inputErr = errors.New("sessão encerrada")
	for _, method := range []string{"FindTaskByBranch", "GetUser"} {
		db.Fail(method)
		if err := a.auto.HandleNote(ctx, tr, note); !errors.Is(err, storetest.ErrInjected) {
			t.Errorf("%s: %v", method, err)
		}
	}
	db.Fail()
	a.sessions.createErr = errors.New("relay fora")
	for i, want := range []string{"relay fora", storetest.ErrInjected.Error()} {
		if i == 1 {
			db.Fail("GetSandbox")
		}
		if err := a.auto.HandleNote(ctx, tr, note); err != nil {
			t.Fatal(err)
		}
		a.auto.Wait()
		task, _ := a.store.FindTaskByIssue(ctx, tr.ID, 7)
		if task.State != cp.TaskFailed || !strings.Contains(task.Detail, want) {
			t.Errorf("%s: %+v", want, task)
		}
		if got := a.commenter.comments; len(got) != i+1 || !strings.Contains(got[i], "Não consegui") || strings.Contains(got[i], want) {
			t.Fatalf("quem comentou precisa saber, sem os detalhes: %v", got)
		}
	}
}

func TestDescricaoTruncadaNaoQuebraAcentos(t *testing.T) {
	got := cp.IssuePrompt(cp.IssueInput{Description: "x" + strings.Repeat("ç", 4000)}, "b", "")
	if strings.ToValidUTF8(got, "") != got || !strings.Contains(got, "descrição truncada") {
		t.Fatal("o corte deveria respeitar os caracteres")
	}
}

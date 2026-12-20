package controlplane_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
)

func TestTrabalhoDaSandbox(t *testing.T) {
	ctx := context.Background()
	a := setupAuto(t, fakeAccounts{username: "ana"})
	tr := startedTask(t, a)
	task, _ := a.store.FindTaskByIssue(ctx, tr.ID, 7)
	mr := cp.Link{Kind: cp.LinkChange, Source: "gitlab", Ref: "!3", Title: " Corrige ", URL: "https://gitlab.com/grupo/api/-/merge_requests/3", State: cp.LinkOpen}
	if err := a.svc.AddLink(ctx, task.SandboxID, mr); err != nil {
		t.Fatal(err)
	}
	work, err := a.svc.Work(ctx, a.ana, task.SandboxID)
	if err != nil || len(work.Links) != 2 {
		t.Fatalf("%+v %v", work, err)
	}
	if l := work.Links[0]; !l.Origin || l.Kind != cp.LinkIssue || l.Ref != "grupo/api#7" || l.Session != "issue-7" || l.Source != cp.ProviderGitLab {
		t.Fatalf("origem: %+v", l)
	}
	if work.Links[1].Title != "Corrige" {
		t.Fatalf("MR: %+v", work.Links[1])
	}
	actions := ""
	for _, e := range work.Activity {
		actions += e.Action + " "
	}
	if !strings.Contains(actions, "task.start") || !strings.Contains(actions, "sandbox.create") {
		t.Fatalf("atividade: %s", actions)
	}
	if _, err := a.svc.Work(ctx, a.bia, task.SandboxID); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("de outra pessoa: %v", err)
	}

	// O estado muda mesmo quando o branch não é o da tarefa.
	in := cp.CloseInput{Project: "grupo/api", MRIID: 3, URL: mr.URL, Branch: "outro", Author: "bia"}
	if err := a.auto.HandleClose(ctx, tr, in); !errors.Is(err, cp.ErrNotFound) {
		t.Fatal(err)
	}
	if work, _ := a.svc.Work(ctx, a.ana, task.SandboxID); work.Links[1].State != cp.LinkClosed {
		t.Fatalf("fechado: %+v", work.Links[1])
	}
}

func TestOrigemAgendada(t *testing.T) {
	ctx := context.Background()
	a := setupAuto(t, fakeAccounts{username: "ana"})
	if err := a.auto.RunSchedule(ctx, a.ana, newSchedule(t, a).ID); err != nil {
		t.Fatal(err)
	}
	a.auto.Wait()
	sbs, _ := a.store.ListSandboxes(ctx, a.ana.ID)
	work, err := a.svc.Work(ctx, a.ana, sbs[0].ID)
	if err != nil || len(work.Links) != 1 || work.Links[0].Kind != cp.LinkSchedule || work.Links[0].Title != "Dependências" || !strings.Contains(fmt.Sprint(work.Activity), "schedule.run") {
		t.Fatalf("%+v %v", work, err)
	}
}

func TestVinculoInvalido(t *testing.T) {
	ctx := context.Background()
	e := setup(t, nil, nil)
	id := sandboxRodando(t, e).ID
	for name, l := range map[string]cp.Link{
		"tipo":          {Kind: "alert", URL: "https://x/1"},
		"script":        {Kind: cp.LinkOther, URL: "javascript:alert(1)"},
		"sem servidor":  {Kind: cp.LinkOther, URL: "https:///x"},
		"com senha":     {Kind: cp.LinkOther, URL: "https://u:s@x/1"},
		"título enorme": {Kind: cp.LinkOther, URL: "https://x/1", Title: strings.Repeat("a", 201)},
		"texto oculto":  {Kind: cp.LinkOther, URL: "https://x/1", Source: "a\u202eb"},
	} {
		if err := e.svc.AddLink(ctx, id, l); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for i := range 50 {
		if err := e.svc.AddLink(ctx, id, cp.Link{Kind: cp.LinkOther, URL: fmt.Sprintf("https://x/%d", i)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.svc.AddLink(ctx, id, cp.Link{Kind: cp.LinkOther, URL: "https://x/1", Title: "novo"}); err != nil {
		t.Fatalf("atualizar cabe no limite: %v", err)
	}
	if err := e.svc.AddLink(ctx, id, cp.Link{Kind: cp.LinkOther, URL: "https://x/99"}); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("limite: %v", err)
	}
}

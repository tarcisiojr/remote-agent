package controlplane_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/automation"
	"remote-agents/internal/controlplane/cptest"
)

func TestTrabalhoDaSandbox(t *testing.T) {
	ctx := context.Background()
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	tr := cptest.StartedTask(t, a)
	task, _ := a.Store.FindTaskByIssue(ctx, tr.ID, 7)
	mr := cp.Link{Kind: cp.LinkChange, Source: "gitlab", Ref: "!3", Title: " Corrige ", URL: "https://gitlab.com/grupo/api/-/merge_requests/3", State: cp.LinkOpen}
	if err := a.Svc.AddLink(ctx, task.SandboxID, mr); err != nil {
		t.Fatal(err)
	}
	work, err := a.Svc.Work(ctx, a.Ana, task.SandboxID)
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
	if _, err := a.Svc.Work(ctx, a.Bia, task.SandboxID); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("de outra pessoa: %v", err)
	}

	// O estado muda mesmo quando o branch não é o da tarefa.
	in := automation.CloseInput{Project: "grupo/api", MRIID: 3, URL: mr.URL, Branch: "outro", Author: "bia"}
	if err := a.Auto.HandleClose(ctx, tr, in); !errors.Is(err, cp.ErrNotFound) {
		t.Fatal(err)
	}
	if work, _ := a.Svc.Work(ctx, a.Ana, task.SandboxID); work.Links[1].State != cp.LinkClosed {
		t.Fatalf("fechado: %+v", work.Links[1])
	}
}

func TestOrigemAgendada(t *testing.T) {
	ctx := context.Background()
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	if err := a.Auto.RunSchedule(ctx, a.Ana, cptest.NewSchedule(t, a).ID); err != nil {
		t.Fatal(err)
	}
	a.Auto.Wait()
	sbs, _ := a.Store.ListSandboxes(ctx, cp.OwnedBy(a.Ana.ID))
	work, err := a.Svc.Work(ctx, a.Ana, sbs[0].ID)
	if err != nil || len(work.Links) != 1 || work.Links[0].Kind != cp.LinkSchedule || work.Links[0].Title != "Dependências" || !strings.Contains(fmt.Sprint(work.Activity), "schedule.run") {
		t.Fatalf("%+v %v", work, err)
	}
}

func TestVinculoInvalido(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	id := cptest.RunningSandbox(t, e).ID
	for name, l := range map[string]cp.Link{
		"tipo":          {Kind: "alert", URL: "https://x/1"},
		"script":        {Kind: cp.LinkOther, URL: "javascript:alert(1)"},
		"sem servidor":  {Kind: cp.LinkOther, URL: "https:///x"},
		"com senha":     {Kind: cp.LinkOther, URL: "https://u:s@x/1"},
		"título enorme": {Kind: cp.LinkOther, URL: "https://x/1", Title: strings.Repeat("a", 201)},
		"texto oculto":  {Kind: cp.LinkOther, URL: "https://x/1", Source: "a\u202eb"},
	} {
		if err := e.Svc.AddLink(ctx, id, l); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for i := range 50 {
		if err := e.Svc.AddLink(ctx, id, cp.Link{Kind: cp.LinkOther, URL: fmt.Sprintf("https://x/%d", i)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.Svc.AddLink(ctx, id, cp.Link{Kind: cp.LinkOther, URL: "https://x/1", Title: "novo"}); err != nil {
		t.Fatalf("atualizar cabe no limite: %v", err)
	}
	if err := e.Svc.AddLink(ctx, id, cp.Link{Kind: cp.LinkOther, URL: "https://x/99"}); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("limite: %v", err)
	}
}

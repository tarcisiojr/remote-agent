package automation_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/scm"
)

func TestAgenteLeAPropriaIssueSabendoQuemInstrui(t *testing.T) {
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	ctx := context.Background()
	tr := cptest.StartedTask(t, a)
	task, _ := a.Store.FindTaskByIssue(ctx, tr.ID, 7)
	if _, err := a.Auto.CommentIssue(ctx, task.SandboxID, task.Session, "Comecei"); err != nil {
		t.Fatal(err)
	}
	ticket, err := a.Auto.ReadIssue(ctx, task.SandboxID)
	if err != nil || ticket.Project != "grupo/api" || ticket.Number != 7 || ticket.Title != "Bug" {
		t.Fatalf("issue: %+v %v", ticket, err)
	}
	if ticket.AuthorInstructs || ticket.Author != "visitante" {
		t.Error("quem não é o dono nem foi liberado não instrui o agente")
	}
	if len(ticket.Comments) != 1 || !ticket.Comments[0].Instructs || ticket.Comments[0].Author != "ana" {
		t.Fatalf("comentários: %+v", ticket.Comments)
	}
	if !strings.HasSuffix(ticket.Body, "o texto completo está na issue]") || len([]rune(ticket.Body)) > 20100 {
		t.Errorf("texto longo precisa ser cortado: %d", len([]rune(ticket.Body)))
	}

	a.Commenter.Err = scm.ErrUnauthorized
	if _, err := a.Auto.ReadIssue(ctx, task.SandboxID); !errors.Is(err, cp.ErrConflict) || !strings.Contains(err.Error(), "permissão Issues") {
		t.Errorf("sem permissão: %v", err)
	}
	a.Commenter.Err = errors.New("fora do ar")
	if _, err := a.Auto.ReadIssue(ctx, task.SandboxID); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("servidor fora: %v", err)
	}
	if _, err := a.Auto.ReadIssue(ctx, "sbx-nada"); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("sandbox sem issue: %v", err)
	}
}

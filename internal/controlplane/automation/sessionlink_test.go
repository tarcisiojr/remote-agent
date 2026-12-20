package automation_test

import (
	"context"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/automation"
	"remote-agents/internal/controlplane/cptest"
)

func TestLinkDaSessaoVaiParaAIssue(t *testing.T) {
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	a.Auto.PublicURL = "https://agentes.example/"
	tr := cptest.StartedTask(t, a)
	task, err := a.Store.FindTaskByIssue(context.Background(), tr.ID, 7)
	if err != nil {
		t.Fatal(err)
	}
	want := "https://agentes.example/#/sandbox/" + task.SandboxID
	if c := a.Commenter.Comments; len(c) != 1 || !strings.HasPrefix(c[0], "grupo/api#7!Comecei") || !strings.Contains(c[0], want) {
		t.Fatalf("comentários: %v", c)
	}
	// O aviso é da plataforma: não pode voltar ao agente como instrução.
	if _, err := automation.NoteText(cp.Trigger{Listen: cp.ListenAll}, strings.SplitN(a.Commenter.Comments[0], "!", 2)[1]); err == nil {
		t.Fatal("o próprio comentário seria entregue ao agente")
	}
}

func TestLinkDaSessaoSemEnderecoPublico(t *testing.T) {
	for _, url := range []string{"", "/"} {
		if got := automation.SessionLink(url, "sbx-1"); got != "" {
			t.Errorf("%q: %q", url, got)
		}
	}
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	cptest.StartedTask(t, a)
	if len(a.Commenter.Comments) != 0 {
		t.Fatalf("sem endereço, não há o que avisar: %v", a.Commenter.Comments)
	}
}

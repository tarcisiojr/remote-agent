package controlplane_test

import (
	"context"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
)

func TestLinkDaSessaoVaiParaAIssue(t *testing.T) {
	a := setupAuto(t, fakeAccounts{username: "ana"})
	a.auto.PublicURL = "https://agentes.example/"
	tr := startedTask(t, a)
	task, err := a.store.FindTaskByIssue(context.Background(), tr.ID, 7)
	if err != nil {
		t.Fatal(err)
	}
	want := "https://agentes.example/#/sandbox/" + task.SandboxID
	if c := a.commenter.comments; len(c) != 1 || !strings.HasPrefix(c[0], "grupo/api#7!Comecei") || !strings.Contains(c[0], want) {
		t.Fatalf("comentários: %v", c)
	}
	// O aviso é da plataforma: não pode voltar ao agente como instrução.
	if _, err := cp.NoteText(cp.Trigger{Listen: cp.ListenAll}, strings.SplitN(a.commenter.comments[0], "!", 2)[1]); err == nil {
		t.Fatal("o próprio comentário seria entregue ao agente")
	}
}

func TestLinkDaSessaoSemEnderecoPublico(t *testing.T) {
	for _, url := range []string{"", "/"} {
		if got := cp.SessionLink(url, "sbx-1"); got != "" {
			t.Errorf("%q: %q", url, got)
		}
	}
	a := setupAuto(t, fakeAccounts{username: "ana"})
	startedTask(t, a)
	if len(a.commenter.comments) != 0 {
		t.Fatalf("sem endereço, não há o que avisar: %v", a.commenter.comments)
	}
}

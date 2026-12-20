package controlplane_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
)

func TestTituloDaSandbox(t *testing.T) {
	ctx := context.Background()
	a := setupAuto(t, fakeAccounts{username: "ana"})
	tr, _ := newTrigger(t, a)
	long := "Login\u202e falha\n" + strings.Repeat("a", 100)
	if _, err := a.auto.StartIssueTask(ctx, tr, cp.IssueInput{Project: "grupo/api", IID: 7, Title: long, Author: "ana"}); err != nil {
		t.Fatal(err)
	}
	a.auto.Wait()
	a.svc.Wait()
	task, _ := a.store.FindTaskByIssue(ctx, tr.ID, 7)
	title := func() string {
		sb, _ := a.store.GetSandbox(ctx, task.SandboxID)
		return sb.Title
	}
	if got := title(); !strings.HasPrefix(got, "Login falha a") || len([]rune(got)) != 80 {
		t.Fatalf("da issue: %q", got)
	}
	if err := a.svc.AgentRename(ctx, task.SandboxID, "Corrigir login"); err != nil || title() != "Corrigir login" {
		t.Fatalf("do agente: %q %v", title(), err)
	}
	for _, bad := range []string{"", strings.Repeat("a", 81)} {
		if err := a.svc.AgentRename(ctx, task.SandboxID, bad); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	if err := a.svc.AgentRename(ctx, "sbx-nenhuma", "x"); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("inexistente: %v", err)
	}
	if err := a.svc.RenameSandbox(ctx, a.bia, task.SandboxID, "Meu"); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("de outra pessoa: %v", err)
	}
	if err := a.svc.RenameSandbox(ctx, a.ana, task.SandboxID, "Meu"); err != nil {
		t.Fatal(err)
	}
	if err := a.svc.AgentRename(ctx, task.SandboxID, "Outro"); !errors.Is(err, cp.ErrConflict) || title() != "Meu" {
		t.Fatalf("o da pessoa fica: %q %v", title(), err)
	}
	// Em branco, a escolha volta ao agente.
	if err := a.svc.RenameSandbox(ctx, a.ana, task.SandboxID, " "); err != nil {
		t.Fatal(err)
	}
	if err := a.svc.AgentRename(ctx, task.SandboxID, "Outro"); err != nil || title() != "Outro" {
		t.Fatalf("%q %v", title(), err)
	}
	if _, err := a.svc.CreateSandbox(ctx, a.ana, cp.CreateSandboxRequest{Blueprint: "linux-claude", Title: strings.Repeat("a", 81)}); !errors.Is(err, cp.ErrInvalidInput) {
		t.Fatalf("na criação: %v", err)
	}
}

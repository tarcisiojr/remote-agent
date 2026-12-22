package automation_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/automation"
	"remote-agents/internal/controlplane/cptest"
)

func TestGatilhoComOutroAgente(t *testing.T) {
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	ctx := context.Background()
	req := automation.CreateTriggerRequest{RepoURL: "https://gitlab.com/grupo/api.git", Blueprint: "linux-claude", Agent: "aider"}
	if _, _, err := a.Auto.CreateTrigger(ctx, a.Ana, req); !errors.Is(err, cp.ErrInvalidInput) {
		t.Fatalf("agente que não está homologado: %v", err)
	}
	req.Agent = "opencode"
	tr, _, err := a.Auto.CreateTrigger(ctx, a.Ana, req)
	if err != nil || tr.Agent != "opencode" {
		t.Fatalf("gatilho com o OpenCode: %+v %v", tr, err)
	}
	if _, err := a.Auto.StartIssueTask(ctx, tr, automation.IssueInput{Project: "grupo/api", IID: 7, Title: "Corrigir login", Author: "ana"}); err != nil {
		t.Fatal(err)
	}
	a.Auto.Wait()
	a.Svc.Wait()
	if len(a.Sessions.Created) != 1 || !strings.Contains(a.Sessions.Created[0], "|issue-7|opencode --prompt $'") {
		t.Fatalf("a tarefa abre o OpenCode com a instrução: %v", a.Sessions.Created)
	}
	if agent := a.Sessions.Agents[0]; agent == nil || agent.ID != "opencode" {
		t.Fatalf("a sessão da tarefa deveria dizer o agente dela: %+v", agent)
	}

	// A sessão terminou: o comentário abre outra, que conta onde está o trabalho.
	a.Sessions.InputErr = errors.New("sessão não encontrada")
	if err := a.Auto.HandleNote(ctx, tr, automation.NoteInput{Project: "grupo/api", SourceBranch: "agent/issue-7", Author: "ana", Body: "/agent continue"}); err != nil {
		t.Fatal(err)
	}
	a.Auto.Wait()
	a.Svc.Wait()
	last := a.Sessions.Created[len(a.Sessions.Created)-1]
	for _, want := range []string{"|issue-7|opencode --prompt $'Você continua a tarefa \"Corrigir login\"", "branch agent/issue-7", "Novo comentário de ana"} {
		if !strings.Contains(last, want) {
			t.Fatalf("retomada sem a conversa deveria ter %q: %s", want, last)
		}
	}
}

func TestTrocaDoAgenteDoGatilho(t *testing.T) {
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	ctx := context.Background()
	tr, _ := cptest.NewTrigger(t, a)
	opencode, none, bad := "opencode", "", "aider"
	if _, err := a.Auto.UpdateTrigger(ctx, a.Ana, tr.ID, automation.TriggerPatch{Agent: &bad}); !errors.Is(err, cp.ErrInvalidInput) {
		t.Fatalf("agente que não está homologado: %v", err)
	}
	if got, err := a.Auto.UpdateTrigger(ctx, a.Ana, tr.ID, automation.TriggerPatch{Agent: &opencode}); err != nil || got.Agent != "opencode" {
		t.Fatalf("troca: %+v %v", got, err)
	}
	if got, _ := a.Store.GetTrigger(ctx, tr.ID); got.Agent != "opencode" {
		t.Fatalf("gravado: %+v", got)
	}
	if got, err := a.Auto.UpdateTrigger(ctx, a.Ana, tr.ID, automation.TriggerPatch{Agent: &none}); err != nil || got.Agent != "" {
		t.Fatalf("de volta ao padrão: %+v %v", got, err)
	}
	if _, err := a.Auto.UpdateTrigger(ctx, a.Bia, tr.ID, automation.TriggerPatch{Agent: &opencode}); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("só o dono: %v", err)
	}
}

func TestAgendamentoComOutroAgente(t *testing.T) {
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	ctx := context.Background()
	req := cptest.ScheduleRequest()
	req.Agent = "aider"
	if _, err := a.Auto.CreateSchedule(ctx, a.Ana, req); !errors.Is(err, cp.ErrInvalidInput) {
		t.Fatalf("agente que não está homologado: %v", err)
	}
	req.Agent = "opencode"
	s, err := a.Auto.CreateSchedule(ctx, a.Ana, req)
	if err != nil || s.Agent != "opencode" {
		t.Fatalf("agendamento com o OpenCode: %+v %v", s, err)
	}
	req.Agent = ""
	if s, err = a.Auto.UpdateSchedule(ctx, a.Ana, s.ID, req); err != nil || s.Agent != "" {
		t.Fatalf("de volta ao padrão: %+v %v", s, err)
	}
}

func TestAgenteDoGatilhoSaiDaHomologacao(t *testing.T) {
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	ctx := context.Background()
	tr, _, err := a.Auto.CreateTrigger(ctx, a.Ana, automation.CreateTriggerRequest{RepoURL: "https://gitlab.com/grupo/api.git", Blueprint: "linux-claude", Agent: "opencode"})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Svc.SetAgents(ctx, a.Admin, &cp.AgentSettings{Enabled: []string{"claude"}, Default: "claude"}); err != nil {
		t.Fatal(err)
	}
	task, err := a.Auto.StartIssueTask(ctx, tr, automation.IssueInput{Project: "grupo/api", IID: 8, Title: "x", Author: "ana"})
	if err != nil {
		t.Fatal(err)
	}
	a.Auto.Wait()
	a.Svc.Wait()
	got, _ := a.Store.FindTaskByIssue(ctx, tr.ID, 8)
	if got.State != cp.TaskFailed || !strings.Contains(got.Detail, "não está homologado") || len(a.Sessions.Created) != 0 {
		t.Fatalf("a tarefa falha dizendo o motivo: %+v %v", got, a.Sessions.Created)
	}
	if sb, err := a.Store.GetSandbox(ctx, task.SandboxID); err == nil && sb.State != cp.StateDeleting {
		t.Fatalf("a sandbox sem agente é apagada: %+v", sb)
	}
}

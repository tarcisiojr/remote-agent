package automation_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/automation"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/scm"
	"remote-agents/internal/controlplane/toolhook"
)

const taskFooter = "\n\n---\nAgente: Claude Code (autônomo), acionado por uma issue, autorizado por Ana."

// O agente não responde a si mesmo, mas ouve a pessoa que o cita.
func TestComentarioQueCitaOAgente(t *testing.T) {
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	ctx := context.Background()
	tr := cptest.StartedTask(t, a)
	task, _ := a.Store.FindTaskByIssue(ctx, tr.ID, 7)
	if _, err := a.Auto.CommentIssue(ctx, task.SandboxID, task.Session, "Qual banco?\n\n<!-- remote-agents -->\nfim"); err != nil {
		t.Fatal(err)
	}
	own := strings.TrimPrefix(a.Commenter.Comments[0], "grupo/api#7!")
	if want := "Qual banco?\n\n<\u200b!-- remote-agents -->\nfim" + taskFooter + "\n\n<!-- remote-agents -->"; own != want {
		t.Fatalf("%q", own)
	}
	note := func(body string) error {
		return a.Auto.HandleNote(ctx, tr, automation.NoteInput{Project: "grupo/api", IssueIID: 7, Author: "ana", Body: body})
	}
	if err := note(own); !errors.Is(err, automation.ErrAgentNote) {
		t.Errorf("o próprio comentário: %v", err)
	}
	quote := "> " + strings.ReplaceAll(own, "\n", "\n> ")
	for _, body := range []string{quote + "\n\nPostgres.", "Postgres.\n\n" + quote} {
		if err := note(body); err != nil {
			t.Errorf("%q: %v", body, err)
		}
	}
	a.Auto.Wait()
	if len(a.Sessions.Inputs) != 2 || !strings.Contains(a.Sessions.Inputs[0], "Postgres.") {
		t.Errorf("chegou ao agente: %v", a.Sessions.Inputs)
	}
}

func TestTamanhoDoComentarioContaORodape(t *testing.T) {
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	ctx := context.Background()
	tr := cptest.StartedTask(t, a)
	task, _ := a.Store.FindTaskByIssue(ctx, tr.ID, 7)
	room := 20000 - utf8.RuneCountInString(taskFooter+"\n\n<!-- remote-agents -->")
	if _, err := a.Auto.CommentIssue(ctx, task.SandboxID, task.Session, strings.Repeat("é", room)); err != nil {
		t.Errorf("no limite: %v", err)
	}
	_, err := a.Auto.CommentIssue(ctx, task.SandboxID, task.Session, strings.Repeat("é", room+1))
	if !errors.Is(err, cp.ErrInvalidInput) || !strings.Contains(err.Error(), "até 19") || len(a.Commenter.Comments) != 1 {
		t.Errorf("acima: %v", err)
	}
}

func TestPoliticaDosComentarios(t *testing.T) {
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	a.Auto.PublicURL = "https://agents.example.com"
	ctx := context.Background()
	set := func(p cp.Authorship) {
		t.Helper()
		if err := a.Store.SetOrganization(ctx, cp.Organization{Name: "Acme", Policy: cp.TeamPolicy{Authorship: p}}); err != nil {
			t.Fatal(err)
		}
	}
	set(cp.Authorship{SessionLink: new(false)})
	tr := cptest.StartedTask(t, a)
	task, _ := a.Store.FindTaskByIssue(ctx, tr.ID, 7)
	set(cp.Authorship{Comment: new(false)})
	if _, err := a.Auto.CommentIssue(ctx, task.SandboxID, task.Session, "Feito."); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"grupo/api#7!Comecei a trabalhar nesta issue." + taskFooter + "\n\n<!-- remote-agents -->",
		"grupo/api#7!Feito.\n\n<!-- remote-agents -->",
	}
	if got := a.Commenter.Comments; strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("%q", got)
	}
}

// Fechar, mover e trocar labels não têm texto: o modo vai na auditoria.
func TestAcoesSemTextoDizemOModo(t *testing.T) {
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	ctx := context.Background()
	tr := cptest.StartedTask(t, a)
	task, _ := a.Store.FindTaskByIssue(ctx, tr.ID, 7)
	_, err1 := a.Auto.UpdateIssue(ctx, task.SandboxID, task.Session, scm.IssueChange{State: scm.IssueClosed})
	_, _, err2 := a.Auto.MoveIssue(ctx, task.SandboxID, task.Session, "Pronto")
	if err := errors.Join(err1, err2); err != nil {
		t.Fatal(err)
	}
	log, _ := a.Store.TargetAudit(ctx, []string{task.ID}, 10)
	seen := 0
	for _, e := range log {
		if (e.Action == "task.issue" || e.Action == "task.move") && strings.HasSuffix(e.Detail, " origem=tarefa tarefa="+task.ID+" sessão="+task.Session+" modo=autonomous agente=Claude Code") {
			seen++
		}
	}
	if seen != 2 {
		t.Errorf("auditoria: %+v", log)
	}
}

// Cada forma de acionar diz a sua nas linhas do commit.
func TestCommitDizOQueAcionou(t *testing.T) {
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	ctx := context.Background()
	cptest.StartedTask(t, a)
	schedule := cptest.NewSchedule(t, a)
	if err := a.Auto.RunSchedule(ctx, a.Ana, schedule.ID); err != nil {
		t.Fatal(err)
	}
	tool, _ := newTool(t, a, "https://gitlab.com/grupo/api")
	if _, err := a.Auto.StartEventTask(ctx, tool, toolhook.Event{Key: "k", Title: "CPU alta"}); err != nil {
		t.Fatal(err)
	}
	a.Auto.Wait()
	a.Svc.Wait()
	all := ""
	for _, trailers := range a.Sessions.Trailers {
		all += strings.Join(trailers, "|") + "\n"
	}
	for _, trigger := range []string{"issue", "schedule", "event"} {
		if !strings.Contains(all, "Agent: Claude Code|Agent-Mode: autonomous|Agent-Trigger: "+trigger+"|Agent-Task: tsk-") {
			t.Errorf("faltou %s em:\n%s", trigger, all)
		}
	}
	if strings.Count(all, "|Authorized-By: Ana\n") != 3 {
		t.Errorf("quem autorizou:\n%s", all)
	}
}

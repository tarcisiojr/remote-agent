package automation_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/automation"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/scm"
	"remote-agents/internal/controlplane/storetest"
)

// asked pede a issue pela label, com o texto que GetIssue devolve.
func asked(t *testing.T, a cptest.AutoEnv, tr cp.Trigger, iid int, how string) cp.Task {
	t.Helper()
	in := automation.IssueInput{Project: "grupo/api", IID: iid, Title: "Bug", Description: strings.Repeat("x", 30000), Author: "ana", How: how}
	if _, err := a.Auto.StartIssueTask(context.Background(), tr, in); err != nil {
		t.Fatal(err)
	}
	return settled(t, a, tr, iid)
}

func edit(a cptest.AutoEnv, fn func(issue *scm.Issue) error) {
	a.Commenter.Edit = func(_ int, issue *scm.Issue) error { return fn(issue) }
}

// left confere que a tarefa saiu da fila sem começar e que a issue soube uma vez.
func left(t *testing.T, a cptest.AutoEnv, tr cp.Trigger, iid int, detail string) {
	t.Helper()
	got := settled(t, a, tr, iid)
	if got.State != cp.TaskCanceled || !strings.Contains(got.Detail, detail) || got.SandboxID != "" || got.Pending != "" {
		t.Fatalf("deveria sair da fila com %q: %+v", detail, got)
	}
	n := 0
	for _, c := range a.Commenter.Comments {
		if strings.Contains(c, fmt.Sprintf("#%d!", iid)) && strings.Contains(c, "saiu da fila sem começar") {
			n++
		}
	}
	if n != 1 {
		t.Errorf("a issue %d deveria saber uma vez, e soube %d: %q", iid, n, a.Commenter.Comments)
	}
}

// Depois de esperar, a tarefa só começa se o pedido ainda vale.
func TestConfereAIssueAntesDeComecar(t *testing.T) {
	soon := func() time.Time { return time.Now().Add(time.Minute) }
	old := time.Now().Add(-time.Hour)
	for name, c := range map[string]struct {
		how    string
		change func(a cptest.AutoEnv)
		out    string // por que sai da fila; vazio, começa
		prompt string // o que o agente passa a saber
	}{
		"nada mudou": {cp.AskedByLabel, func(cptest.AutoEnv) {}, "", ""},
		"fechada na espera": {cp.AskedByLabel, func(a cptest.AutoEnv) {
			edit(a, func(i *scm.Issue) error { i.State, i.ClosedAt = scm.IssueClosed, soon(); return nil })
		}, "a issue foi fechada", ""},
		"fechada, sem dizer quando": {cp.AskedByLabel, func(a cptest.AutoEnv) {
			edit(a, func(i *scm.Issue) error { i.State = scm.IssueClosed; return nil })
		}, "a issue foi fechada", ""},
		"já fechada no pedido": {cp.AskedByComment, func(a cptest.AutoEnv) {
			edit(a, func(i *scm.Issue) error { i.State, i.ClosedAt = scm.IssueClosed, old; return nil })
		}, "", ""},
		"sem a label": {cp.AskedByLabel, func(a cptest.AutoEnv) {
			edit(a, func(i *scm.Issue) error { i.Labels = nil; return nil })
		}, "perdeu a label", ""},
		"sem a label, pedida por comentário": {cp.AskedByComment, func(a cptest.AutoEnv) {
			edit(a, func(i *scm.Issue) error { i.Labels = nil; return nil })
		}, "", ""},
		"texto mudado": {cp.AskedByLabel, func(a cptest.AutoEnv) {
			edit(a, func(i *scm.Issue) error { i.Body = "agora é outra coisa"; return nil })
		}, "", "agora é outra coisa"},
		"MR aberto na espera": {cp.AskedByLabel, func(a cptest.AutoEnv) {
			a.Commenter.Closing = []scm.ClosingChange{{Number: 12, CreatedAt: soon()}}
		}, "o MR !12", ""},
		"MR de antes": {cp.AskedByLabel, func(a cptest.AutoEnv) {
			a.Commenter.Closing = []scm.ClosingChange{{Number: 12, CreatedAt: old}}
		}, "", ""},
	} {
		t.Run(name, func(t *testing.T) {
			a, tr, busy := full(t)
			task := asked(t, a, tr, 1, c.how)
			if task.State != cp.TaskWaiting {
				t.Fatalf("deveria esperar: %+v", task)
			}
			c.change(a)
			suspend(t, a, busy.ID)
			next(t, a)
			next(t, a)
			if c.out != "" {
				left(t, a, tr, 1, c.out)
				if len(audited(t, a, "task.cancel")) != 1 {
					t.Error("a saída fica na auditoria, uma vez")
				}
				return
			}
			if got := settled(t, a, tr, 1); got.State != cp.TaskRunning {
				t.Fatalf("deveria começar: %+v", got)
			}
			cmd := a.Sessions.Created[len(a.Sessions.Created)-1]
			if !strings.Contains(cmd, c.prompt) || strings.Contains(cmd, "A issue mudou") != (c.prompt != "") {
				t.Errorf("o agente deveria saber só do que mudou: %.300s", cmd)
			}
		})
	}
}

// Uma falha do servidor, até um 404, não descarta a tarefa nem segura as outras.
func TestFalhaPassageiraNaoDescartaATarefa(t *testing.T) {
	for name, fail := range map[string]error{"fora do ar": errors.New("502"), "não encontrada": cp.ErrNotFound} {
		t.Run(name, func(t *testing.T) {
			a, tr, busy := full(t)
			asked(t, a, tr, 1, cp.AskedByLabel)
			asked(t, a, tr, 2, cp.AskedByLabel)
			a.Commenter.Edit = func(iid int, _ *scm.Issue) error {
				if iid == 1 {
					return fail
				}
				return nil
			}
			suspend(t, a, busy.ID)
			next(t, a)
			got := settled(t, a, tr, 1)
			if got.State != cp.TaskWaiting || got.Reason != cp.ReasonCheck || !strings.Contains(got.Detail, "não foi possível consultar") {
				t.Fatalf("continua na fila, e diz por quê: %+v", got)
			}
			next(t, a)
			if got := settled(t, a, tr, 2); got.State != cp.TaskRunning {
				t.Errorf("a seguinte começa: %+v", got)
			}
			if len(a.Commenter.Comments) != 0 {
				t.Errorf("a issue não tem nada a saber: %q", a.Commenter.Comments)
			}
		})
	}
}

// Quem pediu e perdeu o acesso não faz o agente começar.
func TestQuemPediuPerdeuOAcesso(t *testing.T) {
	a, tr, busy := full(t)
	task := asked(t, a, tr, 1, cp.AskedByLabel)
	if err := a.Store.SetTaskAsk(context.Background(), task.ID, cp.TaskAsk{By: "bia"}); err != nil {
		t.Fatal(err)
	}
	suspend(t, a, busy.ID)
	next(t, a)
	left(t, a, tr, 1, "bia não pode mais acionar o agente")
	for _, c := range a.Commenter.Comments {
		if strings.Contains(c, "bia") {
			t.Errorf("a issue pode ser pública, e não diz quem: %q", c)
		}
	}
}

func TestCancelarQuemEspera(t *testing.T) {
	ctx := context.Background()
	a, tr, busy := full(t)
	told := &notices{}
	a.Svc.UseNotifier(told, "")
	for iid := 1; iid <= 3; iid++ {
		asked(t, a, tr, iid, cp.AskedByLabel)
	}
	first := settled(t, a, tr, 1)
	if err := a.Auto.CancelTask(ctx, a.Bia, first.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("de outra pessoa: %v", err)
	}
	if err := a.Auto.CancelTask(ctx, a.Ana, first.ID); err != nil {
		t.Fatal(err)
	}
	left(t, a, tr, 1, "cancelada por Ana")
	if err := a.Auto.CancelTask(ctx, a.Ana, first.ID); !errors.Is(err, automation.ErrNotWaiting) || !errors.Is(err, cp.ErrConflict) {
		t.Errorf("cancelar de novo: %v", err)
	}
	if err := a.Auto.CancelTask(ctx, a.Ana, "nao"); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("que não existe: %v", err)
	}
	if n, err := a.Auto.CancelQueue(ctx, a.Ana, tr.ID); err != nil || n != 2 {
		t.Errorf("as outras duas: %d %v", n, err)
	}
	left(t, a, tr, 2, "cancelada por Ana")
	left(t, a, tr, 3, "cancelada por Ana")
	if _, err := a.Auto.CancelQueue(ctx, a.Bia, tr.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("todas, de outra pessoa: %v", err)
	}
	if told.about("cancelada") != 0 {
		t.Error("quem cancelou não precisa de aviso")
	}
	suspend(t, a, busy.ID)
	before := len(a.Sessions.Created)
	next(t, a)
	if len(a.Sessions.Created) != before {
		t.Error("uma cancelada não começa")
	}
	// Um comentário a pede de novo.
	if err := a.Auto.HandleNote(ctx, tr, automation.NoteInput{Project: "grupo/api", IssueIID: 1, Author: "ana", Body: "faça mesmo assim"}); err != nil {
		t.Fatal(err)
	}
	if got := settled(t, a, tr, 1); got.State != cp.TaskRunning {
		t.Errorf("pedida de novo: %+v", got)
	} else if cmd := a.Sessions.Created[len(a.Sessions.Created)-1]; !strings.Contains(cmd, "faça mesmo assim") {
		t.Errorf("com o que se pediu: %.300s", cmd)
	}
}

// Quem mantém o time cancela o que não é dele, e o dono fica sabendo.
func TestMantenedorCancelaEODonoSabe(t *testing.T) {
	ctx := context.Background()
	a, _, tr := teamAuto(t)
	leo, eva := a.Person(t, "Leo", cp.RoleDev), a.Person(t, "Eva", cp.RoleDev)
	for u, role := range map[*cp.User]cp.TeamRole{&leo: cp.TeamMaintainer, &eva: cp.TeamMember} {
		if err := a.Store.AddMember(ctx, "t1", u.ID, role); err != nil {
			t.Fatal(err)
		}
		u.Teams = []cp.Membership{{TeamID: "t1", Role: role}}
	}
	told := &notices{}
	a.Svc.UseNotifier(told, "")
	oneRunning(t, a)
	cptest.RunningSandbox(t, a.Env)
	task := start(t, a, tr, 1)
	if list, err := a.Auto.Queue(ctx, eva); err != nil || len(list) != 0 {
		t.Errorf("quem só participa do time não vê a fila: %+v %v", list, err)
	}
	if err := a.Auto.CancelTask(ctx, eva, task.ID); !errors.Is(err, cp.ErrForbidden) && !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("nem cancela: %v", err)
	}
	list, err := a.Auto.Queue(ctx, leo)
	if err != nil || len(list) != 1 || list[0].ID != task.ID || len(list[0].Can) != 1 || list[0].Can[0] != cp.CancelTask {
		t.Fatalf("a fila de quem mantém: %+v %v", list, err)
	}
	if err := a.Auto.CancelTask(ctx, leo, task.ID); err != nil {
		t.Fatal(err)
	}
	left(t, a, tr, 1, "cancelada por Leo")
	if told.about("cancelada por Leo") != 1 {
		t.Errorf("a dona fica sabendo: %q", told.got)
	}
}

// Cancelar no instante em que a tarefa começa: ela começa inteira ou não começa.
func TestCancelarDisputaComOComeco(t *testing.T) {
	ctx := context.Background()
	for range 20 {
		a, tr, busy := full(t)
		task := asked(t, a, tr, 1, cp.AskedByLabel)
		suspend(t, a, busy.ID)
		sessions := len(a.Sessions.Created)
		var canceled error
		var wg sync.WaitGroup
		wg.Go(func() { _ = a.Auto.StartWaiting(ctx) })
		wg.Go(func() { canceled = a.Auto.CancelTask(ctx, a.Ana, task.ID) })
		wg.Wait()
		got := settled(t, a, tr, 1)
		switch {
		case canceled == nil && got.State == cp.TaskCanceled && got.SandboxID == "" && len(a.Sessions.Created) == sessions:
		case errors.Is(canceled, automation.ErrNotWaiting) && got.State == cp.TaskRunning && len(a.Sessions.Created) == sessions+1:
		default:
			t.Fatalf("pela metade: %v, %+v", canceled, got)
		}
	}
}

func TestPrazoDaEspera(t *testing.T) {
	ctx := context.Background()
	a, tr, _ := full(t)
	for _, days := range []int{0, -1, 91} {
		if _, err := a.Auto.UpdateTrigger(ctx, a.Ana, tr.ID, automation.TriggerPatch{WaitDays: &days}); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("prazo de %d dias: %v", days, err)
		}
	}
	if _, _, err := a.Auto.CreateTrigger(ctx, a.Ana, automation.CreateTriggerRequest{RepoURL: tr.RepoURL, Blueprint: "linux-claude", WaitDays: 91}); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("criar com prazo demais: %v", err)
	}
	if tr.WaitDays != cp.DefaultWaitDays {
		t.Errorf("sem dizer, o padrão: %d", tr.WaitDays)
	}
	told := &notices{}
	a.Svc.UseNotifier(told, "")
	db := &aged{Store: a.Store}
	a.BuildAuto(db, cptest.Accounts{Username: "ana"})
	asked(t, a, tr, 1, cp.AskedByLabel)
	db.by = 24*time.Hour + time.Minute
	next(t, a)
	if got := settled(t, a, tr, 1); got.State != cp.TaskWaiting {
		t.Fatalf("ainda no prazo: %+v", got)
	}
	got, err := a.Auto.UpdateTrigger(ctx, a.Ana, tr.ID, automation.TriggerPatch{WaitDays: new(1)})
	if err != nil || got.WaitDays != 1 || len(audited(t, a, "trigger.wait_days")) != 1 {
		t.Fatalf("mudar o prazo: %+v %v", got, err)
	}
	next(t, a)
	next(t, a)
	left(t, a, tr, 1, "o prazo de espera, de 1 dia, venceu")
	if told.about("venceu") != 1 {
		t.Errorf("a dona fica sabendo uma vez: %q", told.got)
	}
}

// aged faz as tarefas parecerem na fila há mais tempo.
type aged struct {
	cp.Store
	by       time.Duration
	restored bool
}

func (s *aged) WaitingTasks(ctx context.Context) ([]cp.Task, error) {
	list, err := s.Store.WaitingTasks(ctx)
	for i := range list {
		list[i].Since = new(list[i].Since.Add(-s.by))
		list[i].Restored = s.restored
	}
	return list, err
}

func (s *aged) FindTaskByIssue(ctx context.Context, triggerID string, iid int) (cp.Task, error) {
	task, err := s.Store.FindTaskByIssue(ctx, triggerID, iid)
	task.Restored = s.restored && task.State == cp.TaskWaiting
	return task, err
}

func (s *aged) ConfirmWaiting(context.Context, string) (bool, error) {
	was := s.restored
	s.restored = false
	return was, nil
}

// A que voltou de um backup pode já ter sido feita: só uma pessoa a deixa começar.
func TestRestauradaSoComecaComConfirmacao(t *testing.T) {
	ctx := context.Background()
	a, tr, busy := full(t)
	db := &aged{Store: a.Store}
	a.BuildAuto(db, cptest.Accounts{Username: "ana"})
	task := asked(t, a, tr, 1, cp.AskedByLabel)
	db.restored = true
	suspend(t, a, busy.ID)
	next(t, a)
	if got := settled(t, a, tr, 1); got.State != cp.TaskWaiting || len(a.Commenter.Comments) != 0 {
		t.Fatalf("espera a confirmação, em silêncio: %+v", got)
	}
	list, err := a.Auto.Queue(ctx, a.Ana)
	if err != nil || len(list) != 1 || list[0].Reason != cp.ReasonRestored || len(list[0].Can) != 2 {
		t.Fatalf("a lista diz o que falta: %+v %v", list, err)
	}
	if err := a.Auto.ConfirmTask(ctx, a.Bia, task.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("de outra pessoa: %v", err)
	}
	if n, err := a.Auto.ConfirmQueue(ctx, a.Ana, tr.ID); err != nil || n != 1 {
		t.Errorf("confirmar todas: %d %v", n, err)
	}
	if n, err := a.Auto.ConfirmQueue(ctx, a.Ana, tr.ID); err != nil || n != 0 {
		t.Errorf("nada mais a confirmar: %d %v", n, err)
	}
	if err := a.Auto.ConfirmTask(ctx, a.Ana, task.ID); err != nil || len(audited(t, a, "task.confirm")) != 1 {
		t.Errorf("confirmar a que não precisa não faz nada: %v", err)
	}
	next(t, a)
	if got := settled(t, a, tr, 1); got.State != cp.TaskRunning {
		t.Errorf("confirmada, começa: %+v", got)
	}
}

// Sem saber se ela já foi feita, a que voltou de um backup sai da fila sem dizer nada na issue.
func TestRestauradaSaiEmSilencio(t *testing.T) {
	a, tr, _ := full(t)
	db := &aged{Store: a.Store, restored: true}
	a.BuildAuto(db, cptest.Accounts{Username: "ana"})
	asked(t, a, tr, 1, cp.AskedByLabel)
	db.by = (cp.DefaultWaitDays + 1) * 24 * time.Hour
	next(t, a)
	if got := settled(t, a, tr, 1); got.State != cp.TaskCanceled || !strings.Contains(got.Detail, "venceu") || len(a.Commenter.Comments) != 0 {
		t.Errorf("%+v %q", got, a.Commenter.Comments)
	}
}

// Um gatilho com muitas issues não segura os outros do time: a vaga alterna.
func TestAVagaDoTimeAlternaEntreOsGatilhos(t *testing.T) {
	ctx := context.Background()
	a, _, tr := teamAuto(t)
	give(t, a, cp.TeamBudget{Running: 1})
	leo := a.Person(t, "Leo", cp.RoleDev)
	if err := a.Store.AddMember(ctx, "t1", leo.ID, cp.TeamMaintainer); err != nil {
		t.Fatal(err)
	}
	theirs := tr
	theirs.ID, theirs.OwnerID, theirs.SecretHash = "trg-leo", leo.ID, "h2"
	if err := a.Store.CreateTrigger(ctx, theirs); err != nil {
		t.Fatal(err)
	}
	busy, err := a.Svc.CreateSandbox(ctx, a.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude", TeamID: "t1"})
	if err != nil {
		t.Fatal(err)
	}
	cptest.WaitState(t, a.Env, busy.ID, cp.StateRunning)
	for iid := 1; iid <= 4; iid++ {
		start(t, a, tr, iid)
	}
	start(t, a, theirs, 9)

	// Cada volta devolve a vaga e diz quem começou.
	turn := func(running string) (cp.Task, string) {
		t.Helper()
		if _, err := a.Store.GetSandbox(ctx, running); err != nil {
			t.Fatal(err)
		}
		if err := a.Store.UpdateSandbox(ctx, running, cp.StateRunning, cp.StateSuspended, "", ""); err != nil {
			t.Fatal(err)
		}
		next(t, a)
		for _, c := range []struct {
			tr  cp.Trigger
			iid int
		}{{tr, 1}, {tr, 2}, {tr, 3}, {tr, 4}, {theirs, 9}} {
			got := settled(t, a, c.tr, c.iid)
			if got.State == cp.TaskRunning && got.SandboxID != running {
				if sb, _ := a.Store.GetSandbox(ctx, got.SandboxID); sb.State.On() {
					return got, fmt.Sprint(c.iid)
				}
			}
		}
		t.Fatal("ninguém começou")
		return cp.Task{}, ""
	}
	var order []string
	sandbox := busy.ID
	for range 5 {
		task, name := turn(sandbox)
		order, sandbox = append(order, name), task.SandboxID
	}
	if got := strings.Join(order, " "); got != "1 9 2 3 4" {
		t.Errorf("a ordem: %s", got)
	}
}

// Com uma vaga no time, uma rodada tira da fila uma tarefa só.
func TestUmaRodadaNaoTiraMaisDoQueCabe(t *testing.T) {
	ctx := context.Background()
	a, db, tr := teamAuto(t)
	give(t, a, tenBlocking)
	db.hours = 10
	for i, name := range []string{"Leo", "Eva", "Rui"} {
		u := a.Person(t, name, cp.RoleDev)
		if err := a.Store.AddMember(ctx, "t1", u.ID, cp.TeamMember); err != nil {
			t.Fatal(err)
		}
		theirs := tr
		theirs.ID, theirs.OwnerID, theirs.SecretHash = "trg-"+name, u.ID, name
		if err := a.Store.CreateTrigger(ctx, theirs); err != nil {
			t.Fatal(err)
		}
		start(t, a, theirs, 20+i)
	}
	before := len(db.reasons)
	db.hours = 0
	give(t, a, cp.TeamBudget{Running: 1})
	next(t, a)
	if len(a.Sessions.Created) != 1 || len(db.reasons) != before {
		t.Errorf("%d começaram, e %d voltaram à fila", len(a.Sessions.Created), len(db.reasons)-before)
	}
}

// A fila mostra o motivo, a posição no gatilho e o prazo, e uma falha do banco não vira
// uma lista vazia.
func TestAListaDaFila(t *testing.T) {
	ctx := context.Background()
	a, db := withAccounts(t)
	oneRunning(t, a)
	tr, _ := cptest.NewTrigger(t, a)
	cptest.RunningSandbox(t, a.Env)
	start(t, a, tr, 1)
	start(t, a, tr, 2)
	list, err := a.Auto.Queue(ctx, a.Ana)
	if err != nil || len(list) != 2 {
		t.Fatalf("%+v %v", list, err)
	}
	for i, item := range list {
		if item.Kind != automation.QueueTask || item.Position != i+1 || item.Number != i+1 || item.Reason != cp.ReasonLimit || item.TriggerID != tr.ID ||
			item.Deadline == nil || !item.Deadline.Equal(item.Since.AddDate(0, 0, cp.DefaultWaitDays)) || !strings.Contains(item.Detail, "limite") {
			t.Errorf("%d: %+v", i, item)
		}
	}
	if list, err := a.Auto.Queue(ctx, a.Bia); err != nil || len(list) != 0 {
		t.Errorf("de outra pessoa: %+v %v", list, err)
	}
	for _, method := range []string{"ListTriggers", "WaitingTasks", "OpenReviews", "HeldFixes"} {
		db.Fail(method)
		if _, err := a.Auto.Queue(ctx, a.Ana); !errors.Is(err, storetest.ErrInjected) {
			t.Errorf("%s: %v", method, err)
		}
	}
	for _, method := range []string{"GetTask", "CancelWaiting"} {
		db.Fail(method)
		if err := a.Auto.CancelTask(ctx, a.Ana, list[0].ID); !errors.Is(err, storetest.ErrInjected) {
			t.Errorf("cancelar, %s: %v", method, err)
		}
	}
	for _, method := range []string{"WaitingTasks", "CancelWaiting"} {
		db.Fail(method)
		if n, err := a.Auto.CancelQueue(ctx, a.Ana, tr.ID); !errors.Is(err, storetest.ErrInjected) || n != 0 {
			t.Errorf("cancelar todas, %s: %d %v", method, n, err)
		}
	}
	db.Fail("ConfirmWaiting")
	if _, err := a.Auto.ConfirmQueue(ctx, a.Ana, tr.ID); !errors.Is(err, storetest.ErrInjected) {
		t.Errorf("confirmar: %v", err)
	}
	db.Fail()
	if got := settled(t, a, tr, 1); got.State != cp.TaskWaiting || len(a.Commenter.Comments) != 0 {
		t.Errorf("uma falha não muda nada: %+v", got)
	}
}

// Quem espera vaga para revisar aparece na mesma lista, com o mesmo vocabulário.
func TestRevisaoQueEsperaApareceNaFila(t *testing.T) {
	ctx := context.Background()
	e, _ := teamReview(t, cp.TeamBudget{Running: 1})
	if _, err := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude", TeamID: "t1"}); err != nil {
		t.Fatal(err)
	}
	e.wait()
	e.offline()
	e.round()
	list, err := e.Auto.Queue(ctx, e.Ana)
	if err != nil || len(list) != 1 || list[0].Kind != automation.QueueReview || list[0].Reason != cp.ReasonTeamLimit || list[0].Number != 7 ||
		list[0].Since.IsZero() || list[0].Position != 0 || list[0].Deadline != nil || len(list[0].Can) != 0 {
		t.Fatalf("%+v %v", list, err)
	}
}

// A correção do CI que espera a verba também.
func TestCorrecaoQueEsperaApareceNaFila(t *testing.T) {
	e := setupFix(t, 2)
	f := e.fix()
	f.State, f.Detail = cp.FixWatching, noBudget
	f.WaitFor(cp.ReasonTeamBudget, time.Now())
	if _, err := e.Store.PutFix(context.Background(), f); err != nil {
		t.Fatal(err)
	}
	list, err := e.Auto.Queue(context.Background(), e.Ana)
	if err != nil || len(list) != 1 || list[0].Kind != automation.QueueFix || list[0].Reason != cp.ReasonTeamBudget || list[0].Number != 9 || list[0].Detail != noBudget {
		t.Fatalf("%+v %v", list, err)
	}
	e.db.Fail("HeldFixes")
	if _, err := e.Auto.Queue(context.Background(), e.Ana); !errors.Is(err, storetest.ErrInjected) {
		t.Errorf("uma falha do banco: %v", err)
	}
	e.db.Fail("GetTask") // a tela a repete a cada poucos segundos: uma consulta basta
	if list, err := e.Auto.Queue(context.Background(), e.Ana); err != nil || len(list) != 1 || list[0].Title == "" {
		t.Errorf("a tarefa vem junto: %+v %v", list, err)
	}
}

// Com o quadro, sair da fila devolve o cartão; tirado por uma pessoa, ele fica onde está.
func TestCartaoDeQuemSaiDaFila(t *testing.T) {
	ctx := context.Background()
	both(t, func(t *testing.T, f *flowEnv) {
		oneRunning(t, f.AutoEnv)
		busy := cptest.RunningSandbox(t, f.Env)
		for iid := 1; iid <= 4; iid++ {
			f.drag(iid, colQueue, "ana")
			f.at(iid, colQueue, cp.TaskWaiting)
		}
		if err := f.Auto.CancelTask(ctx, f.Ana, f.task(1).ID); err != nil {
			t.Fatal(err)
		}
		f.settle()
		f.at(1, colFailed, cp.TaskCanceled)

		// Outra pessoa tirou o 2 da fila sem a plataforma saber; o 3 foi fechado.
		f.Commenter.Drag(2, colOther, "ana")
		edit(f.AutoEnv, func(i *scm.Issue) error { return nil })
		f.Commenter.Edit = func(iid int, i *scm.Issue) error {
			if iid == 3 {
				i.State, i.ClosedAt = scm.IssueClosed, time.Now().Add(time.Minute)
			}
			return nil
		}
		suspend(t, f.AutoEnv, busy.ID)
		for range 3 {
			next(t, f.AutoEnv)
		}
		f.at(2, colOther, cp.TaskCanceled)
		f.at(3, colDone, cp.TaskCanceled)
		f.at(4, colWorking, cp.TaskRunning)

		// Levar o cartão de novo à fila pede outra vez.
		if _, err := f.Svc.Suspend(ctx, f.Ana, f.task(4).SandboxID); err != nil {
			t.Fatal(err)
		}
		cptest.WaitState(t, f.Env, f.task(4).SandboxID, cp.StateSuspended)
		f.drag(1, colQueue, "ana")
		f.at(1, colWorking, cp.TaskRunning)
	})
}

// Muitos eventos juntos no mesmo gatilho: cada um começa uma vez.
func TestEventosJuntosNaoSeRepetem(t *testing.T) {
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	a.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}, MaxPerUser: 50}, a.Store, a.Prov, cptest.LiveAll{Store: a.Store}, nil)
	a.BuildAuto(a.Store, cptest.Accounts{Username: "ana"})
	tr, secret := newTool(t, a, "")
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			body := []byte(`{"status":"firing","groupKey":"g1","title":"CPU alta","alerts":[{"status":"firing"}]}`)
			if _, err := a.Auto.ReceiveTool(context.Background(), tr.ID, body, secret, ""); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	a.Auto.Wait()
	a.Svc.Wait()
	tasks, err := a.Store.ListTasks(context.Background(), a.Ana.ID)
	if err != nil || len(tasks) != 1 {
		t.Errorf("um alerta, uma tarefa: %d %v", len(tasks), err)
	}
}

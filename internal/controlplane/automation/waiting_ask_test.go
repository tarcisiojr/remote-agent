package automation_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/automation"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/scm"
)

// Este arquivo testa qual pedido se confere em quem esperou, e o que uma saída da fila não
// pode desfazer.

func leftNotices(a cptest.AutoEnv) (n int) {
	for _, c := range a.Commenter.Comments {
		if strings.Contains(c, "saiu da fila") {
			n++
		}
	}
	return n
}

// heldInQueue põe na fila a correção do CI de uma tarefa cujo MR já está aberto.
func heldInQueue(t *testing.T, e *fixing, how string) (busy cp.Sandbox) {
	t.Helper()
	ctx := context.Background()
	if err := e.Store.SetTaskAsk(ctx, e.task.ID, cp.TaskAsk{By: "ana", How: how}); err != nil {
		t.Fatal(err)
	}
	e.Commenter.Closing = []scm.ClosingChange{{Number: 9, CreatedAt: time.Now().Add(time.Second)}}
	suspend(t, e.AutoEnv, e.task.SandboxID)
	oneRunning(t, e.AutoEnv)
	busy = cptest.RunningSandbox(t, e.Env)
	e.screen.mu.Lock()
	e.screen.session = nil
	e.screen.mu.Unlock()
	e.Sessions.InputErr = errors.New("sessão não encontrada")
	e.fails("c1", failure)
	e.want(e.look(), cp.FixWorking, 1, 0, "")
	if got, _ := e.Store.GetTask(ctx, e.task.ID); got.State != cp.TaskWaiting || got.How != cp.AskedToGoOn {
		t.Fatalf("a correção espera a vaga: %+v", got)
	}
	return busy
}

// A tarefa que já andava tem o próprio MR aberto, o cartão em revisão e, às vezes, nem a
// label: nada disso desfaz a correção que espera uma vaga.
func TestCorrecaoQueEsperouNaoEConferidaComoPedido(t *testing.T) {
	ctx := context.Background()
	board := func(e *fixing) {
		e.Commenter.SetBoard(colOther, colQueue, colWorking, colWaiting, colReview, colDone, colFailed)
		e.Commenter.Drag(7, colQueue, "ana")
		if _, err := e.Auto.SetFlow(ctx, e.Ana, e.tr.ID, automation.FlowRequest{BoardID: "1", Stages: allStages}); err != nil {
			e.t.Fatal(err)
		}
		e.wait()
	}
	for how, before := range map[string]func(e *fixing){cp.AskedByLabel: func(*fixing) {}, cp.AskedByCard: board} {
		t.Run(how, func(t *testing.T) {
			e := setupFixWith(t, 2, func(s cp.Store) cp.Store { return s }, func(*fixing) {})
			before(e)
			e.Auto.ChangeOpened(ctx, e.task.SandboxID, scm.CreatedMR{IID: 9, WebURL: "https://gitlab.com/grupo/api/-/merge_requests/9"}, e.task.Branch)
			e.wait()
			if how == cp.AskedByCard && e.Commenter.Column(7) != colReview {
				t.Fatalf("o cartão deveria estar em revisão: %s", e.Commenter.Column(7))
			}
			busy := heldInQueue(t, e, how)
			edit(e.AutoEnv, func(i *scm.Issue) error { i.Labels = nil; return nil })
			sessions := len(e.Sessions.Created)
			suspend(t, e.AutoEnv, busy.ID)
			next(t, e.AutoEnv)
			got := settled(t, e.AutoEnv, e.tr, 7)
			if got.State != cp.TaskRunning || leftNotices(e.AutoEnv) != 0 {
				t.Fatalf("deveria continuar: %s %q, %q", got.State, got.Detail, e.Commenter.Comments)
			}
			if len(e.Sessions.Created) != sessions+1 || !strings.Contains(e.Sessions.Created[sessions], "read_ci_failure") {
				t.Errorf("e o agente recebe a falha: %d sessões", len(e.Sessions.Created)-sessions)
			}
		})
	}
}

// Tirada da fila por uma pessoa, a falha que o agente não recebeu não fica como recebida: ela
// vai quando a tarefa continuar.
func TestCorrecaoTiradaDaFilaNaoFicaComoEntregue(t *testing.T) {
	ctx := context.Background()
	e := setupFix(t, 2)
	busy := heldInQueue(t, e, cp.AskedByLabel)
	if err := e.Auto.CancelTask(ctx, e.Ana, e.task.ID); err != nil {
		t.Fatal(err)
	}
	e.want(e.look(), cp.FixWatching, 0, 0, "antes de o agente receber a falha")
	if c := e.Commenter.Comments; !strings.Contains(c[len(c)-1], "antes de o agente continuar") {
		t.Errorf("a issue não ouve que ela nem começou: %q", c)
	}
	suspend(t, e.AutoEnv, busy.ID)
	if err := e.Auto.HandleNote(ctx, e.tr, automation.NoteInput{Project: "grupo/api", IssueIID: 7, Author: "ana", Body: "continue"}); err != nil {
		t.Fatal(err)
	}
	e.wait()
	e.want(e.look(), cp.FixWorking, 1, 0, "")
}

// Quem fecha a issue com um comentário manda os dois juntos, e o evento do comentário chega
// depois de ela fechar.
func TestFecharComComentarioTiraDaFila(t *testing.T) {
	ctx := context.Background()
	for _, waiting := range []bool{true, false} {
		a, tr, busy := full(t)
		tr.Listen = cp.ListenAll
		at := time.Now().Add(-3 * time.Second)
		if waiting {
			asked(t, a, tr, 1, cp.AskedByIssue)
			at = time.Now()
			time.Sleep(1100 * time.Millisecond) // o evento é tratado noutro segundo
		}
		edit(a, func(i *scm.Issue) error {
			i.State, i.ClosedAt = scm.IssueClosed, at.Truncate(time.Second) // o GitHub conta só os segundos
			return nil
		})
		if err := a.Auto.HandleNote(ctx, tr, automation.NoteInput{Project: "grupo/api", IssueIID: 1, Title: "Bug", Author: "ana", Body: "não precisa mais", At: at}); err != nil {
			t.Fatal(err)
		}
		if got := settled(t, a, tr, 1); got.State != cp.TaskWaiting {
			t.Fatalf("deveria esperar: %+v", got)
		}
		suspend(t, a, busy.ID)
		next(t, a)
		left(t, a, tr, 1, "a issue foi fechada")
	}
}

// Comentar depois não diz que a pessoa viu o MR que outra abriu.
func TestComentarioNaEsperaNaoEscondeOMR(t *testing.T) {
	ctx := context.Background()
	a, tr, busy := full(t)
	asked(t, a, tr, 1, cp.AskedByLabel)
	a.Commenter.Closing = []scm.ClosingChange{{Number: 12, CreatedAt: time.Now()}}
	time.Sleep(1100 * time.Millisecond) // o pedido é comparado em segundos
	if err := a.Auto.HandleNote(ctx, tr, automation.NoteInput{Project: "grupo/api", IssueIID: 1, Author: "ana", Body: "use o Postgres", At: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if got := settled(t, a, tr, 1); got.AskedAt.After(time.Now()) {
		t.Errorf("um relógio adiantado não vale: %v", got.AskedAt)
	}
	suspend(t, a, busy.ID)
	next(t, a)
	left(t, a, tr, 1, "o MR !12")
}

// firstRestored devolve como vinda de um backup só a tarefa da issue 1.
type firstRestored struct{ cp.Store }

func (s firstRestored) WaitingTasks(ctx context.Context) ([]cp.Task, error) {
	list, err := s.Store.WaitingTasks(ctx)
	for i := range list {
		list[i].Restored = list[i].IssueIID == 1
	}
	return list, err
}

// A que não pode ser tentada não gasta a vez do gatilho: quem vem depois dela vai no lugar.
func TestQuemNaoPodeComecarNaoGastaAVez(t *testing.T) {
	ctx := context.Background()
	for _, why := range []string{"restaurada", "conferência falhou"} {
		t.Run(why, func(t *testing.T) {
			a, db, tr := teamAuto(t)
			if why == "restaurada" {
				a.BuildAuto(firstRestored{db}, cptest.Accounts{Username: "ana"})
			}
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
			start(t, a, tr, 1)
			start(t, a, tr, 2)
			start(t, a, theirs, 9)
			if err := a.Store.UpdateSandbox(ctx, busy.ID, cp.StateRunning, cp.StateSuspended, "", ""); err != nil {
				t.Fatal(err)
			}
			if why != "restaurada" {
				a.Commenter.Edit = func(iid int, _ *scm.Issue) error {
					if iid == 1 {
						return errors.New("502")
					}
					return nil
				}
				next(t, a) // só a 1 é tentada, e a conferência dela falha
			}
			next(t, a)
			if second, other := settled(t, a, tr, 2), settled(t, a, theirs, 9); second.State != cp.TaskRunning || other.State != cp.TaskWaiting {
				t.Errorf("a vez era do gatilho que esperava há mais tempo: %s e %s", second.State, other.State)
			}
		})
	}
}

// O dono ligou o quadro com cartões na fila: não importa quem os pôs ali, mas o que saiu dela
// antes de começar não começa.
func TestCartaoQueJaEstavaNaFilaTambemSai(t *testing.T) {
	for _, repo := range []string{"https://gitlab.com/grupo/api.git", "https://github.com/grupo/api.git"} {
		a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
		oneRunning(t, a)
		busy := cptest.RunningSandbox(t, a.Env)
		f := flowOn(t, a, repo)
		for iid := 1; iid <= 2; iid++ {
			a.Commenter.Drag(iid, colQueue, "estranho")
		}
		f.save(automation.FlowRequest{BoardID: "1", Stages: allStages, StartQueued: true})
		f.at(1, colQueue, cp.TaskWaiting)
		f.at(2, colQueue, cp.TaskWaiting)
		f.Commenter.Drag(1, colOther, "estranho")
		suspend(t, a, busy.ID)
		next(t, a)
		next(t, a)
		f.at(1, colOther, cp.TaskCanceled)
		f.at(2, colWorking, cp.TaskRunning)
	}
}

// askedAgain pede o trabalho de novo entre a tarefa sair da fila e a saída ser contada.
type askedAgain struct {
	cp.Store
	again func()
}

func (s *askedAgain) CancelWaiting(ctx context.Context, id, detail string) (cp.Task, error) {
	task, err := s.Store.CancelWaiting(ctx, id, detail)
	if err == nil && s.again != nil {
		s.again()
	}
	return task, err
}

func TestSaidaAtrasadaNaoDesfazOPedidoNovo(t *testing.T) {
	ctx := context.Background()
	both(t, func(t *testing.T, f *flowEnv) {
		oneRunning(t, f.AutoEnv)
		busy := cptest.RunningSandbox(t, f.Env)
		f.drag(1, colQueue, "ana")
		f.at(1, colQueue, cp.TaskWaiting)
		suspend(t, f.AutoEnv, busy.ID)
		db := &askedAgain{Store: f.Store}
		f.BuildAuto(db, cptest.Accounts{Username: "ana"})
		db.again = func() { f.note(1, "faça mesmo assim") }
		if err := f.Auto.CancelTask(ctx, f.Ana, f.task(1).ID); err != nil {
			t.Fatal(err)
		}
		f.settle()
		f.at(1, colWorking, cp.TaskRunning)
		if leftNotices(f.AutoEnv) != 0 {
			t.Errorf("a issue não ouve que saiu da fila quem já trabalha: %q", f.Commenter.Comments)
		}
	})
}

// Um reinício entre a tarefa sair da fila e o cartão ser movido não o deixa preso nela.
func TestReinicioLevaOCartaoDeQuemSaiuDaFila(t *testing.T) {
	ctx := context.Background()
	both(t, func(t *testing.T, f *flowEnv) {
		oneRunning(t, f.AutoEnv)
		cptest.RunningSandbox(t, f.Env)
		for iid := 1; iid <= 2; iid++ {
			f.drag(iid, colQueue, "ana")
			f.at(iid, colQueue, cp.TaskWaiting)
		}
		if _, err := f.Store.CancelWaiting(ctx, f.task(1).ID, "cancelada por Ana"); err != nil {
			t.Fatal(err)
		}
		if err := f.Auto.Reconcile(ctx); err != nil {
			t.Fatal(err)
		}
		f.settle()
		f.at(1, colFailed, cp.TaskCanceled)
		f.at(2, colQueue, cp.TaskWaiting)
	})
}

// Num gatilho que escuta toda issue nova, a label não é o que pede o trabalho.
func TestQuemEscutaTudoNaoPerdeATarefaComALabel(t *testing.T) {
	ctx := context.Background()
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	oneRunning(t, a)
	busy := cptest.RunningSandbox(t, a.Env)
	tr, secret := cptest.NewTrigger(t, a)
	tr, err := a.Auto.UpdateTrigger(ctx, a.Ana, tr.ID, automation.TriggerPatch{Listen: new(cp.ListenAll)})
	if err != nil {
		t.Fatal(err)
	}
	body := strings.ReplaceAll(string(issueHook("ana", 1)), "acme/api", "grupo/api")
	if out, err := a.Auto.ReceiveRepo(ctx, cp.ProviderGitLab, tr.ID, gitlabHeader(secret), []byte(body)); err != nil || out.TaskID == "" {
		t.Fatalf("%+v %v", out, err)
	}
	if got := settled(t, a, tr, 1); got.State != cp.TaskWaiting {
		t.Fatalf("deveria esperar: %+v", got)
	}
	edit(a, func(i *scm.Issue) error { i.Labels = nil; return nil })
	suspend(t, a, busy.ID)
	next(t, a)
	if got := settled(t, a, tr, 1); got.State != cp.TaskRunning {
		t.Errorf("deveria começar: %+v", got)
	}
}

// Levar o cartão de novo à fila é pedir de novo: confirma a que voltou de um backup.
func TestCartaoDeVoltaAFilaConfirmaARestaurada(t *testing.T) {
	both(t, func(t *testing.T, f *flowEnv) {
		oneRunning(t, f.AutoEnv)
		busy := cptest.RunningSandbox(t, f.Env)
		f.drag(1, colQueue, "ana")
		f.at(1, colQueue, cp.TaskWaiting)
		db := &aged{Store: f.Store, restored: true}
		f.BuildAuto(db, cptest.Accounts{Username: "ana"})
		suspend(t, f.AutoEnv, busy.ID)
		f.drag(1, colOther, "ana")
		next(t, f.AutoEnv)
		f.at(1, colOther, cp.TaskWaiting)
		if f.drag(1, colQueue, "estranho"); !db.restored {
			t.Fatal("quem não comanda o agente não confirma")
		}
		f.drag(1, colOther, "ana")
		f.drag(1, colQueue, "ana")
		if db.restored || len(audited(t, f.AutoEnv, "task.confirm")) != 1 {
			t.Fatal("o cartão de volta à fila confirma, uma vez")
		}
		next(t, f.AutoEnv)
		f.at(1, colWorking, cp.TaskRunning)
	})
}

// A troca de sandbox que falha, sem vaga para religar a anterior, também é trabalho que já
// andava.
func TestTrocaQueEsperaVagaNaoEConferidaComoPedido(t *testing.T) {
	ctx := context.Background()
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	bigger(t, a)
	tr, task := runningTask(t, a)
	if err := a.Store.SetTaskAsk(ctx, task.ID, cp.TaskAsk{By: "ana", How: cp.AskedByLabel}); err != nil {
		t.Fatal(err)
	}
	const other = "sbx-outra"
	var once sync.Once
	a.Prov.Fail["create"] = errors.New("nó cheio")
	a.Prov.Hook = func(call string) {
		if strings.HasPrefix(call, "create") { // outra sandbox toma a vaga no meio da troca
			once.Do(func() {
				oneRunning(t, a)
				if err := a.Store.CreateSandbox(ctx, cp.Sandbox{ID: other, OwnerID: a.Ana.ID, Blueprint: "linux-claude", State: cp.StateRunning}, cp.Quota{}); err != nil {
					t.Error(err)
				}
			})
		}
	}
	if _, err := a.Auto.MoveSandbox(ctx, task.SandboxID, "", "maior", "preciso de Docker"); err != nil {
		t.Fatal(err)
	}
	if got := settled(t, a, tr, 7); got.State != cp.TaskWaiting || got.How != cp.AskedToGoOn {
		t.Fatalf("deveria esperar para continuar: %+v", got)
	}
	delete(a.Prov.Fail, "create")
	edit(a, func(i *scm.Issue) error { i.Labels = nil; return nil })
	if err := a.Store.UpdateSandbox(ctx, other, cp.StateRunning, cp.StateSuspended, "", ""); err != nil {
		t.Fatal(err)
	}
	next(t, a)
	if got := settled(t, a, tr, 7); got.State != cp.TaskRunning || leftNotices(a) != 0 {
		t.Errorf("deveria continuar: %+v, %q", got, a.Commenter.Comments)
	}
}

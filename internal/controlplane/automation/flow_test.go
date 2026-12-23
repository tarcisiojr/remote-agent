package automation_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/automation"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/provider"
	"remote-agents/internal/controlplane/scm"
	"remote-agents/internal/protocol"
)

// Colunas do quadro dos testes, com os IDs que o GitLab usa.
const (
	colQueue   = "label:Fila"
	colWorking = "label:Fazendo"
	colWaiting = "label:Aguardando"
	colReview  = "label:Revisão"
	colDone    = "label:Feito"
	colFailed  = "label:Falhou"
	colOther   = "label:Ideias"
)

var allStages = map[string]string{
	cp.StageQueue: colQueue, cp.StageWorking: colWorking, cp.StageWaiting: colWaiting,
	cp.StageReview: colReview, cp.StageDone: colDone, cp.StageFailed: colFailed,
}

// flowEnv é um gatilho da Ana que acompanha um quadro.
type flowEnv struct {
	cptest.AutoEnv
	t       *testing.T
	trigger cp.Trigger
	secret  string
	now     time.Time
	project string
}

func flowOn(t *testing.T, a cptest.AutoEnv, repo string) *flowEnv {
	t.Helper()
	a.Commenter.SetBoard(colOther, colQueue, colWorking, colWaiting, colReview, colDone, colFailed)
	tr, secret, err := a.Auto.CreateTrigger(context.Background(), a.Ana, automation.CreateTriggerRequest{RepoURL: repo, Blueprint: "linux-claude"})
	if err != nil {
		t.Fatal(err)
	}
	a.Commenter.KeepsClosed = tr.Provider == cp.ProviderGitHub
	f := &flowEnv{AutoEnv: a, t: t, trigger: tr, secret: secret, now: time.Now(), project: "grupo/api"}
	f.save(automation.FlowRequest{BoardID: "1", Stages: allStages})
	return f
}

func gitlabFlow(t *testing.T) *flowEnv {
	return flowOn(t, cptest.SetupAuto(t, cptest.Accounts{Username: "ana"}), "https://gitlab.com/grupo/api.git")
}

func githubFlow(t *testing.T) *flowEnv {
	return flowOn(t, cptest.SetupAuto(t, cptest.Accounts{Username: "ana"}), "https://github.com/grupo/api.git")
}

func (f *flowEnv) save(req automation.FlowRequest) {
	f.t.Helper()
	if _, err := f.Auto.SetFlow(context.Background(), f.Ana, f.trigger.ID, req); err != nil {
		f.t.Fatal(err)
	}
	f.settle()
}

func (f *flowEnv) settle() {
	f.Auto.Wait()
	f.Svc.Wait()
}

// drag move o cartão e entrega o aviso do servidor: o webhook, no GitLab, ou a
// consulta seguinte, no GitHub.
func (f *flowEnv) drag(iid int, column, by string) string {
	f.t.Helper()
	from := f.Commenter.Column(iid)
	f.Commenter.Drag(iid, column, by)
	if f.trigger.Provider == cp.ProviderGitHub {
		f.poll()
		return f.lastEvent()
	}
	return f.hook(iid, from, column, by)
}

func hookBody(iid int, from, to, by string) string {
	label := func(c string) string {
		if c == "" {
			return ""
		}
		return fmt.Sprintf(`{"title":%q}`, strings.TrimPrefix(c, "label:"))
	}
	body := fmt.Sprintf(`{"object_kind":"issue","user":{"username":%q},"project":{"path_with_namespace":"grupo/api"},
		"object_attributes":{"iid":%d,"title":"Bug","action":"update","url":"https://gitlab.com/grupo/api/-/issues/%d"},
		"labels":[%s],"changes":{"labels":{"previous":[%s],"current":[%s]}}}`, by, iid, iid, label(to), label(from), label(to))
	return body
}

func (f *flowEnv) hook(iid int, from, to, by string) string {
	f.t.Helper()
	out, err := f.Auto.ReceiveRepo(context.Background(), cp.ProviderGitLab, f.trigger.ID, gitlabHeader(f.secret), []byte(strings.ReplaceAll(hookBody(iid, from, to, by), "grupo/api", f.project)))
	if err != nil {
		f.t.Fatal(err)
	}
	f.settle()
	return out.Result
}

// poll é a consulta de um minuto depois da anterior, sem a folga do relógio.
func (f *flowEnv) poll() {
	f.t.Helper()
	f.age()
	f.now = f.now.Add(2 * time.Hour)
	if err := f.Auto.PollBoards(context.Background(), f.now); err != nil {
		f.t.Fatal(err)
	}
	f.settle()
}

// age faz os cartões parecerem vistos há tempo e vence as novas tentativas.
func (f *flowEnv) age() {
	f.t.Helper()
	ctx := context.Background()
	cards, err := f.Store.FlowCards(ctx, f.trigger.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	for _, c := range cards {
		c.SeenAt, c.NextTry = c.SeenAt.Add(-time.Hour), time.Now().Add(-time.Second)
		if err := f.Store.PutFlowCard(ctx, c); err != nil {
			f.t.Fatal(err)
		}
	}
}

// retry vence a espera e tenta de novo o que falta mover.
func (f *flowEnv) retry() {
	f.t.Helper()
	f.age()
	if err := f.Auto.PlaceDue(context.Background()); err != nil {
		f.t.Fatal(err)
	}
	f.settle()
}

func (f *flowEnv) saved() cp.Trigger {
	f.t.Helper()
	tr, err := f.Store.GetTrigger(context.Background(), f.trigger.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	return tr
}

func (f *flowEnv) lastEvent() string { return f.saved().LastEvent }

func (f *flowEnv) task(iid int) cp.Task {
	f.t.Helper()
	task, err := f.Store.FindTaskByIssue(context.Background(), f.trigger.ID, iid)
	if err != nil {
		f.t.Fatalf("tarefa da issue %d: %v", iid, err)
	}
	return task
}

func (f *flowEnv) noTask(iid int) {
	f.t.Helper()
	if task, err := f.Store.FindTaskByIssue(context.Background(), f.trigger.ID, iid); !errors.Is(err, cp.ErrNotFound) {
		f.t.Fatalf("a issue %d não devia ter tarefa: %+v, %v", iid, task, err)
	}
}

func (f *flowEnv) at(iid int, column, state string) {
	f.t.Helper()
	if got := f.Commenter.Column(iid); got != column {
		f.t.Fatalf("o cartão %d está em %q, esperado %q; aviso %q", iid, got, column, f.saved().FlowError)
	}
	if got := f.task(iid); got.State != state {
		f.t.Fatalf("a tarefa %d está %q (%s), esperado %q", iid, got.State, got.Detail, state)
	}
}

func (f *flowEnv) note(iid int, body string) {
	f.t.Helper()
	if err := f.Auto.HandleNote(context.Background(), f.saved(), automation.NoteInput{Project: "grupo/api", IssueIID: iid, Author: "ana", Body: body}); err != nil {
		f.t.Fatal(err)
	}
	f.settle()
}

func (f *flowEnv) ask(iid int) {
	f.t.Helper()
	task := f.task(iid)
	if _, err := f.Auto.AskIssue(context.Background(), task.SandboxID, task.Session, "Qual banco?"); err != nil {
		f.t.Fatal(err)
	}
	f.settle()
}

func (f *flowEnv) reply(iid int, text string) {
	f.t.Helper()
	task := f.task(iid)
	if _, err := f.Auto.ReplyIssue(context.Background(), task.SandboxID, task.Session, text); err != nil {
		f.t.Fatal(err)
	}
	f.settle()
}

func (f *flowEnv) openChange(iid int) {
	f.t.Helper()
	f.Auto.ChangeOpened(context.Background(), f.task(iid).SandboxID, scm.CreatedMR{}, "")
	f.settle()
}

func (f *flowEnv) closeChange(iid int, merged bool, by string) {
	f.t.Helper()
	err := f.Auto.HandleClose(context.Background(), f.saved(), automation.CloseInput{Project: "grupo/api", MRIID: 3, URL: "u", Branch: automation.TaskBranch(iid), Merged: merged, Author: by})
	if err != nil {
		f.t.Fatal(err)
	}
	f.settle()
}

func (f *flowEnv) inputs() string { return strings.Join(f.Sessions.Inputs, "\n") }

// both roda o cenário nos dois servidores: o comportamento é o mesmo.
func both(t *testing.T, run func(t *testing.T, f *flowEnv)) {
	t.Run("gitlab", func(t *testing.T) { run(t, gitlabFlow(t)) })
	t.Run("github", func(t *testing.T) { run(t, githubFlow(t)) })
}

func TestTarefaAndaNoQuadroDaFilaAteConcluir(t *testing.T) {
	both(t, func(t *testing.T, f *flowEnv) {
		f.drag(7, colQueue, "ana")
		f.at(7, colWorking, cp.TaskRunning)
		if cmd := f.Sessions.Created[0]; !strings.Contains(cmd, "Sprint") || !strings.Contains(cmd, "Esperando resposta") {
			t.Errorf("o agente sabe das etapas: %s", cmd)
		}
		f.ask(7)
		f.at(7, colWaiting, cp.TaskRunning)
		f.note(7, "use o Postgres")
		f.at(7, colWorking, cp.TaskRunning)
		f.reply(7, "Comecei pelo esquema.")
		f.at(7, colWorking, cp.TaskRunning)
		f.openChange(7)
		f.at(7, colReview, cp.TaskRunning)
		f.note(7, "falta um teste")
		f.at(7, colWorking, cp.TaskRunning)
		f.reply(7, "Teste incluído.")
		f.at(7, colReview, cp.TaskRunning)
		f.closeChange(7, true, "bia")
		f.at(7, colDone, cp.TaskDone)
		if got := f.saved().FlowError; got != "" {
			t.Errorf("aviso: %q", got)
		}
		// Nada do que a plataforma moveu volta como ordem.
		sent := len(f.Sessions.Inputs)
		f.poll()
		if len(f.Sessions.Inputs) != sent || len(f.Sessions.Created) != 1 {
			t.Errorf("a plataforma obedeceu a si mesma: %v %v", f.Sessions.Inputs, f.Sessions.Created)
		}
	})
}

// O agente que pergunta assim que recebe a mensagem não perde a etapa para quem a
// entregou.
func TestAgenteQuePerguntaNaHoraEsperaResposta(t *testing.T) {
	f := gitlabFlow(t)
	ctx, asked := context.Background(), 0
	f.Sessions.Answer = func() {
		tasks, err := f.Store.ListTasks(ctx, f.Ana.ID)
		if err == nil && len(tasks) == 1 {
			_, err = f.Auto.AskIssue(ctx, tasks[0].SandboxID, "issue-7", "Qual banco?")
		}
		if err != nil {
			t.Error(err)
		}
		asked++
	}
	f.drag(7, colQueue, "ana")
	f.at(7, colWaiting, cp.TaskRunning)
	f.note(7, "Postgres")
	f.at(7, colWaiting, cp.TaskRunning)
	if asked != 2 {
		t.Fatalf("o agente recebeu %d mensagens", asked)
	}
}

func TestMovimentoRepetidoOuDaPlataformaNaoViraOrdem(t *testing.T) {
	f := gitlabFlow(t)
	f.drag(7, colQueue, "ana")
	first := f.task(7)
	// O GitLab repete o aviso, e conta também o movimento da plataforma, com a
	// conta da Ana.
	f.hook(7, "", colQueue, "ana")
	f.hook(7, colQueue, colWorking, "ana")
	f.hook(7, colQueue, colWorking, "ana")
	if got := f.task(7); got.ID != first.ID || len(f.Sessions.Created) != 1 || len(f.Sessions.Inputs) != 0 {
		t.Fatalf("%+v %v %v", got, f.Sessions.Created, f.Sessions.Inputs)
	}
	f.at(7, colWorking, cp.TaskRunning)
}

func TestReinicioNoMeioDeUmMovimento(t *testing.T) {
	ctx := context.Background()
	both(t, func(t *testing.T, f *flowEnv) {
		f.drag(7, colQueue, "ana")
		// Parou depois de mover e antes de registrar.
		card, _ := f.Store.FlowCard(ctx, f.trigger.ID, 7)
		card.Seen, card.Want = colQueue, cp.StageWorking
		if err := f.Store.PutFlowCard(ctx, card); err != nil {
			t.Fatal(err)
		}
		moves := len(f.Commenter.Placed())
		if f.trigger.Provider == cp.ProviderGitLab {
			f.hook(7, colQueue, colWorking, "ana")
		} else {
			f.poll()
		}
		if len(f.Sessions.Inputs) != 0 {
			t.Fatalf("o próprio movimento virou ordem: %v", f.Sessions.Inputs)
		}
		// Parou antes de mover: a rodada seguinte termina.
		f.Commenter.Drag(7, colQueue, "ana")
		card.Seen, card.Want = colQueue, cp.StageWorking
		if err := f.Store.PutFlowCard(ctx, card); err != nil {
			t.Fatal(err)
		}
		f.retry()
		f.at(7, colWorking, cp.TaskRunning)
		if got := len(f.Commenter.Placed()); got != moves+1 {
			t.Errorf("movimentos: %d, esperado %d", got, moves+1)
		}
	})
}

func TestPessoaRetomaPausaEConcluiPeloQuadro(t *testing.T) {
	both(t, func(t *testing.T, f *flowEnv) {
		f.drag(7, colQueue, "ana")
		f.openChange(7)
		f.at(7, colReview, cp.TaskRunning)

		// Arrastar de volta retoma, e o agente lê o que há de novo.
		out := f.drag(7, colQueue, "ana")
		f.at(7, colWorking, cp.TaskRunning)
		if !strings.Contains(out, "retomada") || !strings.Contains(f.inputs(), "get_ticket") {
			t.Fatalf("%q %q", out, f.inputs())
		}

		// Fora do fluxo, a plataforma para de mover, mas a tarefa segue.
		if out := f.drag(7, colOther, "ana"); !strings.Contains(out, "saiu do fluxo") {
			t.Fatal(out)
		}
		f.ask(7)
		f.at(7, colOther, cp.TaskRunning)
		f.drag(7, colWorking, "ana")
		f.ask(7)
		f.at(7, colWaiting, cp.TaskRunning)

		// Levar a uma etapa que não é ordem só muda a etapa.
		sent := len(f.Sessions.Inputs)
		f.drag(7, colReview, "ana")
		if len(f.Sessions.Inputs) != sent {
			t.Fatal("ir para a revisão não é uma ordem")
		}

		f.drag(7, colDone, "ana")
		f.at(7, colDone, cp.TaskDone)
		if _, err := f.Store.GetSandbox(context.Background(), f.task(7).SandboxID); err != nil {
			t.Fatalf("concluir não apaga a sandbox na hora: %v", err)
		}
		f.drag(7, colWorking, "ana")
		f.at(7, colWorking, cp.TaskRunning)
	})
}

func TestFecharAIssueConclui(t *testing.T) {
	t.Run("github", func(t *testing.T) {
		f := githubFlow(t)
		f.drag(7, colQueue, "ana")
		f.Commenter.Close(7, "ana")
		f.poll()
		f.at(7, colDone, cp.TaskDone)
		f.poll()
		f.at(7, colDone, cp.TaskDone)
	})
	t.Run("gitlab", func(t *testing.T) {
		f := gitlabFlow(t)
		f.drag(7, colQueue, "ana")
		f.Commenter.Drag(7, "state:closed", "ana")
		f.Commenter.Close(7, "ana")
		body := `{"object_kind":"issue","user":{"username":"ana"},"project":{"path_with_namespace":"grupo/api"},"object_attributes":{"iid":7,"action":"close"}}`
		if _, err := f.Auto.ReceiveRepo(context.Background(), cp.ProviderGitLab, f.trigger.ID, gitlabHeader(f.secret), []byte(body)); err != nil {
			t.Fatal(err)
		}
		f.settle()
		if got := f.task(7); got.State != cp.TaskDone {
			t.Fatalf("%+v", got)
		}
	})
}

func TestQuemNaoComandaNaoMoveOAgente(t *testing.T) {
	both(t, func(t *testing.T, f *flowEnv) {
		if out := f.drag(7, colQueue, "bia"); !strings.Contains(out, "bia") || !strings.Contains(out, "não pode acionar") {
			t.Fatal(out)
		}
		f.noTask(7)
		f.drag(8, colQueue, "ana")
		f.openChange(8)
		f.drag(8, colQueue, "bia")
		f.at(8, colQueue, cp.TaskRunning) // ninguém briga pelo cartão
		if len(f.Sessions.Inputs) != 0 {
			t.Fatalf("a bia comandou: %v", f.Sessions.Inputs)
		}
		f.drag(8, colDone, "bia")
		f.at(8, colDone, cp.TaskRunning)
	})
}

func TestQuemMoveCartoesComandaSeODonoEAOrganizacaoDeixarem(t *testing.T) {
	ctx := context.Background()
	f := gitlabFlow(t)
	req := automation.FlowRequest{BoardID: "1", Stages: allStages, AnyMover: true}
	if _, err := f.Auto.SetFlow(ctx, f.Ana, f.trigger.ID, req); !errors.Is(err, cp.ErrInvalidInput) {
		t.Fatalf("a organização não deixa: %v", err)
	}
	allow := func(ok bool) {
		org, err := f.Store.Organization(ctx)
		if err != nil {
			t.Fatal(err)
		}
		org.Policy.BoardMovers = ok
		if err := f.Store.SetOrganization(ctx, org); err != nil {
			t.Fatal(err)
		}
	}
	allow(true)
	f.save(req)
	f.drag(7, colQueue, "bia")
	f.at(7, colWorking, cp.TaskRunning)
	if cmd := f.Sessions.Created[0]; !strings.Contains(cmd, "<texto_da_issue>") {
		t.Errorf("o texto continua sendo de um estranho: %s", cmd)
	}
	// Proibir depois vale na hora.
	allow(false)
	f.drag(8, colQueue, "bia")
	f.noTask(8)
}

// Sem saber quem moveu, vale quem escreveu a issue.
func TestMovimentoSemAutor(t *testing.T) {
	f := githubFlow(t)
	if out := f.drag(7, colQueue, ""); !strings.Contains(out, "visitante") {
		t.Fatal(out)
	}
	f.noTask(7)
	f.Commenter.Opener = "ana"
	f.drag(8, colQueue, "")
	f.at(8, colWorking, cp.TaskRunning)
}

func TestLigarOFluxoNaoDisparaOsCartoesAntigos(t *testing.T) {
	both(t, func(t *testing.T, f *flowEnv) {
		for iid := 1; iid <= 3; iid++ {
			f.Commenter.Drag(iid, colQueue, "bia")
		}
		req := automation.FlowRequest{BoardID: "1", Stages: allStages}
		check, err := f.Auto.CheckFlow(context.Background(), f.Ana, f.trigger.ID, req)
		if err != nil || check.Queued != 3 || check.Polled != (f.trigger.Provider == cp.ProviderGitHub) {
			t.Fatalf("%+v, %v", check, err)
		}
		f.save(req)
		f.poll()
		f.noTask(1)
		// Tirar e pôr de novo dispara.
		f.drag(2, colOther, "ana")
		f.drag(2, colQueue, "ana")
		f.at(2, colWorking, cp.TaskRunning)

		// Com a confirmação do dono, os outros começam, na ordem do quadro.
		req.StartQueued = true
		f.save(req)
		f.next()
		f.next()
		if first, third := f.task(1), f.task(3); first.State != cp.TaskRunning || third.State != cp.TaskRunning || first.CreatedAt.After(third.CreatedAt) {
			t.Fatalf("%+v %+v", first, third)
		}
	})
}

func (f *flowEnv) next() {
	f.t.Helper()
	if err := f.Auto.StartWaiting(context.Background()); err != nil {
		f.t.Fatal(err)
	}
	f.settle()
}

func TestFilaCheiaNaoLigaUmaSandboxPorCartao(t *testing.T) {
	f := githubFlow(t)
	oneRunning(t, f.AutoEnv)
	for iid := 1; iid <= 20; iid++ {
		f.Commenter.Drag(iid, colQueue, "ana")
	}
	f.poll()
	f.next()
	f.next()
	f.at(1, colWorking, cp.TaskRunning)
	for iid := 2; iid <= 20; iid++ {
		f.at(iid, colQueue, cp.TaskWaiting)
	}
	list, _ := f.Store.ListSandboxes(context.Background(), cp.Everything)
	if len(list) != 1 {
		t.Fatalf("sandboxes: %d", len(list))
	}
	suspend(t, f.AutoEnv, f.task(1).SandboxID)
	f.next()
	f.at(2, colWorking, cp.TaskRunning)
	f.at(3, colQueue, cp.TaskWaiting)

	// Concluir pelo quadro uma que nem começou a tira da fila.
	f.drag(3, colDone, "ana")
	f.at(3, colDone, cp.TaskDone)
}

// O total de sandboxes da pessoa também só adia as tarefas do quadro.
func TestLimiteTotalDeSandboxesAdiaATarefaDoQuadro(t *testing.T) {
	f := gitlabFlow(t)
	l := f.Svc.DefaultLimits()
	l.SandboxesPerUser = 1
	if err := f.Store.SetLimits(context.Background(), &l); err != nil {
		t.Fatal(err)
	}
	f.drag(1, colQueue, "ana")
	f.drag(2, colQueue, "ana")
	f.at(2, colQueue, cp.TaskWaiting)
	if got := f.task(2).Detail; !strings.Contains(got, "remover uma") {
		t.Error(got)
	}
}

func TestFalhaDaTarefaApareceNoQuadroENaIssue(t *testing.T) {
	both(t, func(t *testing.T, f *flowEnv) {
		f.Sessions.CreateErr = errors.New("segredo interno")
		f.drag(7, colQueue, "ana")
		f.at(7, colFailed, cp.TaskFailed)
		if n := len(f.Commenter.Comments); n != 1 || strings.Contains(f.Commenter.Comments[0], "segredo interno") || !strings.Contains(f.Commenter.Comments[0], colQueue) {
			t.Fatalf("comentários: %v", f.Commenter.Comments)
		}
		// A resposta a um comentário não repete o aviso da falha.
		f.note(7, "tente de novo")
		if n := len(f.Commenter.Comments); n != 2 {
			t.Fatalf("comentários: %v", f.Commenter.Comments)
		}
		f.Sessions.CreateErr = nil
		f.drag(7, colQueue, "ana")
		f.at(7, colWorking, cp.TaskRunning)
	})
}

func TestFalhaAoMoverNaoParaATarefa(t *testing.T) {
	for name, tc := range map[string]struct {
		err  error
		want string
	}{
		"sem permissão":      {scm.ErrUnauthorized, "não alcança o quadro"},
		"limite de uso":      {scm.ErrRateLimited, "limite de uso"},
		"fora do ar":         {errors.New("conexão recusada em 10.0.0.1"), "não respondeu"},
		"coluna sumiu":       {&scm.ColumnError{Column: "x"}, "não existe mais no quadro"},
		"quadro apagado":     {scm.ErrBoardGone, "não existe mais"},
		"quadro não ligado":  {scm.ErrBoardUnlinked, "ligue-o ao repositório"},
		"quadro enorme":      {scm.ErrBoardTooBig, "mais de"},
		"cartão fora dali":   {scm.ErrNoCard, "não está no quadro"},
		"sem conta":          {&cp.AccountMissingError{}, ""},
		"repositório negado": {&cp.RepoDeniedError{}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			f := gitlabFlow(t)
			f.Commenter.FailBoard("PlaceCard", tc.err)
			f.drag(7, colQueue, "ana")
			f.at(7, colQueue, cp.TaskRunning)
			got := f.saved().FlowError
			if !strings.Contains(got, "issue #7") || !strings.Contains(got, tc.want) || strings.Contains(got, "10.0.0.1") {
				t.Fatalf("aviso: %q", got)
			}
			if errors.Is(tc.err, scm.ErrNoCard) {
				return // não há o que tentar de novo
			}
			f.Commenter.FailBoard("PlaceCard", nil)
			f.retry()
			f.at(7, colWorking, cp.TaskRunning)
			if got := f.saved().FlowError; got != "" {
				t.Fatalf("o aviso devia sumir: %q", got)
			}
		})
	}
}

func TestDesisteDeMoverAteSalvaremOFluxo(t *testing.T) {
	ctx := context.Background()
	f := gitlabFlow(t)
	f.Commenter.FailBoard("PlaceCard", scm.ErrUnauthorized)
	f.drag(7, colQueue, "ana")
	for range 20 {
		f.retry()
	}
	card, _ := f.Store.FlowCard(ctx, f.trigger.ID, 7)
	if card.Want != cp.StageWorking || card.NextTry.Before(time.Now().Add(24*time.Hour)) {
		t.Fatalf("%+v", card)
	}
	f.Commenter.FailBoard("PlaceCard", nil)
	f.save(automation.FlowRequest{BoardID: "1", Stages: allStages})
	if err := f.Auto.PlaceDue(ctx); err != nil {
		t.Fatal(err)
	}
	f.settle()
	f.at(7, colWorking, cp.TaskRunning)

	// Uma etapa que perdeu a coluna não deixa nada pendente.
	f.Commenter.FailBoard("PlaceCard", scm.ErrRateLimited)
	f.openChange(7)
	f.save(automation.FlowRequest{BoardID: "1", Stages: map[string]string{cp.StageQueue: colQueue, cp.StageReview: ""}})
	f.retry()
	if card, _ := f.Store.FlowCard(ctx, f.trigger.ID, 7); card.Want != "" || card.Stage != cp.StageReview {
		t.Fatalf("%+v", card)
	}
	f.at(7, colWorking, cp.TaskRunning)
}

// Se o aviso do movimento se perdeu, a plataforma aceita onde a pessoa deixou.
func TestNaoBrigaComQuemMoveu(t *testing.T) {
	f := gitlabFlow(t)
	f.drag(7, colQueue, "ana")
	f.Commenter.Drag(7, colOther, "ana")
	f.ask(7)
	for range 4 {
		f.retry()
	}
	f.at(7, colOther, cp.TaskRunning)
	card, _ := f.Store.FlowCard(context.Background(), f.trigger.ID, 7)
	if !card.Paused || card.Want != "" || card.Seen != colOther {
		t.Fatalf("%+v", card)
	}
}

func TestQuadroIlegivelAvisaODono(t *testing.T) {
	t.Run("gitlab", func(t *testing.T) {
		f := gitlabFlow(t)
		f.Commenter.FailBoard("Card", scm.ErrUnauthorized)
		if out := f.drag(7, colQueue, "ana"); !strings.Contains(out, "não alcança o quadro") {
			t.Fatal(out)
		}
		if got := f.saved().FlowError; !strings.Contains(got, "Mova o cartão de novo") {
			t.Fatal(got)
		}
		f.Commenter.FailBoard("Card", nil)
		f.drag(7, colOther, "ana")
		f.drag(7, colQueue, "ana")
		if got := f.saved().FlowError; got != "" {
			t.Fatal(got)
		}
		f.at(7, colWorking, cp.TaskRunning)
	})
	t.Run("github", func(t *testing.T) {
		f := githubFlow(t)
		f.Commenter.FailBoard("Cards", scm.ErrRateLimited)
		f.drag(7, colQueue, "ana")
		if got := f.saved().FlowError; !strings.Contains(got, "limite de uso") {
			t.Fatal(got)
		}
		f.noTask(7)
		// Antes da hora, não consulta de novo.
		f.Commenter.FailBoard("Cards", nil)
		if err := f.Auto.PollBoards(context.Background(), f.now.Add(2*time.Minute)); err != nil {
			t.Fatal(err)
		}
		f.settle()
		f.noTask(7)
		f.poll()
		f.at(7, colWorking, cp.TaskRunning)
		if got := f.saved().FlowError; got != "" {
			t.Fatal(got)
		}
		for _, method := range []string{"Board", "CardMover"} {
			f.Commenter.FailBoard(method, errors.New("fora do ar"))
			f.Commenter.Drag(8, colQueue, "ana")
			f.poll()
			f.noTask(8)
			f.Commenter.FailBoard(method, nil)
		}
		f.poll()
		f.task(8)
	})
}

func TestCartaoQueSaiDoQuadro(t *testing.T) {
	ctx := context.Background()
	f := githubFlow(t)
	f.drag(7, colQueue, "bia") // recusado, e guardado
	f.drag(8, colQueue, "ana")
	f.Commenter.RemoveCard(7)
	f.Commenter.RemoveCard(8)
	f.poll()
	if _, err := f.Store.FlowCard(ctx, f.trigger.ID, 7); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("esquecido: %v", err)
	}
	if card, err := f.Store.FlowCard(ctx, f.trigger.ID, 8); err != nil || card.Stage != cp.StageWorking {
		t.Fatalf("a tarefa segue: %+v, %v", card, err)
	}
	// De volta ao quadro, é uma entrada nova.
	f.drag(7, colQueue, "ana")
	f.next()
	f.at(7, colWorking, cp.TaskRunning)
}

func TestIssueReabertaSoAtualiza(t *testing.T) {
	f := githubFlow(t)
	f.drag(7, colQueue, "ana")
	f.Commenter.Close(7, "ana")
	f.poll()
	card := func() cp.FlowCard {
		c, err := f.Store.FlowCard(context.Background(), f.trigger.ID, 7)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	if !card().Closed {
		t.Fatal("fechada")
	}
	// O comentário retoma, e no GitHub a issue continua fechada.
	f.note(7, "faltou um caso")
	f.at(7, colWorking, cp.TaskRunning)
	f.poll()
	f.at(7, colWorking, cp.TaskRunning)
	f.Commenter.Reopen(7)
	f.poll()
	f.at(7, colWorking, cp.TaskRunning)
	if card().Closed {
		t.Fatal("reaberta")
	}
}

func TestTarefaPelaLabelTambemAndaNoQuadro(t *testing.T) {
	f := gitlabFlow(t)
	f.Commenter.Drag(7, colOther, "ana")
	f.hook(7, "", "agent", "ana") // a label do gatilho não é uma coluna
	f.at(7, colWorking, cp.TaskRunning)
}

func TestAcoesDoAgenteNaoViramOrdem(t *testing.T) {
	ctx := context.Background()
	f := gitlabFlow(t)
	f.drag(7, colQueue, "ana")
	task := f.task(7)
	f.Commenter.OnMove(func(iid int, column string) { f.Commenter.Drag(iid, colOther, "ana") })
	if _, _, err := f.Auto.MoveIssue(ctx, task.SandboxID, task.Session, "Pronto"); err != nil {
		t.Fatal(err)
	}
	f.hook(7, colWorking, colOther, "ana")
	card, _ := f.Store.FlowCard(ctx, f.trigger.ID, 7)
	if card.Paused || card.Seen != colOther || card.Stage != cp.StageWorking {
		t.Fatalf("%+v", card)
	}
	// A etapa seguinte continua de onde o agente deixou.
	f.openChange(7)
	f.at(7, colReview, cp.TaskRunning)
	if _, _, err := f.Auto.MoveIssue(ctx, task.SandboxID, task.Session, "não existe"); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("coluna que não existe: %v", err)
	}
	for _, err := range []error{scm.ErrNoCard, errors.New("fora do ar")} { // a ação já valeu
		f.Commenter.FailBoard("Card", err)
		if _, err := f.Auto.UpdateIssue(ctx, task.SandboxID, task.Session, scm.IssueChange{AddLabels: []string{"bug"}}); err != nil {
			t.Fatal(err)
		}
	}
}

// Com o agente no meio do trabalho, mover o cartão não manda outra mensagem.
func TestMoverDuranteOTrabalhoNaoInterrompe(t *testing.T) {
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	live := cptest.LiveAll{Store: a.Store, Sessions: []protocol.SessionInfo{{Name: "issue-7"}}}
	a.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}, MaxPerUser: 5}, a.Store, a.Prov, live, nil)
	a.BuildAuto(a.Store, cptest.Accounts{Username: "ana"})
	f := flowOn(t, a, "https://gitlab.com/grupo/api.git")
	f.drag(7, colQueue, "ana")
	if out := f.drag(7, colQueue, "ana"); !strings.Contains(out, "já cuida") {
		t.Fatal(out)
	}
	f.at(7, colQueue, cp.TaskRunning) // e o cartão fica onde a pessoa pôs
	if len(f.Sessions.Inputs) != 0 {
		t.Fatal(f.Sessions.Inputs)
	}
	live.Sessions[0].Alert = &protocol.SessionAlert{Kind: protocol.AlertDone}
	f.drag(7, colWorking, "ana")
	if len(f.Sessions.Inputs) != 1 {
		t.Fatalf("parado, ele retoma: %v", f.Sessions.Inputs)
	}
}

func TestMRRecusadoPeloQuadroVoltaATrabalhar(t *testing.T) {
	f := gitlabFlow(t)
	f.drag(7, colQueue, "ana")
	f.openChange(7)
	f.closeChange(7, false, "ana")
	f.at(7, colWorking, cp.TaskRunning)
	f.reply(7, "O que faltou?") // sem MR, não há revisão
	f.at(7, colWorking, cp.TaskRunning)
}

func TestLimiteDeInstrucoesValeNoQuadro(t *testing.T) {
	f := gitlabFlow(t)
	l := f.Svc.DefaultLimits()
	l.NotesPerHour = 1
	if err := f.Store.SetLimits(context.Background(), &l); err != nil {
		t.Fatal(err)
	}
	f.drag(7, colQueue, "ana")
	f.openChange(7)
	f.drag(7, colQueue, "ana")
	f.openChange(7)
	if out := f.drag(7, colQueue, "ana"); !strings.Contains(out, "limite de 1") {
		t.Fatal(out)
	}
	if len(f.Sessions.Inputs) != 1 {
		t.Fatal(f.Sessions.Inputs)
	}
}

func TestSoODonoConfiguraOFluxo(t *testing.T) {
	ctx := context.Background()
	f := gitlabFlow(t)
	req := automation.FlowRequest{BoardID: "1", Stages: allStages}
	for _, action := range []struct {
		name string
		call func(cp.User) error
	}{
		{"quadros", func(u cp.User) error { _, err := f.Auto.FlowBoards(ctx, u, f.trigger.ID); return err }},
		{"conferir", func(u cp.User) error { _, err := f.Auto.CheckFlow(ctx, u, f.trigger.ID, req); return err }},
		{"ligar", func(u cp.User) error { _, err := f.Auto.SetFlow(ctx, u, f.trigger.ID, req); return err }},
		{"desligar", func(u cp.User) error { _, err := f.Auto.ClearFlow(ctx, u, f.trigger.ID); return err }},
	} {
		name, call := action.name, action.call
		for _, u := range []cp.User{f.Bia, f.Admin} {
			if err := call(u); err == nil {
				t.Errorf("%s: %s não é o dono", name, u.Name)
			}
		}
		if err := call(f.Ana); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if f.saved().Flow != nil {
		t.Error("desligado")
	}
	sch := cptest.NewSchedule(t, f.AutoEnv)
	if _, err := f.Auto.FlowBoards(ctx, f.Ana, sch.ID); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("agendamento não tem quadro: %v", err)
	}
}

func TestConfereOFluxoAntesDeLigar(t *testing.T) {
	ctx := context.Background()
	f := gitlabFlow(t)
	boards, err := f.Auto.FlowBoards(ctx, f.Ana, f.trigger.ID)
	if err != nil || len(boards) != 1 || len(boards[0].Columns) != 7 {
		t.Fatalf("%+v, %v", boards, err)
	}
	for name, tc := range map[string]struct {
		req  automation.FlowRequest
		want string
	}{
		"sem quadro":         {automation.FlowRequest{}, "escolha o quadro"},
		"quadro que sumiu":   {automation.FlowRequest{BoardID: "9"}, "não existe mais"},
		"sem fila":           {automation.FlowRequest{BoardID: "1", Stages: map[string]string{cp.StageDone: colDone}}, "coluna da fila"},
		"etapa inventada":    {automation.FlowRequest{BoardID: "1", Stages: map[string]string{"deploy": colDone}}, "não existe"},
		"coluna inventada":   {automation.FlowRequest{BoardID: "1", Stages: map[string]string{cp.StageQueue: "x"}}, "não existe no quadro"},
		"fila é a concluída": {automation.FlowRequest{BoardID: "1", Stages: map[string]string{cp.StageQueue: colDone, cp.StageDone: colDone}}, "coluna diferente"},
	} {
		check, err := f.Auto.CheckFlow(ctx, f.Ana, f.trigger.ID, tc.req)
		if err != nil || !strings.Contains(strings.Join(check.Problems, "\n"), tc.want) {
			t.Errorf("%s: %+v, %v", name, check, err)
		}
		if _, err := f.Auto.SetFlow(ctx, f.Ana, f.trigger.ID, tc.req); err == nil {
			t.Errorf("%s: não devia ligar", name)
		}
	}
	check, err := f.Auto.CheckFlow(ctx, f.Ana, f.trigger.ID, automation.FlowRequest{BoardID: "1", Stages: allStages, AnyMover: true})
	if err != nil || len(check.Problems) != 2 || !strings.Contains(strings.Join(check.Problems, " "), "escopo project") || check.MoversAllowed {
		t.Fatalf("política e permissão: %+v, %v", check, err)
	}
	f.Commenter.Err = errors.New("fora do ar")
	f.Commenter.FailBoard("Cards", errors.New("fora do ar"))
	req := automation.FlowRequest{BoardID: "1", Stages: allStages}
	if check, err = f.Auto.CheckFlow(ctx, f.Ana, f.trigger.ID, req); err != nil || len(check.Warnings) != 1 || len(check.Problems) != 1 {
		t.Fatalf("%+v, %v", check, err)
	}
	if _, err := f.Auto.SetFlow(ctx, f.Ana, f.trigger.ID, req); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("sem ler a fila, não liga: %v", err)
	}
	f.Commenter.FailBoard("Boards", scm.ErrUnauthorized)
	if _, err := f.Auto.FlowBoards(ctx, f.Ana, f.trigger.ID); !errors.Is(err, cp.ErrConflict) || !strings.Contains(err.Error(), "token") {
		t.Fatalf("%v", err)
	}
}

func TestOndeATarefaEstaNoQuadro(t *testing.T) {
	ctx := context.Background()
	f := gitlabFlow(t)
	f.drag(7, colQueue, "ana")
	other := cptest.StartedTask(t, f.AutoEnv)
	outside, _ := f.Store.FindTaskByIssue(ctx, other.ID, 7)
	got, err := f.Auto.TaskBoards(ctx, []cp.Task{outside, f.task(7)})
	if err != nil || got[0] != nil || got[1] == nil || got[1].Stage != cp.StageWorking || got[1].Column != colWorking || got[1].Board != "Sprint" || got[1].URL == "" {
		t.Fatalf("%+v, %v", got, err)
	}
}

// gate segura as sandboxes sem conexão até abrir.
type gate struct {
	cptest.LiveAll
	open atomic.Bool
}

func (g *gate) List(ctx context.Context) ([]cp.LiveSandbox, error) {
	if !g.open.Load() {
		return nil, nil
	}
	return g.LiveAll.List(ctx)
}

// Concluir enquanto a sandbox abre vale: a tarefa não volta a andar no quadro.
func TestConcluirEnquantoASandboxAbre(t *testing.T) {
	ctx := context.Background()
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	live := &gate{LiveAll: cptest.LiveAll{Store: a.Store}}
	a.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}, MaxPerUser: 5}, a.Store, a.Prov, live, nil)
	a.BuildAuto(a.Store, cptest.Accounts{Username: "ana"})
	f := flowOn(t, a, "https://github.com/grupo/api.git")
	poll := func() {
		f.age()
		f.now = f.now.Add(2 * time.Hour)
		if err := f.Auto.PollBoards(ctx, f.now); err != nil {
			t.Fatal(err)
		}
	}
	until := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			if ok() {
				return
			}
		}
		t.Fatal("não aconteceu: ", what)
	}
	f.Commenter.Drag(7, colQueue, "ana")
	poll()
	until("a tarefa abrir", func() bool {
		task, err := f.Store.FindTaskByIssue(ctx, f.trigger.ID, 7)
		return err == nil && task.SandboxID != ""
	})
	f.Commenter.Drag(7, colDone, "ana")
	until("a consulta anterior acabar", func() bool {
		poll()
		card, err := f.Store.FlowCard(ctx, f.trigger.ID, 7)
		return err == nil && card.Stage == cp.StageDone
	})
	live.open.Store(true)
	f.settle()
	f.at(7, colDone, cp.TaskDone)
	if got := f.Commenter.Placed(); len(got) != 0 {
		t.Fatalf("o cartão não devia andar: %v", got)
	}
}

// Uma falha do banco vira um erro ou um registro, e a rodada seguinte resolve,
// sem uma tarefa a mais.
func TestFluxoComBancoFalhando(t *testing.T) {
	methods := []string{
		"FlowCard", "PutFlowCard", "DeleteFlowCard", "FlowCards", "FlowTriggers", "DueFlowCards", "FindTaskByIssue", "WaitingTasks", "StartingTasks",
		"WaitTask", "UpdateTask", "CountNote", "GetTrigger", "GetUser", "SetFlowError", "Organization",
	}
	for _, repo := range []string{"https://github.com/grupo/api.git", "https://gitlab.com/grupo/api.git"} {
		for _, method := range methods {
			t.Run(scm.Host(repo)+"/"+method, func(t *testing.T) { flowWithFaults(t, repo, method) })
		}
	}
}

func flowWithFaults(t *testing.T, repo, method string) {
	ctx := context.Background()
	a, db := cptest.SetupFaulty(t, nil)
	f := flowOn(t, a, repo)
	f.drag(1, colQueue, "ana")
	f.openChange(1)
	f.drag(2, colQueue, "bia") // recusado
	board := func(iid int, to string) {
		f.age()
		f.now = f.now.Add(2 * time.Hour)
		_ = f.Auto.PollBoards(ctx, f.now)
		if f.trigger.Provider == cp.ProviderGitLab {
			_, _ = f.Auto.ReceiveRepo(ctx, cp.ProviderGitLab, f.trigger.ID, gitlabHeader(f.secret), []byte(hookBody(iid, "", to, "ana")))
		}
		_ = f.Auto.PlaceDue(ctx)
		f.Auto.ChangeOpened(ctx, f.task(1).SandboxID, scm.CreatedMR{}, "")
		_, _ = f.Auto.TaskBoards(ctx, []cp.Task{f.task(1)})
		f.settle()
	}
	// Cada rodada com falha é seguida de uma em que o banco voltou.
	for _, move := range []struct {
		iid int
		to  string
	}{{1, colQueue}, {1, colReview}, {1, colOther}, {1, colDone}, {2, colOther}, {3, colQueue}, {4, colQueue}} {
		f.Commenter.Drag(move.iid, move.to, "ana")
		db.Fail(method)
		board(move.iid, move.to)
		db.Fail()
		board(move.iid, move.to)
	}
	for range 4 {
		f.next()
	}
	if method == "UpdateTask" { // o estado não pôde ser gravado: quem resolve é a subida
		if err := f.Auto.Reconcile(ctx); err != nil {
			t.Fatal(err)
		}
		f.settle()
	}
	if got := f.task(3); got.State == cp.TaskWaiting || got.State == cp.TaskStarting {
		t.Errorf("a tarefa 3 ficou presa: %+v", got)
	}
	list, err := f.Store.ListTasks(ctx, f.Ana.ID)
	if err != nil || len(list) != 3 {
		t.Errorf("tarefas: %+v, %v", list, err)
	}
}

// O que não dá para saber agora fica para a consulta seguinte.
func TestServidorFalhandoNoMeioDaConsulta(t *testing.T) {
	f := githubFlow(t)
	f.drag(1, colQueue, "ana")
	f.openChange(1)
	f.Commenter.Drag(1, colQueue, "ana")
	f.Commenter.Drag(2, colQueue, "ana")
	f.Commenter.Err = errors.New("fora do ar")
	f.poll()
	f.noTask(2)
	f.Commenter.Err = nil
	f.poll()
	f.next()
	f.at(1, colWorking, cp.TaskRunning)
	f.at(2, colWorking, cp.TaskRunning)
}

func TestContaForaDoArNaoDeixaConfigurar(t *testing.T) {
	ctx := context.Background()
	f := gitlabFlow(t)
	f.drag(7, colQueue, "ana")
	f.BuildAuto(f.Store, cptest.Accounts{Err: cp.ErrForbidden})
	if _, err := f.Auto.FlowBoards(ctx, f.Ana, f.trigger.ID); err == nil {
		t.Error("sem conta, não há quadros")
	}
	if _, err := f.Auto.CheckFlow(ctx, f.Ana, f.trigger.ID, automation.FlowRequest{}); err == nil {
		t.Error("sem conta, não há o que conferir")
	}
	task := f.task(7) // a tarefa não para por isso
	if _, err := f.Auto.AskIssue(ctx, task.SandboxID, task.Session, "E agora?"); err == nil {
		t.Error("sem conta, o comentário não sai")
	}
	f.settle()
	if card, _ := f.Store.FlowCard(ctx, f.trigger.ID, 7); card.Want != cp.StageWaiting {
		t.Errorf("%+v", card)
	}
}

// Com o volume em dúvida, comentar ou mover o cartão não retoma a sandbox: o aviso
// não pode prometer isso.
func TestAvisoDaFalhaComVolumeEmDuvidaPedeUmaPessoa(t *testing.T) {
	ctx := context.Background()
	both(t, func(t *testing.T, f *flowEnv) {
		f.drag(7, colQueue, "ana")
		task := f.task(7)
		suspend(t, f.AutoEnv, task.SandboxID)
		f.Sessions.InputErr = errors.New("sandbox não conectada")
		f.Prov.Fail["start"] = provider.ErrVolumeDoubt
		if _, err := f.Svc.Resume(ctx, f.Ana, task.SandboxID); err != nil {
			t.Fatal(err)
		}
		cptest.WaitState(t, f.Env, task.SandboxID, cp.StateFailed)
		delete(f.Prov.Fail, "start")

		f.note(7, "continue")
		f.at(7, colFailed, cp.TaskFailed)
		said := strings.Join(f.Commenter.Comments, "\n")
		if !strings.Contains(said, "quem é dono da sandbox precisa") || strings.Contains(said, "Para tentar de novo") || strings.Contains(said, provider.VolumeDoubtText) {
			t.Errorf("comentários: %s", said)
		}
		f.drag(7, colQueue, "ana")
		cptest.WaitState(t, f.Env, task.SandboxID, cp.StateFailed)
	})
}

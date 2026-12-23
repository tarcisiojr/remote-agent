package automation_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/automation"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/scm"
	"remote-agents/internal/controlplane/storetest"
)

func (e reviewing) round() {
	e.t.Helper()
	if err := e.Auto.Reviews(context.Background()); err != nil {
		e.t.Fatal(err)
	}
	e.wait()
}

func (e reviewing) set(change func(f *cptest.FakeReviews)) { e.Commenter.Set(change) }

func TestSoGatilhoDeRepositorioRevisa(t *testing.T) {
	a, ctx := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"}), context.Background()
	on := &cp.TriggerReview{}
	if _, err := a.Auto.UpdateTrigger(ctx, a.Ana, cptest.NewSchedule(t, a).ID, automation.TriggerPatch{Review: on}); err == nil {
		t.Error("tarefa agendada não revisa")
	}
	tool := automation.CreateTriggerRequest{Source: "grafana", Name: "Alertas", Blueprint: "linux-claude", RepoURL: "https://gitlab.com/grupo/api.git", Instructions: "x", Review: on}
	if _, _, err := a.Auto.CreateTrigger(ctx, a.Ana, tool); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("ferramenta não revisa: %v", err)
	}
	tr, _ := cptest.NewTrigger(t, a)
	if _, err := a.Auto.UpdateTrigger(ctx, a.Ana, tr.ID, automation.TriggerPatch{Review: on, ReviewOff: true}); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("ligar e desligar: %v", err)
	}
	if _, err := a.Auto.UpdateTrigger(ctx, a.Bia, tr.ID, automation.TriggerPatch{Review: on}); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("gatilho de outra pessoa: %v", err)
	}
}

func TestDesligarORevisorEncerraAFila(t *testing.T) {
	e := setupReview(t, cp.TriggerReview{EveryPush: true})
	e.open("c1111111aaaa")
	id := e.review().SandboxID
	if tr, err := e.Auto.UpdateTrigger(context.Background(), e.Ana, e.tr.ID, automation.TriggerPatch{ReviewOff: true}); err != nil || tr.Review != nil {
		t.Fatalf("%+v %v", tr, err)
	}
	if err := e.Auto.SubmitReview(context.Background(), id, cp.ReviewResult{Summary: "x"}); err == nil {
		t.Error("desligado, nada é publicado")
	}
	r := e.review()
	r.State = cp.ReviewWaiting
	if _, err := e.Store.PutReview(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	e.round()
	e.state(cp.ReviewFailed, "desligado")
	if notes, _ := e.Commenter.Posted(); len(notes) != 0 {
		t.Errorf("%q", notes)
	}
	if out := e.push("c3"); strings.HasPrefix(out, "ok") {
		t.Error(out)
	}
	if list, err := e.Auto.TriggerReviews(context.Background(), e.Ana, e.tr.ID); err != nil || len(list) != 1 {
		t.Errorf("%+v %v", list, err)
	}
	if _, err := e.Auto.TriggerReviews(context.Background(), e.Bia, e.tr.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("gatilho de outra pessoa: %v", err)
	}
}

func TestDoisGatilhosNaoRevisamOMesmoMR(t *testing.T) {
	e := setupReview(t, cp.TriggerReview{})
	e.open("c1111111aaaa")
	other := e
	other.tr, other.secret = cptest.NewTrigger(t, e.AutoEnv)
	if _, err := e.Auto.UpdateTrigger(context.Background(), e.Ana, other.tr.ID, automation.TriggerPatch{Review: &cp.TriggerReview{}}); err != nil {
		t.Fatal(err)
	}
	if out := other.open("c2222222bbbb"); !strings.Contains(out, "outro gatilho") {
		t.Fatal(out)
	}
	e.submit("um", finding(2, "senha"))
	if _, err := e.Auto.UpdateTrigger(context.Background(), e.Ana, e.tr.ID, automation.TriggerPatch{ReviewOff: true}); err != nil {
		t.Fatal(err)
	}
	e.head("c2222222bbbb")
	if out := other.open("c2222222bbbb"); !strings.HasPrefix(out, "ok") {
		t.Fatal(out)
	}
	if r := e.state(cp.ReviewRunning, ""); r.TriggerID != other.tr.ID || r.Note != "" || r.Comments != nil {
		t.Errorf("o novo dono não herda os comentários: %+v", r)
	}
}

func TestMudancaQueDeixouDeValer(t *testing.T) {
	for want, change := range map[string]func(f *cptest.FakeReviews){
		"fechada":        func(f *cptest.FakeReviews) { f.Change.Open = false },
		"rascunho":       func(f *cptest.FakeReviews) { f.Change.Draft = true },
		"fork":           func(f *cptest.FakeReviews) { f.Change.Fork = true },
		"não acrescenta": func(f *cptest.FakeReviews) { f.Files = []scm.FileDiff{{Path: "x.png"}} },
		"HTTP 404": func(f *cptest.FakeReviews) {
			f.Fails = map[string]error{"GetChange": &scm.HTTPError{Server: "x", Status: 404}}
		},
	} {
		t.Run(want, func(t *testing.T) {
			e := setupReview(t, cp.TriggerReview{})
			e.set(change)
			e.open("c1111111aaaa")
			r := e.review()
			if r.State != cp.ReviewFailed || len(e.Sessions.Created) != 0 || !strings.Contains(r.Detail, strings.TrimPrefix(want, "HTTP ")) {
				t.Errorf("%s: %+v", want, r)
			}
			if tr, _ := e.Store.GetTrigger(context.Background(), e.tr.ID); !strings.Contains(tr.LastEvent, "não terminou") {
				t.Errorf("quem cuida do gatilho fica sabendo: %q", tr.LastEvent)
			}
		})
	}
}

func TestPedidoNumaMudancaFechada(t *testing.T) {
	e := setupReview(t, cp.TriggerReview{})
	e.set(func(f *cptest.FakeReviews) { f.Change.Open = false })
	if out := e.comment("ana", "/agent revise"); !strings.Contains(out, "não está aberta") {
		t.Error(out)
	}
}

func TestServidorForaTentaDeNovoEDesiste(t *testing.T) {
	e := setupReview(t, cp.TriggerReview{})
	e.set(func(f *cptest.FakeReviews) { f.Fails = map[string]error{"ChangeFiles": errors.New("fora do ar")} })
	e.open("c1111111aaaa")
	if r := e.state(cp.ReviewWaiting, "fora do ar"); r.Tries != 1 {
		t.Errorf("%+v", r)
	}
	for range 4 {
		e.round()
	}
	e.state(cp.ReviewFailed, "fora do ar")
	// A mesma ponta só volta a pedido.
	e.set(func(f *cptest.FakeReviews) { f.Fails = nil })
	if out := e.open("c1111111aaaa"); !strings.Contains(out, "comente para pedir outra") {
		t.Error(out)
	}
	e.comment("ana", "/agent review")
	e.state(cp.ReviewRunning, "")
}

func TestPublicacaoDesiste(t *testing.T) {
	e := setupReview(t, cp.TriggerReview{})
	e.Auto.PublishRetry = 0
	e.open("c1111111aaaa")
	e.set(func(f *cptest.FakeReviews) { f.Fails = map[string]error{"PutLineComment": errors.New("fora do ar")} })
	e.submit("resumo", finding(2, "senha"))
	for range 4 {
		e.round()
	}
	e.state(cp.ReviewFailed, "não foi publicada")

	// O que saiu de uma tentativa que falhou não fica no MR como se fosse da nova.
	e.set(func(f *cptest.FakeReviews) {
		f.Fails = map[string]error{"PutChangeNote": &scm.HTTPError{Server: "x", Status: 403}}
	})
	e.comment("ana", "/agent review")
	e.submit("resumo", finding(2, "senha"))
	e.state(cp.ReviewFailed, "")
	e.set(func(f *cptest.FakeReviews) { f.Fails = nil })
	e.comment("ana", "/agent review")
	e.submit("resumo", finding(3, "número"))
	e.state(cp.ReviewDone, "")
	if _, lines := e.Commenter.Posted(); len(lines) != 2 || !lines[0].Settled || lines[1].Settled {
		t.Errorf("%+v", lines)
	}
}

func TestComentarioApagadoVaiParaOResumo(t *testing.T) {
	e := setupReview(t, cp.TriggerReview{EveryPush: true})
	e.open("c1111111aaaa")
	e.submit("um", finding(2, "senha"), finding(3, "número"))
	e.set(func(f *cptest.FakeReviews) { f.Notes, f.Lines = nil, nil })
	e.head("c2222222bbbb")
	e.push("c2222222bbbb")
	e.submit("dois", finding(2, "senha de novo"))
	notes, lines := e.Commenter.Posted()
	if len(notes) != 1 || !strings.Contains(notes[0], "senha de novo") || len(lines) != 0 {
		t.Errorf("%q %+v", notes, lines)
	}
}

func TestAmbienteQueNaoAbre(t *testing.T) {
	for name, prepare := range map[string]func(e reviewing){
		"sandbox": func(e reviewing) { e.Prov.Fail["create"] = errors.New("sem imagem secreta") },
		"sessão":  func(e reviewing) { e.Sessions.CreateErr = errors.New("sem imagem secreta") },
	} {
		t.Run(name, func(t *testing.T) {
			e := setupReview(t, cp.TriggerReview{})
			prepare(e)
			e.open("c1111111aaaa")
			e.state(cp.ReviewFailed, "sem imagem secreta")
			notes, _ := e.Commenter.Posted()
			if len(notes) != 1 || !strings.Contains(notes[0], "não abriu") || strings.Contains(notes[0], "secreta") {
				t.Errorf("o MR não conta o erro interno: %q", notes)
			}
			if len(e.reviewers()) != 0 {
				t.Error("a sandbox ficou")
			}
		})
	}
}

func TestLimitePorHoraSegura(t *testing.T) {
	e, ctx := setupReview(t, cp.TriggerReview{}), context.Background()
	limits, _ := e.Svc.Limits(ctx)
	starts := make([]time.Time, limits.EventsPerHour)
	for i := range starts {
		starts[i] = time.Now()
	}
	busy := cp.Review{ID: "rev-x", Repo: "gitlab.com/grupo/api", IID: 1, TriggerID: e.tr.ID, State: cp.ReviewDone, ReviewData: cp.ReviewData{Starts: starts}}
	if _, err := e.Store.PutReview(ctx, busy); err != nil {
		t.Fatal(err)
	}
	e.open("c1111111aaaa")
	e.state(cp.ReviewWaiting, "revisões por hora")
	e.round()
	e.state(cp.ReviewWaiting, "revisões por hora")
}

func TestQuedaDaPlataformaRetomaARevisao(t *testing.T) {
	e, ctx := setupReview(t, cp.TriggerReview{}), context.Background()
	e.open("c1111111aaaa")
	r := e.review()
	lost := r.SandboxID
	r.State = cp.ReviewStarting
	if _, err := e.Store.PutReview(ctx, r); err != nil {
		t.Fatal(err)
	}
	if err := e.Auto.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	e.wait()
	e.state(cp.ReviewWaiting, "reiniciou")
	e.round()
	if r := e.state(cp.ReviewRunning, ""); r.SandboxID == lost || len(e.reviewers()) != 1 {
		t.Errorf("%+v", r)
	}
	// Uma sandbox que ninguém usa sai na rodada seguinte.
	if _, err := e.Svc.StartReviewer(ctx, e.Ana, cp.ReviewerRequest{ReviewID: "rev-sobra", Title: "x", Blueprint: "linux-claude"}); err != nil {
		t.Fatal(err)
	}
	e.wait()
	e.round()
	if list := e.reviewers(); len(list) != 1 || list[0].ReviewID() != r.ID {
		t.Errorf("sobras: %+v", list)
	}
}

func TestMuitosArquivosForaDoDiff(t *testing.T) {
	e := setupReview(t, cp.TriggerReview{})
	e.set(func(f *cptest.FakeReviews) {
		for i := range 12 {
			f.Files = append(f.Files, scm.FileDiff{Path: fmt.Sprintf("g%d.json", i), Omitted: true})
		}
	})
	e.open("c1111111aaaa")
	e.submit("ok")
	if notes, _ := e.Commenter.Posted(); !strings.Contains(notes[0], "e mais 2") {
		t.Errorf("%q", notes)
	}
}

// O banco que falha não perde a revisão nem derruba a rodada: a seguinte continua.
func TestBancoForaDuranteARevisao(t *testing.T) {
	for _, method := range []string{"FindReview", "PutReview"} {
		a, db := cptest.SetupFaulty(t, nil)
		e := reviewing{AutoEnv: a, t: t}
		e.tr, e.secret = cptest.NewTrigger(t, a)
		if _, err := a.Auto.UpdateTrigger(context.Background(), a.Ana, e.tr.ID, automation.TriggerPatch{Review: &cp.TriggerReview{}}); err != nil {
			t.Fatal(err)
		}
		e.head("c1111111aaaa")
		db.Fail(method)
		if _, err := a.Auto.ReceiveRepo(context.Background(), cp.ProviderGitLab, e.tr.ID, gitlabHeader(e.secret), []byte(`{"object_kind":"merge_request","project":{"path_with_namespace":"grupo/api"},"object_attributes":{"iid":7,"action":"open","source_project_id":1,"target_project_id":1,"last_commit":{"id":"c1111111aaaa"}}}`)); err == nil {
			t.Errorf("%s: o servidor de código precisa saber que falhou", method)
		}
	}
	a, db := cptest.SetupFaulty(t, nil)
	checkRounds(t, a, db)
}

func checkRounds(t *testing.T, a cptest.AutoEnv, db *storetest.Faulty) {
	t.Helper()
	tr, _ := cptest.NewTrigger(t, a)
	if err := a.Store.SetTriggerReview(context.Background(), tr.ID, &cp.TriggerReview{}); err != nil {
		t.Fatal(err)
	}
	db.Fail("SetTriggerReview")
	if _, err := a.Auto.UpdateTrigger(context.Background(), a.Ana, tr.ID, automation.TriggerPatch{ReviewOff: true}); err == nil {
		t.Error("a gravação falhou")
	}
	for _, method := range []string{"OpenReviews", "ListSandboxes"} {
		db.Fail(method)
		if err := a.Auto.Reviews(context.Background()); err == nil {
			t.Errorf("%s: a rodada conta o erro", method)
		}
	}
}

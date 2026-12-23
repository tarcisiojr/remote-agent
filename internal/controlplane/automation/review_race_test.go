package automation_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
)

func (e reviewing) put(change func(r *cp.Review)) {
	e.t.Helper()
	r := e.review()
	change(&r)
	if _, err := e.Store.PutReview(context.Background(), r); err != nil {
		e.t.Fatal(err)
	}
}

// O diff e a ponta precisam ser do mesmo commit: um push no meio da leitura recomeça tudo.
func TestPushDuranteALeituraRecomeca(t *testing.T) {
	e := setupReview(t, cp.TriggerReview{})
	e.set(func(f *cptest.FakeReviews) {
		f.OnFiles = func(f *cptest.FakeReviews) { f.Change.Head, f.OnFiles = "c2222222bbbb", nil }
	})
	e.open("c1111111aaaa")
	e.state(cp.ReviewWaiting, "durante a leitura")
	e.round()
	if r := e.state(cp.ReviewRunning, ""); r.Head != "c2222222bbbb" || r.Tries != 0 {
		t.Errorf("%+v", r)
	}
}

func TestQuemPodePedirARevisao(t *testing.T) {
	e := setupReview(t, cp.TriggerReview{})
	if out := e.comment("estranho", "/agent revisar"); !strings.Contains(out, "estranho") || strings.HasPrefix(out, "ok") {
		t.Errorf("%q", out)
	}
	// O que o próprio agente escreve não pede nada.
	e.comment("ana", "/agent revisar\n\n<!-- remote-agents -->")
	if _, err := e.Store.FindReview(context.Background(), "gitlab.com/grupo/api", 7); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("ninguém que possa pediu: %v", err)
	}
}

func TestAmbienteInterrompidoVariasVezesDesiste(t *testing.T) {
	e := setupReview(t, cp.TriggerReview{})
	e.open("c1111111aaaa")
	e.put(func(r *cp.Review) { r.Tries = 4 })
	if err := e.Svc.DropLocked(context.Background(), e.reviewers()[0]); err != nil {
		t.Fatal(err)
	}
	e.round()
	e.state(cp.ReviewFailed, "interrompido")
	if notes, _ := e.Commenter.Posted(); len(notes) != 1 || !strings.Contains(notes[0], "não impede o merge") {
		t.Errorf("%q", notes)
	}
}

func TestPrazoComORevisorDesligadoSoEncerra(t *testing.T) {
	e := setupReview(t, cp.TriggerReview{})
	e.open("c1111111aaaa")
	e.put(func(r *cp.Review) { r.Deadline = new(time.Now().Add(-time.Minute)) })
	if err := e.Store.SetTriggerReview(context.Background(), e.tr.ID, nil); err != nil {
		t.Fatal(err)
	}
	e.round()
	e.state(cp.ReviewFailed, "desligado")
	if notes, _ := e.Commenter.Posted(); len(notes) != 0 || len(e.reviewers()) != 0 {
		t.Errorf("desligado, nada é publicado e a sandbox sai: %q", notes)
	}
}

// Uma sandbox que nunca fica pronta não segura a revisão para sempre.
func TestSandboxQueNaoFicaProntaVoltaAFila(t *testing.T) {
	e := setupReview(t, cp.TriggerReview{})
	e.open("c1111111aaaa")
	e.put(func(r *cp.Review) { r.State = cp.ReviewStarting })
	e.round()
	e.state(cp.ReviewStarting, "")
	e.Auto.ReadyTimeout = -time.Hour
	e.round()
	if r := e.state(cp.ReviewWaiting, "não ficou pronta"); r.Tries != 1 || r.SandboxID != "" {
		t.Errorf("%+v", r)
	}
}

func TestGatilhoApagadoLevaARevisao(t *testing.T) {
	e := setupReview(t, cp.TriggerReview{})
	e.open("c1111111aaaa")
	sandbox := e.review().SandboxID
	if err := e.Auto.DeleteTrigger(context.Background(), e.Ana, e.tr.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.Auto.SubmitReview(context.Background(), sandbox, cp.ReviewResult{Summary: "x"}); err == nil {
		t.Error("sem gatilho, nada é publicado")
	}
	e.round()
	if len(e.reviewers()) != 0 {
		t.Error("a sandbox ficou")
	}
}

// O banco que cai no meio não derruba a rodada, e a revisão continua de onde estava.
func TestBancoForaNaRodada(t *testing.T) {
	a, db := cptest.SetupFaulty(t, nil)
	a.Auto.ReviewRetry = 0
	e := reviewing{AutoEnv: a, t: t}
	e.tr, e.secret = cptest.NewTrigger(t, a)
	if err := a.Store.SetTriggerReview(context.Background(), e.tr.ID, &cp.TriggerReview{}); err != nil {
		t.Fatal(err)
	}
	e.head("c1111111aaaa")
	r := cp.Review{ID: "rev-1", Repo: "gitlab.com/grupo/api", IID: 7, TriggerID: e.tr.ID, State: cp.ReviewWaiting, Head: "c1111111aaaa"}
	if _, err := a.Store.PutReview(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{"GetReview", "Limits", "TriggerReviews", "PutReview"} {
		db.Fail(method)
		e.round()
		db.Fail()
		if r := e.review(); r.State != cp.ReviewWaiting {
			t.Fatalf("%s: %+v", method, r)
		}
	}
	e.round()
	e.state(cp.ReviewRunning, "")
}

// cleaning apaga a revisão encerrada logo antes de a primeira gravação chegar.
type cleaning struct {
	cp.Store
	once sync.Once
}

func (c *cleaning) PutReview(ctx context.Context, r cp.Review) (int, error) {
	var err error
	c.once.Do(func() {
		_, err = c.PurgeExpired(ctx, cp.ExpiredTasks, time.Now().Add(time.Hour), 10, 0, func(int) cp.AuditEntry { return cp.AuditEntry{} })
	})
	if err != nil {
		return 0, err
	}
	return c.Store.PutReview(ctx, r)
}

// Um push num MR parado há muito tempo não se perde se a limpeza passa junto.
func TestPushDuranteALimpezaRevisa(t *testing.T) {
	e := setupReview(t, cp.TriggerReview{EveryPush: true})
	ctx := context.Background()
	old := cp.Review{ID: "rev-antiga", Repo: "gitlab.com/grupo/api", IID: 7, TriggerID: e.tr.ID, State: cp.ReviewDone, Head: "c0", Reviewed: "c0"}
	if _, err := e.Store.PutReview(ctx, old); err != nil {
		t.Fatal(err)
	}
	e.BuildAuto(&cleaning{Store: e.Store}, cptest.Accounts{Username: "ana"})
	if out := e.open("c1111111aaaa"); !strings.HasPrefix(out, "ok") {
		t.Fatalf("%q", out)
	}
	if r := e.review(); r.ID == old.ID || r.Head != "c1111111aaaa" {
		t.Errorf("%+v", r)
	}
}

// A organização que proíbe o revisor não mata a sandbox que já lê, mas nada dela é publicado.
func TestOrganizacaoProibeORevisorDuranteARevisao(t *testing.T) {
	e := setupReview(t, cp.TriggerReview{})
	e.open("c1111111aaaa")
	sandbox := e.review().SandboxID
	org, err := e.Store.Organization(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	org.Policy.Review.Enabled = new(false)
	if err := e.Store.SetOrganization(context.Background(), org); err != nil {
		t.Fatal(err)
	}
	e.round()
	e.state(cp.ReviewRunning, "")
	if err := e.Auto.SubmitReview(context.Background(), sandbox, cp.ReviewResult{Summary: "x"}); err == nil {
		t.Error("proibido, a revisão não é aceita")
	}
	e.put(func(r *cp.Review) { r.Deadline = new(time.Now().Add(-time.Minute)) })
	e.round()
	e.state(cp.ReviewFailed, "desligado")
	if notes, _ := e.Commenter.Posted(); len(notes) != 0 || len(e.reviewers()) != 0 {
		t.Errorf("nada é publicado, e a sandbox sai no prazo: %q", notes)
	}
}

// slowEvents demora a registrar o que houve com um evento, como um banco ocupado.
type slowEvents struct{ cp.Store }

func (s *slowEvents) SetTriggerEvent(ctx context.Context, id, result string) error {
	if strings.Contains(result, "na fila") {
		time.Sleep(50 * time.Millisecond)
	}
	return s.Store.SetTriggerEvent(ctx, id, result)
}

// O resultado de uma revisão rápida não fica por baixo do aviso de que ela entrou na fila.
func TestOResultadoDaRevisaoFicaPorUltimo(t *testing.T) {
	e := setupReview(t, cp.TriggerReview{})
	e.open("c1111111aaaa")
	e.submit("ok")
	e.BuildAuto(&slowEvents{Store: e.Store}, cptest.Accounts{Username: "ana"})
	e.comment("ana", "/agent revisar")
	if tr, _ := e.Store.GetTrigger(context.Background(), e.tr.ID); !strings.Contains(tr.LastEvent, "já foi revisada") {
		t.Errorf("último evento: %q", tr.LastEvent)
	}
}

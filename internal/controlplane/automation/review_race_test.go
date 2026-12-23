package automation_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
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
	header := http.Header{"X-Gitlab-Token": {e.secret}, "X-Gitlab-Event": {"Note Hook"}}
	body := []byte(`{"object_kind":"note","user":{"username":"ana"},"project":{"path_with_namespace":"grupo/api"},"object_attributes":{"note":"/agent revisar","noteable_type":"MergeRequest"},"merge_request":{"iid":7,"source_branch":"x"}}`)
	for _, method := range []string{"GetChange", "Maintains"} {
		e.set(func(f *cptest.FakeReviews) {
			f.Change.Fork, f.Fails = true, map[string]error{method: errors.New("fora do ar")}
		})
		if _, err := e.Auto.ReceiveRepo(context.Background(), cp.ProviderGitLab, e.tr.ID, header, body); err == nil {
			t.Errorf("%s: sem saber quem pediu, o servidor de código manda de novo", method)
		}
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

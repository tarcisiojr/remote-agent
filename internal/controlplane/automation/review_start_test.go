package automation_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
)

// O evento de push pode chegar antes de o servidor atualizar o MR.
func TestEventoAntesDoServidorEspera(t *testing.T) {
	e := setupReview(t, cp.TriggerReview{EveryPush: true})
	e.open("c1111111aaaa")
	e.submit("um")
	e.push("c2222222bbbb")
	e.state(cp.ReviewWaiting, "ainda não mostra")
	// Outro push, e o servidor chega só ao primeiro.
	e.push("c3333333cccc")
	e.head("c2222222bbbb")
	e.round()
	e.state(cp.ReviewWaiting, "ainda não mostra")
	e.head("c3333333cccc")
	e.round()
	if r := e.state(cp.ReviewRunning, ""); r.Head != "c3333333cccc" || r.Unready != 0 || r.Tries != 0 {
		t.Errorf("%+v", r)
	}
}

func TestPontaQueNaoApareceNaoSeguraARevisao(t *testing.T) {
	e := setupReview(t, cp.TriggerReview{EveryPush: true})
	e.head("c2222222bbbb")
	e.open("c1111111aaaa")
	for range 5 {
		e.state(cp.ReviewWaiting, "ainda não mostra")
		e.round()
	}
	if r := e.state(cp.ReviewRunning, ""); r.Head != "c2222222bbbb" {
		t.Errorf("%+v", r)
	}
}

func TestSemRevisarACadaPushAPontaMaisNovaNaoEspera(t *testing.T) {
	e := setupReview(t, cp.TriggerReview{})
	e.head("c2222222bbbb")
	e.open("c1111111aaaa")
	e.state(cp.ReviewRunning, "")
}

func TestContaQueNaoComentaNaoAbreSandbox(t *testing.T) {
	e := setupReview(t, cp.TriggerReview{EveryPush: true})
	e.set(func(f *cptest.FakeReviews) { f.ReadOnly = true })
	e.open("c1111111aaaa")
	e.state(cp.ReviewFailed, "não pode comentar na mudança. Escopo repo.")
	if notes, _ := e.Commenter.Posted(); len(notes) != 0 || len(e.Sessions.Created) != 0 {
		t.Errorf("%q %q", notes, e.Sessions.Created)
	}
	tr, err := e.Store.GetTrigger(context.Background(), e.tr.ID)
	if err != nil || !strings.Contains(tr.LastEvent, "não pode comentar") {
		t.Errorf("o gatilho avisa: %q %v", tr.LastEvent, err)
	}
	e.set(func(f *cptest.FakeReviews) { f.ReadOnly = false })
	e.comment("ana", "/agent revisar")
	e.state(cp.ReviewRunning, "")
}

func TestPermissaoQueNaoSeConfereNaoParaARevisao(t *testing.T) {
	e := setupReview(t, cp.TriggerReview{})
	e.Commenter.Err = errors.New("fora do ar")
	e.open("c1111111aaaa")
	e.state(cp.ReviewRunning, "")
}

func TestAgenteQueNaoComecaEncerraLogo(t *testing.T) {
	e := setupReview(t, cp.TriggerReview{EveryPush: true})
	e.open("c1111111aaaa")
	if r := e.state(cp.ReviewRunning, ""); r.StartBy == nil || !r.StartBy.Before(*r.Deadline) {
		t.Fatalf("%+v", r)
	}
	e.put(func(r *cp.Review) { r.StartBy = new(time.Now().Add(-time.Second)) })
	e.round()
	e.state(cp.ReviewFailed, "pede login")
	notes, _ := e.Commenter.Posted()
	if len(notes) != 1 || !strings.Contains(notes[0], "não começou a ler a mudança em 5 minutos") || strings.Contains(notes[0], "login") || len(e.reviewers()) != 0 {
		t.Errorf("%q", notes)
	}
}

func TestAgenteQueLeuAMudancaTemOPrazoInteiro(t *testing.T) {
	e := setupReview(t, cp.TriggerReview{})
	e.open("c1111111aaaa")
	id := e.review().SandboxID
	for range 2 {
		if _, err := e.Auto.ReadChange(context.Background(), id, "", 0); err != nil {
			t.Fatal(err)
		}
	}
	if r := e.state(cp.ReviewRunning, ""); r.StartBy != nil {
		t.Errorf("%+v", r)
	}
	e.round()
	e.state(cp.ReviewRunning, "")
}

// A plataforma parada não conta na espera pelo começo: o agente pode ter tentado ler.
func TestReinicioRecomecaAEsperaPeloAgente(t *testing.T) {
	e := setupReview(t, cp.TriggerReview{})
	e.open("c1111111aaaa")
	e.put(func(r *cp.Review) { r.StartBy = new(time.Now().Add(-time.Second)) })
	if err := e.Auto.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	e.round()
	if r := e.state(cp.ReviewRunning, ""); r.StartBy == nil {
		t.Errorf("%+v", r)
	}
}

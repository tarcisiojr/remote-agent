package automation_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/automation"
	"remote-agents/internal/controlplane/cptest"
)

// teamReview é o revisor num gatilho do time t1, com a revisão do MR 7 na fila.
func teamReview(t *testing.T, b cp.TeamBudget) (reviewing, *spent) {
	t.Helper()
	a, db, tr := teamAuto(t)
	give(t, a, b)
	a.Auto.ReviewRetry = 0
	e := reviewing{AutoEnv: a, t: t}
	var err error
	if e.tr, err = a.Auto.UpdateTrigger(context.Background(), a.Ana, tr.ID, automation.TriggerPatch{Review: &cp.TriggerReview{}}); err != nil {
		t.Fatal(err)
	}
	e.head("c1111111aaaa")
	e.queue(7)
	return e, db
}

func (e reviewing) queue(iid int) {
	e.t.Helper()
	if _, err := e.Store.PutReview(context.Background(), cp.Review{ID: fmt.Sprint("rev-", iid), Repo: "gitlab.com/grupo/api", IID: iid, TriggerID: e.tr.ID, State: cp.ReviewWaiting, Head: "c1111111aaaa"}); err != nil {
		e.t.Fatal(err)
	}
}

// offline faz a leitura da mudança falhar: quem espera por lugar não pode tentá-la.
func (e reviewing) offline() { e.fail("GetChange", errors.New("não deveria ler a mudança")) }

func (e reviewing) online() {
	e.Commenter.Set(func(f *cptest.FakeReviews) { f.Fails = nil })
}

// decisions conta o que a plataforma decidiu sozinha.
type decisions struct {
	mu   sync.Mutex
	seen map[string]int
}

func (*decisions) SandboxOperation(string, time.Duration, error) {}
func (*decisions) Routine(string, error)                         {}
func (d *decisions) Decision(name string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.seen[name]++
}

func TestRevisaoEsperaVagaNoTime(t *testing.T) {
	e, _ := teamReview(t, cp.TeamBudget{Running: 2})
	ctx := context.Background()

	sb, err := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude", TeamID: "t1"})
	if err != nil {
		t.Fatal(err)
	}
	e.wait()
	e.offline()
	e.round()
	held := e.state(cp.ReviewWaiting, "esperando uma vaga no time: o limite dele é de 2 sandboxes ligadas ao mesmo tempo")
	e.round()
	if again := e.review(); again.Version != held.Version || again.Tries != 0 {
		t.Errorf("esperar não regrava nem gasta tentativa: %+v", again)
	}

	if _, err := e.Svc.Suspend(ctx, e.Ana, sb.ID); err != nil {
		t.Fatal(err)
	}
	e.wait()
	e.online()
	e.round()
	e.state(cp.ReviewRunning, "")
	if got := e.reviewers(); len(got) != 1 || got[0].TeamID != "t1" {
		t.Errorf("a sandbox do revisor conta no time: %+v", got)
	}
}

func TestLimiteDeUmaNoTimeDizQueNaoComeca(t *testing.T) {
	e, _ := teamReview(t, cp.TeamBudget{Running: 1})
	e.offline()
	e.round()
	e.state(cp.ReviewWaiting, "o limite do time é de uma sandbox ligada")
}

func TestRevisaoEsperaAVerbaDoTime(t *testing.T) {
	e, db := teamReview(t, tenBlocking)
	m := &decisions{seen: map[string]int{}}
	e.Svc.UseMeter(m)
	db.hours = 10
	e.queue(8)
	e.queue(9)
	e.offline()
	e.round()
	held := e.state(cp.ReviewWaiting, noBudget)
	if !held.NoBudget {
		t.Error("ela sabe que espera a verba")
	}
	db.sums = 0
	e.round()
	if db.sums != 1 {
		t.Errorf("o gasto foi somado %d vezes numa rodada", db.sums)
	}

	// Um push na espera limpa o motivo, mas a decisão é a mesma.
	held.Head, held.Detail = "c2222222bbbb", ""
	if _, err := e.Store.PutReview(context.Background(), held); err != nil {
		t.Fatal(err)
	}
	e.round()
	held = e.state(cp.ReviewWaiting, noBudget)

	// Sem saber o gasto, quem esperava a verba continua, e não gasta tentativa.
	db.fail = true
	for range 6 {
		e.round()
	}
	if again := e.state(cp.ReviewWaiting, noBudget); again.Version != held.Version {
		t.Errorf("a revisão mudou: %+v", again)
	}

	if n := m.seen[cp.DecisionBudgetBlock]; n != 3 {
		t.Errorf("cada revisão adiada conta uma vez: %d", n)
	}

	db.fail = false
	give(t, e.AutoEnv, cp.TeamBudget{Amount: 11_000_000, Block: true})
	e.online()
	e.round()
	if r := e.state(cp.ReviewRunning, ""); r.NoBudget {
		t.Error("ela não espera mais")
	}
}

// Quem não esperava a verba não para porque a conta falhou.
func TestContaDaVerbaQueFalhaNaoParaARevisao(t *testing.T) {
	e, db := teamReview(t, tenBlocking)
	db.fail = true
	e.round()
	e.state(cp.ReviewRunning, "")
}

// Uma pessoa do time precisa da vaga: o revisor cede e volta à fila.
func TestRevisorCedeAVagaDoTime(t *testing.T) {
	e, _ := teamReview(t, cp.TeamBudget{Running: 2})
	e.round()
	e.state(cp.ReviewRunning, "")
	for range 2 {
		if _, err := e.Svc.CreateSandbox(context.Background(), e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude", TeamID: "t1"}); err != nil {
			t.Fatal(err)
		}
		e.wait()
	}
	e.round()
	e.round()
	e.state(cp.ReviewWaiting, "vaga no time")
	if n := len(e.reviewers()); n != 0 {
		t.Errorf("sobraram %d", n)
	}
}

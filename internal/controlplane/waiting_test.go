package controlplane_test

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/storetest"
)

func TestOrdemJustaDaFila(t *testing.T) {
	at := func(min int) *time.Time { return new(time.Date(2026, 12, 1, 9, min, 0, 0, time.UTC)) }
	queue := func(ids ...string) (out []cp.Task) { // a letra é o gatilho
		for _, id := range ids {
			out = append(out, cp.Task{ID: id, TriggerID: id[:1]})
		}
		return out
	}
	for name, c := range map[string]struct {
		tasks []cp.Task
		turns map[string]*time.Time
		want  []string
	}{
		"vazia":                      {nil, nil, []string{}},
		"um gatilho":                 {queue("a1", "a2", "a3"), nil, []string{"a1", "a2", "a3"}},
		"quem chegou antes":          {queue("a1", "a2", "a3", "b1", "c1", "b2"), nil, []string{"a1", "b1", "c1", "a2", "b2", "a3"}},
		"quem teve a vez há pouco":   {queue("a1", "a2", "b1"), map[string]*time.Time{"a": at(5), "b": at(1)}, []string{"b1", "a1", "a2"}},
		"quem nunca teve vez":        {queue("a1", "b1", "c1"), map[string]*time.Time{"a": at(1), "b": at(2)}, []string{"c1", "a1", "b1"}},
		"a chegada dentro de cada":   {queue("b1", "a1", "b2", "a2"), map[string]*time.Time{"b": at(1)}, []string{"a1", "b1", "a2", "b2"}},
		"um com uma, outro com três": {queue("a1", "a2", "a3", "b1"), map[string]*time.Time{"a": at(9)}, []string{"b1", "a1", "a2", "a3"}},
	} {
		got := []string{}
		for _, task := range cp.FairOrder(c.tasks, func(id string) *time.Time { return c.turns[id] }) {
			got = append(got, task.ID)
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, esperado %v", name, got, c.want)
		}
	}
}

func TestResumoDaIssue(t *testing.T) {
	sum := cp.IssueSum("Bug", "a\nb")
	if sum == "" || sum != cp.IssueSum("Bug", "a\r\nb\n") || sum == cp.IssueSum("Bug", "a\nc") || cp.IssueSum("", " ") != "" {
		t.Error("só o texto muda o resumo, e não o fim de linha")
	}
	// O webhook do GitLab traz o endereço inteiro do anexo, e a API, só o fim.
	const file = "/uploads/0123456789abcdef0123456789abcdef/tela.png"
	api := cp.IssueSum("Bug", "Veja ![tela]("+file+") e [outra]("+file+")")
	for _, base := range []string{"https://git.example.com/acme/api", "https://git.example.com/-/project/7", "http://git.example.com:8080"} {
		if api != cp.IssueSum("Bug", "Veja ![tela]("+base+file+") e [outra]("+base+file+")") {
			t.Errorf("o mesmo anexo, com %s", base)
		}
	}
	if api == cp.IssueSum("Bug", "Veja ![tela](/uploads/ffff/tela.png) e [outra]("+file+")") {
		t.Error("outro anexo muda o texto")
	}
}

// Muitos webhooks chegam juntos, e a soma do gasto é uma consulta cara: uma só atende todos.
func TestPedidosJuntosDividemASomaDoGasto(t *testing.T) {
	b := setupBudgets(t)
	giveSpent(t, b)
	release := make(chan struct{})
	b.db.during = func() { <-release }
	b.db.calls = 0
	const n = 20
	errs := make(chan error, n)
	var started, wg sync.WaitGroup
	started.Add(n)
	for range n {
		wg.Go(func() {
			started.Done()
			errs <- b.Svc.Room(context.Background(), b.Ana.ID, "t1", false)
		})
	}
	started.Wait()
	time.Sleep(50 * time.Millisecond) // todos chegam à soma, que espera por release
	close(release)
	wg.Wait()
	close(errs)
	for err := range errs {
		var budget *cp.TeamBudgetError
		if !errors.As(err, &budget) {
			t.Errorf("todos recebem a mesma resposta: %v", err)
		}
	}
	if b.db.calls != 1 {
		t.Errorf("%d somas para %d pedidos juntos", b.db.calls, n)
	}
	b.db.during = nil
	if _ = b.Svc.Room(context.Background(), b.Ana.ID, "t1", false); b.db.calls != 2 {
		t.Errorf("depois da soma, a resposta não é guardada: %d", b.db.calls)
	}
}

// Quem pediu a soma e desistiu não tira a resposta dos que esperam por ela, e quem espera
// pode desistir.
func TestDesistirDaSomaNaoAfetaOsOutros(t *testing.T) {
	b := setupBudgets(t)
	giveSpent(t, b)
	inside, release := make(chan struct{}), make(chan struct{})
	b.db.during = func() { close(inside); <-release }
	first, cancelFirst := context.WithCancel(context.Background())
	got := make(chan error, 1)
	go func() { got <- b.Svc.Room(first, b.Ana.ID, "t1", true) }()
	<-inside
	cancelFirst()
	impatient, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if err := b.Svc.Room(impatient, b.Ana.ID, "t1", true); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("quem espera pode desistir: %v", err)
	}
	close(release)
	var budget *cp.TeamBudgetError
	if err := <-got; !errors.As(err, &budget) {
		t.Errorf("a soma terminou: %v", err)
	}
}

func TestVagasDoTime(t *testing.T) {
	b := setupBudgets(t)
	ctx := context.Background()
	if _, limited, err := b.Svc.TeamSlots(ctx, "t1"); err != nil || limited {
		t.Errorf("sem quota: %v %v", limited, err)
	}
	if err := storetest.GiveBudget(b.db, cp.TeamBudget{TeamID: "t1", Running: 2}); err != nil {
		t.Fatal(err)
	}
	if free, limited, err := b.Svc.TeamSlots(ctx, "t1"); err != nil || !limited || free != 2 {
		t.Errorf("com quota: %d %v %v", free, limited, err)
	}
	for _, method := range []string{"TeamBudgets", "ListSandboxes"} {
		b.db.Fail(method)
		if _, _, err := b.Svc.TeamSlots(ctx, "t1"); !errors.Is(err, storetest.ErrInjected) {
			t.Errorf("%s: %v", method, err)
		}
		b.db.Fail()
	}
}

// giveSpent dá ao t1 uma verba de 10 que já acabou.
func giveSpent(t *testing.T, b *budgetEnv) {
	t.Helper()
	b.db.hours = map[string]float64{"t1": 10}
	b.must(t, b.Svc.SetPrice(context.Background(), b.Admin, brl, false))
	if err := storetest.GiveBudget(b.db, cp.TeamBudget{TeamID: "t1", Amount: 10 * unit, Block: true}); err != nil {
		t.Fatal(err)
	}
}

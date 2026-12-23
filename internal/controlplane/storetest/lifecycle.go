package storetest

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
)

// testLifecycle confere o ciclo de vida das sandboxes: vagas, fixadas, exclusão
// marcada e o que cada mudança de estado limpa.
func testLifecycle(t *testing.T, s cp.Store) {
	eva, _ := s.UpsertUser(ctx, cp.User{Subject: "kc|v", Email: "eva@x.com", Name: "Eva", Role: cp.RoleDev})
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	conflict := func(what string, err error) {
		t.Helper()
		if !errors.Is(err, cp.ErrConflict) {
			t.Errorf("%s: %v", what, err)
		}
	}
	get := func(id string) cp.Sandbox {
		t.Helper()
		sb, err := s.GetSandbox(ctx, id)
		must(err)
		return sb
	}
	for _, id := range []string{"sbx-l1", "sbx-l2", "sbx-l3"} {
		must(s.CreateSandbox(ctx, cp.Sandbox{ID: id, OwnerID: eva.ID, Blueprint: "linux", Size: "Médio", State: cp.StateRunning, ImageDigest: "sha256:l1"}, cp.Quota{}))
	}
	if sb := get("sbx-l1"); sb.Size != "Médio" || sb.Pinned || sb.SuspendedAt != nil || sb.Work != "" || sb.Retention != (cp.Retention{}) {
		t.Errorf("sandbox nova: %+v", sb)
	}

	// O que vale só ligada acaba ao suspender; o que vale só suspensa, ao retomar.
	since := time.Now().UTC().Truncate(time.Microsecond)
	at := since.Add(time.Hour)
	seen := func(id string) cp.Expiry {
		sb := get(id)
		return cp.Expiry{SuspendedAt: sb.SuspendedAt, DeleteAt: sb.DeleteAt}
	}
	must(s.SetSandboxKeepOn(ctx, "sbx-l1", since, &at))
	if got := get("sbx-l1"); got.KeepOnUntil == nil || !got.KeepOnUntil.Equal(at) || got.KeepOnSince == nil || !got.KeepOnSince.Equal(since) {
		t.Errorf("manter ligada: %+v", got)
	}
	r := cp.Retention{DeleteAt: &at, NoticeAt: &at, NoticeSent: true}
	conflict("marcar a exclusão de uma ligada", s.SetSandboxRetention(ctx, "sbx-l1", r))
	suspend := func(id string) {
		t.Helper()
		must(s.UpdateSandbox(ctx, id, cp.StateRunning, cp.StateSuspending, "", ""))
		if sb := get(id); sb.Work != cp.WorkUnknown || sb.AgreedKeep != 0 {
			t.Errorf("suspendendo, nada se sabe ainda: %+v", sb)
		}
		must(s.SetSandboxWork(ctx, id, cp.WorkUnsent))
		must(s.SetSandboxAgreedKeep(ctx, id, 0, 70))
		must(s.SetSandboxAgreedKeep(ctx, id, 9, 80)) // já não é 9: nada muda
		must(s.UpdateSandbox(ctx, id, cp.StateSuspending, cp.StateSuspended, "", ""))
		must(s.SetSandboxRetention(ctx, id, r))
	}
	suspend("sbx-l1")
	if sb := get("sbx-l1"); sb.KeepOnUntil != nil || sb.KeepOnSince != nil || sb.AgreedKeep != 70 || sb.SuspendedAt == nil || sb.Work != cp.WorkUnsent || sb.DeleteAt == nil || !sb.DeleteAt.Equal(at) || !sb.NoticeSent {
		t.Errorf("suspensa: %+v", sb)
	}
	first := seen("sbx-l1")
	conflict("apagar com outra data", s.ExpireSandbox(ctx, "sbx-l1", cp.Expiry{SuspendedAt: first.SuspendedAt, DeleteAt: &since}))
	conflict("apagar sem ver a data", s.ExpireSandbox(ctx, "sbx-l1", cp.Expiry{SuspendedAt: first.SuspendedAt}))
	conflict("apagar a de outra suspensão", s.ExpireSandbox(ctx, "sbx-l1", cp.Expiry{SuspendedAt: &since, DeleteAt: first.DeleteAt}))

	var full *cp.RunningLimitError
	if err := s.ResumeSandbox(ctx, "sbx-l1", cp.StateSuspended, 2); !errors.As(err, &full) || full.Limit != 2 {
		t.Errorf("retomar sem vaga: %v", err)
	}
	err := s.CreateSandbox(ctx, cp.Sandbox{ID: "sbx-l4", OwnerID: eva.ID, Blueprint: "linux", State: cp.StateProvisioning}, cp.Quota{Owned: 9, Running: 2})
	if !errors.As(err, &full) {
		t.Errorf("criar sem vaga: %v", err)
	}
	must(s.ResumeSandbox(ctx, "sbx-l1", cp.StateSuspended, 3))
	if sb := get("sbx-l1"); sb.State != cp.StateResuming || sb.SuspendedAt != nil || sb.Work != "" || sb.AgreedKeep != 0 || sb.Retention != (cp.Retention{}) {
		t.Errorf("retomada: %+v", sb)
	}
	must(s.UpdateSandbox(ctx, "sbx-l1", cp.StateResuming, cp.StateFailed, "", "o que se perdeu"))
	must(s.ResumeSandbox(ctx, "sbx-l1", cp.StateFailed, 0))
	if sb := get("sbx-l1"); sb.LastError != "o que se perdeu" {
		t.Errorf("a perda vale até a retomada dar certo: %q", sb.LastError)
	}
	conflict("retomar duas vezes", s.ResumeSandbox(ctx, "sbx-l1", cp.StateSuspended, 0))
	conflict("apagar a retomada", s.ExpireSandbox(ctx, "sbx-l1", first))
	must(s.UpdateSandbox(ctx, "sbx-l1", cp.StateResuming, cp.StateRunning, "", ""))

	suspend("sbx-l1")
	must(s.PinSandbox(ctx, "sbx-l1", true, 1))
	if sb := get("sbx-l1"); !sb.Pinned || sb.AgreedKeep != 0 || sb.Retention != (cp.Retention{}) {
		t.Errorf("fixar desfaz a exclusão: %+v", sb)
	}
	must(s.SetSandboxAgreedKeep(ctx, "sbx-l1", 0, 70))
	if sb := get("sbx-l1"); sb.AgreedKeep != 0 {
		t.Errorf("a fixada só sai com aviso: %+v", sb)
	}
	conflict("apagar a fixada", s.ExpireSandbox(ctx, "sbx-l1", seen("sbx-l1")))
	conflict("fixar além do limite", s.PinSandbox(ctx, "sbx-l2", true, 1))
	conflict("fixar quando é proibido", s.PinSandbox(ctx, "sbx-l1", true, 0))
	must(s.PinSandbox(ctx, "sbx-l1", false, 0))

	must(s.SetSandboxSize(ctx, "sbx-l1", ""))
	if sb := get("sbx-l1"); sb.ImageDigest != "sha256:l1" {
		t.Errorf("imagem com que ela foi pedida: %q", sb.ImageDigest)
	}
	if sb := get("sbx-l1"); sb.Docker != nil {
		t.Errorf("Docker que ninguém guardou: %v", *sb.Docker)
	}
	for _, on := range []bool{true, false} {
		must(s.SetSandboxDocker(ctx, "sbx-l1", on))
		if sb := get("sbx-l1"); sb.Docker == nil || *sb.Docker != on {
			t.Errorf("Docker: %+v", sb)
		}
		must(s.SetSandboxBrowser(ctx, "sbx-l1", on))
		if sb := get("sbx-l1"); sb.Browser != on {
			t.Errorf("navegador: %+v", sb)
		}
	}
	must(s.SetSandboxRetention(ctx, "sbx-l1", r))
	must(s.ExpireSandbox(ctx, "sbx-l1", seen("sbx-l1")))
	if sb := get("sbx-l1"); sb.State != cp.StateDeleting || sb.Size != "" {
		t.Errorf("apagando: %+v", sb)
	}
	// Quando a política não deixa mais fixar, a fixação não segura.
	suspend("sbx-l2")
	must(s.PinSandbox(ctx, "sbx-l2", true, 1))
	last := seen("sbx-l2")
	last.PinnedToo = true
	must(s.ExpireSandbox(ctx, "sbx-l2", last))
	conflict("fixar a que está sendo apagada", s.PinSandbox(ctx, "sbx-l1", true, 5))

	// A reserva deixa uma vaga livre e não conta contra a pessoa; usada, conta.
	dan, _ := s.UpsertUser(ctx, cp.User{Subject: "kc|dan", Email: "dan@x.com", Name: "Dan", Role: cp.RoleDev})
	add := func(id, pool string, running int) error {
		return s.CreateSandbox(ctx, cp.Sandbox{ID: id, OwnerID: dan.ID, Blueprint: "linux", Pool: pool, State: cp.StateRunning}, cp.Quota{Owned: 9, Running: running, Reserve: pool != ""})
	}
	if err := add("sbx-r1", "trg-dan", 1); !errors.As(err, &full) {
		t.Errorf("reserva sem folga: %v", err)
	}
	must(add("sbx-r1", "trg-dan", 2))
	if err := add("sbx-r2", "trg-dan", 2); !errors.As(err, &full) {
		t.Errorf("as reservas contam entre si: %v", err)
	}
	must(add("sbx-d1", "", 1))
	if _, err := s.ClaimWarmSandbox(ctx, "trg-dan", "linux", "", 1); !errors.As(err, &full) {
		t.Errorf("usar a reserva sem vaga: %v", err)
	}
	if _, err := s.ClaimWarmSandbox(ctx, "trg-nenhum", "linux", "", 1); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("gatilho sem reserva: %v", err)
	}
	for what, err := range map[string]error{
		"de outro gatilho": s.YieldReserve(ctx, "sbx-r1", "trg-x", cp.StateRunning, cp.StateDeleting),
		"de outro estado":  s.YieldReserve(ctx, "sbx-r1", "trg-dan", cp.StateSuspended, cp.StateDeleting),
	} {
		conflict("ceder a reserva "+what, err)
	}
	if sb, err := s.ClaimWarmSandbox(ctx, "trg-dan", "linux", "", 2); err != nil || sb.ID != "sbx-r1" || sb.Pool != "" {
		t.Errorf("usar a reserva: %+v %v", sb, err)
	}
	conflict("ceder a que uma tarefa pegou", s.YieldReserve(ctx, "sbx-r1", "trg-dan", cp.StateRunning, cp.StateDeleting))
	conflict("ceder a que nunca foi reserva", s.YieldReserve(ctx, "sbx-r1", "", cp.StateRunning, cp.StateDeleting))
	must(errors.Join(s.DeleteSandbox(ctx, "sbx-r1"), s.DeleteSandbox(ctx, "sbx-d1")))

	for what, err := range map[string]error{
		"retomar": s.ResumeSandbox(ctx, "nao", cp.StateSuspended, 0), "retomar com limite": s.ResumeSandbox(ctx, "nao", cp.StateSuspended, 1),
		"fixar": s.PinSandbox(ctx, "nao", true, 1), "soltar": s.PinSandbox(ctx, "nao", false, 1), "manter": s.SetSandboxKeepOn(ctx, "nao", since, nil),
		"tamanho": s.SetSandboxSize(ctx, "nao", ""), "trabalho": s.SetSandboxWork(ctx, "nao", ""), "docker": s.SetSandboxDocker(ctx, "nao", true), "navegador": s.SetSandboxBrowser(ctx, "nao", true),
		"exclusão": s.SetSandboxRetention(ctx, "nao", r), "apagar": s.ExpireSandbox(ctx, "nao", first), "prazo": s.SetSandboxAgreedKeep(ctx, "nao", 0, 1),
		"ceder": s.YieldReserve(ctx, "nao", "p", cp.StateRunning, cp.StateDeleting),
	} {
		if !errors.Is(err, cp.ErrNotFound) {
			t.Errorf("%s uma que não existe: %v", what, err)
		}
	}
}

// testRunningTogether confere que criações, retomadas e fixações simultâneas não
// passam do limite da pessoa.
func testRunningTogether(t *testing.T, s cp.Store) {
	const attempts, limit = 10, 3
	leo, _ := s.UpsertUser(ctx, cp.User{Subject: "kc|j", Email: "leo@x.com", Name: "Leo", Role: cp.RoleDev})
	for i := range attempts / 2 {
		if err := s.CreateSandbox(ctx, cp.Sandbox{ID: fmt.Sprintf("sbx-t%d", i), OwnerID: leo.ID, Blueprint: "linux", State: cp.StateSuspended}, cp.Quota{}); err != nil {
			t.Fatal(err)
		}
	}
	together := func(op func(i int) error) (accepted int) {
		errs := make(chan error, attempts)
		for i := range attempts {
			go func() { errs <- op(i) }()
		}
		for range attempts {
			if err := <-errs; err == nil {
				accepted++
			} else if !errors.Is(err, cp.ErrConflict) {
				t.Errorf("a recusa deveria ser um conflito: %v", err)
			}
		}
		return accepted
	}
	on := together(func(i int) error {
		if i < attempts/2 {
			return s.ResumeSandbox(ctx, fmt.Sprintf("sbx-t%d", i), cp.StateSuspended, limit)
		}
		return s.CreateSandbox(ctx, cp.Sandbox{ID: fmt.Sprintf("sbx-t%d", i), OwnerID: leo.ID, Blueprint: "linux", State: cp.StateProvisioning}, cp.Quota{Running: limit})
	})
	if on != limit {
		t.Errorf("ligadas: %d, esperado %d", on, limit)
	}
	if pinned := together(func(i int) error { return s.PinSandbox(ctx, fmt.Sprintf("sbx-t%d", i%(attempts/2)), true, 2) }); pinned < 2 {
		t.Errorf("fixações aceitas: %d", pinned)
	}
	list, err := s.ListSandboxes(ctx, cp.OwnedBy(leo.ID))
	pinned := 0
	for _, sb := range list {
		if sb.Pinned {
			pinned++
		}
	}
	if err != nil || pinned != 2 {
		t.Errorf("fixadas: %d, esperado 2 (%v)", pinned, err)
	}
}

// testWaitingTasks confere a fila das tarefas sem vaga.
func testWaitingTasks(t *testing.T, s cp.Store) {
	rui, _ := s.UpsertUser(ctx, cp.User{Subject: "kc|e", Email: "rui@x.com", Name: "Rui", Role: cp.RoleDev})
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.CreateTrigger(ctx, cp.Trigger{ID: "trg-e", Provider: cp.ProviderGitLab, OwnerID: rui.ID, RepoURL: "https://git.example.com/a/b", Label: "agent", Blueprint: "linux", SecretHash: "h"}))
	for i, id := range []string{"tsk-e1", "tsk-e2"} {
		must(s.CreateTask(ctx, cp.Task{ID: id, TriggerID: "trg-e", OwnerID: rui.ID, Project: "a/b", IssueIID: i + 1, Branch: id, State: cp.TaskStarting}))
	}
	must(s.WaitTask(ctx, "tsk-e2", cp.Wait{Pending: "faça", Detail: "sem vaga"}))
	must(s.WaitTask(ctx, "tsk-e1", cp.Wait{Pending: "comece", Detail: "sem vaga"}))
	must(s.WaitTask(ctx, "tsk-e2", cp.Wait{Pending: "e mais isto", Detail: "sem vaga"})) // não perde o lugar
	list, err := s.WaitingTasks(ctx)
	if err != nil || len(list) != 2 || list[0].ID != "tsk-e2" || list[0].Pending != "faça\n\ne mais isto" || list[0].Detail != "sem vaga" {
		t.Fatalf("fila: %+v %v", list, err)
	}
	got, err := s.StartWaiting(ctx, "tsk-e2")
	if err != nil || got.State != cp.TaskStarting || got.Pending != "faça\n\ne mais isto" {
		t.Fatalf("a vez: %+v %v", got, err)
	}
	if _, err := s.StartWaiting(ctx, "tsk-e2"); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("só um a leva: %v", err)
	}
	must(s.WaitTask(ctx, "tsk-e2", cp.Wait{Pending: "", Detail: "sem vaga de novo"})) // volta ao mesmo lugar
	if list, _ := s.WaitingTasks(ctx); len(list) != 2 || list[0].ID != "tsk-e2" || list[0].Pending != "faça\n\ne mais isto" {
		t.Errorf("de volta à fila: %+v", list)
	}
	must(s.UpdateTask(ctx, "tsk-e2", "", "s", cp.TaskRunning, ""))
	if got, _ := s.FindTaskByIssue(ctx, "trg-e", 2); got.Pending != "" {
		t.Errorf("começou: nada mais a dizer: %+v", got)
	}
	for _, c := range []struct {
		id, from, to string
		want         bool
	}{
		{"tsk-e1", "outro motivo", "sem verba", false}, {"tsk-e1", "sem vaga", "sem verba", true}, {"tsk-e1", "sem vaga", "sem verba", false},
		{"tsk-e2", "", "sem verba", false}, {"nao", "", "sem verba", false}, // já começou, e não existe
	} {
		if ok, err := s.SetWaitingDetail(ctx, c.id, c.from, cp.Wait{Detail: c.to, Reason: cp.ReasonTeamBudget}); err != nil || ok != c.want {
			t.Errorf("motivo de %s: %v %v", c.id, ok, err)
		}
	}
	if got, _ := s.FindTaskByIssue(ctx, "trg-e", 1); got.Detail != "sem verba" || got.State != cp.TaskWaiting || got.Pending != "comece" {
		t.Errorf("só o motivo muda: %+v", got)
	}
	// O aviso da verba é um por mês e por espera: sair da fila e voltar não o apaga.
	told := func(what string, month time.Time, want bool) {
		t.Helper()
		if ok, err := s.MarkBudgetTold(ctx, "tsk-e1", month); err != nil || ok != want {
			t.Errorf("%s: %v %v", what, ok, err)
		}
	}
	told("o primeiro", november, true)
	told("o mesmo mês", november, false)
	if _, err := s.StartWaiting(ctx, "tsk-e1"); err != nil {
		t.Fatal(err)
	}
	told("fora da fila", december, false)
	must(s.WaitTask(ctx, "tsk-e1", cp.Wait{Detail: "sem verba"}))
	told("de volta, no mesmo mês", november, false)
	if got, _ := s.FindTaskByIssue(ctx, "trg-e", 1); got.BudgetTold == nil || !got.BudgetTold.Equal(november) {
		t.Errorf("a marca: %+v", got)
	}
	told("o mês seguinte", december, true)
	must(s.UpdateTask(ctx, "tsk-e1", "", "s", cp.TaskRunning, ""))
	if got, _ := s.FindTaskByIssue(ctx, "trg-e", 1); got.BudgetTold != nil {
		t.Errorf("começou, a próxima espera é outra: %+v", got)
	}
	if err := s.WaitTask(ctx, "nao", cp.Wait{}); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("tarefa que não existe: %v", err)
	}
}

// testLeavingQueue confere o que tira uma tarefa da fila, e o que a fila guarda dela.
func testLeavingQueue(t *testing.T, s cp.Store) {
	rui, _ := s.UpsertUser(ctx, cp.User{Subject: "kc|q", Email: "rui@x.com", Name: "Rui", Role: cp.RoleDev})
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	find := func(iid int) cp.Task {
		t.Helper()
		got, err := s.FindTaskByIssue(ctx, "trg-q", iid)
		must(err)
		return got
	}
	must(s.CreateTrigger(ctx, cp.Trigger{ID: "trg-q", Provider: cp.ProviderGitLab, OwnerID: rui.ID, RepoURL: "https://git.example.com/a/b", Label: "agent", Blueprint: "linux", SecretHash: "h", WaitDays: 7}))
	for i, id := range []string{"tsk-q1", "tsk-q2", "tsk-q3"} {
		must(s.CreateTask(ctx, cp.Task{ID: id, TriggerID: "trg-q", OwnerID: rui.ID, Project: "a/b", IssueIID: i + 1, Branch: id, State: cp.TaskStarting}))
		must(s.SetTaskAsk(ctx, id, cp.TaskAsk{By: "rui", How: cp.AskedByLabel, IssueSum: "s1"}))
	}
	if got := find(1); got.How != cp.AskedByLabel || got.IssueSum != "s1" || got.AskedAt == nil || got.Since != nil {
		t.Errorf("o pedido: %+v", got)
	}
	for _, id := range []string{"tsk-q1", "tsk-q2"} {
		must(s.WaitTask(ctx, id, cp.Wait{Pending: "comece", Detail: "sem vaga", Reason: cp.ReasonLimit}))
	}
	first := *find(1).AskedAt
	must(s.SetTaskAsk(ctx, "tsk-q1", cp.TaskAsk{By: "bia", How: cp.AskedByComment}))
	if got := find(1); got.RequestedBy != "bia" || got.How != cp.AskedByLabel || got.IssueSum != "s1" || got.AskedAt.Before(first) || got.Since == nil || got.Reason != cp.ReasonLimit {
		t.Errorf("um comentário em quem espera não muda por que a tarefa existe: %+v", got)
	}

	// Na fila, a hora do pedido é a do servidor de código, e nunca volta.
	last := *find(1).AskedAt
	must(s.SetTaskAsk(ctx, "tsk-q1", cp.TaskAsk{By: "bia", At: last.Add(-time.Hour)}))
	if got := find(1); !got.AskedAt.Equal(last) {
		t.Errorf("um evento atrasado: %v, e era %v", got.AskedAt, last)
	}
	must(s.SetTaskAsk(ctx, "tsk-q1", cp.TaskAsk{By: "bia", At: last.Add(time.Second)}))
	if got := find(1); !got.AskedAt.Equal(last.Add(time.Second)) {
		t.Errorf("a hora do evento: %v", got.AskedAt)
	}
	must(s.SetTaskAsk(ctx, "tsk-q3", cp.TaskAsk{By: "rui", How: cp.AskedByLabel, IssueSum: "s1", At: last.Add(-time.Hour)}))
	if got := find(3); !got.AskedAt.Equal(last.Add(-time.Hour)) {
		t.Errorf("fora da fila, vale a do pedido novo: %v", got.AskedAt)
	}
	must(s.CreateTask(ctx, cp.Task{ID: "tsk-q4", TriggerID: "trg-q", OwnerID: rui.ID, Project: "a/b", IssueIID: 4, Branch: "q4", State: cp.TaskStarting, TaskWait: cp.TaskWait{AskedAt: &last}}))
	if got := find(4); got.AskedAt == nil || !got.AskedAt.Equal(last) {
		t.Errorf("a hora do pedido que criou a tarefa: %v", got.AskedAt)
	}

	// Quem já andava entra na fila sem um pedido; quem já está nela continua com o seu.
	must(s.WaitTask(ctx, "tsk-q4", cp.Wait{Detail: "sem vaga", GoesOn: true}))
	must(s.WaitTask(ctx, "tsk-q2", cp.Wait{Detail: "sem vaga", GoesOn: true}))
	if on, asked := find(4), find(2); on.How != cp.AskedToGoOn || asked.How != cp.AskedByLabel {
		t.Errorf("quem pediu: %q e %q", on.How, asked.How)
	}

	// Só quem espera recebe mais texto.
	for id, want := range map[string]bool{"tsk-q1": true, "tsk-q3": false, "nao": false} {
		if ok, err := s.AddPending(ctx, id, "e mais isto"); err != nil || ok != want {
			t.Errorf("texto a mais em %s: %v %v", id, ok, err)
		}
	}
	if got := find(1); got.Pending != "comece\n\ne mais isto" {
		t.Errorf("o que falta dizer: %q", got.Pending)
	}

	// Nenhuma voltou de um backup.
	if ok, err := s.ConfirmWaiting(ctx, "tsk-q1"); err != nil || ok {
		t.Errorf("nada a confirmar: %v %v", ok, err)
	}

	// Quem cancela e quem começa disputam a mesma troca: só um ganha.
	out, err := s.CancelWaiting(ctx, "tsk-q1", "cancelada")
	if err != nil || out.State != cp.TaskCanceled || out.Detail != "cancelada" || out.Pending != "" || out.Since != nil {
		t.Errorf("cancelada: %+v %v", out, err)
	}
	if got := find(1); got.State != cp.TaskCanceled || got.Pending != "" {
		t.Errorf("guardada: %+v", got)
	}
	_, again := s.CancelWaiting(ctx, "tsk-q1", "x")
	_, late := s.StartWaiting(ctx, "tsk-q1")
	_, running := s.CancelWaiting(ctx, "tsk-q3", "x")
	for what, err := range map[string]error{"cancelar de novo": again, "começar a cancelada": late, "cancelar a que não espera": running} {
		if !errors.Is(err, cp.ErrNotFound) {
			t.Errorf("%s: %v", what, err)
		}
	}
	must(s.WaitTask(ctx, "tsk-q3", cp.Wait{Detail: "sem vaga"}))
	for _, id := range []string{"tsk-q2", "tsk-q3"} {
		var wins atomic.Int32
		var wg sync.WaitGroup
		for i := range 8 {
			wg.Go(func() {
				var err error
				if i%2 == 0 {
					_, err = s.StartWaiting(ctx, id)
				} else {
					_, err = s.CancelWaiting(ctx, id, "cancelada")
				}
				if err == nil {
					wins.Add(1)
				} else if !errors.Is(err, cp.ErrNotFound) {
					t.Error(err)
				}
			})
		}
		wg.Wait()
		if wins.Load() != 1 {
			t.Errorf("%s: %d ganharam", id, wins.Load())
		}
	}

	// A vez do gatilho e o prazo dele.
	must(s.WaitTask(ctx, "tsk-q1", cp.Wait{Detail: "sem vaga"}))
	before := time.Now().Add(-time.Minute)
	if _, err := s.StartWaiting(ctx, "tsk-q1"); err != nil {
		t.Fatal(err)
	}
	tr, err := s.GetTrigger(ctx, "trg-q")
	if err != nil || tr.TurnAt == nil || tr.TurnAt.Before(before) || tr.WaitDays != 7 {
		t.Errorf("o gatilho: %+v %v", tr, err)
	}
	must(s.SetTriggerWaitDays(ctx, "trg-q", 90))
	if tr, err := s.GetTrigger(ctx, "trg-q"); err != nil || tr.WaitDays != 90 {
		t.Errorf("o prazo: %+v %v", tr, err)
	}
	if err := s.SetTriggerWaitDays(ctx, "nao", 5); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("gatilho que não existe: %v", err)
	}
	must(s.CreateTrigger(ctx, cp.Trigger{ID: "trg-q0", Provider: cp.ProviderGitLab, OwnerID: rui.ID, Label: "agent", Blueprint: "linux", SecretHash: "h0"}))
	if tr, err := s.GetTrigger(ctx, "trg-q0"); err != nil || cp.WaitDaysOr(tr.WaitDays) != cp.DefaultWaitDays || tr.TurnAt != nil {
		t.Errorf("sem dizer o prazo: %+v %v", tr, err)
	}
}

// testRunningMixed mistura tudo o que liga uma sandbox: criar, pegar e fazer
// reserva e retomar. A pessoa nunca passa do limite, e ninguém trava ninguém.
func testRunningMixed(t *testing.T, s cp.Store) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	ana, err := s.UpsertUser(ctx, cp.User{Subject: "kc|ana", Email: "ana@x.com", Name: "Ana"})
	if err != nil {
		t.Fatal(err)
	}
	const limit = 3
	for round := range 5 {
		pool := fmt.Sprintf("p%d", round)
		sandbox := func(id string, state cp.SandboxState, pool string) cp.Sandbox {
			return cp.Sandbox{ID: fmt.Sprintf("%s-%d", id, round), OwnerID: ana.ID, Blueprint: "linux", Pool: pool, State: state}
		}
		for i := range 2 {
			for _, sb := range []cp.Sandbox{sandbox(fmt.Sprint("reserva", i), cp.StateRunning, pool), sandbox(fmt.Sprint("suspensa", i), cp.StateSuspended, "")} {
				if err := s.CreateSandbox(ctx, sb, cp.Quota{}); err != nil {
					t.Fatal(err)
				}
			}
		}
		var wg sync.WaitGroup
		for i := range 4 {
			for _, turnOn := range []func() error{
				func() error {
					return s.CreateSandbox(ctx, sandbox(fmt.Sprint("nova", i), cp.StateProvisioning, ""), cp.Quota{Running: limit})
				},
				func() error {
					return s.CreateSandbox(ctx, sandbox(fmt.Sprint("outra", i), cp.StateProvisioning, pool), cp.Quota{Running: limit, Reserve: true})
				},
				func() error {
					_, err := s.ClaimWarmSandbox(ctx, pool, "linux", "", limit)
					return err
				},
				func() error {
					return s.ResumeSandbox(ctx, fmt.Sprintf("suspensa%d-%d", i%2, round), cp.StateSuspended, limit)
				},
			} {
				wg.Go(func() {
					var full *cp.RunningLimitError
					if err := turnOn(); err != nil && !errors.As(err, &full) && !errors.Is(err, cp.ErrConflict) && !errors.Is(err, cp.ErrNotFound) {
						t.Errorf("só a falta de vaga ou de reserva recusa: %v", err)
					}
				})
			}
		}
		wg.Wait()
		list, err := s.ListSandboxes(ctx, cp.Everything)
		if err != nil {
			t.Fatal(err)
		}
		on := 0
		for _, sb := range list {
			if sb.State.On() && sb.Pool == "" {
				on++
			}
			if err := s.DeleteSandbox(ctx, sb.ID); err != nil {
				t.Fatal(err)
			}
		}
		if on != limit {
			t.Fatalf("ligadas: %d, esperado o limite, %d", on, limit)
		}
	}
}

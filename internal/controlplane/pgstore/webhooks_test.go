package pgstore

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/storetest"
)

// A mudança e o evento valem juntos: se o evento não se grava, a mudança também
// não, e ninguém recebe a notícia do que não aconteceu.
func TestEventoNaTransacaoDaMudanca(t *testing.T) {
	s := newStore(t).(*Store)
	s.PublicURL = "https://agentes.example.com"
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	ana, err := s.UpsertUser(ctx, cp.User{Subject: "kc|ana", Email: "ana@x.com", Name: "Ana", Role: cp.RoleDev})
	must(err)
	must(storetest.SetPolicy(s, cp.WebhookPolicy{Enabled: true}))
	must(s.CreateWebhook(ctx, cp.Webhook{ID: "whk-1", OwnerID: ana.ID, Scope: cp.WebhookPersonal, State: cp.WebhookActive, Events: cp.EventTypes, CreatedAt: time.Now()}, 1))
	must(s.CreateTrigger(ctx, cp.Trigger{ID: "trg-1", OwnerID: ana.ID, Provider: "gitlab"}))
	sandbox := func(id, pool string) cp.Sandbox {
		return cp.Sandbox{ID: id, OwnerID: ana.ID, Blueprint: "b", Pool: pool, State: cp.StateRunning}
	}
	must(s.CreateSandbox(ctx, sandbox("sbx-1", ""), cp.Quota{}))
	must(s.CreateSandbox(ctx, sandbox("sbx-r", "trg-1"), cp.Quota{}))
	must(s.CreateTask(ctx, cp.Task{ID: "tsk-1", TriggerID: "trg-1", OwnerID: ana.ID, IssueIID: 1, State: cp.TaskStarting}))
	list, err := s.PageDeliveries(ctx, "whk-1", cp.PageQuery{Limit: 9})
	if err != nil || len(list) != 2 {
		t.Fatalf("a sandbox criada e pronta: %+v %v", list, err)
	}

	_, err = s.pool.Exec(ctx, "ALTER TABLE webhook_deliveries ADD CONSTRAINT quebrada CHECK (false) NOT VALID")
	must(err)
	link := cp.Link{Kind: cp.LinkChange, URL: "https://git.example.com/1", State: cp.LinkOpen}
	_, claimed := s.ClaimWarmSandbox(ctx, "trg-1", "b", "", 0)
	for what, err := range map[string]error{
		"criar sandbox": s.CreateSandbox(ctx, sandbox("sbx-2", ""), cp.Quota{}),
		"mudar sandbox": s.UpdateSandbox(ctx, "sbx-1", cp.StateRunning, cp.StateFailed, "", ""),
		"apagar":        s.DeleteSandbox(ctx, "sbx-1"),
		"pegar reserva": claimed,
		"criar tarefa":  s.CreateTask(ctx, cp.Task{ID: "tsk-2", TriggerID: "trg-1", OwnerID: ana.ID, IssueIID: 2, State: cp.TaskRunning}),
		"mudar tarefa":  s.UpdateTask(ctx, "tsk-1", "", "", cp.TaskRunning, ""),
		"abrir MR":      s.PutLink(ctx, "sbx-1", link),
	} {
		if err == nil {
			t.Errorf("%s: valeu sem o evento", what)
		}
	}
	sb, err := s.GetSandbox(ctx, "sbx-1")
	if err != nil || sb.State != cp.StateRunning {
		t.Errorf("sandbox: %+v %v", sb, err)
	}
	if _, err := s.GetSandbox(ctx, "sbx-2"); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("a sandbox que não foi criada: %v", err)
	}
	if reserve, _ := s.GetSandbox(ctx, "sbx-r"); reserve.Pool != "trg-1" {
		t.Errorf("a reserva: %+v", reserve)
	}
	if tasks, _ := s.ListTasks(ctx, ana.ID); len(tasks) != 1 || tasks[0].State != cp.TaskStarting {
		t.Errorf("tarefas: %+v", tasks)
	}
	if links, _ := s.ListLinks(ctx, "sbx-1"); len(links) != 0 {
		t.Errorf("vínculos: %+v", links)
	}

	// Com os webhooks desligados, a fila nem é tocada.
	_, err = s.pool.Exec(ctx, "DELETE FROM webhook_policy")
	must(err)
	must(s.UpdateSandbox(ctx, "sbx-1", cp.StateRunning, cp.StateSuspending, "", ""))
}

// Um processo lê a fila enquanto outro pega, falha e reagenda: a entrega não sai
// de novo antes da hora. A fila é grande para a leitura demorar.
func TestReagendadaNaoSaiAntesDaHora(t *testing.T) {
	s := newStore(t).(*Store)
	ctx := context.Background()
	ana, err := s.UpsertUser(ctx, cp.User{Subject: "kc|ana", Email: "ana@x.com", Name: "Ana", Role: cp.RoleDev})
	err = errors.Join(err, storetest.SetPolicy(s, cp.WebhookPolicy{Enabled: true}),
		s.CreateWebhook(ctx, cp.Webhook{ID: "whk-1", OwnerID: ana.ID, Scope: cp.WebhookPersonal, State: cp.WebhookActive, Events: cp.EventTypes, CreatedAt: time.Now()}, 1))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO webhook_deliveries (id, webhook_id, event_id, type, body, owner_id, team_id, sandbox_id, trigger_id, created_at, next_attempt_at)
		SELECT 'whd-' || i, 'whk-1', 'evt-' || i, 'x', '{}', $1, '', '', '', now(), now() - interval '1 minute' FROM generate_series(1, 20000) i`, ana.ID); err != nil {
		t.Fatal(err)
	}
	limits := cp.DeliveryLimits{Total: 32, PerHost: 32, PerOwner: 32}
	for range 12 {
		var wg sync.WaitGroup
		for who := range 2 {
			wg.Go(func() {
				time.Sleep(time.Duration(who) * 15 * time.Millisecond)
				now := time.Now()
				list, err := s.ClaimDeliveries(ctx, now, time.Minute, limits)
				if err != nil {
					t.Error(err)
				}
				for _, d := range list {
					if d.Attempts > 1 {
						t.Errorf("%s saiu antes da hora", d.ID)
					}
					if _, err := s.FinishDelivery(ctx, d.Delivery, cp.DeliveryResult{Status: cp.DeliveryPending, At: now, NextAttemptAt: now.Add(time.Hour), Error: cp.ErrorNoAnswer}); err != nil {
						t.Error(err)
					}
				}
			})
		}
		wg.Wait()
	}
}

// A mudança e o registro dela são uma coisa só: sem ele, a cópia da auditoria não para;
// e uma perda que não pôde ser registrada volta à fila.
func TestCopiaDaAuditoriaNaoParaSemRegistro(t *testing.T) {
	ctx := context.Background()
	s := newStore(t).(*Store)
	ana, err := s.UpsertUser(ctx, cp.User{Subject: "kc|ana", Email: "ana@example.com", Name: "Ana", Role: cp.RoleAdmin})
	w := cp.Webhook{ID: "whk-1", OwnerID: ana.ID, Name: "SIEM", Scope: cp.WebhookOrganization, URL: "https://siem.example.com/a", Host: "siem.example.com",
		Events: []cp.EventType{cp.EventAuditRecorded}, State: cp.WebhookActive, CreatedAt: time.Now()}
	err = errors.Join(err, storetest.SetPolicy(s, cp.WebhookPolicy{Enabled: true}), s.CreateWebhook(ctx, w, 9), s.AppendAudit(ctx, cp.AuditEntry{Action: "team.create"}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, "ALTER TABLE audit_log ADD CONSTRAINT recusa CHECK (action NOT LIKE 'webhook.%') NOT VALID"); err != nil {
		t.Fatal(err)
	}
	paused := w
	paused.State = cp.WebhookPaused
	_, deleted := s.DeleteWebhook(ctx, w.ID, cp.AuditEntry{Action: "webhook.delete"})
	for what, err := range map[string]error{"pausar": storetest.UpdateHook(s, paused), "apagar": deleted, "desligar tudo": storetest.SetPolicy(s, cp.WebhookPolicy{})} {
		if err == nil {
			t.Errorf("%s: valeu sem o registro", what)
		}
	}
	policy, _ := s.WebhookPolicy(ctx)
	if got, err := s.GetWebhook(ctx, w.ID); err != nil || got.State != cp.WebhookActive || !policy.Enabled || !got.AuditGap.Since.IsZero() {
		t.Fatalf("%+v %+v %v", got, policy, err)
	}
	now := time.Now().Add(time.Second)
	list, err := s.ClaimDeliveries(ctx, now, time.Minute, cp.DeliveryLimits{Total: 9, PerHost: 9, PerOwner: 9})
	if err != nil || len(list) != 1 {
		t.Fatalf("na fila: %+v %v", list, err)
	}
	lost := cp.DeliveryResult{Status: cp.DeliveryFailed, At: now, Lost: true, LostEntry: cp.AuditEntry{Action: "webhook.lost"}}
	end, err := s.FinishDelivery(ctx, list[0].Delivery, lost)
	got, _ := s.GetWebhook(ctx, w.ID)
	d, _ := s.GetDelivery(ctx, w.ID, list[0].ID)
	if err == nil || end.Told || d.Status != cp.DeliveryPending || !got.AuditGap.Since.IsZero() {
		t.Fatalf("a perda sem registro: %+v %v %+v %+v", end, err, d, got.AuditGap)
	}
}

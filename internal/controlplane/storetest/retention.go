package storetest

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
)

func testAuditEvents(t *testing.T, s cp.Store) {
	h := newHooks(t, s)
	w := cp.Webhook{ID: "whk-aud", OwnerID: h.ana.ID, Name: "SIEM", Scope: cp.WebhookOrganization, URL: "https://a.example.com/x", Host: "a.example.com",
		Events: []cp.EventType{cp.EventAuditRecorded}, State: cp.WebhookActive, CreatedAt: time.Now().Add(time.Minute).UTC()}
	h.must(s.CreateWebhook(ctx, w, 100))
	// A tela não deixa, e a fila também não: a auditoria é da organização.
	for _, scope := range []cp.WebhookScope{cp.WebhookPersonal, cp.WebhookTeam} {
		other := w
		other.ID, other.Scope = "whk-"+string(scope), scope
		if scope == cp.WebhookTeam {
			other.TeamID = "team-w"
		}
		h.must(s.CreateWebhook(ctx, other, 100))
	}
	h.must(s.AppendAudit(ctx, cp.AuditEntry{ActorID: h.ana.ID, Actor: "Ana", Action: "team.create", Target: "t9", Detail: "Vendas"}))
	h.must(s.AppendAudit(ctx, cp.AuditEntry{Actor: "Plataforma", Action: "webhook.stop", Target: "whk-1"}))
	list, err := s.PageAudit(ctx, cp.PageQuery{Limit: 10, Asc: true})
	h.must(err)
	sent := h.history("whk-aud")
	if len(sent) != 2 || len(list) != 2 {
		t.Fatalf("um evento por registro, também sem uma pessoa e com o relógio do banco atrás: %+v", sent)
	}
	for i, d := range sent {
		want := cp.AuditFact(list[i]).Body("", cp.EventPerson{}, nil)
		var event struct{ Data cp.AuditEventData }
		h.check(fmt.Sprintf("a entrega e o arquivo dizem o mesmo:\n%s\n%s", d.Body, want.Hidden), d.EventID == want.ID && d.Body == string(want.Hidden))
		h.check("o registro", json.Unmarshal([]byte(d.Body), &event) == nil && event.Data.Entry.ID == list[i].ID && event.Data.Entry.Action == list[i].Action)
	}
	h.check("só a organização recebe", len(h.history("whk-personal")) == 0 && len(h.history("whk-team")) == 0)
	w.State = cp.WebhookPaused
	h.must(s.UpdateWebhook(ctx, w))
	h.must(s.AppendAudit(ctx, cp.AuditEntry{Actor: "Ana", Action: "team.update"}))
	h.check("pausado não recebe", len(h.history("whk-aud")) == 2)
}

func testRetention(t *testing.T, s cp.Store) {
	h := newHooks(t, s)
	r, err := s.DataRetention(ctx)
	h.check("nasce sem prazos", err == nil && r == nil)
	change := cp.AuditEntry{Actor: "Ops", Action: "retention.update"}
	h.check("revisão que não existe", errors.Is(s.SetDataRetention(ctx, cp.DataRetention{Revision: 3}, change), cp.ErrConflict))
	h.must(s.SetDataRetention(ctx, cp.DataRetention{AuditDays: 200, TaskDays: 30, UsageDays: 100}, change))
	h.check("outra pessoa salvou antes", errors.Is(s.SetDataRetention(ctx, cp.DataRetention{AuditDays: 1}, change), cp.ErrConflict))
	h.must(s.SetDataRetention(ctx, cp.DataRetention{AuditDays: 0, TaskDays: 31, UsageDays: 100, Revision: 1}, change))
	h.check("revisão velha", errors.Is(s.SetDataRetention(ctx, cp.DataRetention{AuditDays: 1, Revision: 1}, change), cp.ErrConflict))
	r, err = s.DataRetention(ctx)
	h.check(fmt.Sprintf("gravados: %+v", r), err == nil && *r == cp.DataRetention{TaskDays: 31, UsageDays: 100, Revision: 2})
	trail := func() []cp.AuditEntry {
		list, err := s.PageAudit(ctx, cp.PageQuery{Limit: 100, Asc: true})
		h.must(err)
		return list
	}
	h.check("só as que valeram entram na auditoria", len(trail()) == 2)

	h.must(s.CreateTrigger(ctx, cp.Trigger{ID: "trg-r", OwnerID: h.ana.ID, Provider: cp.ProviderGitLab}))
	h.sandbox("sbx-viva", h.ana, "")
	for i, c := range []struct{ state, sandbox string }{
		{cp.TaskDone, "sbx-gone"}, {cp.TaskFailed, ""}, {cp.TaskRunning, "sbx-gone"}, // terminadas
		{cp.TaskDone, "sbx-viva"}, {cp.TaskStarting, ""}, {cp.TaskWaiting, ""}, // ficam
	} {
		h.must(s.CreateTask(ctx, cp.Task{ID: fmt.Sprintf("tsk-%d", i), TriggerID: "trg-r", OwnerID: h.ana.ID, IssueIID: i + 1, State: c.state, SandboxID: c.sandbox}))
	}
	soon := time.Now().Add(time.Hour)
	note := func(n int) cp.AuditEntry {
		return cp.AuditEntry{Actor: "Plataforma", Action: "retention.purge", Detail: fmt.Sprint(n)}
	}
	n, err := s.CountExpired(ctx, map[cp.ExpiredKind]time.Time{cp.ExpiredTasks: soon, cp.ExpiredAudit: soon})
	h.check(fmt.Sprintf("a contagem: %v %v", n, err), err == nil && n[cp.ExpiredTasks] == 3 && n[cp.ExpiredAudit] == 2)
	n, err = s.CountExpired(ctx, map[cp.ExpiredKind]time.Time{cp.ExpiredTasks: time.Now().Add(-time.Hour)})
	h.check("nada é tão antigo", err == nil && n[cp.ExpiredTasks] == 0)

	purge := func(kind cp.ExpiredKind, before time.Time, limit, want int) {
		h.Helper()
		got, err := s.PurgeExpired(ctx, kind, before, limit, 2, note)
		h.check(fmt.Sprintf("%s: saíram %d, esperado %d: %v", kind, got, want, err), err == nil && got == want)
	}
	_, err = s.PurgeExpired(ctx, cp.ExpiredTasks, soon, 10, 1, note)
	h.check("os prazos mudaram no meio", errors.Is(err, cp.ErrConflict))
	purge(cp.ExpiredTasks, time.Now().Add(-time.Hour), 10, 0)
	h.check("nada a contar, nada na auditoria", len(trail()) == 2)
	purge(cp.ExpiredTasks, soon, 2, 2)
	purge(cp.ExpiredTasks, soon, 2, 1)
	purge(cp.ExpiredTasks, soon, 2, 0)
	left, err := s.ListTasks(ctx, h.ana.ID)
	h.must(err)
	ids := []string{}
	for _, k := range left {
		ids = append(ids, k.ID)
	}
	h.check(fmt.Sprintf("ficam as que não terminaram e a que tem sandbox: %v", ids), len(ids) == 3 && !strings.Contains(strings.Join(ids, " "), "tsk-0") &&
		!strings.Contains(strings.Join(ids, " "), "tsk-1") && !strings.Contains(strings.Join(ids, " "), "tsk-2"))
	// Dois registros de mudança e dois de limpeza; os mais antigos saem primeiro.
	purge(cp.ExpiredAudit, soon, 3, 3)
	list := trail()
	h.check(fmt.Sprintf("a auditoria da limpeza: %+v", list), len(list) == 2 && list[0].Detail == "1" && list[1].Detail == "3" && list[1].Action == "retention.purge")
}

package storetest

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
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
	skip := len(auditTrail(h)) // as regras dos webhooks
	h.must(s.AppendAudit(ctx, cp.AuditEntry{ActorID: h.ana.ID, Actor: "Ana", Action: "team.create", Target: "t9", Detail: "Vendas"}))
	h.must(s.AppendAudit(ctx, cp.AuditEntry{Actor: "Plataforma", Action: "webhook.stop", Target: "whk-1"}))
	list := auditTrail(h)[skip:]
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
	rules, err := s.SecurityRules(ctx)
	h.must(err)
	h.must(s.SetSecurityRules(ctx, rules, rules.Revision(), cp.AuditEntry{Actor: "Ana", Action: "organization.policy_apply"}))
	h.check("o registro gravado junto de um perfil de segurança também sai", len(h.history("whk-aud")) == 3)
	w.State = cp.WebhookPaused
	h.must(UpdateHook(s, w))
	h.must(s.AppendAudit(ctx, cp.AuditEntry{Actor: "Ana", Action: "team.update"}))
	h.check("pausado recebe o registro da pausa, e mais nenhum", len(h.history("whk-aud")) == 4)
}

func auditTrail(h hooks) []cp.AuditEntry {
	h.Helper()
	list, err := h.s.PageAudit(ctx, cp.PageQuery{Limit: 100, Asc: true})
	h.must(err)
	return list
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
		return slices.DeleteFunc(auditTrail(h), func(e cp.AuditEntry) bool { return e.Action == "webhook.policy" })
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
	for i, c := range []struct{ state, sandbox string }{
		{cp.ReviewDone, ""}, {cp.ReviewFailed, "sbx-gone"}, // terminadas
		{cp.ReviewDone, "sbx-viva"}, {cp.ReviewWaiting, ""}, // ficam
	} {
		_, err := s.PutReview(ctx, cp.Review{ID: fmt.Sprintf("rev-%d", i), Repo: "git.example.com/acme/api", IID: i + 1, TriggerID: "trg-r", State: c.state, SandboxID: c.sandbox})
		h.must(err)
	}
	now := time.Now().UTC()
	for _, id := range []string{"nrq-respondido", "nrq-pendente"} {
		_, err := s.CreateNetworkRequest(ctx, cp.NetworkRequest{ID: id, BlueprintID: "linux", Host: id + ".example.com", Reason: "preciso", RequestedBy: h.ana.ID, CreatedAt: now, ExpiresAt: now.Add(time.Hour)}, 9)
		h.must(err)
	}
	_, err = s.DecideNetworkRequest(ctx, "nrq-respondido", cp.NetworkDecision{Status: cp.RequestRejected, By: "Ops", At: now})
	h.must(err)
	soon := time.Now().Add(time.Hour)
	note := func(n int) cp.AuditEntry {
		return cp.AuditEntry{Actor: "Plataforma", Action: "retention.purge", Detail: fmt.Sprint(n)}
	}
	// A tarefa com o MR aberto fica: sem ela, ninguém ouve o comentário nem move o cartão.
	open := cp.FlowCard{TriggerID: "trg-r", IssueIID: 1, Change: true}
	h.must(s.PutFlowCard(ctx, open))
	n, err := s.CountExpired(ctx, map[cp.ExpiredKind]time.Time{cp.ExpiredTasks: soon})
	h.check(fmt.Sprintf("com o MR aberto: %v %v", n, err), err == nil && n[cp.ExpiredTasks] == 4)
	open.Change = false
	h.must(s.PutFlowCard(ctx, open))
	// Também a que tem o CI de um MR acompanhado; quando ele para, ela sai, e leva o histórico.
	fix := cp.ChangeFix{ID: "fix-r", TaskID: "tsk-1", IID: 4, Branch: "agent/issue-2", State: cp.FixWatching, CheckAt: &soon}
	fix.Version, err = s.PutFix(ctx, fix)
	h.must(err)
	n, err = s.CountExpired(ctx, map[cp.ExpiredKind]time.Time{cp.ExpiredTasks: soon})
	h.check(fmt.Sprintf("com o CI acompanhado: %v %v", n, err), err == nil && n[cp.ExpiredTasks] == 4)
	fix.State, fix.CheckAt = cp.FixDone, nil
	_, err = s.PutFix(ctx, fix)
	h.must(err)
	// A varredura da rede não leva o respondido: o prazo dele é o da auditoria.
	_, err = s.SweepNetworkRequests(ctx, now.Add(time.Minute))
	h.must(err)
	n, err = s.CountExpired(ctx, map[cp.ExpiredKind]time.Time{cp.ExpiredTasks: soon, cp.ExpiredAudit: soon})
	h.check(fmt.Sprintf("a contagem: %v %v", n, err), err == nil && n[cp.ExpiredTasks] == 5 && n[cp.ExpiredAudit] == 4)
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
	purge(cp.ExpiredTasks, soon, 2, 4) // o lote vale para cada parte
	purge(cp.ExpiredTasks, soon, 2, 1)
	purge(cp.ExpiredTasks, soon, 2, 0)
	_, err = s.GetFix(ctx, "fix-r")
	h.check("o acompanhamento sai com a tarefa", errors.Is(err, cp.ErrNotFound))
	reviews, err := s.TriggerReviews(ctx, "trg-r", time.Time{}, 10)
	h.must(err)
	h.check(fmt.Sprintf("ficam a revisão aberta e a que tem sandbox: %+v", reviews), len(reviews) == 2 && !slices.ContainsFunc(reviews, func(r cp.Review) bool { return r.ID == "rev-0" || r.ID == "rev-1" }))
	left, err := s.ListTasks(ctx, h.ana.ID)
	h.must(err)
	ids := []string{}
	for _, k := range left {
		ids = append(ids, k.ID)
	}
	h.check(fmt.Sprintf("ficam as que não terminaram e a que tem sandbox: %v", ids), len(ids) == 3 && !strings.Contains(strings.Join(ids, " "), "tsk-0") &&
		!strings.Contains(strings.Join(ids, " "), "tsk-1") && !strings.Contains(strings.Join(ids, " "), "tsk-2"))
	// O das regras, dois de mudança e dois de limpeza; os mais antigos saem primeiro.
	purge(cp.ExpiredAudit, soon, 4, 5)
	requests, err := s.NetworkRequests(ctx, cp.NetworkRequestFilter{})
	h.must(err)
	h.check(fmt.Sprintf("fica o pedido pendente: %+v", requests), len(requests) == 1 && requests[0].ID == "nrq-pendente")
	list := trail()
	h.check(fmt.Sprintf("a auditoria da limpeza: %+v", list), len(list) == 2 && list[0].Detail == "1" && list[1].Detail == "5" && list[1].Action == "retention.purge")
}

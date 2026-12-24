package storetest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
)

// hooks são os webhooks de um teste: a Ana e a Bia num time, e o Rui fora dele.
type hooks struct {
	*testing.T
	s             cp.Store
	ana, bia, rui cp.User
}

func newHooks(t *testing.T, s cp.Store) hooks {
	t.Helper()
	h := hooks{T: t, s: s}
	person := func(name string) cp.User {
		u, err := s.UpsertUser(ctx, cp.User{Subject: "kc|w-" + name, Email: name + "@x.com", Name: name, Role: cp.RoleDev})
		h.must(err)
		return u
	}
	h.ana, h.bia, h.rui = person("Ana"), person("Bia"), person("Rui")
	h.must(s.CreateTeam(ctx, cp.Team{ID: "team-w", Name: "Pagamentos", Policy: cp.Unrestricted}))
	h.must(s.AddMember(ctx, "team-w", h.ana.ID, cp.TeamMember))
	h.must(s.AddMember(ctx, "team-w", h.bia.ID, cp.TeamMaintainer))
	h.must(SetPolicy(s, cp.WebhookPolicy{Enabled: true}))
	return h
}

// SetPolicy, UpdateHook e deleteHook fazem a mudança com um registro qualquer.
func SetPolicy(s cp.WebhookStore, p cp.WebhookPolicy) error {
	_, err := s.SetWebhookPolicy(ctx, p, cp.AuditEntry{Actor: "Ops", Action: "webhook.policy"})
	return err
}

func UpdateHook(s cp.WebhookStore, w cp.Webhook) error {
	_, err := s.UpdateWebhook(ctx, w, cp.AuditEntry{Actor: "Ops", Action: "webhook.update", Target: w.ID})
	return err
}

func deleteHook(s cp.WebhookStore, id string) error {
	_, err := s.DeleteWebhook(ctx, id, cp.AuditEntry{Actor: "Ops", Action: "webhook.delete", Target: id})
	return err
}

func (h hooks) purge(before time.Time) []string {
	h.Helper()
	ended, err := h.s.PurgeDeliveries(ctx, before)
	h.must(err)
	return ended
}

func (h hooks) must(err error) {
	h.Helper()
	if err != nil {
		h.Fatal(err)
	}
}

func (h hooks) check(what string, ok bool) {
	h.Helper()
	if !ok {
		h.Errorf("%s", what)
	}
}

// add cria um webhook que recebe tudo.
func (h hooks) add(id string, owner cp.User, scope cp.WebhookScope, host string) cp.Webhook {
	h.Helper()
	w := cp.Webhook{ID: id, OwnerID: owner.ID, Name: id, Scope: scope, URL: "https://" + host + "/x", Host: host, Events: cp.EventTypes,
		State: cp.WebhookActive, CreatedAt: time.Now().UTC().Truncate(time.Millisecond)}
	if scope == cp.WebhookTeam {
		w.TeamID = "team-w"
	}
	h.must(h.s.CreateWebhook(ctx, w, 100))
	return w
}

func (h hooks) history(id string) []cp.Delivery {
	h.Helper()
	list, err := h.s.PageDeliveries(ctx, id, cp.PageQuery{Limit: 100, Asc: true})
	h.must(err)
	return list
}

func (h hooks) types(id string) []cp.EventType {
	h.Helper()
	out := []cp.EventType{}
	for _, d := range h.history(id) {
		out = append(out, d.Type)
	}
	slices.Sort(out)
	return out
}

func (h hooks) sandbox(id string, owner cp.User, team string) {
	h.Helper()
	h.must(h.s.CreateSandbox(ctx, cp.Sandbox{ID: id, OwnerID: owner.ID, TeamID: team, Title: "Segredo do título", Blueprint: "b",
		RepoURL: "https://git.example.com/acme/api", State: cp.StateProvisioning}, cp.Quota{}))
}

var anyLimits = cp.DeliveryLimits{Total: 100, PerHost: 100, PerOwner: 100}

func (h hooks) claim(now time.Time, limits cp.DeliveryLimits) []cp.ClaimedDelivery {
	h.Helper()
	list, err := h.s.ClaimDeliveries(ctx, now, time.Minute, limits)
	h.must(err)
	return list
}

// due é uma hora em que tudo o que já está na fila venceu. O banco marca cada
// entrega com a hora de verdade: chame depois de enfileirar, nunca antes.
func due() time.Time { return time.Now().Add(time.Second).UTC().Truncate(time.Millisecond) }

func testWebhooks(t *testing.T, s cp.Store) {
	off, err := s.WebhookPolicy(ctx)
	if err != nil || off.Enabled || off.Hosts == nil || len(off.Hosts) != 0 {
		t.Fatalf("os webhooks nascem desligados: %+v %v", off, err)
	}
	h := newHooks(t, s)
	h.must(SetPolicy(s, cp.WebhookPolicy{Enabled: true, Hosts: []string{".example.com"}}))
	on, err := s.WebhookPolicy(ctx)
	h.check("regras trocadas", err == nil && on.Enabled && slices.Equal(on.Hosts, []string{".example.com"}))

	mine := h.add("whk-1", h.ana, cp.WebhookPersonal, "a.example.com")
	team := h.add("whk-2", h.bia, cp.WebhookTeam, "b.example.com")
	h.check("limite por pessoa", errors.Is(s.CreateWebhook(ctx, cp.Webhook{ID: "whk-3", OwnerID: h.ana.ID, Scope: cp.WebhookPersonal, State: cp.WebhookActive}, 1), cp.ErrConflict))
	got, err := s.GetWebhook(ctx, "whk-2")
	h.check("lido", err == nil && got.Owner == "Bia" && got.TeamID == "team-w" && got.URL == team.URL && got.Host == team.Host &&
		slices.Equal(got.Events, cp.EventTypes) && got.State == cp.WebhookActive && got.FailingSince.IsZero() && got.LastDeliveredAt.IsZero() && got.CreatedAt.Equal(team.CreatedAt))
	_, err = s.GetWebhook(ctx, "nao")
	h.check("webhook que não existe", errors.Is(err, cp.ErrNotFound))

	for _, c := range []struct {
		reach cp.Reach
		want  int
	}{{cp.Everything, 2}, {cp.OwnedBy(h.ana.ID), 1}, {cp.Reach{TeamIDs: []string{"team-w"}}, 1}, {cp.OwnedBy(h.rui.ID), 0}} {
		list, err := s.ListWebhooks(ctx, c.reach)
		h.check(fmt.Sprintf("alcance %+v: %d", c.reach, len(list)), err == nil && list != nil && len(list) == c.want)
	}

	mine.Name, mine.Events, mine.State = "Outro", []cp.EventType{cp.EventTaskFailed}, cp.WebhookPaused
	h.must(UpdateHook(s, mine))
	got, _ = s.GetWebhook(ctx, "whk-1")
	h.check("editado", got.Name == "Outro" && len(got.Events) == 1 && got.State == cp.WebhookPaused)
	mine.ID = "nao"
	h.check("editar o que não existe", errors.Is(UpdateHook(s, mine), cp.ErrNotFound))

	h.must(s.DeleteTeam(ctx, "team-w"))
	got, err = s.GetWebhook(ctx, "whk-2")
	h.check("o webhook de um time apagado fica sem time", err == nil && got.TeamID == "" && got.Scope == cp.WebhookTeam)
	h.sandbox("sbx-w0", h.bia, "")
	h.check("e não recebe nada", len(h.history("whk-2")) == 0)
	h.must(deleteHook(s, "whk-1"))
	h.check("apagar de novo", errors.Is(deleteHook(s, "whk-1"), cp.ErrNotFound))
}

// Cada mudança gera os eventos dela, para quem os alcança.
func testEvents(t *testing.T, s cp.Store) {
	h := newHooks(t, s)
	h.add("whk-ana", h.ana, cp.WebhookPersonal, "ana.example.com")
	h.add("whk-bia", h.bia, cp.WebhookPersonal, "bia.example.com")
	h.add("whk-time", h.bia, cp.WebhookTeam, "time.example.com")
	h.add("whk-org", h.rui, cp.WebhookOrganization, "org.example.com")
	paused := h.add("whk-pausado", h.ana, cp.WebhookPersonal, "p.example.com")
	paused.State = cp.WebhookPaused
	h.must(UpdateHook(s, paused))
	few := h.add("whk-poucos", h.ana, cp.WebhookPersonal, "f.example.com")
	few.Events = []cp.EventType{cp.EventSandboxDeleted}
	h.must(UpdateHook(s, few))

	h.sandbox("sbx-e1", h.ana, "team-w")
	step := func(from, to cp.SandboxState) {
		t.Helper()
		h.must(s.UpdateSandbox(ctx, "sbx-e1", from, to, "", "erro com senha=abc"))
	}
	step(cp.StateProvisioning, cp.StateRunning)
	h.check("mudança que perdeu a vez não gera evento", errors.Is(s.UpdateSandbox(ctx, "sbx-e1", cp.StateProvisioning, cp.StateFailed, "", ""), cp.ErrConflict))
	step(cp.StateRunning, cp.StateRunning)
	step(cp.StateRunning, cp.StateSuspending)
	step(cp.StateSuspending, cp.StateSuspended)
	now := time.Now().UTC()
	soon, later := now.Add(7*24*time.Hour), now.Add(9*24*time.Hour)
	for _, r := range []cp.Retention{
		{NoticeAt: &now}, // avisada de que fica: sem data, sem evento
		{DeleteAt: &soon, NoticeAt: &now},
		{DeleteAt: &soon, NoticeAt: &now, NoticeSent: true}, // o aviso saiu: a data é a mesma
		{DeleteAt: &later, NoticeAt: &now, NoticeSent: true},
		{},
	} {
		h.must(s.SetSandboxRetention(ctx, "sbx-e1", r))
	}
	var dates []string
	for _, d := range h.history("whk-time") {
		if d.Type == cp.EventSandboxExpiring {
			var body struct{ Data struct{ DeleteAt time.Time } }
			h.must(json.Unmarshal([]byte(d.Body), &body))
			dates = append(dates, body.Data.DeleteAt.UTC().Format(time.DateOnly))
		}
	}
	h.check(fmt.Sprintf("um evento por data: %v", dates), slices.Equal(dates, []string{soon.Format(time.DateOnly), later.Format(time.DateOnly)}))
	step(cp.StateSuspended, cp.StateResuming)
	step(cp.StateResuming, cp.StateFailed)
	link := cp.Link{Kind: cp.LinkChange, Source: "gitlab", Ref: "!3", Title: "Segredo do título", URL: "https://git.example.com/3", State: cp.LinkOpen}
	h.must(s.PutLink(ctx, "sbx-e1", link))
	h.must(s.PutLink(ctx, "sbx-e1", link)) // atualizar não é abrir
	h.must(s.PutLink(ctx, "sbx-e1", cp.Link{Kind: cp.LinkIssue, URL: "https://git.example.com/4"}))
	h.must(s.DeleteSandbox(ctx, "sbx-e1"))
	all := []cp.EventType{cp.EventChangeOpened, cp.EventSandboxCreated, cp.EventSandboxDeleted, cp.EventSandboxExpiring, cp.EventSandboxExpiring, cp.EventSandboxFailed, cp.EventSandboxReady, cp.EventSandboxSuspended}
	for id, want := range map[string][]cp.EventType{
		"whk-ana": all, "whk-time": all, "whk-org": all, "whk-bia": {}, "whk-pausado": {}, "whk-poucos": {cp.EventSandboxDeleted},
	} {
		if got := h.types(id); !slices.Equal(got, want) {
			t.Errorf("%s recebeu %v, esperado %v", id, got, want)
		}
	}
	ids := map[string]bool{}
	for _, d := range h.history("whk-ana") {
		ids[d.EventID] = true
		h.check("com o título para o dono: "+d.Body, strings.Contains(d.Body, "Segredo do título"))
	}
	for _, id := range []string{"whk-time", "whk-org"} {
		for _, d := range h.history(id) {
			h.check("sem o título para os outros: "+d.Body, !strings.Contains(d.Body, "Segredo do título") && strings.Contains(d.Body, `"titleHidden":true`))
			h.check("o mesmo evento tem o mesmo id em todos", ids[d.EventID])
		}
	}
	first := h.history("whk-time")[0]
	var body struct {
		ID      string `json:"id"`
		Type    string `json:"type"`
		Version int    `json:"version"`
		Data    struct {
			Owner cp.EventPerson `json:"owner"`
			Team  cp.EventTeam   `json:"team"`
		} `json:"data"`
	}
	h.must(json.Unmarshal([]byte(first.Body), &body))
	h.check(fmt.Sprintf("corpo: %+v", body), body.ID == first.EventID && body.Type == "sandbox.created" && body.Version == 1 &&
		body.Data.Owner == cp.EventPerson{ID: h.ana.ID, Name: "Ana"} && body.Data.Team == cp.EventTeam{ID: "team-w", Name: "Pagamentos"})
	h.check("o recurso da entrega", first.OwnerID == h.ana.ID && first.TeamID == "team-w" && first.SandboxID == "sbx-e1")
	for _, d := range h.history("whk-ana") {
		h.check("sem o erro nem o e-mail: "+d.Body, !strings.Contains(d.Body, "senha=") && !strings.Contains(d.Body, "@x.com"))
	}

	h.must(SetPolicy(s, cp.WebhookPolicy{}))
	h.check("desligar descarta a fila", !slices.ContainsFunc(h.history("whk-ana"), func(d cp.Delivery) bool { return d.Status != cp.DeliveryDiscarded || d.Body != "" }))
	h.sandbox("sbx-e2", h.ana, "")
	h.check("e, desligados, nada é gravado", len(h.history("whk-ana")) == len(all))
}

func testTaskEvents(t *testing.T, s cp.Store) {
	h := newHooks(t, s)
	h.add("whk-ana", h.ana, cp.WebhookPersonal, "ana.example.com")
	h.add("whk-time", h.bia, cp.WebhookTeam, "time.example.com")
	// A reserva só existe para as pessoas quando uma tarefa a pega.
	h.must(s.CreateSandbox(ctx, cp.Sandbox{ID: "sbx-r", OwnerID: h.ana.ID, Blueprint: "b", Pool: "trg-w", State: cp.StateProvisioning}, cp.Quota{}))
	h.must(s.UpdateSandbox(ctx, "sbx-r", cp.StateProvisioning, cp.StateRunning, "", ""))
	h.check("a reserva não aparece", len(h.history("whk-ana")) == 0)
	_, err := s.ClaimWarmSandbox(ctx, "trg-w", "b", "", 0)
	h.must(err)
	h.check("a reserva entregue nasce pronta", slices.Equal(h.types("whk-ana"), []cp.EventType{cp.EventSandboxCreated, cp.EventSandboxReady}))

	h.must(s.CreateTrigger(ctx, cp.Trigger{ID: "trg-w", OwnerID: h.ana.ID, TeamID: "team-w", Provider: "github", Blueprint: "b"}))
	h.must(s.CreateTask(ctx, cp.Task{ID: "tsk-w", TriggerID: "trg-w", OwnerID: h.ana.ID, Project: "acme/api", IssueIID: 7, IssueURL: "https://u:senha@git.example.com/7", Title: "Título da issue", State: cp.TaskStarting}))
	// Sem vaga, ela espera; tentar e não achar é a mesma espera.
	h.must(s.WaitTask(ctx, "tsk-w", cp.Wait{Pending: "faça", Detail: "sem vaga"}))
	_, err = s.StartWaiting(ctx, "tsk-w")
	h.must(err)
	h.must(s.WaitTask(ctx, "tsk-w", cp.Wait{Pending: "", Detail: "sem vaga"}))
	h.check("a espera diz o motivo", strings.Contains(h.history("whk-time")[0].Body, `"reason":"limit"`))
	for _, state := range []string{cp.TaskRunning, cp.TaskRunning, cp.TaskDone, cp.TaskRunning, cp.TaskFailed} {
		h.must(s.UpdateTask(ctx, "tsk-w", "sbx-r", "issue-7", state, "motivo com token"))
	}
	h.check("tarefa que não existe", errors.Is(s.UpdateTask(ctx, "nao", "", "", cp.TaskDone, ""), cp.ErrNotFound))
	want := []cp.EventType{cp.EventTaskCompleted, cp.EventTaskFailed, cp.EventTaskStarted, cp.EventTaskStarted, cp.EventTaskWaiting}
	if got := h.types("whk-time"); !slices.Equal(got, want) {
		t.Errorf("o time do gatilho recebeu %v, esperado %v", got, want)
	}
	for _, d := range h.history("whk-time") {
		h.check("corpo da tarefa: "+d.Body, strings.Contains(d.Body, `"source":"github"`) && strings.Contains(d.Body, `"issueNumber":7`) &&
			!strings.Contains(d.Body, "senha") && !strings.Contains(d.Body, "motivo") && !strings.Contains(d.Body, "Título da issue"))
	}

	// O mesmo alerta, visto duas vezes, é um evento só; o de antes do webhook não vai.
	sb, _ := s.GetSandbox(ctx, "sbx-r")
	alert := func(key string, at time.Time) []cp.Fact {
		return cp.AlertFacts(sb, cp.EventSession{Name: "s1"}, "question", key, at, nil)
	}
	before := len(h.history("whk-ana"))
	now := time.Now().Add(time.Second)
	h.must(s.EmitEvents(ctx, alert("a", now)...))
	h.must(s.EmitEvents(ctx, alert("a", now)...))
	h.must(s.EmitEvents(ctx, alert("b", now.Add(-time.Hour))...))
	h.check("alerta repetido", len(h.history("whk-ana")) == before+1)

	h.add("whk-bia", h.bia, cp.WebhookPersonal, "bia.example.com")
	h.must(s.CreateTrigger(ctx, cp.Trigger{ID: "trg-b", OwnerID: h.bia.ID, Provider: "github", Blueprint: "b", SecretHash: "b"}))
	for i, reason := range []string{cp.ReasonTeamLimit, cp.ReasonTeamBudget} {
		h.must(s.CreateTask(ctx, cp.Task{ID: "tsk-" + reason, TriggerID: "trg-b", OwnerID: h.bia.ID, Project: "acme/api", IssueIID: 90 + i, Branch: reason, State: cp.TaskStarting}))
		h.must(s.WaitTask(ctx, "tsk-"+reason, cp.Wait{Detail: "sem lugar", Reason: reason}))
		h.check("o motivo "+reason, slices.ContainsFunc(h.history("whk-bia"), func(d cp.Delivery) bool { return strings.Contains(d.Body, `"reason":"`+reason+`"`) }))
	}
}

// A fila: quem pega, o prazo, as cotas e o fim de cada tentativa.
func testDeliveries(t *testing.T, s cp.Store) {
	h := newHooks(t, s)
	h.add("whk-lento", h.ana, cp.WebhookPersonal, "lento.example.com")
	h.add("whk-bom", h.bia, cp.WebhookPersonal, "bom.example.com")
	for i := range 6 {
		h.sandbox(fmt.Sprintf("sbx-l%d", i), h.ana, "")
	}
	h.sandbox("sbx-b", h.bia, "")
	now := due()

	first := h.claim(now, cp.DeliveryLimits{Total: 10, PerHost: 2, PerOwner: 10})
	hosts := map[string]int{}
	for _, c := range first {
		hosts[c.Webhook.Host]++
		h.check("a tentativa conta ao pegar", c.Attempts == 1 && c.Body != "" && c.Webhook.URL != "" && c.OwnerID == c.Webhook.OwnerID)
	}
	h.check(fmt.Sprintf("o destino lento não toma a vez dos outros: %v", hosts), hosts["lento.example.com"] == 2 && hosts["bom.example.com"] == 1)
	h.check("com a cota cheia, ele espera", len(h.claim(now, cp.DeliveryLimits{Total: 10, PerHost: 2, PerOwner: 10})) == 0)
	h.check("cota por dono", len(h.claim(now, cp.DeliveryLimits{Total: 10, PerHost: 10, PerOwner: 3})) == 1)
	h.check("total", len(h.claim(now, cp.DeliveryLimits{Total: 2, PerHost: 10, PerOwner: 10})) == 2)
	h.check("o resto", len(h.claim(now, anyLimits)) == 1 && len(h.claim(now, anyLimits)) == 0)

	// Quem pegou morreu: a entrega volta depois do prazo, e a resposta atrasada
	// dele não vale mais.
	later := now.Add(2 * time.Minute)
	again := h.claim(later, anyLimits)
	h.check("de volta à fila", len(again) == 7)
	finish := func(d cp.Delivery, r cp.DeliveryResult) bool {
		t.Helper()
		end, err := s.FinishDelivery(ctx, d, r)
		h.must(err)
		return end.Stopped
	}
	read := func(d cp.Delivery) cp.Delivery {
		t.Helper()
		got, err := s.GetDelivery(ctx, d.WebhookID, d.ID)
		h.must(err)
		return got
	}
	finish(first[0].Delivery, cp.DeliveryResult{Status: cp.DeliveryDelivered, At: later, StatusCode: 200})
	h.check("resposta atrasada", read(first[0].Delivery).Status == cp.DeliveryPending)

	slow := slices.DeleteFunc(slices.Clone(again), func(c cp.ClaimedDelivery) bool { return c.WebhookID != "whk-lento" })
	d := slow[0].Delivery
	retry := later.Add(10 * time.Second)
	finish(d, cp.DeliveryResult{Status: cp.DeliveryPending, At: later, StatusCode: 503, Duration: 1500 * time.Millisecond, Error: cp.ErrorRejected, NextAttemptAt: retry, Blames: true})
	got := read(d)
	h.check(fmt.Sprintf("nova tentativa: %+v", got), got.Status == cp.DeliveryPending && got.StatusCode == 503 && got.DurationMs == 1500 && got.Error == cp.ErrorRejected &&
		got.NextAttemptAt.Equal(retry) && got.LastAttemptAt.Equal(later) && got.Attempts == 2)
	w, _ := s.GetWebhook(ctx, "whk-lento")
	h.check("falhando desde", w.FailingSince.Equal(later))
	h.check("antes da hora", len(h.claim(retry.Add(-time.Second), anyLimits)) == 0)
	h.check("na hora", len(h.claim(retry, anyLimits)) == 1)
	finish(slow[1].Delivery, cp.DeliveryResult{Status: cp.DeliveryFailed, At: retry, Error: cp.ErrorNoAnswer, Blames: true})
	w, _ = s.GetWebhook(ctx, "whk-lento")
	h.check("a primeira falha é que conta", w.FailingSince.Equal(later))
	finish(slow[2].Delivery, cp.DeliveryResult{Status: cp.DeliveryDelivered, At: retry, StatusCode: 204})
	w, _ = s.GetWebhook(ctx, "whk-lento")
	h.check("uma entrega boa limpa a falha", w.FailingSince.IsZero() && w.LastDeliveredAt.Equal(retry))
	h.check("entregue", read(slow[2].Delivery).Status == cp.DeliveryDelivered && read(slow[2].Delivery).NextAttemptAt.IsZero())
	finish(slow[3].Delivery, cp.DeliveryResult{Status: cp.DeliveryDiscarded, At: retry})
	h.check("descartada sem sair, sem corpo", read(slow[3].Delivery).Body == "" && read(slow[3].Delivery).LastAttemptAt.IsZero())

	h.check("410 desliga uma vez", finish(slow[4].Delivery, cp.DeliveryResult{Status: cp.DeliveryFailed, At: retry, StatusCode: 410, Error: cp.ErrorRejected, StopAs: cp.WebhookGone}))
	h.check("e só uma", !finish(slow[5].Delivery, cp.DeliveryResult{Status: cp.DeliveryFailed, At: retry, StatusCode: 410, StopAs: cp.WebhookGone}))
	w, _ = s.GetWebhook(ctx, "whk-lento")
	h.check("desligado", w.State == cp.WebhookGone)
	h.check("nada mais na fila dele", !slices.ContainsFunc(h.history("whk-lento"), func(d cp.Delivery) bool { return d.Status == cp.DeliveryPending }))
	h.check("o que já tinha saído guarda o corpo", read(d).Status == cp.DeliveryDiscarded && read(d).Body != "")

	// Ping e reenvio.
	ping := func(id string) error {
		return s.AddDelivery(ctx, cp.Delivery{ID: id, WebhookID: "whk-bom", EventID: "evt-ping", Type: cp.EventPing, Body: "{}", OwnerID: h.bia.ID, CreatedAt: later}, 2)
	}
	h.must(ping("whd-p1"))
	h.must(ping("whd-p2"))
	h.check("pedidos demais", errors.Is(ping("whd-p3"), cp.ErrConflict))
	h.check("ping de um webhook que não existe", errors.Is(s.AddDelivery(ctx, cp.Delivery{ID: "whd-p4", WebhookID: "nao", CreatedAt: later}, 2), cp.ErrNotFound))
	h.check("manual", read(cp.Delivery{WebhookID: "whk-bom", ID: "whd-p1"}).Manual)
	_, err := s.GetDelivery(ctx, "whk-lento", "whd-p1")
	h.check("entrega de outro webhook", errors.Is(err, cp.ErrNotFound))

	page, err := s.PageDeliveries(ctx, "whk-lento", cp.PageQuery{Limit: 2, Filters: []cp.Filter{{Field: "status", Op: cp.OpEq, Values: []any{"failed"}}}})
	h.check(fmt.Sprintf("filtro: %d %v", len(page), err), err == nil && len(page) == 2)
	h.purge(later.Add(time.Hour))
	h.check("a limpeza leva também o que ficou preso", len(h.history("whk-lento")) == 0 && len(h.history("whk-bom")) == 0)
}

// A fila de quatro pessoas, com destinos lentos, não atrasa a quinta: nem com o
// destino dela, nem num que todas usam.
func testTurns(t *testing.T, s cp.Store) {
	h := newHooks(t, s)
	limits := cp.DeliveryLimits{Total: 32, PerHost: 4, PerOwner: 8}
	people := []cp.User{}
	for i := range 5 {
		u, err := s.UpsertUser(ctx, cp.User{Subject: fmt.Sprint("kc|t", i), Email: fmt.Sprintf("t%d@x.com", i), Name: fmt.Sprint("T", i), Role: cp.RoleDev})
		h.must(err)
		people = append(people, u)
		for n := range 2 {
			h.add(fmt.Sprintf("whk-%d-%d", i, n), u, cp.WebhookPersonal, fmt.Sprintf("h%d-%d.example.com", i, n))
		}
		h.add(fmt.Sprintf("whk-%d-junto", i), u, cp.WebhookPersonal, "junto.example.com")
	}
	for i, u := range people[:4] {
		for n := range 12 {
			h.sandbox(fmt.Sprintf("sbx-t%d-%d", i, n), u, "")
		}
	}
	h.sandbox("sbx-t4", people[4], "")
	now := due()
	last := func(list []cp.ClaimedDelivery) (own, shared int) {
		for _, c := range list {
			if c.OwnerID == people[4].ID && c.Webhook.Host == "junto.example.com" {
				shared++
			} else if c.OwnerID == people[4].ID {
				own++
			}
		}
		return own, shared
	}
	first := h.claim(now, limits)
	own, shared := last(first)
	h.check(fmt.Sprintf("na primeira vez: %d de %d", own, len(first)), own == 2 && len(first) == 32)
	i := slices.IndexFunc(first, func(c cp.ClaimedDelivery) bool { return c.Webhook.Host == "junto.example.com" })
	_, err := s.FinishDelivery(ctx, first[i].Delivery, cp.DeliveryResult{Status: cp.DeliveryDelivered, At: now})
	h.must(err)
	_, later := last(h.claim(now, limits))
	h.check(fmt.Sprintf("a primeira vaga do destino de todos: %d e %d", shared, later), shared+later == 1)
}

// O time do que foi apagado, só enquanto há webhooks para usá-lo.
func testLastTeams(t *testing.T, s cp.Store) {
	h := newHooks(t, s)
	want := func(what, id, team string, wantErr error) {
		t.Helper()
		got, err := s.LastTeam(ctx, id)
		h.check(fmt.Sprintf("%s: %q %v", what, got, err), got == team && errors.Is(err, wantErr))
	}
	h.sandbox("sbx-1", h.ana, "team-w")
	h.sandbox("sbx-2", h.ana, "")
	h.sandbox("sbx-3", h.ana, "team-w")
	h.must(s.CreateTrigger(ctx, cp.Trigger{ID: "trg-1", OwnerID: h.ana.ID, TeamID: "team-w", Provider: "gitlab"}))
	want("o que existe", "sbx-1", "", cp.ErrNotFound)
	h.must(errors.Join(s.DeleteSandbox(ctx, "sbx-1"), s.DeleteSandbox(ctx, "sbx-2"), s.DeleteTrigger(ctx, "trg-1")))
	h.check("gatilho que não existe", errors.Is(s.DeleteTrigger(ctx, "trg-1"), cp.ErrNotFound))
	want("do time", "sbx-1", "team-w", nil)
	want("pessoal", "sbx-2", "", nil)
	want("gatilho", "trg-1", "team-w", nil)
	h.must(SetPolicy(s, cp.WebhookPolicy{}))
	h.must(s.DeleteSandbox(ctx, "sbx-3"))
	want("com os webhooks desligados", "sbx-3", "", cp.ErrNotFound)
	h.purge(time.Now().Add(time.Hour))
	want("depois da limpeza", "sbx-1", "", cp.ErrNotFound)
}

// Vários processos pegando ao mesmo tempo: cada entrega sai uma vez.
func testClaimRace(t *testing.T, s cp.Store) {
	h := newHooks(t, s)
	h.add("whk-1", h.ana, cp.WebhookPersonal, "a.example.com")
	const total = 40
	for i := range total {
		h.sandbox(fmt.Sprintf("sbx-c%d", i), h.ana, "")
	}
	now := due()
	var mu sync.Mutex
	seen := map[string]int{}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 20 {
				list, err := s.ClaimDeliveries(context.Background(), now, time.Minute, cp.DeliveryLimits{Total: 3, PerHost: 1000, PerOwner: 1000})
				if err != nil {
					t.Error(err)
					return
				}
				mu.Lock()
				for _, d := range list {
					seen[d.ID]++
				}
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	for _, c := range h.claim(now, anyLimits) {
		seen[c.ID]++
	}
	if len(seen) != total {
		t.Errorf("%d entregas pegas, de %d", len(seen), total)
	}
	for id, n := range seen {
		if n != 1 {
			t.Errorf("%s foi pega %d vezes", id, n)
		}
	}
}

// Falhas dos webhooks.

func (f *Faulty) WebhookPolicy(ctx context.Context) (cp.WebhookPolicy, error) {
	return query(f, "WebhookPolicy", func() (cp.WebhookPolicy, error) { return f.Store.WebhookPolicy(ctx) })
}

func (f *Faulty) SetWebhookPolicy(ctx context.Context, p cp.WebhookPolicy, e cp.AuditEntry) (cp.WebhookChange, error) {
	return query(f, "SetWebhookPolicy", func() (cp.WebhookChange, error) { return f.Store.SetWebhookPolicy(ctx, p, e) })
}

func (f *Faulty) CreateWebhook(ctx context.Context, w cp.Webhook, limit int) error {
	return run(f, "CreateWebhook", func() error { return f.Store.CreateWebhook(ctx, w, limit) })
}

func (f *Faulty) GetWebhook(ctx context.Context, id string) (cp.Webhook, error) {
	return query(f, "GetWebhook", func() (cp.Webhook, error) { return f.Store.GetWebhook(ctx, id) })
}

func (f *Faulty) ListWebhooks(ctx context.Context, reach cp.Reach) ([]cp.Webhook, error) {
	return query(f, "ListWebhooks", func() ([]cp.Webhook, error) { return f.Store.ListWebhooks(ctx, reach) })
}

func (f *Faulty) UpdateWebhook(ctx context.Context, w cp.Webhook, e cp.AuditEntry) (cp.WebhookChange, error) {
	return query(f, "UpdateWebhook", func() (cp.WebhookChange, error) { return f.Store.UpdateWebhook(ctx, w, e) })
}

func (f *Faulty) DeleteWebhook(ctx context.Context, id string, e cp.AuditEntry) (cp.WebhookChange, error) {
	return query(f, "DeleteWebhook", func() (cp.WebhookChange, error) { return f.Store.DeleteWebhook(ctx, id, e) })
}

func (f *Faulty) EmitEvents(ctx context.Context, facts ...cp.Fact) error {
	return run(f, "EmitEvents", func() error { return f.Store.EmitEvents(ctx, facts...) })
}

func (f *Faulty) AddDelivery(ctx context.Context, d cp.Delivery, limit int) error {
	return run(f, "AddDelivery", func() error { return f.Store.AddDelivery(ctx, d, limit) })
}

func (f *Faulty) ClaimDeliveries(ctx context.Context, now time.Time, lease time.Duration, limits cp.DeliveryLimits) ([]cp.ClaimedDelivery, error) {
	return query(f, "ClaimDeliveries", func() ([]cp.ClaimedDelivery, error) { return f.Store.ClaimDeliveries(ctx, now, lease, limits) })
}

func (f *Faulty) FinishDelivery(ctx context.Context, d cp.Delivery, r cp.DeliveryResult) (cp.DeliveryEnd, error) {
	return query(f, "FinishDelivery", func() (cp.DeliveryEnd, error) { return f.Store.FinishDelivery(ctx, d, r) })
}

func (f *Faulty) PurgeDeliveries(ctx context.Context, before time.Time) ([]string, error) {
	return query(f, "PurgeDeliveries", func() ([]string, error) { return f.Store.PurgeDeliveries(ctx, before) })
}

func (f *Faulty) LastTeam(ctx context.Context, id string) (string, error) {
	return query(f, "LastTeam", func() (string, error) { return f.Store.LastTeam(ctx, id) })
}

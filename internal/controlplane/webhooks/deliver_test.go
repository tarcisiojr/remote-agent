package webhooks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/storetest"
)

// facts é um fato de cada tipo, de uma sandbox e de uma tarefa da ana no time.
func (e *env) facts() []cp.Fact {
	e.t.Helper()
	e.sandbox("sbx-1", e.ana, "team-1")
	e.must(e.db.CreateTrigger(ctx, cp.Trigger{ID: "trg-1", OwnerID: e.ana.ID, TeamID: "team-1", Provider: "gitlab"}))
	e.must(e.db.CreateTask(ctx, cp.Task{ID: "tsk-1", TriggerID: "trg-1", OwnerID: e.ana.ID, SandboxID: "sbx-1", State: cp.TaskRunning}))
	sb, err := e.db.GetSandbox(ctx, "sbx-1")
	e.must(err)
	out := []cp.Fact{}
	for _, typ := range cp.EventTypes {
		f := cp.Fact{Type: typ, OwnerID: e.ana.ID}
		if strings.HasPrefix(string(typ), "task.") {
			f.Task = cp.Task{ID: "tsk-1", TriggerID: "trg-1", OwnerID: e.ana.ID, SandboxID: sb.ID, Title: "Título secreto"}
		} else {
			f.TeamID, f.Sandbox = "team-1", sb
		}
		out = append(out, f)
	}
	return out
}

// moveTrigger põe o agendamento dos fatos em outro time, com as sandboxes dele.
func moveTrigger(e *env, teamID string) error {
	old, err := e.db.GetTrigger(ctx, "trg-1")
	next := old
	next.TeamID = teamID
	return errors.Join(err, e.db.UpdateSchedule(ctx, old, next))
}

func closeTeam(e *env) error {
	return e.db.UpdateTeam(ctx, cp.Team{ID: "team-1", Name: "Pagamentos", Policy: cp.TeamPolicy{NoWebhooks: true}})
}

// Cada evento contra cada pessoa e cada alcance, e o que muda entre o evento e a
// entrega.
func TestQuemRecebeCadaEvento(t *testing.T) {
	const all, none = true, false
	for name, c := range map[string]struct {
		owner  func(*env) cp.User
		scope  cp.WebhookScope
		change func(*env) error // entre o evento e a entrega
		want   bool
		title  bool
	}{
		"dono":                 {owner: func(e *env) cp.User { return e.ana }, scope: cp.WebhookPersonal, want: all, title: true},
		"maintainer, pessoal":  {owner: func(e *env) cp.User { return e.bia }, scope: cp.WebhookPersonal, want: none},
		"de fora, pessoal":     {owner: func(e *env) cp.User { return e.rui }, scope: cp.WebhookPersonal, want: none},
		"administração, seu":   {owner: func(e *env) cp.User { return e.ops }, scope: cp.WebhookPersonal, want: none},
		"maintainer, do time":  {owner: func(e *env) cp.User { return e.bia }, scope: cp.WebhookTeam, want: all},
		"administração, todos": {owner: func(e *env) cp.User { return e.ops }, scope: cp.WebhookOrganization, want: all},
		"dono bloqueado": {owner: func(e *env) cp.User { return e.ana }, scope: cp.WebhookPersonal,
			change: func(e *env) error { return e.db.SetUserAccess(ctx, e.ana.ID, cp.RoleDev, true) }},
		"dono virou auditor": {owner: func(e *env) cp.User { return e.ana }, scope: cp.WebhookPersonal,
			change: func(e *env) error { return e.db.SetUserAccess(ctx, e.ana.ID, cp.RoleAuditor, false) }},
		"maintainer bloqueado": {owner: func(e *env) cp.User { return e.bia }, scope: cp.WebhookTeam,
			change: func(e *env) error { return e.db.SetUserAccess(ctx, e.bia.ID, cp.RoleDev, true) }},
		"maintainer virou membro": {owner: func(e *env) cp.User { return e.bia }, scope: cp.WebhookTeam,
			change: func(e *env) error { return e.db.SetMemberRole(ctx, "team-1", e.bia.ID, cp.TeamMember) }},
		"maintainer saiu": {owner: func(e *env) cp.User { return e.bia }, scope: cp.WebhookTeam,
			change: func(e *env) error { return e.db.RemoveMember(ctx, "team-1", e.bia.ID) }},
		"dono do recurso saiu do time": {owner: func(e *env) cp.User { return e.bia }, scope: cp.WebhookTeam,
			change: func(e *env) error { return e.db.RemoveMember(ctx, "team-1", e.ana.ID) }},
		"dono saiu, e a sandbox acabou": {owner: func(e *env) cp.User { return e.bia }, scope: cp.WebhookTeam,
			change: func(e *env) error {
				return errors.Join(e.db.RemoveMember(ctx, "team-1", e.ana.ID), e.db.DeleteSandbox(ctx, "sbx-1"))
			}},
		"a sandbox acabou, o dono ficou": {owner: func(e *env) cp.User { return e.bia }, scope: cp.WebhookTeam,
			change: func(e *env) error { return e.db.DeleteSandbox(ctx, "sbx-1") }, want: all},
		"o time acabou": {owner: func(e *env) cp.User { return e.bia }, scope: cp.WebhookTeam,
			change: func(e *env) error { return e.db.DeleteTeam(ctx, "team-1") }},
		"tudo virou pessoal": {owner: func(e *env) cp.User { return e.bia }, scope: cp.WebhookTeam,
			change: func(e *env) error { return moveTrigger(e, "") }},
		"virou pessoal e foi apagado": {owner: func(e *env) cp.User { return e.bia }, scope: cp.WebhookTeam,
			change: func(e *env) error {
				return errors.Join(moveTrigger(e, ""), e.db.DeleteSandbox(ctx, "sbx-1"), e.db.DeleteTrigger(ctx, "trg-1"))
			}},
		"apagado no time, o dono ficou": {owner: func(e *env) cp.User { return e.bia }, scope: cp.WebhookTeam,
			change: func(e *env) error {
				return errors.Join(e.db.DeleteSandbox(ctx, "sbx-1"), e.db.DeleteTrigger(ctx, "trg-1"))
			}, want: all},
		"ninguém guardou de quem era": {owner: func(e *env) cp.User { return e.ana }, scope: cp.WebhookPersonal,
			change: func(e *env) error {
				return errors.Join(e.db.DeleteSandbox(ctx, "sbx-1"), e.db.DeleteTrigger(ctx, "trg-1"), forgetTeams(e))
			}},
		"o time fechou, e o dono o deixou": {owner: func(e *env) cp.User { return e.ana }, scope: cp.WebhookPersonal,
			change: func(e *env) error { return errors.Join(closeTeam(e), moveTrigger(e, "")) }},
		"o time fechou e acabou, pessoal": {owner: func(e *env) cp.User { return e.ana }, scope: cp.WebhookPersonal,
			change: func(e *env) error { return errors.Join(closeTeam(e), e.db.DeleteTeam(ctx, "team-1")) }},
		"o time fechou, do time": {owner: func(e *env) cp.User { return e.bia }, scope: cp.WebhookTeam, change: closeTeam},
		"o time fechou, pessoal": {owner: func(e *env) cp.User { return e.ana }, scope: cp.WebhookPersonal, change: closeTeam},
		"o time fechou, a sandbox acabou": {owner: func(e *env) cp.User { return e.ana }, scope: cp.WebhookPersonal,
			change: func(e *env) error { return errors.Join(closeTeam(e), e.db.DeleteSandbox(ctx, "sbx-1")) }},
		"o time fechou, da organização": {owner: func(e *env) cp.User { return e.ops }, scope: cp.WebhookOrganization, change: closeTeam, want: all},
		"a organização fechou os times": {owner: func(e *env) cp.User { return e.ana }, scope: cp.WebhookPersonal,
			change: func(e *env) error {
				return e.db.SetOrganization(ctx, cp.Organization{Name: "Acme", Policy: cp.TeamPolicy{NoWebhooks: true}})
			}},
		"deixou de administrar": {owner: func(e *env) cp.User { return e.ops }, scope: cp.WebhookOrganization,
			change: func(e *env) error {
				return errors.Join(e.db.SetUserAccess(ctx, e.rui.ID, cp.RoleAdmin, false), e.db.SetUserAccess(ctx, e.ops.ID, cp.RoleDev, false))
			}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := setup(t)
			facts := e.facts()
			w := e.hook(c.owner(e), c.scope)
			e.must(e.db.EmitEvents(ctx, facts...))
			if c.change != nil {
				e.must(c.change(e))
			}
			for range 5 { // o limite por destino deixa sair poucas de cada vez
				e.round()
			}
			got := map[string]string{}
			for _, r := range e.taken() {
				var event cp.WebhookEvent
				e.must(json.Unmarshal([]byte(r.body), &event))
				got[string(event.Type)] = r.body
			}
			for _, f := range facts {
				body, ok := got[string(f.Type)]
				e.check(fmt.Sprintf("%s chegou: %v", f.Type, ok), ok == c.want)
				titled := c.title && !strings.HasPrefix(string(f.Type), "blueprint.") // o de um blueprint não leva título a ninguém
				e.check("título: "+body, !ok || strings.Contains(body, "Título secreto") == titled)
			}
			for _, d := range e.history(w.ID) {
				// Presa na fila, a entrega também não chega: não prova que foi recusada.
				e.check("ainda na fila: "+string(d.Type), d.Status != cp.DeliveryPending)
				if d.Status == cp.DeliveryDiscarded && d.Body != "" {
					t.Errorf("a entrega descartada guardou o corpo: %+v", d)
				}
			}
		})
	}
}

// forgetTeams apaga os times guardados, como a limpeza de dias depois.
func forgetTeams(e *env) error {
	list, err := e.db.ListWebhooks(ctx, cp.Everything)
	if err != nil {
		return err
	}
	if _, err := e.db.PurgeDeliveries(ctx, time.Now().Add(time.Hour)); err != nil {
		return err
	}
	for _, d := range []cp.Delivery{
		{ID: "whd-s", EventID: "evt-s", Type: cp.EventSandboxReady, SandboxID: "sbx-1"},
		{ID: "whd-t", EventID: "evt-t", Type: cp.EventTaskCompleted, SandboxID: "sbx-1", TriggerID: "trg-1"},
	} {
		d.WebhookID, d.OwnerID, d.TeamID, d.Body, d.CreatedAt = list[0].ID, e.ana.ID, "team-1", "{}", time.Now().UTC()
		if err := e.db.AddDelivery(ctx, d, 9); err != nil {
			return err
		}
	}
	return nil
}

// A tarefa sem sandbox, e o caminho inverso: o que era pessoal entra num time
// fechado com o evento na fila.
func TestTarefaMudaDeTime(t *testing.T) {
	for name, c := range map[string]struct {
		from, to string
		closed   bool
		owner    func(*env) cp.User
		scope    cp.WebhookScope
		want     cp.DeliveryStatus
	}{
		"saiu do time":                  {"team-1", "", false, func(e *env) cp.User { return e.bia }, cp.WebhookTeam, cp.DeliveryDiscarded},
		"ficou no time":                 {"team-1", "team-1", false, func(e *env) cp.User { return e.bia }, cp.WebhookTeam, cp.DeliveryDelivered},
		"entrou num time fechado":       {"", "team-1", true, func(e *env) cp.User { return e.ana }, cp.WebhookPersonal, cp.DeliveryDiscarded},
		"entrou num time aberto":        {"", "team-1", false, func(e *env) cp.User { return e.ana }, cp.WebhookPersonal, cp.DeliveryDelivered},
		"entrou no time depois do fato": {"", "team-1", false, func(e *env) cp.User { return e.bia }, cp.WebhookTeam, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := setup(t)
			e.must(e.db.CreateTrigger(ctx, cp.Trigger{ID: "trg-1", OwnerID: e.ana.ID, TeamID: c.from, Provider: cp.ProviderSchedule}))
			w := e.hook(c.owner(e), c.scope)
			e.must(e.db.CreateTask(ctx, cp.Task{ID: "tsk-1", TriggerID: "trg-1", OwnerID: e.ana.ID, State: cp.TaskFailed}))
			e.must(moveTrigger(e, c.to))
			if c.closed {
				e.must(closeTeam(e))
			}
			e.round()
			var got cp.DeliveryStatus
			if h := e.history(w.ID); len(h) > 0 {
				got = h[0].Status
			}
			e.check("a entrega: "+string(got), got == c.want)
			if c.want != cp.DeliveryDelivered {
				return
			}
			// O reenvio passa pela mesma conferência.
			e.must(moveTrigger(e, ""))
			_, err := e.Resend(ctx, c.owner(e), w.ID, e.history(w.ID)[0].ID)
			e.must(err)
			e.round()
			last := e.history(w.ID)[1]
			want := cp.DeliveryDiscarded
			if c.scope == cp.WebhookPersonal {
				want = cp.DeliveryDelivered
			}
			e.check("o reenvio: "+string(last.Status), last.Status == want)
		})
	}
}

// Quem perdeu o acesso não lê o que o webhook já levou.
func TestHistoricoDeQuemPerdeuOAcesso(t *testing.T) {
	for name, c := range map[string]struct {
		owner func(*env) cp.User
		scope cp.WebhookScope
		lose  func(*env) error
	}{
		"administrador rebaixado": {func(e *env) cp.User { return e.ops }, cp.WebhookOrganization, func(e *env) error {
			return errors.Join(e.db.SetUserAccess(ctx, e.rui.ID, cp.RoleAdmin, false), e.db.SetUserAccess(ctx, e.ops.ID, cp.RoleDev, false))
		}},
		"maintainer que virou membro": {func(e *env) cp.User { return e.bia }, cp.WebhookTeam, func(e *env) error {
			return e.db.SetMemberRole(ctx, "team-1", e.bia.ID, cp.TeamMember)
		}},
		"maintainer que saiu": {func(e *env) cp.User { return e.bia }, cp.WebhookTeam, func(e *env) error { return e.db.RemoveMember(ctx, "team-1", e.bia.ID) }},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := setup(t)
			w := e.hook(c.owner(e), c.scope)
			e.sandbox("sbx-1", e.ana, "team-1")
			e.round()
			read := func() cp.Delivery {
				t.Helper()
				list, err := e.Deliveries(ctx, e.user(c.owner(e)), w.ID, cp.PageQuery{Limit: 10})
				e.must(err)
				return list[0]
			}
			e.check("com acesso, lê", read().Body != "")
			e.must(c.lose(e))
			e.check("sem acesso, só vê que houve", read().Body == "" && read().Status == cp.DeliveryDelivered)
			// Nem com os webhooks desligados, que é outro motivo para nada sair.
			e.must(storetest.SetPolicy(e.db, cp.WebhookPolicy{}))
			e.check("com tudo desligado também", read().Body == "")
		})
	}
}

// A entrega presa num webhook pausado, ou com a plataforma fora do ar, não sai
// dias depois.
func TestEntregaPresa(t *testing.T) {
	t.Parallel()
	e := setup(t)
	w := e.hook(e.ana, cp.WebhookPersonal)
	e.sandbox("sbx-1", e.ana, "")
	e.pass(giveUp + time.Minute)
	e.round()
	d := e.history(w.ID)[0]
	e.check("descartada: "+string(d.Status), d.Status == cp.DeliveryDiscarded && d.Body == "" && len(e.taken()) == 0)
}

// Sem resposta, o tempo diria se há algo no endereço.
func TestDuracaoSoComResposta(t *testing.T) {
	t.Parallel()
	e := setup(t)
	w := e.hook(e.ana, cp.WebhookPersonal)
	e.gotMu.Lock()
	e.answer = func(http.ResponseWriter, *http.Request) {
		time.Sleep(20 * time.Millisecond)
		panic(http.ErrAbortHandler)
	}
	e.gotMu.Unlock()
	e.sandbox("sbx-1", e.ana, "")
	e.round()
	d := e.history(w.ID)[0]
	e.check(fmt.Sprintf("sem resposta: %+v", d), d.Error == cp.ErrorNoAnswer && d.StatusCode == 0 && d.DurationMs == 0)
	e.gotMu.Lock()
	e.answer = func(http.ResponseWriter, *http.Request) { time.Sleep(20 * time.Millisecond) }
	e.gotMu.Unlock()
	e.pass(time.Hour)
	e.round()
	e.check("com resposta", e.history(w.ID)[0].DurationMs >= 20)
}

func TestEntregaETentaDeNovo(t *testing.T) {
	t.Parallel()
	e := setup(t)
	w := e.hook(e.ana, cp.WebhookPersonal)
	e.sandbox("sbx-1", e.ana, "")
	e.reply(http.StatusServiceUnavailable)
	var id, body string
	attempts := 0
	start := e.now()
	for range 100 {
		e.round()
		for _, r := range e.taken() {
			if attempts++; attempts == 1 {
				id, body = r.id, r.body
			}
			e.check("o mesmo id e o mesmo corpo", r.id == id && r.body == body)
			signature, _ := sign(w.Secret, r.id, e.now(), r.body)
			e.check("cada tentativa tem o horário dela", r.timestamp == fmt.Sprint(e.now().Unix()) && r.signature == signature)
		}
		d := e.history(w.ID)[0]
		if d.Status != cp.DeliveryPending {
			break
		}
		e.check("nada antes da hora", d.NextAttemptAt.After(e.now()))
		e.pass(d.NextAttemptAt.Sub(e.now()))
	}
	d := e.history(w.ID)[0]
	took := e.now().Sub(start)
	e.check(fmt.Sprintf("desiste em 24 h: %v, %d tentativas", took, attempts), d.Status == cp.DeliveryFailed && took > giveUp-time.Minute && took <= giveUp+time.Minute && attempts >= 10 && attempts <= 30)
	e.check(fmt.Sprintf("falha registrada: %+v", d), d.StatusCode == 503 && d.Error == cp.ErrorRejected && d.Attempts == attempts)
	raw, _ := json.Marshal(d)
	e.check("nada da resposta do destino, em lugar nenhum", !strings.Contains(string(raw)+e.logs.String()+e.platform.trail(), "rede de dentro"))
	e.check("um dia de falha não desliga", !e.history(w.ID)[0].LastAttemptAt.IsZero() && e.state(w.ID) == cp.WebhookActive)

	e.reply(http.StatusOK)
	again, err := e.Resend(ctx, e.ana, w.ID, d.ID)
	e.check("reenvio", err == nil && again.EventID == d.EventID && again.Manual && again.Body == "")
	_, err = e.Resend(ctx, e.ana, w.ID, again.ID)
	e.check("o que ainda não saiu não se reenvia", errors.Is(err, cp.ErrConflict))
	page, err := e.Deliveries(ctx, e.ana, w.ID, cp.PageQuery{Limit: 10})
	e.check("o corpo só aparece depois de sair", err == nil && page[0].ID == again.ID && page[0].Body == "" && page[1].Body == body)
	e.round()
	got := e.taken()
	e.check("chegou", len(got) == 1 && got[0].id == id && got[0].body == body)
	hook, _ := e.db.GetWebhook(ctx, w.ID)
	e.check("a falha foi esquecida", hook.FailingSince.IsZero() && hook.LastDeliveredAt.Equal(e.now()))
	e.check("medidas: "+strings.Join(e.meter.results, " "), e.meter.results[0] == ResultRetry && e.meter.results[attempts-1] == ResultFailed && e.meter.results[attempts] == ResultDelivered)
}

// late põe na fila um evento da hora do relógio dos testes: o banco marca os que
// ele grava com a hora de verdade.
func (e *env) late(webhookID, sandboxID string) {
	e.t.Helper()
	e.must(e.db.CreateSandbox(ctx, cp.Sandbox{ID: sandboxID, OwnerID: e.ana.ID, Pool: "reserva"}, cp.Quota{}))
	e.must(e.db.AddDelivery(ctx, cp.Delivery{ID: "whd-" + sandboxID, EventID: "evt-" + sandboxID, WebhookID: webhookID, Type: cp.EventSandboxReady,
		OwnerID: e.ana.ID, SandboxID: sandboxID, Body: "{}", CreatedAt: e.now()}, 9))
}

func (e *env) state(id string) cp.WebhookState {
	e.t.Helper()
	w, err := e.db.GetWebhook(ctx, id)
	e.must(err)
	return w.State
}

// failsFor é um webhook cujo destino falha durante todo o tempo.
func failsFor(t *testing.T, d time.Duration) (*env, Created) {
	t.Helper()
	e := setup(t)
	w := e.hook(e.ana, cp.WebhookPersonal)
	e.reply(http.StatusInternalServerError)
	e.sandbox("sbx-1", e.ana, "")
	e.round()
	e.pass(d)
	e.round()
	e.check("desistiu da entrega", e.history(w.ID)[0].Status == cp.DeliveryFailed)
	return e, w
}

func TestDestinoQueFalhaPorUmDia(t *testing.T) {
	t.Parallel()
	e, w := failsFor(t, giveUp)
	e.check("continua ligado", e.state(w.ID) == cp.WebhookActive && len(e.platform.notices) == 0)
}

// Dias de falha desligam o webhook, com um aviso só.
func TestDestinoQueFalhaPorDias(t *testing.T) {
	t.Parallel()
	e, w := failsFor(t, stopAfter)
	e.check("desligado", e.state(w.ID) == cp.WebhookFailed)
	e.check(e.platform.trail(), len(e.platform.notices) == 1 && strings.HasPrefix(e.platform.notices[0], e.ana.ID+"|*Webhook desligado* · Avisos: o destino falha há dias") &&
		strings.Contains(e.platform.trail(), cp.Platform.Name+"|webhook.stop|"+w.ID+"|Avisos: "))
	active := cp.WebhookActive
	got, err := e.Update(ctx, e.ana, w.ID, UpdateRequest{State: &active})
	e.check("ligado de novo, sem as falhas", err == nil && got.State == cp.WebhookActive && got.FailingSince.IsZero())
}

func TestDestinoQueNaoQuerMais(t *testing.T) {
	t.Parallel()
	e := setup(t)
	w := e.hook(e.ana, cp.WebhookPersonal)
	e.sandbox("sbx-1", e.ana, "")
	e.reply(http.StatusGone)
	e.round()
	e.check("410 desliga na hora", e.state(w.ID) == cp.WebhookGone && len(e.platform.notices) == 1 && strings.Contains(e.platform.notices[0], "(410)"))
}

func TestPing(t *testing.T) {
	t.Parallel()
	e := setup(t)
	w := e.hook(e.bia, cp.WebhookTeam)
	e.reply(http.StatusTeapot)
	d, err := e.Ping(ctx, e.bia, w.ID)
	e.must(err)
	e.round()
	got := e.taken()
	e.check(fmt.Sprintf("ping: %+v", got), len(got) == 1 && strings.Contains(got[0].body, `"type":"ping"`) && strings.Contains(got[0].body, w.ID))
	done, err := e.db.GetDelivery(ctx, w.ID, d.ID)
	e.check("uma tentativa só", err == nil && done.Status == cp.DeliveryFailed && done.StatusCode == 418)
	hook, _ := e.db.GetWebhook(ctx, w.ID)
	e.check("um teste não conta contra o destino", hook.FailingSince.IsZero())
	for range maxManual {
		_, err := e.Ping(ctx, e.bia, w.ID)
		e.must(err)
	}
	_, err = e.Ping(ctx, e.bia, w.ID)
	e.check("pedidos demais", errors.Is(err, cp.ErrConflict))
	for method, call := range map[string]func() error{
		"WebhookPolicy": func() error { _, err := e.Ping(ctx, e.bia, w.ID); return err },
		"GetUser":       func() error { _, err := e.Ping(ctx, e.bia, w.ID); return err },
		"AddDelivery":   func() error { _, err := e.Ping(ctx, e.bia, w.ID); return err },
		"ListWebhooks":  func() error { _, err := e.List(ctx, e.bia); return err },
	} {
		e.db.Fail(method)
		e.check(method+" fora", errors.Is(call(), storetest.ErrInjected))
	}
	e.db.Fail("GetUser")
	_, err = e.List(ctx, e.bia)
	e.check("lista sem as pessoas", errors.Is(err, storetest.ErrInjected))
	e.db.Fail("WebhookPolicy")
	_, err = e.List(ctx, e.bia)
	e.check("lista sem as regras", errors.Is(err, storetest.ErrInjected))
	_, err = e.Create(ctx, e.bia, CreateRequest{})
	e.check("criar sem as regras", errors.Is(err, storetest.ErrInjected))
	e.db.Fail()
	_, err = e.Resend(ctx, e.bia, w.ID, "whd-nao")
	e.check("entrega que não existe", errors.Is(err, cp.ErrNotFound))
	e.db.Fail("SetWebhookPolicy")
	_, err = e.SetPolicy(ctx, e.ops, cp.WebhookPolicy{})
	e.check("regras não gravadas", errors.Is(err, storetest.ErrInjected))
}

// A falha da plataforma não é do destino: tenta de novo e não conta contra ele.
func TestFalhaDaPlataforma(t *testing.T) {
	for name, c := range map[string]struct{ broke, fix func(*env, string) }{
		"cofre fora":      {func(e *env, _ string) { e.vault.fail(errors.New("fora")) }, func(e *env, _ string) { e.vault.fail(nil) }},
		"banco fora":      {func(e *env, _ string) { e.db.Fail("GetUser") }, func(e *env, _ string) { e.db.Fail() }},
		"sem a sandbox":   {func(e *env, _ string) { e.db.Fail("GetSandbox") }, func(e *env, _ string) { e.db.Fail() }},
		"sem o segredo":   {func(e *env, id string) { e.vault.secrets[id] = cp.WebhookSecret{} }, func(e *env, id string) { e.vault.secrets[id] = cp.WebhookSecret{Current: newSecret()} }},
		"fim não gravado": {func(e *env, _ string) { e.db.Fail("FinishDelivery") }, func(e *env, _ string) { e.db.Fail() }},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := setup(t)
			w := e.hook(e.bia, cp.WebhookTeam)
			e.sandbox("sbx-1", e.ana, "team-1")
			c.broke(e, w.ID)
			e.round()
			first := e.taken()
			c.fix(e, w.ID)
			d := e.history(w.ID)[0]
			hook, _ := e.db.GetWebhook(ctx, w.ID)
			e.check(fmt.Sprintf("continua na fila: %+v", d), d.Status == cp.DeliveryPending && hook.FailingSince.IsZero())
			e.check("registrada", strings.Contains(e.logs.String(), d.ID))
			e.pass(lease + time.Second)
			e.round()
			second := e.taken()
			e.check("chega depois", len(second) == 1 && e.history(w.ID)[0].Status == cp.DeliveryDelivered)
			if name == "fim não gravado" {
				e.check("repetida com o mesmo id", len(first) == 1 && first[0].id == second[0].id)
			}
		})
	}
}

// Um destino que não responde ocupa só a cota dele.
func TestDestinoLento(t *testing.T) {
	t.Parallel()
	e := setup(t)
	release := make(chan struct{})
	e.answer = func(_ http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/lento") {
			<-release
		}
	}
	slow := e.hook(e.ana, cp.WebhookPersonal)
	url := e.target.URL + "/lento"
	_, err := e.Update(ctx, e.ana, slow.ID, UpdateRequest{URL: &url})
	e.must(err)
	for i := range maxPerHost + 3 {
		e.sandbox(fmt.Sprintf("sbx-%d", i), e.ana, "")
	}
	e.must(e.Deliver(ctx))
	e.must(e.Deliver(ctx))
	e.check("a cota do destino", e.flying.Load() == maxPerHost)
	close(release)
	e.Wait()
	e.check("nada mais no ar", e.flying.Load() == 0)

	e.flying.Store(maxFlying)
	before := len(e.taken())
	e.must(e.Deliver(ctx))
	e.Wait()
	e.check("no limite, não pega mais", before == maxPerHost && len(e.taken()) == 0)
}

// Dois processos com a mesma fila: um morre com a entrega na mão, e o outro a
// faz quando o prazo acaba. O que o primeiro disser depois não vale.
func TestOutroProcessoAssume(t *testing.T) {
	t.Parallel()
	e := setup(t)
	w := e.hook(e.ana, cp.WebhookPersonal)
	e.sandbox("sbx-1", e.ana, "")
	limits := cp.DeliveryLimits{Total: 10, PerHost: 10, PerOwner: 10}
	e.sync()
	dead, err := e.db.ClaimDeliveries(ctx, e.now(), lease, limits)
	e.check("o primeiro pegou", err == nil && len(dead) == 1)
	e.round()
	e.check("ainda é dele", len(e.taken()) == 0)
	e.pass(lease)
	e.round()
	e.check("o segundo entregou", len(e.taken()) == 1)
	end, err := e.db.FinishDelivery(ctx, dead[0].Delivery, cp.DeliveryResult{Status: cp.DeliveryFailed, At: e.now(), StopAs: cp.WebhookFailed})
	e.check("o que o primeiro diz não vale", err == nil && !end.Stopped && e.state(w.ID) == cp.WebhookActive && e.history(w.ID)[0].Status == cp.DeliveryDelivered)
}

// slowPurge é um banco em que a limpeza demora.
type slowPurge struct {
	cp.Store
	e *env
}

func (s slowPurge) PurgeDeliveries(ctx context.Context, before time.Time) ([]string, error) {
	s.e.pass(lease)
	return s.Store.PurgeDeliveries(ctx, before)
}

// Num servidor lento, a limpeza não gasta o prazo da reserva: outro processo
// repetiria a entrega com esta ainda no ar.
func TestLimpezaLentaNaoGastaAReserva(t *testing.T) {
	t.Parallel()
	e := setup(t)
	e.store = slowPurge{e.db, e}
	e.hook(e.ana, cp.WebhookPersonal)
	e.sandbox("sbx-1", e.ana, "")
	release := make(chan struct{})
	e.gotMu.Lock()
	e.answer = func(http.ResponseWriter, *http.Request) { <-release }
	e.gotMu.Unlock()
	e.must(e.Deliver(ctx))
	other, err := e.db.ClaimDeliveries(ctx, e.now(), lease, cp.DeliveryLimits{Total: 9, PerHost: 9, PerOwner: 9})
	close(release)
	e.Wait()
	e.check(fmt.Sprintf("a entrega no ar é de quem a pegou: %+v %v", other, err), err == nil && len(other) == 0)
	e.check("e sai uma vez", len(e.taken()) == 1)
}

func TestRotinaDeEntrega(t *testing.T) {
	t.Parallel()
	e := setup(t)
	w := e.hook(e.ana, cp.WebhookPersonal)
	e.sandbox("sbx-velha", e.ana, "")
	e.round()
	e.pass(history + time.Hour)
	run, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	e.db.Fail("PurgeDeliveries", "ClaimDeliveries")
	go func() { e.Watch(run, time.Millisecond); close(done) }()
	until := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
			if ok() {
				return
			}
		}
		t.Fatal(what)
	}
	until("aviso da queda", func() bool { return strings.Contains(e.logs.String(), "não pôde ser lida") })
	e.db.Fail("ClaimDeliveries")
	until("limpeza do histórico", func() bool { return len(e.history(w.ID)) == 0 })
	e.db.Fail()
	e.late(w.ID, "sbx-nova")
	until("entrega", func() bool {
		return slices.ContainsFunc(e.history(w.ID), func(d cp.Delivery) bool { return d.Status == cp.DeliveryDelivered })
	})
	stop()
	<-done
	e.Wait()
	e.check("um aviso por queda", strings.Count(e.logs.String(), "não pôde ser lida") == 1)
	New(e.db, e.vault, e.platform, e.sender, nil, e.log).meter.WebhookDelivery("", 0)
	New(e.db, e.vault, e.platform, e.sender, nil, e.log).meter.Routine("", nil)
}

func TestEsperaCresceComSorteio(t *testing.T) {
	last := time.Duration(0)
	for attempt, base := range []time.Duration{10 * time.Second, 30 * time.Second, 90 * time.Second, 270 * time.Second} {
		seen := map[time.Duration]bool{}
		for range 50 {
			d := wait(attempt + 1)
			seen[d] = true
			if d < base/2 || d >= base || d < last/3 {
				t.Errorf("tentativa %d: %v", attempt+1, d)
			}
		}
		if last = base; len(seen) < 10 {
			t.Errorf("tentativa %d sem sorteio", attempt+1)
		}
	}
	if d := wait(1000); d < maxRetry/2 || d >= maxRetry {
		t.Errorf("teto: %v", d)
	}
}

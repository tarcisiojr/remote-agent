package webhooks

import (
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

// auditHook é um webhook da organização que leva a auditoria, com um registro na fila.
func auditHook(t *testing.T) (*env, Created) {
	t.Helper()
	e := setup(t)
	w, err := e.Create(ctx, e.ops, CreateRequest{Name: "SIEM", URL: e.target.URL + "/siem", Scope: cp.WebhookOrganization, Events: []cp.EventType{cp.EventAuditRecorded}})
	e.must(err)
	e.record()
	return e, w
}

func (e *env) record() {
	e.t.Helper()
	e.must(e.db.AppendAudit(ctx, cp.AuditEntry{ActorID: e.ana.ID, Actor: "Ana", Action: "team.create", Target: "t1"}))
}

// lateRecord põe na fila um registro da hora do relógio dos testes.
func (e *env) lateRecord(w Created, id string) {
	e.t.Helper()
	e.must(e.db.AddDelivery(ctx, cp.Delivery{ID: "whd-" + id, EventID: "evt-" + id, WebhookID: w.ID, Type: cp.EventAuditRecorded, Body: "{}", CreatedAt: e.now()}, 9))
}

func TestSoAOrganizacaoRecebeAAuditoria(t *testing.T) {
	t.Parallel()
	e := setup(t)
	req := CreateRequest{Name: "SIEM", URL: "https://hooks.example.com", Events: []cp.EventType{cp.EventAuditRecorded}}
	try := func(who cp.User, scope cp.WebhookScope, team string) error {
		req.Scope, req.TeamID = scope, team
		_, err := e.Create(ctx, who, req)
		return err
	}
	e.check("pessoal", errors.Is(try(e.ops, cp.WebhookPersonal, ""), cp.ErrInvalidInput))
	e.check("do time", errors.Is(try(e.bia, cp.WebhookTeam, "team-1"), cp.ErrInvalidInput))
	e.check("da organização, por quem não administra", errors.Is(try(e.ana, cp.WebhookOrganization, ""), cp.ErrForbidden))
	w := e.hook(e.ana, cp.WebhookPersonal)
	_, err := e.Update(ctx, e.ana, w.ID, UpdateRequest{Events: []cp.EventType{cp.EventAuditRecorded}})
	e.check("nem ao editar", errors.Is(err, cp.ErrInvalidInput))
}

// Um fim de semana fora do ar não perde nada, e o mesmo id chega a cada tentativa.
func TestAuditoriaEsperaODestinoVoltar(t *testing.T) {
	t.Parallel()
	e, w := auditHook(t)
	e.reply(http.StatusServiceUnavailable)
	e.round()
	first := e.taken()
	for range 17 { // 68 horas
		e.pass(maxRetry)
		e.round()
	}
	tries := e.taken()
	e.check("continua tentando", len(tries) > 5 && e.state(w.ID) == cp.WebhookActive && len(e.platform.notices) == 0)
	e.reply(http.StatusOK)
	e.pass(3 * time.Hour)
	e.round()
	e.pass(time.Hour - time.Minute)
	e.round()
	got := e.taken()
	e.check("chega ao voltar, com o mesmo id", len(first) == 1 && len(got) == 1 && got[0].id == first[0].id && got[0].body == first[0].body)
	e.check("nada se perdeu", e.history(w.ID)[0].Status == cp.DeliveryDelivered)
}

// Vencido o prazo sem o destino aceitar nada, o webhook para já: os próximos também
// se perderiam. Quem é avisado é a administração, e não só quem o criou.
func TestAuditoriaParaEAvisaAAdministracao(t *testing.T) {
	t.Parallel()
	e, w := auditHook(t)
	e.reply(http.StatusServiceUnavailable)
	e.round()
	e.pass(auditGiveUp)
	e.round()
	e.check("desligado", e.state(w.ID) == cp.WebhookFailed)
	e.check(e.platform.trail(), len(e.platform.notices) == 1 && strings.HasPrefix(e.platform.notices[0], "administração|*Webhook desligado* · SIEM") && strings.Contains(e.platform.notices[0], "Exportar"))
}

// O destino recusa um registro e aceita os outros: ele continua ligado, e o buraco
// é contado uma vez por dia.
func TestRegistroRecusadoNaoPassaCalado(t *testing.T) {
	t.Parallel()
	e, w := auditHook(t)
	bad := e.history(w.ID)[0].EventID
	e.gotMu.Lock()
	e.answer = func(rw http.ResponseWriter, r *http.Request) {
		if r.Header.Get("webhook-id") == bad {
			rw.WriteHeader(http.StatusBadRequest)
		}
	}
	e.gotMu.Unlock()
	e.round()
	for day := range 3 {
		e.pass(24 * time.Hour)
		e.lateRecord(w, fmt.Sprint("bom-", day))
		e.round()
	}
	e.check("o destino que aceita os outros continua ligado", e.state(w.ID) == cp.WebhookActive)
	e.check(e.platform.trail(), len(e.platform.notices) == 1 && strings.Contains(e.platform.notices[0], "recusou um registro") && strings.Contains(e.platform.trail(), "Plataforma|webhook.lost|"+w.ID+"|SIEM: "))
}

func TestAuditoriaPerdida(t *testing.T) {
	for name, c := range map[string]struct {
		broke func(*env, Created)
		wait  time.Duration
		want  string
	}{
		"plataforma fora":     {func(e *env, _ Created) { e.vault.fail(errors.New("fora")) }, auditGiveUp, "a plataforma não conseguiu enviar"},
		"parada tempo demais": {func(*env, Created) {}, auditGiveUp + time.Hour, "esperou demais"},
		"quem criou deixou a administração": {func(e *env, _ Created) {
			e.must(errors.Join(e.db.SetUserAccess(ctx, e.rui.ID, cp.RoleAdmin, false), e.db.SetUserAccess(ctx, e.ops.ID, cp.RoleDev, false)))
		}, 0, "não administra mais"},
		// Dias depois, a limpeza do histórico passa antes da entrega, e não leva a perda junto.
		"parada além do histórico": {func(*env, Created) {}, history + time.Hour, "esperou demais"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, w := auditHook(t)
			e.record()
			if name == "plataforma fora" { // as duas começam a tentar antes da falha
				e.reply(http.StatusServiceUnavailable)
				e.round()
				_ = e.taken()
			}
			c.broke(e, w)
			e.pass(c.wait)
			e.round()
			e.check("nada saiu", len(e.taken()) == 0)
			trail := e.platform.trail()
			e.check(trail, strings.Count(trail, "webhook.lost") == 1 && len(e.platform.notices) == 1 && strings.HasPrefix(e.platform.notices[0], "administração|") && strings.Contains(e.platform.notices[0], c.want))
			gap := e.gap(w.ID)
			first := e.history(w.ID)[0]
			e.check(fmt.Sprintf("o período fica no webhook: %+v", gap), gap.Since.Equal(first.CreatedAt) && !gap.Until.Before(gap.Since))
			e.record()
			e.round()
			e.check("um aviso por dia", len(e.platform.notices) == 1)
			e.pass(auditGiveUp + 25*time.Hour)
			e.record()
			e.round()
			e.check("e outro no dia seguinte, mesmo depois de um reinício", len(e.platform.notices) == 2)
		})
	}
}

// O reenvio que falha é resposta a quem pediu, e não um buraco.
func TestReenvioDaAuditoriaNaoViraPerda(t *testing.T) {
	t.Parallel()
	e, w := auditHook(t)
	e.round()
	d := e.history(w.ID)[0]
	e.reply(http.StatusBadGateway)
	_, err := e.Resend(ctx, e.ops, w.ID, d.ID)
	e.must(err)
	e.round()
	e.check("sem aviso", len(e.platform.notices) == 0 && !strings.Contains(e.platform.trail(), "webhook.lost"))
}

// O motivo de cada perda, também no que entrou na fila enquanto a mudança acontecia.
func TestMotivoDaPerda(t *testing.T) {
	t.Parallel()
	e, w := auditHook(t)
	c := cp.ClaimedDelivery{Webhook: w.Webhook, Delivery: cp.Delivery{WebhookID: w.ID, Type: cp.EventAuditRecorded}}
	discarded := cp.DeliveryResult{Status: cp.DeliveryDiscarded}
	why := func(c cp.ClaimedDelivery) string { return e.whyLost(ctx, c, discarded) }
	e.must(storetest.SetPolicy(e.db, cp.WebhookPolicy{Enabled: true, Hosts: []string{"outro.example.com"}}))
	e.check("lista: "+why(c), strings.Contains(why(c), "saiu da lista"))
	e.must(storetest.SetPolicy(e.db, cp.WebhookPolicy{}))
	e.check("regras: "+why(c), strings.Contains(why(c), "desligou os webhooks"))
	last := c
	last.LastURL = "https://antigo.example.com"
	e.check("um dos últimos: "+why(last), strings.Contains(why(last), "esperou demais"))
	c.Webhook.State = cp.WebhookFailed
	e.check("desligado: "+why(c), strings.Contains(why(c), "com o webhook desligado"))
	c.Webhook.State = cp.WebhookActive
	e.db.Fail("WebhookPolicy")
	e.check("sem saber o motivo, conta assim mesmo", why(c) != "" && strings.Contains(e.logs.String(), storetest.ErrInjected.Error()))
}

func (e *env) gap(id string) cp.AuditGap {
	e.t.Helper()
	w, err := e.db.GetWebhook(ctx, id)
	e.must(err)
	return w.AuditGap
}

// at conta o que chegou em cada caminho do destino, por ação.
func (e *env) at() map[string][]string {
	out := map[string][]string{}
	for range 3 { // a cota por destino reparte a fila
		e.round()
	}
	for _, r := range e.taken() {
		_, action, _ := strings.Cut(r.body, `"action":"`)
		action, _, _ = strings.Cut(action, `"`)
		out[r.path] = append(out[r.path], action)
	}
	for _, actions := range out {
		slices.Sort(actions)
	}
	return out
}

// Quem para a cópia da auditoria não some sem deixar rastro nela: o registro da mudança
// ainda chega, com o que estava na fila, e a administração é avisada.
func TestParadaDaCopiaDeixaRastroNela(t *testing.T) {
	paused, active := cp.WebhookPaused, cp.WebhookActive
	others := []cp.EventType{cp.EventTaskFailed}
	update := func(req UpdateRequest) func(*env, string) error {
		return func(e *env, id string) error { _, err := e.Update(ctx, e.ops, id, req); return err }
	}
	policy := func(p cp.WebhookPolicy) func(*env, string) error {
		return func(e *env, _ string) error { _, err := e.SetPolicy(ctx, e.ops, p); return err }
	}
	on := policy(cp.WebhookPolicy{Enabled: true})
	for name, c := range map[string]struct {
		cut, back func(*env, string) error
		action    string
	}{
		"pausar":               {update(UpdateRequest{State: &paused}), update(UpdateRequest{State: &active}), "webhook.update"},
		"tirar o evento":       {update(UpdateRequest{Events: others}), update(UpdateRequest{Events: []cp.EventType{cp.EventAuditRecorded}}), "webhook.update"},
		"desligar os webhooks": {policy(cp.WebhookPolicy{}), on, "webhook.policy"},
		"tirar da lista":       {policy(cp.WebhookPolicy{Enabled: true, Hosts: []string{"outro.example.com"}}), on, "webhook.policy"},
		"apagar":               {func(e *env, id string) error { return e.Delete(ctx, e.ops, id) }, nil, "webhook.delete"},
		"pausar e depois apagar": {func(e *env, id string) error {
			return errors.Join(update(UpdateRequest{State: &paused})(e, id), e.Delete(ctx, e.ops, id))
		}, nil, "webhook.update"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, w := auditHook(t)
			e.must(c.cut(e, w.ID))
			e.check(e.platform.trail(), len(e.platform.notices) == 1 && strings.Contains(e.platform.notices[0], "deixou de receber a auditoria* · webhook SIEM, para 127.0.0.1, por uma mudança de Ops"))
			e.record()
			got := e.at()["/siem"]
			e.check(fmt.Sprintf("chegam o que esperava e o registro da mudança, e nada depois: %v", got), slices.Equal(got, []string{"team.create", c.action}))
			if c.back == nil {
				_, err := e.db.GetWebhook(ctx, w.ID)
				e.check("some da tela", errors.Is(err, cp.ErrNotFound) && errors.Is(c.cut(e, w.ID), cp.ErrNotFound))
				e.pass(purgeEvery)
				e.round()
				e.check("o segredo sai do cofre quando a fila acaba", len(e.vault.secrets) == 0)
				return
			}
			open := e.gap(w.ID)
			e.check(fmt.Sprintf("o buraco começou: %+v", open), !open.Since.IsZero() && open.Until.IsZero())
			e.must(c.back(e, w.ID))
			closed := e.gap(w.ID)
			e.check(fmt.Sprintf("e terminou: %+v", closed), closed.Since.Equal(open.Since) && !closed.Until.Before(closed.Since))
			e.round()
			sent := e.taken()
			period := fmt.Sprintf("podem faltar registros de %s a %s", closed.Since.UTC().Format(time.RFC3339), closed.Until.UTC().Format(time.RFC3339))
			e.check(fmt.Sprintf("o destino recebe o período: %+v", sent), len(sent) == 1 && strings.Contains(sent[0].body, "webhook.resume") && strings.Contains(sent[0].body, period))
		})
	}
}

// O endereço antigo recebe o registro da troca e o que esperava, e o novo segue sem
// buraco. Os últimos ao antigo não contam contra o novo.
func TestTrocarOEnderecoContaAoAntigo(t *testing.T) {
	t.Parallel()
	e, w := auditHook(t)
	moved := e.target.URL + "/novo"
	_, err := e.Update(ctx, e.ops, w.ID, UpdateRequest{URL: &moved})
	e.must(err)
	e.gotMu.Lock()
	e.answer = func(rw http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/siem" {
			rw.WriteHeader(http.StatusGone)
		}
	}
	e.gotMu.Unlock()
	e.record()
	got := e.at()
	e.check(fmt.Sprintf("%v", got), slices.Equal(got["/siem"], []string{"team.create", "webhook.update"}) && slices.Equal(got["/novo"], []string{"team.create", "team.create", "webhook.update"}))
	now, err := e.db.GetWebhook(ctx, w.ID)
	e.must(err)
	e.check(fmt.Sprintf("o novo continua bem: %+v", now), now.State == cp.WebhookActive && now.FailingSince.IsZero() && now.AuditGap.Since.IsZero())
	e.check("um aviso só, o da troca", len(e.platform.notices) == 1 && strings.Contains(e.platform.notices[0], "deixou de receber"))
}

// O antigo fora do ar é tentado como qualquer registro, e não uma vez só.
func TestOEnderecoAntigoTambemEspera(t *testing.T) {
	t.Parallel()
	e, w := auditHook(t)
	e.reply(http.StatusServiceUnavailable)
	e.must(e.Delete(ctx, e.ops, w.ID))
	e.check("tentou", len(e.at()["/siem"]) == 2)
	e.reply(http.StatusOK)
	e.pass(time.Hour)
	e.check("e de novo", len(e.at()["/siem"]) == 2 && len(e.vault.secrets) == 1)
}

// Quem deixou a administração não recebe nem os últimos registros.
func TestUltimosRegistrosNaoVaoAQuemPerdeuOAcesso(t *testing.T) {
	t.Parallel()
	e, w := auditHook(t)
	paused := cp.WebhookPaused
	_, err := e.Update(ctx, e.ops, w.ID, UpdateRequest{State: &paused})
	e.must(errors.Join(err, e.db.SetUserAccess(ctx, e.rui.ID, cp.RoleAdmin, false), e.db.SetUserAccess(ctx, e.ops.ID, cp.RoleDev, false)))
	e.check("nada sai", len(e.at()) == 0)
	e.check(e.platform.trail(), strings.Contains(e.platform.trail(), "não administra mais"))
}

// Desligado por falhas, o que ainda está no prazo espera alguém religar.
func TestReligarEntregaOQueEsperava(t *testing.T) {
	for name, late := range map[string]bool{"a tempo": false, "tarde demais": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, w := auditHook(t)
			e.record()
			e.reply(http.StatusServiceUnavailable)
			e.round()
			tries := e.taken()
			e.gotMu.Lock()
			e.answer = func(rw http.ResponseWriter, r *http.Request) {
				if r.Header.Get("webhook-id") == tries[0].id {
					rw.WriteHeader(http.StatusGone)
				} else {
					rw.WriteHeader(http.StatusServiceUnavailable)
				}
			}
			e.gotMu.Unlock()
			e.pass(time.Minute)
			e.round()
			e.check("desligado, com o outro na fila", e.state(w.ID) == cp.WebhookGone && len(e.taken()) == 2)
			e.reply(http.StatusOK)
			e.pass(time.Hour)
			e.check("desligado, nada sai", len(e.at()) == 0)
			if late {
				e.pass(auditGiveUp)
				e.check("nem vencido", len(e.at()) == 0)
				e.check(e.platform.trail(), strings.Contains(e.platform.trail(), "venceu com o webhook desligado"))
				return
			}
			active := cp.WebhookActive
			_, err := e.Update(ctx, e.ops, w.ID, UpdateRequest{State: &active})
			e.must(err)
			got := e.at()["/siem"]
			e.check(fmt.Sprintf("religado, saem o que esperava, o desligamento e o período: %v", got), slices.Equal(got, []string{"team.create", "webhook.resume", "webhook.stop"}))
		})
	}
}

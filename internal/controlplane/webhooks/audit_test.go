package webhooks

import (
	"errors"
	"fmt"
	"net/http"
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
		want  string // vazio não avisa
	}{
		"plataforma fora":     {func(e *env, _ Created) { e.vault.fail(errors.New("fora")) }, auditGiveUp, "a plataforma não conseguiu enviar"},
		"parada tempo demais": {func(*env, Created) {}, auditGiveUp + time.Hour, "esperou demais"},
		"quem criou deixou a administração": {func(e *env, _ Created) {
			e.must(errors.Join(e.db.SetUserAccess(ctx, e.rui.ID, cp.RoleAdmin, false), e.db.SetUserAccess(ctx, e.ops.ID, cp.RoleDev, false)))
		}, 0, "não administra mais"},
		"destino fora da lista": {func(e *env, _ Created) {
			e.must(e.db.SetWebhookPolicy(ctx, cp.WebhookPolicy{Enabled: true, Hosts: []string{"outro.example.com"}}))
		}, 0, "saiu da lista"},
		"webhooks desligados": {func(e *env, w Created) {
			e.must(e.db.SetWebhookPolicy(ctx, cp.WebhookPolicy{}))
			e.lateRecord(w, "depois")
		}, 0, ""},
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
			if c.want == "" {
				e.check(trail, !strings.Contains(trail, "webhook.lost") && len(e.platform.notices) == 0)
				return
			}
			e.check(trail, strings.Count(trail, "webhook.lost") == 1 && len(e.platform.notices) == 1 && strings.HasPrefix(e.platform.notices[0], "administração|") && strings.Contains(e.platform.notices[0], c.want))
			e.lateRecord(w, "outro")
			e.round()
			e.check("um aviso por dia", len(e.platform.notices) == 1)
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
	e.db.Fail("WebhookPolicy")
	e.lost(ctx, cp.ClaimedDelivery{Webhook: w.Webhook, Delivery: cp.Delivery{WebhookID: w.ID}}, cp.DeliveryResult{Status: cp.DeliveryDiscarded})
	e.check("sem saber o motivo, avisa assim mesmo", len(e.platform.notices) == 1 && strings.Contains(e.logs.String(), storetest.ErrInjected.Error()))
}

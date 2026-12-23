package webhooks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"sync/atomic"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/notify"
	"remote-agents/internal/ids"
)

const (
	// Entregas no ar ao mesmo tempo. Um destino lento, ou os vários destinos de
	// uma pessoa só, não ocupam a vez dos outros.
	maxFlying   = 32
	maxPerHost  = 4
	ownerFlying = 8

	// workLimit cobre uma tentativa inteira: conferir, enviar e gravar.
	workLimit = 30 * time.Second
	// lease é por quanto tempo a entrega é de quem a pegou; maior que workLimit,
	// ou outro processo a repetiria com esta ainda no ar.
	lease = time.Minute

	firstRetry = 10 * time.Second
	maxRetry   = 4 * time.Hour
	// giveUp é por quanto tempo uma entrega é tentada. A da auditoria insiste mais.
	giveUp      = 24 * time.Hour
	auditGiveUp = cp.AuditPatience
	// stopAfter é há quanto tempo o destino falha, sem nenhuma entrega boa,
	// quando a plataforma desiste dele.
	stopAfter = 3 * 24 * time.Hour
	// auditStopAfter é menor que auditGiveUp: o destino que não aceitou nada até um
	// registro vencer é desligado já, com aviso, em vez de perder os próximos.
	auditStopAfter = 2 * 24 * time.Hour

	// history é por quanto tempo as entregas aparecem na tela.
	history    = 7 * 24 * time.Hour
	purgeEvery = time.Hour
)

// queue é o estado de quem entrega.
type queue struct {
	background cp.Background
	flying     atomic.Int32
	purgedAt   time.Time // só a rotina a usa
}

func pingEvent(w cp.Webhook, now time.Time) cp.Delivery {
	event := cp.WebhookEvent{
		ID: ids.New("evt-"), Type: cp.EventPing, Version: cp.EventVersion, Timestamp: now.UTC(),
		Data: cp.PingEventData{Webhook: cp.EventWebhook{ID: w.ID, Name: w.Name}},
	}
	body, _ := json.Marshal(event) // só textos e datas: não falha
	return cp.Delivery{EventID: event.ID, Type: event.Type, Body: string(body), OwnerID: w.OwnerID, TeamID: w.TeamID}
}

// Watch entrega o que está na fila até ctx terminar; Wait espera o que ficou no
// ar.
func (s *Service) Watch(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	failing := false
	for {
		err := s.Deliver(ctx)
		if ctx.Err() != nil {
			return
		}
		s.meter.Routine(Routine, err)
		if err != nil && !failing { // a rotina é curta: um aviso por queda, não por rodada
			s.log.Warn("a fila de webhooks não pôde ser lida", "erro", err)
		}
		failing = err != nil
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Wait espera as entregas que estão no ar.
func (s *Service) Wait() { s.background.Wait() }

// Deliver pega o que venceu e o entrega em segundo plano.
func (s *Service) Deliver(ctx context.Context) error {
	now := s.now()
	if now.Sub(s.purgedAt) >= purgeEvery {
		ended, err := s.store.PurgeDeliveries(ctx, now.Add(-history))
		if err != nil {
			return err
		}
		for _, id := range ended {
			s.forgetSecret(ctx, id)
		}
		s.purgedAt = now
	}
	free := maxFlying - int(s.flying.Load())
	if free <= 0 {
		return nil
	}
	// A hora de agora, e não a de antes da limpeza, que pode demorar: a reserva
	// nasceria com parte do prazo já gasta.
	list, err := s.store.ClaimDeliveries(ctx, s.now(), lease, cp.DeliveryLimits{Total: free, PerHost: maxPerHost, PerOwner: ownerFlying})
	if err != nil {
		return err
	}
	for _, c := range list {
		s.flying.Add(1)
		s.background.GoFrom(ctx, workLimit, func(ctx context.Context) {
			defer s.flying.Add(-1)
			s.deliver(ctx, c)
		})
	}
	return nil
}

func (s *Service) deliver(ctx context.Context, c cp.ClaimedDelivery) {
	result := s.attempt(ctx, c)
	s.meter.WebhookDelivery(resultOf(result.Status), result.Duration)
	if result.StatusCode == 0 {
		// Quanto uma conexão leva para falhar diz se há algo naquele endereço.
		result.Duration = 0
	}
	why := s.whyLost(ctx, c, result)
	if result.Lost = why != ""; result.Lost {
		result.LostEntry = cp.NewAudit(cp.Platform, "webhook.lost", c.WebhookID, fmt.Sprintf("%s: %s, o de %s", c.Webhook.Name, why, c.CreatedAt.UTC().Format(time.RFC3339)))
	}
	if result.StopAs != "" {
		result.StopEntry = cp.NewAudit(cp.Platform, "webhook.stop", c.WebhookID, c.Webhook.Name+": "+whyStopped(result.StopAs))
	}
	end, err := s.store.FinishDelivery(ctx, c.Delivery, result)
	if err != nil {
		// Sem gravar o fim, a entrega volta quando o prazo dela acaba: quem recebe
		// a reconhece pelo id.
		s.log.WarnContext(ctx, "resultado da entrega não gravado", "webhook", c.WebhookID, "entrega", c.ID, "erro", err)
	}
	switch {
	case end.Stopped:
		s.stopped(ctx, c.Webhook, result.StopAs)
	case end.Told:
		s.platform.NotifyAdmins(ctx, fmt.Sprintf("*Registros da auditoria não entregues* · webhook %s: %s. O período está em Configurações > Webhooks. Baixe-o em Configurações > Auditoria para completar o destino.", notify.Plain(c.Webhook.Name), why))
	}
}

// halted diz que a plataforma desligou o webhook. O que ainda vem dele é a auditoria que
// venceu esperando alguém o religar.
func halted(c cp.ClaimedDelivery) bool {
	return !c.Parting() && (c.Webhook.State == cp.WebhookFailed || c.Webhook.State == cp.WebhookGone)
}

// whyLost diz por que um registro da auditoria não vai mais chegar ao destino; vazio, ele
// não se perdeu. O arquivo exportado preenche o buraco.
func (s *Service) whyLost(ctx context.Context, c cp.ClaimedDelivery, r cp.DeliveryResult) string {
	if c.Type != cp.EventAuditRecorded || c.Manual {
		return ""
	}
	switch {
	case r.Status == cp.DeliveryFailed && r.Error == cp.ErrorPlatform:
		return "a plataforma não conseguiu enviar um registro a tempo"
	case r.Status == cp.DeliveryFailed:
		return "o destino recusou um registro até o prazo acabar"
	case r.Status != cp.DeliveryDiscarded:
		return ""
	case halted(c):
		return "um registro venceu com o webhook desligado"
	}
	block, err := s.blocked(ctx, c.Webhook)
	if err != nil {
		s.log.WarnContext(ctx, "sem o motivo de um registro não entregue", "webhook", c.WebhookID, "erro", err)
	}
	switch {
	case block == BlockAccess:
		return "quem o criou não administra mais a organização"
	case block == BlockHost && !c.Parting():
		return "o destino saiu da lista da organização"
	case block == BlockPolicy && !c.Parting():
		return "a organização desligou os webhooks"
	}
	return "um registro esperou demais para sair"
}

func resultOf(status cp.DeliveryStatus) string {
	switch status {
	case cp.DeliveryDelivered:
		return ResultDelivered
	case cp.DeliveryPending:
		return ResultRetry
	case cp.DeliveryDiscarded:
		return ResultDiscarded
	}
	return ResultFailed
}

// attempt confere de novo se a entrega pode sair, e a faz.
func (s *Service) attempt(ctx context.Context, c cp.ClaimedDelivery) cp.DeliveryResult {
	// O que esperou tanto sem sair ficou preso num webhook parado, ou com a
	// plataforma fora do ar: não é mais notícia.
	if halted(c) || c.LastAttemptAt.IsZero() && s.now().Sub(c.CreatedAt) > patience(c.Type) {
		return cp.DeliveryResult{Status: cp.DeliveryDiscarded, At: s.now().UTC()}
	}
	allowed, err := s.reaches(ctx, c.Webhook, c.Delivery)
	if err != nil {
		return s.platformFailed(ctx, c, err)
	}
	if !allowed {
		return cp.DeliveryResult{Status: cp.DeliveryDiscarded, At: s.now().UTC()}
	}
	secret, err := s.secrets.WebhookSecret(ctx, c.WebhookID)
	if err == nil && secret.Current == "" {
		err = errors.New("o webhook está sem segredo no cofre")
	}
	at, signature := s.now().UTC(), ""
	if err == nil {
		signature, err = signatures(secret, c.EventID, at, c.Body)
	}
	if err != nil {
		return s.platformFailed(ctx, c, err)
	}
	url, host := c.Webhook.URL, c.Webhook.Host
	if c.Parting() {
		url, host = c.LastURL, c.LastHost
	}
	r := s.sender.send(ctx, url, host, c.EventID, c.Body, signature, at)
	result := cp.DeliveryResult{Status: cp.DeliveryDelivered, At: at, StatusCode: r.status, Duration: r.took, Error: r.err}
	if r.ok() {
		return result
	}
	result.Blames = c.Type != cp.EventPing && !c.Parting() // o destino antigo não conta contra o de agora
	return s.retry(c, result)
}

// platformFailed é a falha que não é do destino.
func (s *Service) platformFailed(ctx context.Context, c cp.ClaimedDelivery, err error) cp.DeliveryResult {
	s.log.WarnContext(ctx, "a entrega não saiu por uma falha da plataforma", "webhook", c.WebhookID, "entrega", c.ID, "erro", err)
	return s.retry(c, cp.DeliveryResult{At: s.now().UTC(), Error: cp.ErrorPlatform})
}

// patience é por quanto tempo um evento é tentado.
func patience(typ cp.EventType) time.Duration {
	if typ == cp.EventAuditRecorded {
		return auditGiveUp
	}
	return giveUp
}

func stopLimit(typ cp.EventType) time.Duration {
	if typ == cp.EventAuditRecorded {
		return auditStopAfter
	}
	return stopAfter
}

// retry marca a próxima tentativa, ou desiste.
func (s *Service) retry(c cp.ClaimedDelivery, r cp.DeliveryResult) cp.DeliveryResult {
	deadline := c.CreatedAt.Add(patience(c.Type))
	switch {
	case r.StatusCode == 410 && c.Parting():
		r.Status = cp.DeliveryFailed
	case r.StatusCode == 410:
		r.Status, r.StopAs = cp.DeliveryFailed, cp.WebhookGone
	case c.Manual && !c.Parting():
		r.Status = cp.DeliveryFailed
	case r.At.Before(deadline):
		r.Status, r.NextAttemptAt = cp.DeliveryPending, r.At.Add(wait(c.Attempts))
		if r.NextAttemptAt.After(deadline) {
			r.NextAttemptAt = deadline
		}
	default:
		r.Status = cp.DeliveryFailed
		if since := c.Webhook.FailingSince; r.Blames && !since.IsZero() && r.At.Sub(since) >= stopLimit(c.Type) {
			r.StopAs = cp.WebhookFailed
		}
	}
	return r
}

// wait cresce a cada tentativa. O sorteio espalha as que falharam juntas: sem
// ele, um destino que volta receberia todas de uma vez.
func wait(attempts int) time.Duration {
	d := firstRetry
	for range attempts - 1 {
		if d *= 3; d >= maxRetry {
			d = maxRetry
			break
		}
	}
	return d/2 + rand.N(d/2)
}

// reaches confere, na hora da entrega, se quem criou o webhook ainda pode
// receber este evento.
func (s *Service) reaches(ctx context.Context, w cp.Webhook, d cp.Delivery) (bool, error) {
	if d.Parting() {
		// As regras de agora já não aceitam o destino, ou o webhook parou, e estes são os
		// registros de antes disso. Quem deixou a administração não os recebe nem assim.
		owner, err := s.store.GetUser(ctx, w.OwnerID)
		return err == nil && entitled(owner, w) == nil, ignoreMissing(err)
	}
	block, err := s.blocked(ctx, w)
	if err != nil || block != "" {
		return false, ignoreMissing(err)
	}
	if d.Type == cp.EventPing || w.Scope == cp.WebhookOrganization {
		return true, nil
	}
	teams, gone, err := s.teamsOf(ctx, d)
	if err != nil || len(teams) == 0 {
		return false, err
	}
	if w.Scope == cp.WebhookPersonal {
		if d.OwnerID != w.OwnerID {
			return false, nil
		}
		// O que aconteceu num time fechado também não sai depois de deixá-lo.
		for _, id := range append(teams, d.TeamID) {
			if closed, err := s.teamCloses(ctx, id); closed || err != nil {
				return false, err
			}
		}
		return true, nil
	}
	if d.TeamID != w.TeamID || slices.ContainsFunc(teams, func(id string) bool { return id != w.TeamID }) {
		return false, nil
	}
	if !gone {
		return true, nil
	}
	// Apagado no time, vale o dono: o que ele levou ao sair não é mais dele.
	owner, err := s.store.GetUser(ctx, d.OwnerID)
	in := slices.ContainsFunc(owner.Teams, func(m cp.Membership) bool { return m.TeamID == w.TeamID })
	return in && err == nil, ignoreMissing(err)
}

// teamsOf são os times de agora do que o evento conta: o do gatilho, nas
// tarefas, e o da sandbox. Do que foi apagado (gone), é o último. Sem nenhum, não
// se sabe de quem é, e o evento não sai.
func (s *Service) teamsOf(ctx context.Context, d cp.Delivery) (teams []string, gone bool, err error) {
	add := func(id string, team func() (string, error)) error {
		if id == "" {
			return nil
		}
		now, err := team()
		if errors.Is(err, cp.ErrNotFound) {
			gone = true
			now, err = s.store.LastTeam(ctx, id)
		}
		if err == nil {
			teams = append(teams, now)
		}
		return err
	}
	err = add(d.TriggerID, func() (string, error) {
		t, err := s.store.GetTrigger(ctx, d.TriggerID)
		return t.TeamID, err
	})
	if err != nil {
		return nil, gone, ignoreMissing(err)
	}
	// A tarefa é do gatilho: ela pode terminar bem depois da sandbox.
	err = add(d.SandboxID, func() (string, error) {
		sb, err := s.store.GetSandbox(ctx, d.SandboxID)
		return sb.TeamID, err
	})
	return teams, gone, ignoreMissing(err)
}

func ignoreMissing(err error) error {
	if errors.Is(err, cp.ErrNotFound) {
		return nil
	}
	return err
}

func whyStopped(as cp.WebhookState) string {
	if as == cp.WebhookGone {
		return "o destino respondeu que não quer mais eventos (410)"
	}
	return "o destino falha há dias"
}

// stopped conta a quem criou que a plataforma desligou o webhook.
func (s *Service) stopped(ctx context.Context, w cp.Webhook, as cp.WebhookState) {
	text := fmt.Sprintf("*Webhook desligado* · %s: %s. Confira o destino e ligue de novo em Configurações > Webhooks.", notify.Plain(w.Name), whyStopped(as))
	if !slices.Contains(w.Events, cp.EventAuditRecorded) {
		s.platform.Notify(w.OwnerID, text)
		return
	}
	// Quem o criou pode nem estar mais na empresa.
	s.platform.NotifyAdmins(ctx, text+" Ele levava a auditoria para fora: ao ligar, saem os registros das últimas 72 horas que estavam na fila, e o resto se baixa em Configurações > Auditoria, em Exportar.")
}

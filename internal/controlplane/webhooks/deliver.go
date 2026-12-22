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
	// giveUp é por quanto tempo uma entrega é tentada.
	giveUp = 24 * time.Hour
	// stopAfter é há quanto tempo o destino falha, sem nenhuma entrega boa,
	// quando a plataforma desiste dele.
	stopAfter = 3 * 24 * time.Hour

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
		if err := s.store.PurgeDeliveries(ctx, now.Add(-history)); err != nil {
			return err
		}
		s.purgedAt = now
	}
	free := maxFlying - int(s.flying.Load())
	if free <= 0 {
		return nil
	}
	list, err := s.store.ClaimDeliveries(ctx, now, lease, cp.DeliveryLimits{Total: free, PerHost: maxPerHost, PerOwner: ownerFlying})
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
	stopped, err := s.store.FinishDelivery(ctx, c.Delivery, result)
	if err != nil {
		// Sem gravar o fim, a entrega volta quando o prazo dela acaba: quem recebe
		// a reconhece pelo id.
		s.log.WarnContext(ctx, "resultado da entrega não gravado", "webhook", c.WebhookID, "entrega", c.ID, "erro", err)
	}
	s.meter.WebhookDelivery(resultOf(result.Status), result.Duration)
	if stopped {
		s.stopped(ctx, c.Webhook, result.StopAs)
	}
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
	r := s.sender.send(ctx, c.Webhook.URL, c.Webhook.Host, c.EventID, c.Body, signature, at)
	result := cp.DeliveryResult{Status: cp.DeliveryDelivered, At: at, StatusCode: r.status, Duration: r.took, Error: r.err}
	if r.ok() {
		return result
	}
	result.Blames = c.Type != cp.EventPing
	return s.retry(c, result)
}

// platformFailed é a falha que não é do destino.
func (s *Service) platformFailed(ctx context.Context, c cp.ClaimedDelivery, err error) cp.DeliveryResult {
	s.log.WarnContext(ctx, "a entrega não saiu por uma falha da plataforma", "webhook", c.WebhookID, "entrega", c.ID, "erro", err)
	return s.retry(c, cp.DeliveryResult{At: s.now().UTC(), Error: cp.ErrorPlatform})
}

// retry marca a próxima tentativa, ou desiste.
func (s *Service) retry(c cp.ClaimedDelivery, r cp.DeliveryResult) cp.DeliveryResult {
	deadline := c.CreatedAt.Add(giveUp)
	switch {
	case r.StatusCode == 410:
		r.Status, r.StopAs = cp.DeliveryFailed, cp.WebhookGone
	case c.Manual:
		r.Status = cp.DeliveryFailed
	case r.At.Before(deadline):
		r.Status, r.NextAttemptAt = cp.DeliveryPending, r.At.Add(wait(c.Attempts))
		if r.NextAttemptAt.After(deadline) {
			r.NextAttemptAt = deadline
		}
	default:
		r.Status = cp.DeliveryFailed
		if since := c.Webhook.FailingSince; r.Blames && !since.IsZero() && r.At.Sub(since) >= stopAfter {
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
	block, err := s.blocked(ctx, w)
	if err != nil || block != "" {
		return false, ignoreMissing(err)
	}
	if d.Type == cp.EventPing || w.Scope == cp.WebhookOrganization {
		return true, nil
	}
	// O time é o de agora; sem a sandbox, o de quando o evento aconteceu.
	teamID, gone := d.TeamID, true
	if d.SandboxID != "" {
		sb, err := s.store.GetSandbox(ctx, d.SandboxID)
		if ignoreMissing(err) != nil {
			return false, err
		}
		if err == nil {
			teamID, gone = sb.TeamID, false
		}
	}
	if w.Scope == cp.WebhookPersonal {
		if d.OwnerID != w.OwnerID {
			return false, nil
		}
		closed, err := s.teamCloses(ctx, teamID)
		return !closed && err == nil, err
	}
	if d.TeamID != w.TeamID || teamID != w.TeamID {
		return false, nil
	}
	if !gone {
		return true, nil
	}
	// Sem a sandbox, vale o dono: o que ele levou ao sair do time não é mais dele.
	owner, err := s.store.GetUser(ctx, d.OwnerID)
	in := slices.ContainsFunc(owner.Teams, func(m cp.Membership) bool { return m.TeamID == w.TeamID })
	return in && err == nil, ignoreMissing(err)
}

func ignoreMissing(err error) error {
	if errors.Is(err, cp.ErrNotFound) {
		return nil
	}
	return err
}

// stopped conta a quem criou que a plataforma desligou o webhook.
func (s *Service) stopped(ctx context.Context, w cp.Webhook, as cp.WebhookState) {
	why := "o destino falha há dias"
	if as == cp.WebhookGone {
		why = "o destino respondeu que não quer mais eventos (410)"
	}
	s.platform.Audit(ctx, cp.Platform, "webhook.stop", w.ID, w.Name+": "+why)
	s.platform.Notify(w.OwnerID, fmt.Sprintf("*Webhook desligado* · %s: %s. Confira o destino e ligue de novo em Configurações > Webhooks.", notify.Plain(w.Name), why))
}

// Package webhooks avisa programas de fora do que acontece na plataforma: quem
// cria os webhooks e o que cada um alcança, as regras da organização, a
// assinatura e a entrega. A fila é gravada pelo store, na transação da mudança
// que causou o evento.
package webhooks

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/notify"
	"remote-agents/internal/ids"
)

const (
	maxPerOwner = 20
	// maxManual é quantos pings e reenvios de um webhook esperam ao mesmo tempo.
	maxManual = 5
	// secretOverlap é por quanto tempo o segredo trocado ainda assina.
	secretOverlap = 24 * time.Hour
)

// Store é o que o serviço guarda e consulta.
type Store interface {
	cp.WebhookStore
	GetUser(ctx context.Context, id string) (cp.User, error)
	GetSandbox(ctx context.Context, id string) (cp.Sandbox, error)
	GetTrigger(ctx context.Context, id string) (cp.Trigger, error)
	GetTeam(ctx context.Context, id string) (cp.Team, error)
	Organization(ctx context.Context) (cp.Organization, error)
}

// Secrets guarda no cofre o segredo de cada webhook.
type Secrets interface {
	WebhookSecret(ctx context.Context, webhookID string) (cp.WebhookSecret, error)
	SetWebhookSecret(ctx context.Context, webhookID string, s cp.WebhookSecret) error
	DeleteWebhookSecret(ctx context.Context, webhookID string) error
}

// Platform registra o que foi feito e avisa as pessoas.
type Platform interface {
	cp.Auditor
	Notify(userID, text string)
	// NotifyAdmins avisa todos os que cuidam dos webhooks da organização.
	NotifyAdmins(ctx context.Context, text string)
}

// Meter recebe as medidas das entregas. Os resultados são os Result* abaixo.
type Meter interface {
	WebhookDelivery(result string, took time.Duration)
	Routine(name string, err error)
}

// Resultados de uma tentativa, para as métricas.
const (
	ResultDelivered = "delivered"
	ResultRetry     = "retry"
	ResultFailed    = "failed"
	ResultDiscarded = "discarded"
)

// Routine é o nome da rotina de entrega nas métricas.
const Routine = "webhooks"

// Service administra os webhooks e entrega os eventos.
type Service struct {
	store    Store
	secrets  Secrets
	platform Platform
	sender   *Sender
	meter    Meter
	log      *slog.Logger
	now      func() time.Time
	queue
}

// New cria o serviço. meter pode ser nil.
func New(store Store, secrets Secrets, platform Platform, sender *Sender, meter Meter, log *slog.Logger) *Service {
	if meter == nil {
		meter = noMeter{}
	}
	return &Service{store: store, secrets: secrets, platform: platform, sender: sender, meter: meter, log: log, now: time.Now}
}

type noMeter struct{}

func (noMeter) WebhookDelivery(string, time.Duration) {}
func (noMeter) Routine(string, error)                 {}

// Block é por que um webhook ligado não recebe nada.
type Block string

// Motivos.
const (
	BlockPolicy Block = "policy" // a organização desligou os webhooks
	BlockHost   Block = "host"   // o destino saiu da lista da organização
	BlockAccess Block = "access" // quem o criou perdeu o acesso ao que ele alcança
	BlockTeam   Block = "team"   // o time não deixa sair o que é dele
)

// View é um webhook como a pessoa o vê.
type View struct {
	cp.Webhook
	Blocked Block       `json:"blocked,omitempty"`
	Can     []cp.Action `json:"can"`
}

// Created é um webhook novo, com o segredo que não volta mais.
type Created struct {
	View
	Secret string `json:"secret"`
}

// view é o webhook para quem o pede. O endereço inteiro é só de quem o edita.
func (s *Service) view(user cp.User, w cp.Webhook, block Block) View {
	if !cp.Can(user, cp.EditWebhook, w.Resource()) {
		w.URL = ""
	}
	return View{Webhook: w, Blocked: block, Can: cp.Allowed(user, "webhook:", w.Resource())}
}

// entitled diz se a pessoa ainda pode receber o que o webhook dela alcança. Vale
// para criar e a cada entrega: quem foi bloqueado, virou auditor ou saiu do time
// para de receber. Com a senha provisória, a conta ainda não é de ninguém.
func entitled(owner cp.User, w cp.Webhook) error {
	if err := cp.CheckOperator(owner); err != nil {
		return err
	}
	if owner.MustChangePassword {
		return cp.ErrForbidden
	}
	switch w.Scope {
	case cp.WebhookPersonal:
		return nil
	case cp.WebhookTeam:
		if w.TeamID == "" {
			return cp.ErrNotInTeam
		}
		return cp.Authorize(owner, cp.ManageTeamWebhooks, cp.Resource{TeamID: w.TeamID})
	case cp.WebhookOrganization:
		return cp.Authorize(owner, cp.ManageWebhooks, cp.OrgWide)
	}
	return fmt.Errorf("%w: escolha de quem são os eventos: personal, team ou organization", cp.ErrInvalidInput)
}

// blockOf diz por que o webhook não recebe nada, se for o caso.
func (s *Service) blockOf(ctx context.Context, p cp.WebhookPolicy, owner cp.User, w cp.Webhook) (Block, error) {
	switch {
	case !p.Enabled:
		return BlockPolicy, nil
	case entitled(owner, w) != nil:
		return BlockAccess, nil
	case !p.Allows(w.Host):
		return BlockHost, nil
	case w.Scope == cp.WebhookTeam:
		if closed, err := s.teamCloses(ctx, w.TeamID); closed || err != nil {
			return BlockTeam, err
		}
	}
	return "", nil
}

// teamCloses diz se o time não deixa sair o que é dele. O que não tem time é
// pessoal. Um time apagado levou a regra com ele: conta como fechado.
func (s *Service) teamCloses(ctx context.Context, teamID string) (bool, error) {
	if teamID == "" {
		return false, nil
	}
	team, err := s.store.GetTeam(ctx, teamID)
	if err != nil {
		return errors.Is(err, cp.ErrNotFound), ignoreMissing(err)
	}
	org, err := s.store.Organization(ctx)
	return !cp.EffectiveRules(org.Policy, &team.Policy).Webhooks.Value, err
}

// blocked lê o que decide o bloqueio de um webhook.
func (s *Service) blocked(ctx context.Context, w cp.Webhook) (Block, error) {
	policy, err := s.store.WebhookPolicy(ctx)
	if err != nil {
		return "", err
	}
	owner, err := s.store.GetUser(ctx, w.OwnerID)
	if err != nil {
		return "", err
	}
	return s.blockOf(ctx, policy, owner, w)
}

// List traz os webhooks da pessoa, os dos times de que ela é maintainer e, para
// quem administra, os de todos.
func (s *Service) List(ctx context.Context, user cp.User) ([]View, error) {
	policy, err := s.store.WebhookPolicy(ctx)
	if err != nil {
		return nil, err
	}
	list, err := s.store.ListWebhooks(ctx, cp.ReachOf(user, cp.ViewWebhook))
	if err != nil {
		return nil, err
	}
	owners := map[string]cp.User{}
	out := make([]View, len(list))
	for i, w := range list {
		owner, ok := owners[w.OwnerID]
		if !ok {
			if owner, err = s.store.GetUser(ctx, w.OwnerID); err != nil {
				return nil, err
			}
			owners[w.OwnerID] = owner
		}
		block, err := s.blockOf(ctx, policy, owner, w)
		if err != nil {
			return nil, err
		}
		out[i] = s.view(user, w, block)
	}
	return out, nil
}

// CreateRequest é o pedido de um webhook.
type CreateRequest struct {
	Name  string          `json:"name"`
	URL   string          `json:"url"`
	Scope cp.WebhookScope `json:"scope"`
	// TeamID é o time, com scope team.
	TeamID string         `json:"teamId,omitempty"`
	Events []cp.EventType `json:"events"`
	// State é active, o padrão, ou paused, para conferir antes de o primeiro
	// aviso sair.
	State cp.WebhookState `json:"state,omitempty"`
}

// Create cria um webhook e devolve o segredo, que não volta mais.
func (s *Service) Create(ctx context.Context, user cp.User, req CreateRequest) (Created, error) {
	policy, err := s.store.WebhookPolicy(ctx)
	if err != nil {
		return Created{}, err
	}
	if !policy.Enabled {
		return Created{}, fmt.Errorf("%w: a organização desligou os webhooks", cp.ErrConflict)
	}
	w := cp.Webhook{
		ID: ids.New("whk-"), OwnerID: user.ID, Owner: user.Name, Scope: req.Scope, Name: req.Name, URL: req.URL, Events: req.Events,
		State: cp.WebhookActive, CreatedAt: s.now().UTC(),
	}
	switch req.State {
	case "", cp.WebhookActive:
	case cp.WebhookPaused:
		w.State = cp.WebhookPaused
	default:
		return Created{}, fmt.Errorf("%w: o webhook nasce active ou paused", cp.ErrInvalidInput)
	}
	if req.Scope == cp.WebhookTeam {
		w.TeamID = req.TeamID
	} else if req.TeamID != "" {
		return Created{}, fmt.Errorf("%w: teamId só vale com o alcance team", cp.ErrInvalidInput)
	}
	if err := entitled(user, w); err != nil {
		return Created{}, err
	}
	if closed, err := s.teamCloses(ctx, w.TeamID); err != nil {
		return Created{}, err
	} else if closed {
		return Created{}, fmt.Errorf("%w: o time não aceita webhooks", cp.ErrConflict)
	}
	if err := s.checkTarget(policy, &w); err != nil {
		return Created{}, err
	}
	secret := newSecret()
	// O segredo vai antes: um webhook sem ele não teria como assinar.
	if err := s.secrets.SetWebhookSecret(ctx, w.ID, cp.WebhookSecret{Current: secret}); err != nil {
		return Created{}, unavailable(err)
	}
	if err := s.store.CreateWebhook(ctx, w, maxPerOwner); err != nil {
		s.forgetSecret(ctx, w.ID)
		if errors.Is(err, cp.ErrConflict) {
			return Created{}, fmt.Errorf("%w: o limite é de %d webhooks por pessoa; apague um que não usa mais", cp.ErrConflict, maxPerOwner)
		}
		return Created{}, err
	}
	s.platform.Audit(ctx, user, "webhook.create", w.ID, describe(w))
	return Created{View: s.view(user, w, ""), Secret: secret}, nil
}

func unavailable(err error) error { return errors.Join(cp.ErrSecretsUnavailable, err) }

// describe resume o webhook na auditoria: o destino sem o caminho, que pode ter
// uma credencial.
func describe(w cp.Webhook) string {
	return fmt.Sprintf("%s: %s, %s, para %s", w.Name, w.Scope, joinEvents(w.Events), w.Host)
}

func joinEvents(events []cp.EventType) string {
	out := make([]string, len(events))
	for i, e := range events {
		out[i] = string(e)
	}
	return strings.Join(out, " ")
}

// checkTarget confere o que a pessoa escreveu e se o destino é aceito.
func (s *Service) checkTarget(p cp.WebhookPolicy, w *cp.Webhook) error {
	if err := w.Check(); err != nil {
		return err
	}
	if !p.Allows(w.Host) {
		return fmt.Errorf("%w: %s não está entre os destinos que a organização aceita", cp.ErrInvalidInput, w.Host)
	}
	if !s.sender.AllowsHost(w.Host) {
		return fmt.Errorf("%w: a plataforma não entrega nesse endereço de rede", cp.ErrInvalidInput)
	}
	return nil
}

func (s *Service) forgetSecret(ctx context.Context, id string) {
	if err := s.secrets.DeleteWebhookSecret(ctx, id); err != nil {
		s.log.WarnContext(ctx, "o segredo de um webhook apagado ficou no cofre", "webhook", id, "erro", err)
	}
}

// find acha o webhook em que a pessoa pode fazer a ação.
func (s *Service) find(ctx context.Context, user cp.User, action cp.Action, id string) (cp.Webhook, error) {
	w, err := s.store.GetWebhook(ctx, id)
	if err == nil {
		err = cp.Authorize(user, action, w.Resource())
	}
	if err != nil {
		return cp.Webhook{}, err
	}
	return w, nil
}

// UpdateRequest muda um webhook; o que não vem fica como está.
type UpdateRequest struct {
	Name   *string        `json:"name,omitempty"`
	URL    *string        `json:"url,omitempty"`
	Events []cp.EventType `json:"events,omitempty"`
	// State liga (active) ou pausa (paused).
	State *cp.WebhookState `json:"state,omitempty"`
}

// Update muda o webhook. Ligar de novo um que a plataforma desligou esquece as
// falhas dele.
func (s *Service) Update(ctx context.Context, user cp.User, id string, req UpdateRequest) (View, error) {
	w, err := s.find(ctx, user, cp.EditWebhook, id)
	if err != nil {
		return View{}, err
	}
	policy, err := s.store.WebhookPolicy(ctx)
	if err != nil {
		return View{}, err
	}
	before := w
	if req.Name != nil {
		w.Name = *req.Name
	}
	if req.URL != nil {
		w.URL = *req.URL
	}
	if req.Events != nil {
		w.Events = req.Events
	}
	if req.State != nil {
		if *req.State != cp.WebhookActive && *req.State != cp.WebhookPaused {
			return View{}, fmt.Errorf("%w: o estado é active ou paused", cp.ErrInvalidInput)
		}
		if w.State = *req.State; before.State != cp.WebhookActive {
			w.FailingSince = time.Time{}
		}
	}
	if err := w.Check(); err != nil {
		return View{}, err
	}
	// Pausar vale mesmo que o destino não seja mais aceito.
	if w.URL != before.URL {
		if err := s.checkTarget(policy, &w); err != nil {
			return View{}, err
		}
	}
	block, err := s.blockOf(ctx, policy, user, w)
	if err != nil {
		return View{}, err
	}
	change, err := s.store.UpdateWebhook(ctx, w, cp.NewAudit(user, "webhook.update", w.ID, describe(w)+", "+string(w.State)))
	if err != nil {
		return View{}, err
	}
	s.left(ctx, user, change)
	return s.view(user, w, block), nil
}

// Delete apaga o webhook, o segredo e o histórico dele.
func (s *Service) Delete(ctx context.Context, user cp.User, id string) error {
	w, err := s.find(ctx, user, cp.DeleteWebhook, id)
	if err != nil {
		return err
	}
	detail := describe(w)
	if w.OwnerID != user.ID {
		detail += ", de " + w.Owner
	}
	change, err := s.store.DeleteWebhook(ctx, id, cp.NewAudit(user, "webhook.delete", id, detail))
	if err != nil {
		return err
	}
	if !change.Draining { // senão, ele ainda assina os últimos registros da auditoria
		s.forgetSecret(ctx, id)
	}
	s.left(ctx, user, change)
	return nil
}

// left avisa a administração de que um destino deixou de receber a auditoria: quem quer
// esconder o que faz também pode desligar a cópia dela.
func (s *Service) left(ctx context.Context, user cp.User, change cp.WebhookChange) {
	for _, w := range change.Left {
		s.platform.NotifyAdmins(ctx, fmt.Sprintf("*Um destino deixou de receber a auditoria* · webhook %s, para %s, por uma mudança de %s. O que já estava na fila ainda sai. Se não foi combinado, confira em Configurações > Auditoria.",
			notify.Plain(w.Name), w.Host, notify.Plain(user.Name)))
	}
}

// RotateSecret troca o segredo e devolve o novo. O antigo também assina por mais
// um dia, para quem recebe trocar o valor sem perder nada.
func (s *Service) RotateSecret(ctx context.Context, user cp.User, id string) (string, error) {
	w, err := s.find(ctx, user, cp.EditWebhook, id)
	if err != nil {
		return "", err
	}
	old, err := s.secrets.WebhookSecret(ctx, id)
	if err != nil {
		return "", unavailable(err)
	}
	next := cp.WebhookSecret{Current: newSecret(), Previous: old.Current, PreviousUntil: s.now().Add(secretOverlap)}
	if err := s.secrets.SetWebhookSecret(ctx, id, next); err != nil {
		return "", unavailable(err)
	}
	s.platform.Audit(ctx, user, "webhook.secret", id, w.Name)
	return next.Current, nil
}

// Deliveries é o histórico do webhook. O corpo só aparece depois que saiu: antes
// disso, ainda se vai conferir se a pessoa pode recebê-lo. Quem perdeu o acesso
// ao que o webhook alcança também não lê o que ele já levou.
func (s *Service) Deliveries(ctx context.Context, user cp.User, id string, q cp.PageQuery) ([]cp.Delivery, error) {
	w, err := s.find(ctx, user, cp.EditWebhook, id)
	if err != nil {
		return nil, err
	}
	lost := entitled(user, w) != nil
	list, err := s.store.PageDeliveries(ctx, id, q)
	for i := range list {
		if lost || list[i].LastAttemptAt.IsZero() {
			list[i].Body = ""
		}
	}
	return list, err
}

// Ping pede uma entrega de teste.
func (s *Service) Ping(ctx context.Context, user cp.User, id string) (cp.Delivery, error) {
	w, err := s.find(ctx, user, cp.EditWebhook, id)
	if err != nil {
		return cp.Delivery{}, err
	}
	event := pingEvent(w, s.now())
	return s.request(ctx, user, w, event, "webhook.ping")
}

// Resend pede de novo uma entrega do histórico, com o mesmo id e o mesmo corpo.
func (s *Service) Resend(ctx context.Context, user cp.User, id, deliveryID string) (cp.Delivery, error) {
	w, err := s.find(ctx, user, cp.EditWebhook, id)
	if err != nil {
		return cp.Delivery{}, err
	}
	d, err := s.store.GetDelivery(ctx, id, deliveryID)
	if err != nil {
		return cp.Delivery{}, err
	}
	if d.Status == cp.DeliveryPending || d.LastAttemptAt.IsZero() {
		return cp.Delivery{}, fmt.Errorf("%w: só dá para reenviar uma entrega que já terminou", cp.ErrConflict)
	}
	return s.request(ctx, user, w, d, "webhook.resend")
}

// request põe na fila uma entrega pedida na tela, que tem uma tentativa só.
func (s *Service) request(ctx context.Context, user cp.User, w cp.Webhook, d cp.Delivery, action string) (cp.Delivery, error) {
	block, err := s.blocked(ctx, w)
	if err != nil {
		return cp.Delivery{}, err
	}
	if w.State != cp.WebhookActive || block != "" {
		return cp.Delivery{}, fmt.Errorf("%w: o webhook está desligado", cp.ErrConflict)
	}
	now := s.now().UTC()
	next := cp.Delivery{
		ID: ids.New("whd-"), WebhookID: w.ID, EventID: d.EventID, Type: d.Type, Status: cp.DeliveryPending, Manual: true, Body: d.Body,
		CreatedAt: now, NextAttemptAt: now, OwnerID: d.OwnerID, TeamID: d.TeamID, SandboxID: d.SandboxID, TriggerID: d.TriggerID,
	}
	err = s.store.AddDelivery(ctx, next, maxManual)
	if errors.Is(err, cp.ErrConflict) {
		return cp.Delivery{}, fmt.Errorf("%w: espere os envios que você já pediu", cp.ErrConflict)
	}
	if err != nil {
		return cp.Delivery{}, err
	}
	s.platform.Audit(ctx, user, action, w.ID, fmt.Sprintf("%s: %s", w.Name, next.EventID))
	next.Body = ""
	return next, nil
}

// Policy são as regras da organização; qualquer pessoa as vê ao criar um webhook.
func (s *Service) Policy(ctx context.Context) (cp.WebhookPolicy, error) {
	return s.store.WebhookPolicy(ctx)
}

// SetPolicy troca as regras da organização.
func (s *Service) SetPolicy(ctx context.Context, user cp.User, p cp.WebhookPolicy) (cp.WebhookPolicy, error) {
	if err := cp.Authorize(user, cp.ManageWebhooks, cp.OrgWide); err != nil {
		return cp.WebhookPolicy{}, err
	}
	if err := p.Check(); err != nil {
		return cp.WebhookPolicy{}, err
	}
	state, hosts := "desligados", "qualquer destino"
	if p.Enabled {
		state = "ligados"
	}
	if len(p.Hosts) > 0 {
		hosts = "só para " + strings.Join(p.Hosts, " ")
	}
	change, err := s.store.SetWebhookPolicy(ctx, p, cp.NewAudit(user, "webhook.policy", "", state+", "+hosts))
	if err != nil {
		return cp.WebhookPolicy{}, err
	}
	s.left(ctx, user, change)
	return p, nil
}

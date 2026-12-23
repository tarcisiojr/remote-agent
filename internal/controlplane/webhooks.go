package controlplane

import (
	"context"
	"fmt"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// WebhookScope diz de quem são os eventos que o webhook recebe.
type WebhookScope string

// Alcances de um webhook.
const (
	// WebhookPersonal recebe o que é da própria pessoa.
	WebhookPersonal WebhookScope = "personal"
	// WebhookTeam recebe o que é do time, e WebhookOrganization, o de todos.
	WebhookTeam         WebhookScope = "team"
	WebhookOrganization WebhookScope = "organization"
)

// WebhookState diz se o webhook recebe eventos.
type WebhookState string

// Estados de um webhook.
const (
	WebhookActive WebhookState = "active"
	WebhookPaused WebhookState = "paused" // por quem o criou
	// WebhookFailed e WebhookGone são desligados pela plataforma: o destino
	// falhou por dias, ou respondeu 410 (não quer mais eventos).
	WebhookFailed WebhookState = "failed"
	WebhookGone   WebhookState = "gone"
)

const (
	maxWebhookName = 60
	maxWebhookURL  = 2000
	maxHosts       = 100
)

// Webhook é um endereço de fora que recebe eventos da plataforma. O segredo que
// assina as entregas fica no cofre.
type Webhook struct {
	ID      string       `json:"id"`
	Name    string       `json:"name"`
	Scope   WebhookScope `json:"scope"`
	OwnerID string       `json:"ownerId"`
	Owner   string       `json:"owner"`
	// TeamID é o time cujos eventos ele recebe; vazio se o time foi apagado.
	TeamID string `json:"teamId,omitempty"`
	// URL pode trazer uma credencial no caminho: só quem edita o webhook a lê. Os
	// outros veem Host.
	URL    string       `json:"url,omitempty"`
	Host   string       `json:"host"`
	Events []EventType  `json:"events"`
	State  WebhookState `json:"state"`
	// FailingSince é desde quando nenhuma entrega dá certo; zero se a última deu.
	FailingSince    time.Time `json:"failingSince,omitzero"`
	LastDeliveredAt time.Time `json:"lastDeliveredAt,omitzero"`
	CreatedAt       time.Time `json:"createdAt"`
	// AuditGap é o que faltou da auditoria no destino, se ele a recebe.
	AuditGap AuditGap `json:"auditGap,omitzero"`
	// Removed indica que a pessoa o apagou, e ele só termina de entregar a auditoria
	// que já estava na fila. Ninguém mais o vê.
	Removed bool `json:"-"`
}

// Resource descreve o webhook para a autorização.
func (w Webhook) Resource() Resource { return Resource{OwnerID: w.OwnerID, TeamID: w.TeamID} }

// Wants diz se o webhook recebe o fato: o tipo foi escolhido e o recurso está
// no alcance dele.
func (w Webhook) Wants(f Fact) bool {
	if w.State != WebhookActive || !slices.Contains(w.Events, f.Type) || f.Audit == nil && !f.At.IsZero() && w.CreatedAt.After(f.At) {
		return false
	}
	if f.Type == EventAuditRecorded && w.Scope != WebhookOrganization {
		return false
	}
	switch w.Scope {
	case WebhookPersonal:
		return w.OwnerID == f.OwnerID
	case WebhookTeam:
		return w.TeamID != "" && w.TeamID == f.TeamID
	}
	return w.Scope == WebhookOrganization
}

// Check confere e arruma o que a pessoa escreveu, e preenche Host.
func (w *Webhook) Check() error {
	w.Name = strings.Join(strings.Fields(w.Name), " ")
	if w.Name == "" || utf8.RuneCountInString(w.Name) > maxWebhookName || strings.ContainsFunc(w.Name, HiddenRune) {
		return fmt.Errorf("%w: dê um nome ao webhook, com até %d caracteres", ErrInvalidInput, maxWebhookName)
	}
	if w.Scope != WebhookOrganization && slices.Contains(w.Events, EventAuditRecorded) {
		return fmt.Errorf("%w: só um webhook da organização recebe a auditoria", ErrInvalidInput)
	}
	if w.Events = validEvents(w.Scope, w.Events); len(w.Events) == 0 {
		return fmt.Errorf("%w: escolha ao menos um evento da lista", ErrInvalidInput)
	}
	w.URL = strings.TrimSpace(w.URL)
	u, err := url.Parse(w.URL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" || len(w.URL) > maxWebhookURL || strings.ContainsFunc(w.URL, HiddenRune) {
		return fmt.Errorf("%w: use um endereço https completo, sem usuário, senha nem #", ErrInvalidInput)
	}
	w.Host = strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if addr, err := netip.ParseAddr(w.Host); err == nil && addr.Zone() == "" || webhookName.MatchString(w.Host) {
		return nil
	}
	return fmt.Errorf("%w: %q não é um domínio válido", ErrInvalidInput, w.Host)
}

// webhookName aceita um domínio cujo fim não é um número: "127.1" e "0x7f.1"
// são jeitos de escrever um IP que alguns programas entendem.
var webhookName = regexp.MustCompile(`^([a-z0-9_]([a-z0-9_-]*[a-z0-9_])?\.)*[a-z]([a-z0-9-]*[a-z0-9])?$`)

// WebhookSecret é o segredo que assina as entregas de um webhook.
type WebhookSecret struct {
	Current string
	// Previous também assina até PreviousUntil, para quem recebe trocar o valor
	// sem perder nenhuma entrega.
	Previous      string
	PreviousUntil time.Time
}

// WebhookPolicy são as regras da organização para os webhooks.
type WebhookPolicy struct {
	// Enabled deixa criar e entregar. Desligar para tudo na hora e esquece o que
	// esperava na fila, menos a auditoria já registrada; os webhooks ficam.
	Enabled bool `json:"enabled"`
	// Hosts são os destinos aceitos; vazio aceita qualquer um da internet. Um
	// que começa com ponto vale também para os subdomínios.
	Hosts []string `json:"hosts"`
}

// Check confere e arruma os destinos.
func (p *WebhookPolicy) Check() error {
	if len(p.Hosts) > maxHosts {
		return fmt.Errorf("%w: a lista tem até %d destinos", ErrInvalidInput, maxHosts)
	}
	hosts := []string{}
	for _, raw := range p.Hosts {
		host := strings.TrimSpace(raw)
		// Um IP só alcança algo se a instalação o liberou; a lista o aceita.
		if addr, err := netip.ParseAddr(host); err == nil {
			host = addr.String()
		} else if host, err = NormalizeHost(raw); err != nil {
			return err
		}
		if !slices.Contains(hosts, host) {
			hosts = append(hosts, host)
		}
	}
	slices.Sort(hosts)
	p.Hosts = hosts
	return nil
}

// Allows diz se um webhook pode entregar no destino.
func (p WebhookPolicy) Allows(host string) bool {
	return len(p.Hosts) == 0 || slices.ContainsFunc(p.Hosts, func(allowed string) bool {
		return host == strings.TrimPrefix(allowed, ".") || allowed[0] == '.' && strings.HasSuffix(host, allowed)
	})
}

// DeliveryStatus é o que aconteceu com uma entrega.
type DeliveryStatus string

// Estados de uma entrega.
const (
	DeliveryPending   DeliveryStatus = "pending"
	DeliveryDelivered DeliveryStatus = "delivered"
	DeliveryFailed    DeliveryStatus = "failed"
	// DeliveryDiscarded não foi, e não vai: o webhook foi desligado ou quem o
	// criou perdeu o acesso ao recurso.
	DeliveryDiscarded DeliveryStatus = "discarded"
)

// DeliveryError é por que uma entrega não deu certo. A lista é fixa e curta de
// propósito: um motivo detalhado diria a quem cria webhooks o que existe na
// rede de quem hospeda a plataforma.
type DeliveryError string

// Motivos de falha.
const (
	// ErrorAddress vale para o nome que não existe e para o endereço proibido.
	ErrorAddress  DeliveryError = "address"
	ErrorNoAnswer DeliveryError = "no_answer"
	ErrorTLS      DeliveryError = "tls"
	// ErrorRejected é uma resposta fora de 2xx, também um redirecionamento.
	ErrorRejected DeliveryError = "rejected"
	// ErrorPlatform é da plataforma, como o cofre fora do ar. Não conta contra o
	// destino.
	ErrorPlatform DeliveryError = "platform"
)

// Delivery é um evento a caminho de um webhook, ou que já foi.
type Delivery struct {
	ID        string         `json:"id"`
	WebhookID string         `json:"-"`
	EventID   string         `json:"eventId"`
	Type      EventType      `json:"type"`
	Status    DeliveryStatus `json:"status"`
	// Manual é um ping ou um reenvio, pedido na tela.
	Manual   bool `json:"manual"`
	Attempts int  `json:"attempts"`
	// LastAttemptAt, StatusCode, DurationMs e Error são da última tentativa.
	LastAttemptAt time.Time `json:"lastAttemptAt,omitzero"`
	StatusCode    int       `json:"statusCode,omitempty"`
	// DurationMs só vem com uma resposta: sem ela, o tempo conta algo da rede.
	DurationMs    int           `json:"durationMs,omitempty"`
	Error         DeliveryError `json:"error,omitempty"`
	NextAttemptAt time.Time     `json:"nextAttemptAt,omitzero"`
	// Body é o corpo enviado; vazio se ele nunca saiu, ou se quem criou o webhook
	// perdeu o acesso ao que ele alcança.
	Body      string    `json:"body,omitempty"`
	CreatedAt time.Time `json:"createdAt"`

	// OwnerID, TeamID, SandboxID e TriggerID são os do evento, para conferir na
	// hora da entrega se ele ainda está ao alcance do webhook: o time pode ter
	// mudado. TriggerID só vem nos eventos de tarefa, que são do time do gatilho.
	OwnerID   string `json:"-"`
	TeamID    string `json:"-"`
	SandboxID string `json:"-"`
	TriggerID string `json:"-"`

	// LastURL e LastHost são o destino de um registro da auditoria que já estava na
	// fila quando a cópia parou ou mudou de endereço: ele ainda sai, e para lá. Vazios,
	// vale o destino do webhook.
	LastURL  string `json:"-"`
	LastHost string `json:"-"`
}

// Parting diz se a entrega é uma das últimas a um destino que a auditoria deixou.
func (d Delivery) Parting() bool { return d.LastURL != "" }

// KeepsAudit diz se a entrega é um registro da auditoria à espera, que só sai da fila
// entregue ou contado como perda.
func (d Delivery) KeepsAudit() bool {
	return d.Type == EventAuditRecorded && !d.Manual && d.Status == DeliveryPending
}

// ClaimedDelivery é uma entrega que um processo pegou para fazer.
type ClaimedDelivery struct {
	Delivery
	Webhook Webhook
}

// DeliveryLimits é quantas entregas podem estar no ar ao mesmo tempo. Um
// destino lento ocupa a cota dele, e não a dos outros.
type DeliveryLimits struct {
	Total    int // desta vez, para quem pede
	PerHost  int
	PerOwner int
}

// DeliveryResult é o fim de uma tentativa.
type DeliveryResult struct {
	Status     DeliveryStatus
	At         time.Time
	StatusCode int
	Duration   time.Duration
	Error      DeliveryError
	// NextAttemptAt é a próxima tentativa, se Status é DeliveryPending.
	NextAttemptAt time.Time
	// Blames diz que a falha é do destino: conta em FailingSince.
	Blames bool
	// StopAs desliga o webhook e descarta o que esperava, menos a auditoria; vazio o
	// mantém. StopEntry é o registro disso.
	StopAs    WebhookState
	StopEntry AuditEntry
	// Lost diz que um registro da auditoria não vai mais chegar, e LostEntry o conta.
	Lost      bool
	LostEntry AuditEntry
}

// WebhookStore guarda os webhooks, as regras e a fila de entregas. Os segredos
// ficam no cofre.
type WebhookStore interface {
	// WebhookPolicy nasce desligada e sem destinos.
	WebhookPolicy(ctx context.Context) (WebhookPolicy, error)
	// SetWebhookPolicy, UpdateWebhook e DeleteWebhook gravam e na mesma transação. Se um
	// webhook deixa de levar a auditoria, ele ainda entrega o que já estava na fila, com
	// e no fim, e passa a contar o que falta. Se volta, recebe o período que faltou.
	//
	// SetWebhookPolicy, ao desligar, descarta o resto da fila.
	SetWebhookPolicy(ctx context.Context, p WebhookPolicy, e AuditEntry) (WebhookChange, error)
	// CreateWebhook devolve ErrConflict se a pessoa já tem limit webhooks. A
	// conferência e a criação são uma coisa só.
	CreateWebhook(ctx context.Context, w Webhook, limit int) error
	GetWebhook(ctx context.Context, id string) (Webhook, error)
	// ListWebhooks traz os mais novos primeiro.
	ListWebhooks(ctx context.Context, reach Reach) ([]Webhook, error)
	// UpdateWebhook grava nome, endereço, eventos e estado. Fora de
	// WebhookActive, descarta o resto da fila; ao voltar, esquece as falhas.
	UpdateWebhook(ctx context.Context, w Webhook, e AuditEntry) (WebhookChange, error)
	DeleteWebhook(ctx context.Context, id string, e AuditEntry) (WebhookChange, error)

	// EmitEvents põe na fila os eventos dos fatos, para os webhooks que os
	// querem. As mudanças de sandbox, tarefa e vínculo já fazem isso sozinhas, na
	// transação delas; aqui entra o que não está no banco, como os alertas.
	EmitEvents(ctx context.Context, facts ...Fact) error
	// AddDelivery põe na fila uma entrega manual; ErrConflict se o webhook já tem
	// limit delas esperando.
	AddDelivery(ctx context.Context, d Delivery, limit int) error
	// GetDelivery e PageDeliveries são o histórico de um webhook. PageDeliveries
	// filtra por status, type, eventId e createdAt.
	GetDelivery(ctx context.Context, webhookID, id string) (Delivery, error)
	PageDeliveries(ctx context.Context, webhookID string, q PageQuery) ([]Delivery, error)
	// ClaimDeliveries pega as entregas vencidas de webhooks ativos, por lease. Da
	// auditoria, também as de um webhook pausado e, para contar a perda, as que passaram
	// de AuditPatience num desligado por falhas.
	// Dois processos nunca pegam a mesma; a de quem morreu volta quando o lease
	// acaba. Cada pega conta uma tentativa. A vez é de quem tem menos entregas no
	// ar: a fila de uma pessoa não atrasa a das outras.
	ClaimDeliveries(ctx context.Context, now time.Time, lease time.Duration, limits DeliveryLimits) ([]ClaimedDelivery, error)
	// FinishDelivery grava o fim da tentativa d.Attempts. Se outra já começou ou
	// a entrega não espera mais, nada muda. O registro de um desligamento ou de uma
	// perda entra junto.
	FinishDelivery(ctx context.Context, d Delivery, r DeliveryResult) (DeliveryEnd, error)
	// LastTeam é o time que uma sandbox ou um gatilho apagado tinha no fim, vazio
	// se era só da pessoa. ErrNotFound se ninguém o guardou: com os webhooks
	// desligados, ou apagado há mais tempo que o histórico.
	LastTeam(ctx context.Context, id string) (string, error)
	// PurgeDeliveries apaga as entregas que nasceram antes de before, também as
	// que ficaram presas num webhook parado, e os times guardados antes disso. A
	// auditoria à espera fica: ela sai pela tentativa. Devolve os webhooks apagados que
	// terminaram de entregar.
	PurgeDeliveries(ctx context.Context, before time.Time) (ended []string, err error)
}

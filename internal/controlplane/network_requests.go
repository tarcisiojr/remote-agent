package controlplane

import (
	"context"
	"errors"
	"time"
)

// Situação de um pedido de liberação.
const (
	RequestPending  = "pending"
	RequestApproved = "approved"
	RequestRejected = "rejected"
	RequestExpired  = "expired"
)

// NetworkTarget é a quem um destino é liberado: às sandboxes de um blueprint ou às de um
// time, e só um dos dois.
type NetworkTarget struct{ BlueprintID, TeamID string }

// NetworkRequest pede que as sandboxes de um blueprint, ou as de um time, alcancem um
// destino que a organização não libera.
type NetworkRequest struct {
	ID          string
	BlueprintID string
	TeamID      string
	Host        string
	Reason      string
	// Internal diz que o nome leva à rede interna: um curinga já o libera, e o que se pede é
	// o nome completo (ADR 0032).
	Internal bool
	// RequestedBy é o ID de quem pediu, e RequestedByName, o nome.
	RequestedBy     string
	RequestedByName string
	Status          string
	DecidedBy       string
	DecidedAt       time.Time
	// Note é o recado de quem decidiu.
	Note      string
	CreatedAt time.Time
	ExpiresAt time.Time
}

// Target é a quem o destino seria liberado.
func (r NetworkRequest) Target() NetworkTarget { return NetworkTarget{r.BlueprintID, r.TeamID} }

// NetworkRequestFilter escolhe pedidos; campo vazio não filtra.
type NetworkRequestFilter struct {
	ID, RequestedBy, BlueprintID, TeamID, Status string
	// Since deixa de fora os respondidos antes dele. Eles ficam guardados pelo prazo da
	// auditoria.
	Since time.Time
}

// NetworkDecision é a resposta a um pedido.
type NetworkDecision struct {
	Status string
	By     string
	At     time.Time
	Note   string
	// Grant é a liberação de um pedido aprovado; nil se a organização inteira passou a
	// alcançar o destino.
	Grant *NetworkGrant
}

// NetworkGrant é um destino de fora da organização, liberado só a um blueprint ou a um time.
type NetworkGrant struct {
	BlueprintID string
	TeamID      string
	Host        string
	Reason      string
	// RequestedBy é o ID de quem pediu; vazio se a pessoa não existe mais.
	RequestedBy string
	CreatedBy   string
	CreatedAt   time.Time
	// ExpiresAt zero é sem prazo.
	ExpiresAt time.Time
	// Noticed diz que o aviso de vencimento já saiu.
	Noticed bool
}

// Target é a quem o destino foi liberado.
func (g NetworkGrant) Target() NetworkTarget { return NetworkTarget{g.BlueprintID, g.TeamID} }

// Active diz se a liberação vale em now.
func (g NetworkGrant) Active(now time.Time) bool {
	return g.ExpiresAt.IsZero() || now.Before(g.ExpiresAt)
}

// SandboxBlock é um destino recusado a uma sandbox.
type SandboxBlock struct {
	SandboxID string
	Host      string
	// Cause é a lista que não tinha o destino na última recusa.
	Cause  string
	Count  int
	LastAt time.Time
}

// ErrTooManyRequests: a pessoa já espera resposta de pedidos demais.
var ErrTooManyRequests = errors.New("pedidos demais à espera")

// NetworkRequestStore guarda os pedidos, as liberações e o que foi recusado a cada sandbox.
type NetworkRequestStore interface {
	// CreateNetworkRequest grava o pedido, ou devolve o que já espera pelo mesmo destino para
	// o mesmo alvo, que passa a ser Internal se este for. ErrTooManyRequests se a pessoa já tem
	// maxPending à espera, e ErrNotInTeam se ela não é do time. Sair do time apaga os dela.
	CreateNetworkRequest(ctx context.Context, r NetworkRequest, maxPending int) (NetworkRequest, error)
	// NetworkRequests traz os pedidos, do mais novo para o mais antigo.
	NetworkRequests(ctx context.Context, f NetworkRequestFilter) ([]NetworkRequest, error)
	// DecideNetworkRequest responde ao pedido e grava a liberação junto. Só uma resposta
	// vale: ErrConflict se ele não espera mais, ErrNotFound se não existe.
	DecideNetworkRequest(ctx context.Context, id string, d NetworkDecision) (NetworkRequest, error)
	// DeleteNetworkRequest retira um pedido que ainda espera; ErrNotFound se não é da
	// pessoa ou já foi respondido.
	DeleteNetworkRequest(ctx context.Context, id, requestedBy string) error
	// SweepNetworkRequests vence os que passaram do prazo e os devolve. Apaga os que
	// esperam, de quem foi desativado. Os respondidos saem por PurgeExpired, com a
	// auditoria.
	SweepNetworkRequests(ctx context.Context, now time.Time) ([]NetworkRequest, error)

	// CloseNetworkHost fecha o destino para a organização: grava rule, ou apaga a que há se
	// rule for nil. Encerra junto as liberações que o alcançam e as devolve. ErrNotFound se
	// não há regra para apagar.
	CloseNetworkHost(ctx context.Context, host string, rule *NetworkRule) ([]NetworkGrant, error)
	// NetworkGrants traz as liberações do blueprint e as do time em of, ou todas se ele for
	// vazio, inclusive as vencidas que ainda não foram apagadas.
	NetworkGrants(ctx context.Context, of NetworkTarget) ([]NetworkGrant, error)
	// DeleteNetworkGrant devolve ErrNotFound se ela não existe.
	DeleteNetworkGrant(ctx context.Context, of NetworkTarget, host string) error
	// NoticeNetworkGrant marca que o aviso saiu, e diz se foi esta chamada que marcou.
	NoticeNetworkGrant(ctx context.Context, of NetworkTarget, host string) (bool, error)
	// SweepNetworkGrants apaga as vencidas e as devolve.
	SweepNetworkGrants(ctx context.Context, now time.Time) ([]NetworkGrant, error)

	// RecordSandboxBlocks soma as recusas, sem as de sandboxes que não existem mais. Apaga
	// as anteriores a since e mantém só as max mais recentes de cada sandbox.
	RecordSandboxBlocks(ctx context.Context, blocks []SandboxBlock, since time.Time, max int) error
	// SandboxBlocks traz as recusas da sandbox, a mais recente primeiro.
	SandboxBlocks(ctx context.Context, sandboxID string) ([]SandboxBlock, error)
	// BlockedBlueprints diz em que blueprints a organização recusou cada destino.
	BlockedBlueprints(ctx context.Context) (map[string][]string, error)
}

package controlplane

import (
	"context"
	"time"
)

// NetworkRule é a decisão do administrador sobre um destino da internet:
// liberar um que a instalação não traz, ou desligar um que ela traz.
type NetworkRule struct {
	// Host é o domínio; com ponto inicial (".exemplo.com") vale também para
	// os subdomínios.
	Host      string    `json:"host"`
	Allowed   bool      `json:"allowed"`
	CreatedBy string    `json:"createdBy"`
	CreatedAt time.Time `json:"createdAt"`
}

// NetworkBlock resume as tentativas recusadas de um domínio.
type NetworkBlock struct {
	Host   string    `json:"host"`
	Count  int       `json:"count"`
	LastAt time.Time `json:"lastAt"`
}

// NetworkGuard diz até onde as sandboxes de cada blueprint alcançam. Quem faz a conta é
// o pacote network; daqui saem as perguntas de quem troca e copia blueprints.
type NetworkGuard interface {
	// MoveLimit é o limite da sandbox que continua o trabalho de sb no blueprint to. widens
	// diz que to alcança algo que o blueprint de sb não alcança, no time dela ou em outro: as
	// próximas sandboxes podem nascer em qualquer um.
	MoveLimit(ctx context.Context, sb Sandbox, to string) (limit NetworkLimit, widens bool, err error)
	// CopyList é a lista de quem nasce do blueprint, dentro de limit: nil é sem lista. O
	// que foi liberado só a ele não vai junto.
	CopyList(ctx context.Context, blueprintID string, limit []string) ([]string, error)
	// SandboxHosts são os destinos da sandbox agora.
	SandboxHosts(ctx context.Context, sb Sandbox) ([]string, error)
}

// NetworkLimit é o limite de uma sandbox: os destinos e, deles, os nomes completos que quem
// administra liberou (NetworkLimit e NetworkLimitExact da sandbox).
type NetworkLimit struct{ Hosts, Exact []string }

// openNetwork é a rede sem listas: todo blueprint alcança o mesmo.
type openNetwork struct{}

func (openNetwork) MoveLimit(_ context.Context, sb Sandbox, _ string) (NetworkLimit, bool, error) {
	return NetworkLimit{sb.NetworkLimit, sb.NetworkLimitExact}, false, nil
}
func (openNetwork) CopyList(_ context.Context, _ string, limit []string) ([]string, error) {
	return limit, nil
}
func (openNetwork) SandboxHosts(context.Context, Sandbox) ([]string, error) { return nil, nil }

// UseNetwork liga as listas por blueprint. Chame antes de começar a atender.
func (s *Service) UseNetwork(g NetworkGuard) { s.network = g }

// Network é quem sabe até onde cada blueprint alcança.
func (s *Service) Network() NetworkGuard { return s.network }

// NetworkStore guarda as regras de rede e os bloqueios recentes.
type NetworkStore interface {
	ListNetworkRules(ctx context.Context) ([]NetworkRule, error)
	// PutNetworkRule cria ou substitui a regra do host.
	PutNetworkRule(ctx context.Context, r NetworkRule) error
	// DeleteNetworkRule devolve ErrNotFound se o host não tiver regra.
	DeleteNetworkRule(ctx context.Context, host string) error
	// RecordNetworkBlocks soma as tentativas aos bloqueios guardados, apaga os
	// anteriores a since e mantém só os max mais recentes.
	RecordNetworkBlocks(ctx context.Context, blocks []NetworkBlock, since time.Time, max int) error
	// ListNetworkBlocks traz os bloqueios, o mais recente primeiro.
	ListNetworkBlocks(ctx context.Context) ([]NetworkBlock, error)
}

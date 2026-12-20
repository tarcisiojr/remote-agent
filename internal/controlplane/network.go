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

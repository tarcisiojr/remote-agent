package controlplane

import (
	"context"
	"time"
)

// MaxNetworkHosts limita os destinos de uma lista.
const MaxNetworkHosts = 50

// NetworkList são os únicos destinos da internet das sandboxes de um blueprint, além
// dos agentes. Só reduz: o que a organização não libera continua fechado.
type NetworkList struct {
	BlueprintID string
	// Catalog diz, ao criar, que o blueprint vem do catálogo e não está no banco.
	Catalog bool
	// Hosts vazio é nenhum destino. Sem lista, o blueprint usa os da organização.
	Hosts []string
	// Revision muda a cada gravação e não se repete, nem numa lista refeita: quem edita diz
	// sobre qual está escrevendo.
	Revision  int
	UpdatedBy string
	UpdatedAt time.Time
}

// Estados do reconhecimento das sandboxes pela rede.
const (
	// IdentityUnknown: ainda não passou tráfego pelo proxy.
	IdentityUnknown = "unknown"
	IdentityOK      = "ok"
	// IdentityFailing: passou tráfego, e nenhum endereço era de uma sandbox. Há NAT
	// no caminho, ou a rede esconde a origem de outro jeito.
	IdentityFailing = "failing"
)

// NetworkIdentity diz se o proxy reconhece de que sandbox é o tráfego.
type NetworkIdentity struct {
	State     string
	CheckedAt time.Time
}

// NetworkListStore guarda as listas por blueprint.
type NetworkListStore interface {
	// NetworkList devolve nil se o blueprint não tiver lista.
	NetworkList(ctx context.Context, blueprintID string) (*NetworkList, error)
	// NetworkLists traz as de todos os blueprints.
	NetworkLists(ctx context.Context) ([]NetworkList, error)
	// PutNetworkList troca a lista de revisão l.Revision, ou a cria se for 0, e
	// devolve a gravada. ErrConflict diz que outra pessoa mudou antes, e
	// ErrNotFound, que o blueprint foi apagado.
	PutNetworkList(ctx context.Context, l NetworkList) (NetworkList, error)
	// DeleteNetworkList devolve ErrConflict se a lista não estiver nessa revisão.
	DeleteNetworkList(ctx context.Context, blueprintID string, revision int) error
	// NetworkNarrowed diz se alguma sandbox pode ter destinos diferentes dos da
	// organização em now: só então o proxy pergunta de quem é cada conexão.
	NetworkNarrowed(ctx context.Context, now time.Time) (bool, error)
	// NetworkIdentity devolve IdentityUnknown se nada foi guardado.
	NetworkIdentity(ctx context.Context) (NetworkIdentity, error)
	SetNetworkIdentity(ctx context.Context, i NetworkIdentity) error
}

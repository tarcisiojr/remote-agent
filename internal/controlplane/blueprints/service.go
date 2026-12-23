// Package blueprints cuida dos pontos de partida das sandboxes: o catálogo da
// empresa, os salvos a partir de um workspace, as edições com imagem própria e
// as propostas dos agentes.
package blueprints

import (
	"context"
	"log/slog"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/provider"
)

// Store é o que a edição de blueprints guarda e consulta.
type Store interface {
	cp.BlueprintStore
	cp.UpkeepStore
	GetUser(ctx context.Context, id string) (cp.User, error)
	ListSandboxes(ctx context.Context, reach cp.Reach) ([]cp.Sandbox, error)
	ListTriggers(ctx context.Context, reach cp.Reach) ([]cp.Trigger, error)
}

// Service cria, edita e apaga blueprints, e cuida das propostas dos agentes.
type Service struct {
	*Library
	cfg       cp.Config
	store     Store
	prov      provider.Provider
	sandboxes *cp.Service
	secrets   cp.UserSecrets
	log       *slog.Logger
	now       func() time.Time
	meter     Meter
	builds    builds
	sizes     *sizes
	woken     chan struct{} // uma rodada mudou
}

// New cria o serviço. secrets pode ser nil: o agente não vê os nomes
// das variáveis da pessoa.
func New(cfg cp.Config, library *Library, store Store, prov provider.Provider, sandboxes *cp.Service, secrets cp.UserSecrets, log *slog.Logger) *Service {
	return &Service{Library: library, cfg: cfg, store: store, prov: prov, sandboxes: sandboxes, secrets: secrets, log: log, now: time.Now, meter: noMeter{}, sizes: newSizes(), woken: make(chan struct{}, 1)}
}

// Reconcile marca como falhas as construções que um reinício interrompeu.
func (s *Service) Reconcile(ctx context.Context) error {
	return s.store.FailBuildingVersions(ctx, "\nErro: a construção foi interrompida; salve de novo.\n")
}

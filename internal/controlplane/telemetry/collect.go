package telemetry

import (
	"context"
	"log/slog"
	"sync"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/health"
	"remote-agents/internal/metrics"
)

const (
	// statsTTL é por quanto tempo as contagens do banco valem: várias coletas
	// seguidas custam uma consulta.
	statsTTL = 15 * time.Second
	// ttlTTL é o mesmo para a validade do token do cofre, que muda devagar.
	ttlTTL = 5 * time.Minute
	// collectTimeout é o prazo de cada consulta durante a coleta.
	collectTimeout = 3 * time.Second
)

// Collect publica as medidas lidas a cada coleta: contagens do banco, conexões,
// dependências e a validade do token do cofre.
func (t *Telemetry) Collect(src Sources, log *slog.Logger) {
	state := func(values []string) metrics.Label { return metrics.Label{Name: "state", Values: values} }
	stats := &cached[cp.Stats]{ttl: statsTTL, read: src.Stats.Stats}
	t.reg.Read([]metrics.Family{
		{Name: "sandboxes", Help: "Sandboxes por estado.", Labels: []metrics.Label{state(sandboxStates)}},
		{Name: "tasks", Help: "Tarefas autônomas por estado e origem.", Labels: []metrics.Label{state(taskStates), {Name: "source", Values: taskSources}}},
		{Name: "scheduler_lag_seconds", Help: "Atraso da tarefa agendada que mais espera; zero se nenhuma venceu."},
		{Name: "webhook_queue_lag_seconds", Help: "Atraso da entrega de webhook que mais espera, sem contar os destinos que estão falhando; zero se nenhuma venceu."},
		{Name: "network_identity_ok", Help: "1 se a plataforma reconhece de qual sandbox vem o tráfego, 0 se não; ausente enquanto não há tráfego para conferir."},
		{Name: "network_lists_in_use", Help: "1 se algum blueprint tem lista ou liberação própria, ou alguma sandbox guarda um limite."},
		{Name: "network_requests_pending", Help: "Pedidos de destinos da internet à espera de resposta."},
	}, func() []metrics.Sample {
		now, err := stats.get()
		if err != nil {
			log.Warn("contagens das métricas indisponíveis", "erro", err)
			return nil
		}
		return countSamples(now)
	})
	t.reg.Read([]metrics.Family{
		{Name: "db_pool_connections", Help: "Conexões com o banco, em uso e ociosas.", Labels: []metrics.Label{state([]string{"in_use", "idle"})}},
		{Name: "db_pool_max_connections", Help: "Limite de conexões com o banco."},
		{Name: "db_pool_waits_total", Help: "Vezes em que foi preciso esperar por uma conexão com o banco.", Total: true},
	}, func() []metrics.Sample {
		pool := src.Stats.PoolStats()
		return []metrics.Sample{
			{Name: "db_pool_connections", Value: float64(pool.InUse), Labels: []string{"in_use"}},
			{Name: "db_pool_connections", Value: float64(pool.Idle), Labels: []string{"idle"}},
			{Name: "db_pool_max_connections", Value: float64(pool.Max)},
			{Name: "db_pool_waits_total", Value: float64(pool.Waits)},
		}
	})
	t.reg.Read([]metrics.Family{
		{Name: "dependency_up", Help: "1 se a dependência responde, 0 se não.", Labels: []metrics.Label{{Name: "dependency", Values: []string{Database, Vault, Relay, RelayRoute}}}},
	}, func() []metrics.Sample {
		var out []metrics.Sample
		for name, status := range src.Health.Report().Checks {
			if name == Reserve || name == RelayReserve {
				continue // tem medida e alerta próprios: ver Turn
			}
			up := 0.0
			if status == health.OK {
				up = 1
			}
			out = append(out, metrics.Sample{Name: "dependency_up", Value: up, Labels: []string{name}})
		}
		return out
	})
	if src.TokenTTL != nil {
		t.collectTokenTTL(src.TokenTTL, log)
	}
}

type tokenTTL struct {
	left    time.Duration
	expires bool
}

func (t *Telemetry) collectTokenTTL(read func(context.Context) (time.Duration, bool, error), log *slog.Logger) {
	ttl := &cached[tokenTTL]{ttl: ttlTTL, read: func(ctx context.Context) (tokenTTL, error) {
		left, expires, err := read(ctx)
		return tokenTTL{left, expires}, err
	}}
	t.reg.Read([]metrics.Family{
		{Name: "vault_token_ttl_seconds", Help: "Tempo até o token do cofre vencer; ausente se ele não vence ou o cofre não responde."},
	}, func() []metrics.Sample {
		now, err := ttl.get()
		if err != nil {
			log.Warn("validade do token do cofre indisponível", "erro", err)
		}
		if err != nil || !now.expires {
			return nil
		}
		return []metrics.Sample{{Name: "vault_token_ttl_seconds", Value: now.left.Seconds()}}
	})
}

// countSamples publica também os estados sem ninguém: a série em zero mostra que
// a contagem funciona.
func countSamples(s cp.Stats) []metrics.Sample {
	var out []metrics.Sample
	for _, state := range sandboxStates {
		out = append(out, metrics.Sample{Name: "sandboxes", Labels: []string{state}})
	}
	for state, n := range s.Sandboxes {
		out = append(out, metrics.Sample{Name: "sandboxes", Value: float64(n), Labels: []string{string(state)}})
	}
	for _, state := range taskStates {
		for _, source := range taskSources {
			out = append(out, metrics.Sample{Name: "tasks", Labels: []string{state, source}})
		}
	}
	for group, n := range s.Tasks {
		out = append(out, metrics.Sample{Name: "tasks", Value: float64(n), Labels: []string{group.State, group.Source}})
	}
	switch s.NetworkIdentity {
	case cp.IdentityOK:
		out = append(out, metrics.Sample{Name: "network_identity_ok", Value: 1})
	case cp.IdentityFailing:
		out = append(out, metrics.Sample{Name: "network_identity_ok"})
	}
	narrowed := 0.0
	if s.NetworkNarrowed {
		narrowed = 1
	}
	return append(out,
		metrics.Sample{Name: "network_lists_in_use", Value: narrowed},
		metrics.Sample{Name: "network_requests_pending", Value: float64(s.NetworkRequests)},
		metrics.Sample{Name: "scheduler_lag_seconds", Value: s.SchedulerLag.Seconds()},
		metrics.Sample{Name: "webhook_queue_lag_seconds", Value: s.WebhookLag.Seconds()})
}

// cached guarda uma leitura por ttl, também a que falhou: uma dependência fora
// do ar não segura cada coleta.
type cached[T any] struct {
	ttl  time.Duration
	read func(ctx context.Context) (T, error)

	mu    sync.Mutex
	at    time.Time
	value T
	err   error
}

func (c *cached[T]) get() (T, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.at.IsZero() || time.Since(c.at) >= c.ttl {
		ctx, cancel := context.WithTimeout(context.Background(), collectTimeout)
		defer cancel()
		c.value, c.err = c.read(ctx)
		c.at = time.Now()
	}
	return c.value, c.err
}

package pgstore

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	cp "remote-agents/internal/controlplane"
)

// Stats conta sandboxes e tarefas e mede o atraso do agendador e dos webhooks.
func (s *Store) Stats(ctx context.Context) (cp.Stats, error) {
	out := cp.Stats{Sandboxes: map[cp.SandboxState]int{}, Tasks: map[cp.TaskGroup]int{}}
	var state, source string
	var n int
	rows, err := s.pool.Query(ctx, "SELECT state, count(*) FROM sandboxes GROUP BY state")
	if err != nil {
		return cp.Stats{}, err
	}
	if _, err := pgx.ForEachRow(rows, []any{&state, &n}, func() error {
		out.Sandboxes[cp.SandboxState(state)] = n
		return nil
	}); err != nil {
		return cp.Stats{}, err
	}
	rows, err = s.pool.Query(ctx, "SELECT t.state, g.provider, count(*) FROM tasks t JOIN triggers g ON g.id = t.trigger_id GROUP BY t.state, g.provider")
	if err != nil {
		return cp.Stats{}, err
	}
	if _, err := pgx.ForEachRow(rows, []any{&state, &source, &n}, func() error {
		out.Tasks[cp.TaskGroup{State: state, Source: source}] = n
		return nil
	}); err != nil {
		return cp.Stats{}, err
	}
	var lag, hooks float64
	err = s.pool.QueryRow(ctx, "SELECT coalesce(extract(epoch FROM now() - min(next_run_at)), 0)::float8 FROM triggers WHERE next_run_at <= now()").Scan(&lag)
	if err != nil {
		return cp.Stats{}, err
	}
	err = s.pool.QueryRow(ctx, `SELECT coalesce(extract(epoch FROM now() - min(d.next_attempt_at)), 0)::float8
		FROM webhook_deliveries d JOIN webhooks w ON w.id = d.webhook_id AND w.state = 'active' AND w.failing_since IS NULL
		WHERE d.status = 'pending' AND d.next_attempt_at <= now()`).Scan(&hooks)
	if err != nil {
		return cp.Stats{}, err
	}
	if err := s.pool.QueryRow(ctx, "SELECT count(*) FROM network_requests WHERE status = 'pending'").Scan(&out.NetworkRequests); err != nil {
		return cp.Stats{}, err
	}
	if out.NetworkNarrowed, err = s.NetworkNarrowed(ctx, time.Now()); err != nil {
		return cp.Stats{}, err
	}
	identity, err := s.NetworkIdentity(ctx)
	out.NetworkIdentity = identity.State
	out.SchedulerLag, out.WebhookLag = time.Duration(lag*float64(time.Second)), time.Duration(hooks*float64(time.Second))
	return out, err
}

// PoolStats é o uso das conexões com o banco.
type PoolStats struct {
	InUse, Idle, Max int
	// Waits é quantas vezes alguém esperou por uma conexão livre.
	Waits int64
}

// PoolStats lê o uso do pool, sem consultar o banco.
func (s *Store) PoolStats() PoolStats {
	st := s.pool.Stat()
	return PoolStats{InUse: int(st.AcquiredConns()), Idle: int(st.IdleConns()), Max: int(st.MaxConns()), Waits: st.EmptyAcquireCount()}
}

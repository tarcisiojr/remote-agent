package pgstore

import (
	"context"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
)

func TestContagens(t *testing.T) {
	ctx := context.Background()
	s := newStore(t).(*Store)
	empty, err := s.Stats(ctx)
	if err != nil || len(empty.Sandboxes) != 0 || len(empty.Tasks) != 0 || empty.SchedulerLag != 0 || empty.WebhookLag != 0 || empty.NetworkIdentity != cp.IdentityUnknown {
		t.Fatalf("banco vazio: %+v %v", empty, err)
	}
	for _, sql := range []string{
		"INSERT INTO users (id, subject, email, name, role) VALUES ('00000000-0000-4000-8000-000000000001', 's', 'ana@example.com', 'Ana', 'dev')",
		"INSERT INTO sandboxes (id, owner_id, blueprint, state) SELECT 'sbx-' || n, '00000000-0000-4000-8000-000000000001', 'b', CASE WHEN n < 3 THEN 'running' ELSE 'failed' END FROM generate_series(1, 3) n",
		`INSERT INTO triggers (id, owner_id, repo_url, label, blueprint, permission_mode, secret_hash, provider, next_run_at)
			SELECT 'trg-' || p, '00000000-0000-4000-8000-000000000001', '', '', 'b', 'auto', '', p, at
			FROM (VALUES ('gitlab', NULL), ('schedule', now() - interval '90 seconds'), ('grafana', now() + interval '1 hour')) v(p, at)`,
		`INSERT INTO tasks (id, trigger_id, owner_id, project, issue_iid, branch, state)
			SELECT 'tsk-' || n, CASE WHEN n = 1 THEN 'trg-gitlab' ELSE 'trg-schedule' END, '00000000-0000-4000-8000-000000000001', 'a/b', n, 'x', 'done' FROM generate_series(1, 3) n`,
	} {
		if _, err := s.pool.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	for _, sql := range []string{
		`INSERT INTO webhooks (id, owner_id, scope, name, url, host, events, state, failing_since, created_at)
			SELECT 'whk-' || state || n, '00000000-0000-4000-8000-000000000001', 'personal', 'x', 'x', 'x', '{}', state, CASE WHEN n = 2 THEN now() END, now()
			FROM (VALUES ('active'), ('paused')) v (state), generate_series(1, 2) n`,
		// Só a primeira conta: as outras são de quem falha, de quem parou ou do futuro.
		`INSERT INTO webhook_deliveries (id, webhook_id, event_id, type, body, owner_id, team_id, sandbox_id, trigger_id, next_attempt_at, created_at)
			VALUES ('1', 'whk-active1', 'a', '', '', '', '', '', '', now() - interval '3 minutes', now()), ('2', 'whk-active2', 'a', '', '', '', '', '', '', now() - interval '1 hour', now()),
			('3', 'whk-paused1', 'a', '', '', '', '', '', '', now() - interval '1 hour', now()), ('4', 'whk-active1', 'b', '', '', '', '', '', '', now() + interval '1 hour', now())`,
		`INSERT INTO network_requests (id, blueprint_id, host, reason, requested_by, status, expires_at)
			SELECT 'nrq-' || n, 'b', 'h' || n, 'r', '00000000-0000-4000-8000-000000000001', CASE WHEN n < 3 THEN 'pending' ELSE 'rejected' END, now() FROM generate_series(1, 3) n`,
	} {
		if _, err := s.pool.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.Stats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.Sandboxes[cp.StateRunning] != 2 || got.Sandboxes[cp.StateFailed] != 1 {
		t.Errorf("sandboxes: %v", got.Sandboxes)
	}
	if got.Tasks[cp.TaskGroup{State: "done", Source: "schedule"}] != 2 || got.Tasks[cp.TaskGroup{State: "done", Source: "gitlab"}] != 1 {
		t.Errorf("tarefas: %v", got.Tasks)
	}
	if got.NetworkRequests != 2 {
		t.Errorf("pedidos à espera: %d", got.NetworkRequests)
	}
	if got.SchedulerLag < 90*time.Second || got.SchedulerLag > 5*time.Minute {
		t.Errorf("atraso: %s", got.SchedulerLag)
	}
	if got.WebhookLag < 3*time.Minute || got.WebhookLag > 10*time.Minute {
		t.Errorf("atraso dos webhooks: %s", got.WebhookLag)
	}
	if pool := s.PoolStats(); pool.Max < 1 || pool.InUse != 0 || pool.Idle < 1 {
		t.Errorf("conexões: %+v", pool)
	}
	s.Close()
	if _, err := s.Stats(ctx); err == nil {
		t.Error("banco fechado deveria falhar")
	}
}

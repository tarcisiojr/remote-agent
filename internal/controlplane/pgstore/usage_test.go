package pgstore

import (
	"context"
	"errors"
	"math"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/storetest"
)

func TestContratoDoUso(t *testing.T) {
	storetest.RunUsage(t, func(t *testing.T) storetest.UsageBench {
		s := newStore(t).(*Store)
		return storetest.UsageBench{Store: s, Elapse: func(t *testing.T, d time.Duration) {
			t.Helper()
			if _, err := s.pool.Exec(context.Background(), `
				UPDATE usage_runs SET started_at = started_at - make_interval(secs => `+secs(d)+`), ended_at = ended_at - make_interval(secs => `+secs(d)+`);
				UPDATE usage_sessions SET opened_at = opened_at - make_interval(secs => `+secs(d)+`);
				UPDATE usage_tasks SET created_at = created_at - make_interval(secs => `+secs(d)+`);
				UPDATE usage_clock SET since = since - make_interval(secs => `+secs(d)+`), beat_at = beat_at - make_interval(secs => `+secs(d)+`)`); err != nil {
				t.Fatal(err)
			}
		}}
	})
}

func secs(d time.Duration) string { return strconv.FormatFloat(d.Seconds(), 'f', -1, 64) }

// Duas mudanças do mesmo trecho em transações abertas juntas: a segunda espera a
// primeira e parte do que ela deixou.
func TestTrechoEmTransacoesConcorrentes(t *testing.T) {
	ctx := context.Background()
	s := newStore(t).(*Store)
	ana, err := s.UpsertUser(ctx, cp.User{Subject: "kc|a", Email: "a@example.com", Name: "Ana", Role: cp.RoleDev})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CreateSandbox(ctx, cp.Sandbox{ID: "sbx-1", OwnerID: ana.ID, Blueprint: "linux", State: cp.StateProvisioning, CPUs: 2, MemoryMB: 2048}, cp.Quota{}); err != nil {
		t.Fatal(err)
	}
	slow, err := s.pool.Begin(ctx) // começa antes, e o now() dela fica para trás
	if err != nil {
		t.Fatal(err)
	}
	defer slow.Rollback(ctx)
	if _, err := slow.Exec(ctx, "SELECT now()"); err != nil {
		t.Fatal(err)
	}
	for _, step := range [][2]cp.SandboxState{{cp.StateProvisioning, cp.StateRunning}, {cp.StateRunning, cp.StateSuspending}, {cp.StateSuspending, cp.StateSuspended}} {
		if err := s.UpdateSandbox(ctx, "sbx-1", step[0], step[1], "", ""); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.changeState(ctx, slow, "sbx-1", cp.StateSuspended, cp.StateRunning, "", ""); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- s.SetSandboxResources(ctx, "sbx-1", 4, 4096) }()
	select {
	case err := <-done:
		t.Fatalf("não esperou a trava: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	if err := slow.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	var runs, open, overlaps int
	if err := s.pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE ended_at IS NULL),
		(SELECT count(*) FROM usage_runs a JOIN usage_runs b ON a.id < b.id AND b.started_at < coalesce(a.ended_at, 'infinity')) FROM usage_runs`).Scan(&runs, &open, &overlaps); err != nil {
		t.Fatal(err)
	}
	if runs != 3 || open != 1 || overlaps != 0 {
		t.Errorf("%d trechos, %d abertos, %d sobrepostos", runs, open, overlaps)
	}
}

// As sandboxes que já estavam ligadas contam a partir da migração.
func TestMigracaoDoUsoComSandboxLigada(t *testing.T) {
	ctx := context.Background()
	url := databaseUntil(t, "migrations/0047_politicas_de_seguranca.sql")
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	const ana = "11111111-1111-1111-1111-111111111111"
	_, err = conn.Exec(ctx, `
		INSERT INTO users (id, subject, email, name, role) VALUES ('`+ana+`', 'kc|ana', 'ana@example.com', 'Ana', 'dev');
		INSERT INTO teams (id, name, policy) VALUES ('t1', 'Time', '{}');
		INSERT INTO team_members (team_id, user_id, role) VALUES ('t1', '`+ana+`', 'member');
		INSERT INTO sandboxes (id, owner_id, blueprint, repo_url, branch, save_wip, state, pool, origin_task, team_id, created_at) VALUES
			('sbx-p', '`+ana+`', 'linux', '', '', false, 'running', '', '', 't1', now() - interval '9 days'),
			('sbx-t', '`+ana+`', 'linux', '', '', false, 'running', '', 'tsk-1', NULL, now()),
			('sbx-r', '`+ana+`', 'linux', '', '', false, 'running', 'trg-1', '', NULL, now()),
			('sbx-s', '`+ana+`', 'linux', '', '', false, 'suspended', '', '', NULL, now())`)
	conn.Close(ctx)
	if err != nil {
		t.Fatal(err)
	}
	s, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	rows, err := s.pool.Query(ctx, "SELECT sandbox_id || ' ' || kind || ' ' || team_id FROM usage_runs WHERE ended_at IS NULL AND started_at > now() - interval '1 hour' ORDER BY 1")
	if err != nil {
		t.Fatal(err)
	}
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if want := "sbx-p person t1|sbx-r reserve |sbx-t task "; err != nil || strings.Join(got, "|") != want {
		t.Errorf("trechos: %q %v", got, err)
	}
	if _, err := s.StartUsage(ctx); err != nil {
		t.Fatal(err)
	}
	r, err := s.Usage(ctx, cp.UsageQuery{Edges: []time.Time{time.Now().Add(-time.Hour), time.Now().Add(time.Hour)}})
	if err != nil || !r.UnknownResources {
		t.Errorf("os recursos ainda faltam: %+v %v", r, err)
	}
}

// scripts/backup/ajustes.py muda a sandbox direto no banco, e o trecho continua
// aberto. Quem o termina é a partida, na última batida.
func TestUsoDeUmaCopiaRestaurada(t *testing.T) {
	ctx := context.Background()
	s := newStore(t).(*Store)
	if _, err := s.pool.Exec(ctx, `
		INSERT INTO users (id, subject, email, name, role) VALUES ('11111111-1111-1111-1111-111111111111', 'kc|ana', 'ana@example.com', 'Ana', 'dev');
		INSERT INTO sandboxes (id, owner_id, blueprint, repo_url, branch, save_wip, state) VALUES ('sbx-1', '11111111-1111-1111-1111-111111111111', 'linux', '', '', false, 'suspending');
		INSERT INTO usage_runs (sandbox_id, owner_id, kind, cpus, memory_mb, started_at) VALUES ('sbx-1', '11111111-1111-1111-1111-111111111111', 'person', 2, 4096, now() - interval '4 hours');
		UPDATE usage_clock SET beat_at = now() - interval '3 hours'`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.StartUsage(ctx); err != nil {
		t.Fatal(err)
	}
	r, err := s.Usage(ctx, cp.UsageQuery{Edges: []time.Time{time.Now().Add(-5 * time.Hour), time.Now().Add(time.Hour)}})
	if got := r.Total.Time[cp.UsageByPerson].Seconds; err != nil || math.Abs(got-3600) > 60 {
		t.Errorf("1 h antes da cópia e 3 h até restaurar: %v s, %v", got, err)
	}
}

func TestUsoComBancoForaDoAr(t *testing.T) {
	ctx := context.Background()
	s := newStore(t).(*Store)
	s.Close()
	_, startErr := s.StartUsage(ctx)
	_, usageErr := s.Usage(ctx, cp.UsageQuery{Edges: []time.Time{time.Now(), time.Now()}})
	for name, err := range map[string]error{
		"StartUsage": startErr, "Usage": usageErr, "SetSandboxResources": s.SetSandboxResources(ctx, "x", 1, 1),
		"EndRun": s.EndRun(ctx, "x", time.Now()), "BeatUsage": s.BeatUsage(ctx), "PurgeUsage": s.PurgeUsage(ctx, time.Now(), 1),
	} {
		if err == nil || errors.Is(err, cp.ErrNotFound) {
			t.Errorf("%s: esperava a falha do banco, veio %v", name, err)
		}
	}
}

// Volume de verdade, à parte: RA_TEST_USAGE_ROWS=1000000 go test -run Volume -v.
// O número medido está no ADR 0024.
func TestVolumeDoUso(t *testing.T) {
	n, err := strconv.Atoi(os.Getenv("RA_TEST_USAGE_ROWS"))
	if err != nil {
		t.Skip("RA_TEST_USAGE_ROWS não definida")
	}
	ctx := context.Background()
	s := newStore(t).(*Store)
	if _, err := s.pool.Exec(ctx, `INSERT INTO teams (id, name, policy) SELECT 't' || i, 'Time ' || i, '{}' FROM generate_series(1, 40) i`); err != nil {
		t.Fatal(err)
	}
	// Trechos de até 20 h, em 400 dias, de 500 pessoas.
	if _, err := s.pool.Exec(ctx, `INSERT INTO usage_runs (sandbox_id, owner_id, team_id, kind, cpus, memory_mb, started_at, ended_at)
		SELECT 'sbx-' || i, 'p' || i % 500, CASE i % 45 WHEN 0 THEN '' ELSE 't' || i % 45 END, (ARRAY['person','task','reserve'])[1 + i % 3], 2, 4096, at, at + random() * interval '20 hours'
		FROM (SELECT i, now() - interval '1 day' - random() * interval '399 days' AS at FROM generate_series(1, $1::int) i) r`, n); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, "ANALYZE usage_runs"); err != nil {
		t.Fatal(err)
	}
	edges := []time.Time{}
	for d := -90; d <= 0; d++ {
		edges = append(edges, time.Now().Truncate(24*time.Hour).AddDate(0, 0, d))
	}
	for name, q := range map[string]cp.UsageQuery{"organização": {}, "time": {TeamID: "t3"}, "pessoa": {OwnerID: "p7"}} {
		q.Edges = edges
		best := math.Inf(1)
		var r cp.UsageReport
		for range 3 {
			start := time.Now()
			if r, err = s.Usage(ctx, q); err != nil {
				t.Fatal(err)
			}
			best = min(best, time.Since(start).Seconds())
		}
		t.Logf("%s, 90 dias, %d trechos: %.3f s (%d pessoas)", name, n, best, r.Total.ActivePeople)
	}
}

package pgstore

import (
	"context"
	"errors"
	"math"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/storetest"
)

func newUsageBench(t *testing.T) storetest.UsageBench {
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
}

func TestContratoDoUso(t *testing.T) { storetest.RunUsage(t, newUsageBench) }

func TestContratoDosOrcamentos(t *testing.T) { storetest.RunBudgets(t, newUsageBench) }

// Uma rodada marca com o preço antigo enquanto ele muda: ela espera a mudança e não
// marca, e o aviso com o preço certo ainda sai.
func TestAvisoEsperaOPrecoQueMuda(t *testing.T) {
	ctx := context.Background()
	s := newStore(t).(*Store)
	month := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	wrong, right := cp.Price{Currency: "BRL", CPUHour: 100, TimeZone: "UTC"}, cp.Price{Currency: "BRL", CPUHour: 1, TimeZone: "UTC"}
	b := cp.TeamBudget{TeamID: "t1", Amount: 5}
	err := errors.Join(s.CreateTeam(ctx, cp.Team{ID: "t1", Name: "t1"}), s.SetUsagePrice(ctx, &wrong), storetest.GiveBudget(s, b))
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := s.MarkBudget(ctx, b, wrong, month, 80); err != nil || !ok {
		t.Fatalf("a primeira marca: %v %v", ok, err)
	}
	hold, err := s.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = hold.Rollback(ctx) }()
	if _, err := hold.Exec(ctx, "SELECT 1 FROM team_budgets FOR UPDATE"); err != nil {
		t.Fatal(err)
	}
	var priceErr, markErr error
	var marked bool
	var wg sync.WaitGroup
	wg.Go(func() { priceErr = s.SetUsagePrice(ctx, &right) }) // com o preço travado, para na verba
	waiting(t, s, 1)
	wg.Go(func() { marked, markErr = s.MarkBudget(ctx, b, wrong, month, 100) })
	waiting(t, s, 2)
	if err := hold.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	if priceErr != nil || markErr != nil || marked {
		t.Errorf("preço: %v; marca do preço errado: %v %v", priceErr, marked, markErr)
	}
	if ok, err := s.MarkBudget(ctx, b, right, month, 80); err != nil || !ok {
		t.Errorf("com o preço certo: %v %v", ok, err)
	}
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
	_, teamsErr := s.TeamsTime(ctx, time.Now(), time.Now())
	_, sandboxErr := s.SandboxTime(ctx, "x")
	_, priceErr := s.UsagePrice(ctx)
	_, budgetsErr := s.TeamBudgets(ctx)
	_, markErr := s.MarkBudget(ctx, cp.TeamBudget{}, cp.Price{}, time.Now(), 80)
	for name, err := range map[string]error{
		"TeamsTime": teamsErr, "SandboxTime": sandboxErr, "UsagePrice": priceErr, "TeamBudgets": budgetsErr, "MarkBudget": markErr,
		"SetUsagePrice": s.SetUsagePrice(ctx, &cp.Price{}), "SetTeamBudget": storetest.GiveBudget(s, cp.TeamBudget{TeamID: "t1", Amount: 1}),
		"StartUsage": startErr, "Usage": usageErr, "SetSandboxResources": s.SetSandboxResources(ctx, "x", 1, 1), "SetWebEditorResources": s.SetWebEditorResources(ctx, "x", 1, 1),
		"EndRun": s.EndRun(ctx, "x", time.Now()), "BeatUsage": s.BeatUsage(ctx),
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
	// O que a conferência dos orçamentos lê a cada rodada, e o custo de uma sandbox.
	timed := func(name string, op func() error) {
		best := math.Inf(1)
		for range 3 {
			start := time.Now()
			if err := op(); err != nil {
				t.Fatal(err)
			}
			best = min(best, time.Since(start).Seconds())
		}
		t.Logf("%s, %d trechos: %.3f s", name, n, best)
	}
	timed("um mês por time", func() error {
		_, err := s.TeamsTime(ctx, time.Now().AddDate(0, 0, -31), time.Now())
		return err
	})
	timed("uma sandbox", func() error {
		_, err := s.SandboxTime(ctx, "sbx-7")
		return err
	})
	timed("criar o índice por sandbox", func() error {
		_, err := s.pool.Exec(ctx, "DROP INDEX usage_runs_sandbox; CREATE INDEX usage_runs_sandbox ON usage_runs (sandbox_id)")
		return err
	})
}

// A migração não mexe no que existe, e só aceita um preço e verbas que fazem sentido.
func TestMigracaoDoPrecoComBancoPopulado(t *testing.T) {
	ctx := context.Background()
	url := databaseUntil(t, "migrations/0049_quem_acionou_a_tarefa.sql")
	conn := connect(t, url)
	execSQL(t, conn, `
		INSERT INTO teams (id, name, policy) VALUES ('t1', 'Time', '{}');
		INSERT INTO usage_runs (sandbox_id, owner_id, team_id, kind, cpus, memory_mb, started_at, ended_at)
			VALUES ('sbx-1', 'ana', 't1', 'person', 2, 4096, '2026-01-01', '2026-01-02')`)
	const all = "SELECT string_agg(r::text, '|') || (SELECT string_agg(t::text, '|') FROM teams t) FROM usage_runs r"
	var before, after string
	if err := conn.QueryRow(ctx, all).Scan(&before); err != nil {
		t.Fatal(err)
	}
	open(t, url)
	if err := conn.QueryRow(ctx, all).Scan(&after); err != nil || before != after {
		t.Errorf("antes %s, depois %s, %v", before, after, err)
	}
	for name, sql := range map[string]string{
		"moeda vazia":    "INSERT INTO usage_price VALUES (true, '', 1, 1, 'UTC')",
		"moeda comprida": "INSERT INTO usage_price VALUES (true, 'treze letras!', 1, 1, 'UTC')",
		"preço negativo": "INSERT INTO usage_price VALUES (true, 'BRL', -1, 1, 'UTC')",
		"preço zerado":   "INSERT INTO usage_price VALUES (true, 'BRL', 0, 0, 'UTC')",
		"segundo preço":  "INSERT INTO usage_price VALUES (false, 'BRL', 1, 1, 'UTC')",
		"verba zerada":   "INSERT INTO team_budgets (team_id, amount) VALUES ('t1', 0)",
		"verba sem time": "INSERT INTO team_budgets (team_id, amount) VALUES ('t9', 1)",
		"verba sem teto": "INSERT INTO team_budgets (team_id, amount) VALUES ('t1', 1000000000000001)",
		"linha sem nada": "INSERT INTO team_budgets (team_id) VALUES ('t1')",
		"quota zerada":   "INSERT INTO team_budgets (team_id, running) VALUES ('t1', 0)",
		"impedir à toa":  "INSERT INTO team_budgets (team_id, running, block) VALUES ('t1', 1, true)",
	} {
		if _, err := conn.Exec(ctx, sql); err == nil {
			t.Errorf("%s: o banco aceitou", name)
		}
	}
}

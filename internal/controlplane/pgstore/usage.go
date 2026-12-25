package pgstore

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	cp "remote-agents/internal/controlplane"
)

// Este arquivo grava e consulta o uso (cp.UsageStore). Quem muda o estado, o time,
// a origem ou os recursos de uma sandbox chama syncRun na mesma transação: sem
// isso, o trecho aberto fica errado até a plataforma reiniciar.

// syncRun deixa o trecho aberto da sandbox como ela está agora. Repetir não muda
// nada. A sandbox precisa ter sido lida ou mudada nesta transação, com a trava da
// linha dela: é o que impede dois trechos abertos.
func syncRun(ctx context.Context, tx pgx.Tx, sb cp.Sandbox) error {
	want, on := cp.RunOf(sb)
	var id int64
	open := cp.UsageRun{SandboxID: sb.ID}
	// A hora é a de depois da trava, e não a do começo da transação: assim um
	// trecho nunca começa antes do fim do anterior.
	var at time.Time
	err := tx.QueryRow(ctx, `SELECT id, owner_id, team_id, kind, cpus, memory_mb, greatest(started_at, clock_timestamp())
		FROM usage_runs WHERE sandbox_id = $1 AND ended_at IS NULL`, sb.ID).
		Scan(&id, &open.OwnerID, &open.TeamID, &open.Kind, &open.CPUs, &open.MemoryMB, &at)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		if !on {
			return nil
		}
		return openRun(ctx, tx, want, nil)
	case err != nil:
		return err
	case !on:
		return endRun(ctx, tx, id, at)
	}
	fixed := open.Amend(want)
	if fixed != open {
		if _, err := tx.Exec(ctx, "UPDATE usage_runs SET kind = $2, cpus = $3, memory_mb = $4 WHERE id = $1", id, fixed.Kind, fixed.CPUs, fixed.MemoryMB); err != nil {
			return err
		}
	}
	if fixed.Same(want) {
		return nil
	}
	if err := endRun(ctx, tx, id, at); err != nil {
		return err
	}
	return openRun(ctx, tx, want, &at)
}

// openRun abre um trecho; at nil é agora.
func openRun(ctx context.Context, tx pgx.Tx, r cp.UsageRun, at *time.Time) error {
	_, err := tx.Exec(ctx, `INSERT INTO usage_runs (sandbox_id, owner_id, team_id, kind, cpus, memory_mb, started_at)
		VALUES ($1, $2, $3, $4, $5, $6, coalesce($7, clock_timestamp()))`, r.SandboxID, r.OwnerID, r.TeamID, r.Kind, r.CPUs, r.MemoryMB, at)
	return err
}

func endRun(ctx context.Context, tx pgx.Tx, id int64, at time.Time) error {
	_, err := tx.Exec(ctx, "UPDATE usage_runs SET ended_at = $2 WHERE id = $1", id, at)
	return err
}

// syncRuns é syncRun para várias, travadas em ordem.
func syncRuns(ctx context.Context, tx pgx.Tx, ids []string) error {
	rows, err := tx.Query(ctx, "SELECT "+sandboxCols+" FROM sandboxes WHERE id = ANY($1) ORDER BY id FOR NO KEY UPDATE", ids)
	if err != nil {
		return err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (cp.Sandbox, error) { return scanSandbox(row) })
	if err != nil {
		return err
	}
	for _, sb := range list {
		if err := syncRun(ctx, tx, sb); err != nil {
			return err
		}
	}
	return nil
}

// syncTeamRuns acerta as sandboxes ligadas que saíram do time, de uma pessoa ou
// (userID vazio) de todas. Quem as tira é a chave estrangeira, sem passar por
// aqui: o trecho aberto é que ainda diz o time de antes.
func syncTeamRuns(ctx context.Context, tx pgx.Tx, teamID, userID string) error {
	rows, err := tx.Query(ctx, "SELECT sandbox_id FROM usage_runs WHERE ended_at IS NULL AND team_id = $1 AND ($2 = '' OR owner_id = $2)", teamID, userID)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	return syncRuns(ctx, tx, ids)
}

// dropUsage termina o que ainda contava da sandbox que acabou de ser apagada. A
// tarefa que rodava nela está parada, como na lista de tarefas.
func dropUsage(ctx context.Context, tx pgx.Tx, sandboxID string) error {
	if err := syncRun(ctx, tx, cp.Sandbox{ID: sandboxID}); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `UPDATE usage_tasks SET state = 'stopped'
		WHERE state = 'running' AND task_id IN (SELECT id FROM tasks WHERE sandbox_id = $1)`, sandboxID)
	return err
}

// countSession conta a sessão que abriu, no time que a sandbox tem agora.
func countSession(ctx context.Context, tx pgx.Tx, m cp.SessionMark) error {
	_, err := tx.Exec(ctx, `INSERT INTO usage_sessions (sandbox_id, owner_id, team_id, agent, mode)
		SELECT id, owner_id::text, coalesce(team_id, ''), $2, $3 FROM sandboxes WHERE id = $1`, m.SandboxID, m.Agent, m.Mode)
	return err
}

// countTask conta a tarefa que acabou de ser criada, no time do gatilho.
func countTask(ctx context.Context, tx pgx.Tx, id string) error {
	_, err := tx.Exec(ctx, `INSERT INTO usage_tasks (task_id, owner_id, team_id, state, created_at)
		SELECT k.id, k.owner_id::text, coalesce(t.team_id, ''), k.state, k.created_at FROM tasks k JOIN triggers t ON t.id = k.trigger_id WHERE k.id = $1`, id)
	return err
}

// setTaskUsage guarda o estado da tarefa. A que é de antes de o uso ser medido não
// está na tabela, e isso não é erro.
func setTaskUsage(ctx context.Context, tx pgx.Tx, id, state string) error {
	_, err := tx.Exec(ctx, "UPDATE usage_tasks SET state = $2 WHERE task_id = $1", id, state)
	return err
}

// stopTasks dá por paradas as tarefas não concluídas do gatilho que vai ser
// apagado: elas somem com ele. A trava evita que uma nova apareça no meio.
func stopTasks(ctx context.Context, tx pgx.Tx, triggerID string) error {
	if _, err := tx.Exec(ctx, "SELECT 1 FROM triggers WHERE id = $1 FOR UPDATE", triggerID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "SELECT 1 FROM tasks WHERE trigger_id = $1 ORDER BY id FOR UPDATE", triggerID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `UPDATE usage_tasks SET state = 'stopped'
		WHERE state NOT IN ('done', 'failed', 'canceled', 'stopped') AND task_id IN (SELECT id FROM tasks WHERE trigger_id = $1)`, triggerID)
	return err
}

// SetSandboxResources guarda o que a sandbox reserva.
func (s *Store) SetSandboxResources(ctx context.Context, id string, cpus, memoryMB int) error {
	return s.setResources(ctx, "cpus = $2, memory_mb = $3", id, cpus, memoryMB)
}

// SetWebEditorResources guarda o que o editor no navegador da sandbox reserva.
func (s *Store) SetWebEditorResources(ctx context.Context, id string, cpus, memoryMB int) error {
	return s.setResources(ctx, "web_editor_cpus = $2, web_editor_memory_mb = $3", id, cpus, memoryMB)
}

func (s *Store) setResources(ctx context.Context, set, id string, cpus, memoryMB int) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		sb, err := scanSandbox(tx.QueryRow(ctx, "UPDATE sandboxes SET "+set+" WHERE id = $1 RETURNING "+sandboxCols, id, cpus, memoryMB))
		if err != nil {
			return err
		}
		return syncRun(ctx, tx, sb)
	})
}

// StartUsage repara o uso quando a plataforma sobe.
func (s *Store) StartUsage(ctx context.Context) (last time.Time, err error) {
	err = s.inTx(ctx, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, "SELECT beat_at FROM usage_clock FOR UPDATE").Scan(&last); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE usage_runs r SET ended_at = greatest(started_at, $1) WHERE ended_at IS NULL
			AND NOT EXISTS (SELECT 1 FROM sandboxes s WHERE s.id = r.sandbox_id AND s.state = 'running')`, last); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE sandboxes SET web_editor_cpus = 0, web_editor_memory_mb = 0 WHERE web_editor_cpus <> 0 OR web_editor_memory_mb <> 0"); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, "SELECT id FROM sandboxes WHERE state = 'running'")
		if err != nil {
			return err
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		if err := syncRuns(ctx, tx, ids); err != nil {
			return err
		}
		// Sem a tarefa, a que não tinha terminado parou; com ela, vale o que a lista mostra.
		if _, err := tx.Exec(ctx, `UPDATE usage_tasks u SET state = n.state FROM (
				SELECT u.task_id, CASE
					WHEN k.id IS NULL AND u.state NOT IN ('done', 'failed', 'canceled') THEN 'stopped'
					WHEN k.id IS NULL THEN u.state
					WHEN k.state = 'running' AND NOT EXISTS (SELECT 1 FROM sandboxes s WHERE s.id = k.sandbox_id) THEN 'stopped'
					ELSE k.state END AS state
				FROM usage_tasks u LEFT JOIN tasks k ON k.id = u.task_id) n
			WHERE n.task_id = u.task_id AND n.state <> u.state`); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "UPDATE usage_clock SET beat_at = now()")
		return err
	})
	return last, err
}

// EndRun termina em at o trecho aberto da sandbox.
func (s *Store) EndRun(ctx context.Context, sandboxID string, at time.Time) error {
	_, err := s.pool.Exec(ctx, "UPDATE usage_runs SET ended_at = greatest(started_at, $2) WHERE sandbox_id = $1 AND ended_at IS NULL", sandboxID, at)
	return err
}

// BeatUsage registra que a plataforma está no ar.
func (s *Store) BeatUsage(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, "UPDATE usage_clock SET beat_at = now()")
	return err
}

// Usage soma o uso do período. Tudo é lido da mesma fotografia do banco: os
// totais, os dias e os times fecham entre si.
func (s *Store) Usage(ctx context.Context, q cp.UsageQuery) (cp.UsageReport, error) {
	out := cp.NewUsageReport(len(q.Edges) - 1)
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, "SELECT since FROM usage_clock").Scan(&out.Since); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, "SELECT id, name FROM teams")
		if err != nil {
			return err
		}
		teams := []string{}
		var id, name string
		if _, err := pgx.ForEachRow(rows, []any{&id, &name}, func() error {
			teams, out.Names[id] = append(teams, id), name
			return nil
		}); err != nil {
			return err
		}
		// $1 os times que existem, $2 e $3 o período, $4 quem.
		where, who := "$4 = ''", ""
		switch {
		case q.OwnerID != "":
			where, who = "owner_id = $4", q.OwnerID
		case q.TeamID != "":
			where, who = "team_id = $4", q.TeamID
		}
		args := []any{teams, q.Edges[0], q.Edges[len(q.Edges)-1], who}
		for _, read := range []func(context.Context, pgx.Tx, string, []any, []time.Time, *cp.UsageReport) error{readTime, readPeople, readSessions, readTasks} {
			if err := read(ctx, tx, where, args, q.Edges, &out); err != nil {
				return err
			}
		}
		return nil
	})
	return out, err
}

const (
	// usageTeam junta num grupo só os times que não existem mais.
	usageTeam = "CASE WHEN team_id = '' OR team_id = ANY($1::text[]) THEN team_id ELSE '" + cp.UsageDeletedTeams + "' END"
	// usageRunsIn são os trechos que cruzam o período. O aberto vai até agora.
	usageRunsIn = "started_at < $3::timestamptz AND (ended_at > $2::timestamptz OR ended_at IS NULL AND $2::timestamptz < now())"
)

// readTime recorta cada trecho nos dias que ele toca.
func readTime(ctx context.Context, tx pgx.Tx, where string, args []any, edges []time.Time, out *cp.UsageReport) error {
	rows, err := tx.Query(ctx, `SELECT `+usageTeam+`, kind, day, sum(secs), sum(secs * cpus), sum(secs * memory_mb), bool_or(cpus = 0 AND memory_mb = 0)
		FROM usage_runs
		CROSS JOIN LATERAL (SELECT least(coalesce(ended_at, now()), $3::timestamptz) AS until) u
		CROSS JOIN LATERAL generate_series(
			width_bucket(greatest(started_at, $2::timestamptz), $5::timestamptz[]),
			least(width_bucket(until, $5::timestamptz[]), cardinality($5::timestamptz[]) - 1)) AS day
		CROSS JOIN LATERAL (SELECT greatest(0, date_part('epoch',
			least(until, ($5::timestamptz[])[day + 1]) - greatest(started_at, ($5::timestamptz[])[day]))) AS secs) c
		WHERE `+usageRunsIn+` AND `+where+` GROUP BY 1, 2, 3`, append(args[:len(args):len(args)], edges)...)
	if err != nil {
		return err
	}
	var team string
	var kind cp.UsageKind
	var day int
	var t cp.UsageTime
	var unknown bool
	_, err = pgx.ForEachRow(rows, []any{&team, &kind, &day, &t.Seconds, &t.CPUSeconds, &t.MemoryMBSeconds, &unknown}, func() error {
		out.AddTime(team, kind, day-1, t)
		out.UnknownResources = out.UnknownResources || unknown
		return nil
	})
	return err
}

// TeamsTime soma o tempo de cada time entre from e to.
func (s *Store) TeamsTime(ctx context.Context, from, to time.Time) (map[string]cp.UsageTime, error) {
	rows, err := s.pool.Query(ctx, `SELECT team_id, sum(secs), sum(secs * cpus), sum(secs * memory_mb), bool_or(secs > 0 AND cpus = 0 AND memory_mb = 0)
		FROM usage_runs CROSS JOIN LATERAL (SELECT greatest(0, date_part('epoch',
			least(coalesce(ended_at, now()), $2::timestamptz) - greatest(started_at, $1::timestamptz))) AS secs) c
		WHERE started_at < $2 AND (ended_at > $1 OR ended_at IS NULL) GROUP BY team_id`, from, to)
	if err != nil {
		return nil, err
	}
	out := map[string]cp.UsageTime{}
	var team string
	var t cp.UsageTime
	_, err = pgx.ForEachRow(rows, []any{&team, &t.Seconds, &t.CPUSeconds, &t.MemoryMBSeconds, &t.Unknown}, func() error {
		out[team] = t
		return nil
	})
	return out, err
}

// SandboxTime soma todo o tempo guardado da sandbox.
func (s *Store) SandboxTime(ctx context.Context, sandboxID string) (t cp.UsageTime, err error) {
	err = s.pool.QueryRow(ctx, `SELECT coalesce(sum(secs), 0), coalesce(sum(secs * cpus), 0), coalesce(sum(secs * memory_mb), 0),
			coalesce(bool_or(secs > 0 AND cpus = 0 AND memory_mb = 0), false)
		FROM usage_runs CROSS JOIN LATERAL (SELECT greatest(0, date_part('epoch', coalesce(ended_at, now()) - started_at)) AS secs) c
		WHERE sandbox_id = $1`, sandboxID).Scan(&t.Seconds, &t.CPUSeconds, &t.MemoryMBSeconds, &t.Unknown)
	return t, err
}

// readPeople conta cada pessoa uma vez por time e uma vez no total.
func readPeople(ctx context.Context, tx pgx.Tx, where string, args []any, _ []time.Time, out *cp.UsageReport) error {
	rows, err := tx.Query(ctx, `SELECT coalesce(team, ''), grouping(team) = 1, count(DISTINCT owner_id) FROM (
			SELECT `+usageTeam+` AS team, owner_id FROM usage_runs WHERE kind = 'person' AND `+usageRunsIn+` AND `+where+`
			UNION
			SELECT `+usageTeam+`, owner_id FROM usage_sessions WHERE mode = 'assisted' AND opened_at >= $2 AND opened_at < $3 AND `+where+`
		) p GROUP BY GROUPING SETS ((team), ())`, args...)
	if err != nil {
		return err
	}
	var team string
	var all bool
	var n int
	_, err = pgx.ForEachRow(rows, []any{&team, &all, &n}, func() error {
		if all {
			out.Total.ActivePeople = n
		} else {
			out.Team(team).ActivePeople = n
		}
		return nil
	})
	return err
}

func readSessions(ctx context.Context, tx pgx.Tx, where string, args []any, _ []time.Time, out *cp.UsageReport) error {
	rows, err := tx.Query(ctx, `SELECT `+usageTeam+`, agent, mode, count(*) FROM usage_sessions
		WHERE opened_at >= $2 AND opened_at < $3 AND `+where+` GROUP BY 1, 2, 3`, args...)
	if err != nil {
		return err
	}
	var team string
	var g cp.SessionGroup
	var n int
	_, err = pgx.ForEachRow(rows, []any{&team, &g.Agent, &g.Mode, &n}, func() error {
		out.AddSessions(team, g, n)
		return nil
	})
	return err
}

func readTasks(ctx context.Context, tx pgx.Tx, where string, args []any, _ []time.Time, out *cp.UsageReport) error {
	rows, err := tx.Query(ctx, `SELECT `+usageTeam+`, state, count(*) FROM usage_tasks
		WHERE created_at >= $2 AND created_at < $3 AND `+where+` GROUP BY 1, 2`, args...)
	if err != nil {
		return err
	}
	var team, state string
	var n int
	_, err = pgx.ForEachRow(rows, []any{&team, &state, &n}, func() error {
		out.AddTasks(team, state, n)
		return nil
	})
	return err
}

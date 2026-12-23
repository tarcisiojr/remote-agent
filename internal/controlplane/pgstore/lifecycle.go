package pgstore

import (
	"cmp"
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	cp "remote-agents/internal/controlplane"
)

// checkQuota confere, com a pessoa travada, se cabe mais uma.
func checkQuota(ctx context.Context, tx pgx.Tx, ownerID string, quota cp.Quota) error {
	var owned, on, warm int
	err := tx.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE up AND pool = ''), count(*) FILTER (WHERE up AND pool <> '')
		FROM (SELECT pool, state IN ('provisioning', 'running', 'resuming') AS up FROM sandboxes WHERE owner_id::text = $1) mine`, ownerID).Scan(&owned, &on, &warm)
	if err != nil {
		return err
	}
	return quota.Check(owned, on, warm)
}

// checkTeamQuota confere se cabe mais uma no time, com a linha da quota travada: quem
// liga outra no mesmo time espera. A pessoa é sempre travada antes. Sem quota, nada é
// travado.
func checkTeamQuota(ctx context.Context, tx pgx.Tx, teamID string, quota cp.Quota) error {
	if teamID == "" {
		return nil
	}
	var limit, on, warm int
	var name string
	err := tx.QueryRow(ctx, `SELECT b.running, t.name FROM team_budgets b JOIN teams t ON t.id = b.team_id
		WHERE b.team_id = $1 AND b.running IS NOT NULL FOR NO KEY UPDATE OF b`, teamID).Scan(&limit, &name)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	err = tx.QueryRow(ctx, `SELECT count(*) FILTER (WHERE pool = ''), count(*) FILTER (WHERE pool <> '')
		FROM sandboxes WHERE team_id = $1 AND state IN ('provisioning', 'running', 'resuming')`, teamID).Scan(&on, &warm)
	if err != nil {
		return err
	}
	return quota.CheckTeam(name, limit, on, warm)
}

// checkTurnOn confere a pessoa e o time de uma sandbox que já existe.
func checkTurnOn(ctx context.Context, tx pgx.Tx, ownerID, teamID string, running int) error {
	if running > 0 {
		if err := lockOwner(ctx, tx, ownerID); err != nil {
			return err
		}
		if err := checkQuota(ctx, tx, ownerID, cp.Quota{Running: running}); err != nil {
			return err
		}
	}
	return checkTeamQuota(ctx, tx, teamID, cp.Quota{})
}

func (s *Store) ResumeSandbox(ctx context.Context, id string, from cp.SandboxState, running int) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		var owner, team string
		if err := tx.QueryRow(ctx, "SELECT owner_id::text, coalesce(team_id, '') FROM sandboxes WHERE id = $1", id).Scan(&owner, &team); err != nil {
			return mapErr(err)
		}
		if err := checkTurnOn(ctx, tx, owner, team, running); err != nil {
			return err
		}
		var lastError string
		if err := tx.QueryRow(ctx, "SELECT last_error FROM sandboxes WHERE id = $1 FOR UPDATE", id).Scan(&lastError); err != nil {
			return mapErr(err)
		}
		return s.changeState(ctx, tx, id, from, cp.StateResuming, "", lastError)
	})
}

// changeState muda o estado, com os eventos, e o que só vale enquanto a sandbox
// está suspensa ou ligada.
func (s *Store) changeState(ctx context.Context, tx pgx.Tx, id string, from, to cp.SandboxState, providerRef, lastError string) error {
	after, err := scanSandbox(tx.QueryRow(ctx, `
		UPDATE sandboxes SET state = $2, last_error = $4, updated_at = now(),
		       provider_ref = CASE WHEN $3 = '' THEN provider_ref ELSE $3 END,
		       suspended_at = CASE $2 WHEN 'suspended' THEN now() WHEN 'resuming' THEN NULL ELSE suspended_at END,
		       keep_on_until = CASE WHEN $2 = 'suspending' THEN NULL ELSE keep_on_until END,
		       keep_on_since = CASE WHEN $2 = 'suspending' THEN NULL ELSE keep_on_since END,
		       work = CASE $2 WHEN 'suspending' THEN 'unknown' WHEN 'resuming' THEN '' ELSE work END,
		       agreed_keep = CASE WHEN $2 IN ('suspending', 'resuming') THEN 0 ELSE agreed_keep END,
		       delete_at = CASE WHEN $2 = 'resuming' THEN NULL ELSE delete_at END,
		       notice_at = CASE WHEN $2 = 'resuming' THEN NULL ELSE notice_at END,
		       notice_sent = $2 <> 'resuming' AND notice_sent
		WHERE id = $1 AND state = $5 RETURNING `+sandboxCols, id, string(to), providerRef, lastError, string(from)))
	if errors.Is(err, cp.ErrNotFound) {
		if err := sandboxExists(ctx, tx, id); err != nil {
			return err
		}
		return cp.StaleStateError(from)
	}
	if err != nil {
		return err
	}
	if err := syncRun(ctx, tx, after); err != nil {
		return err
	}
	before := after
	before.State = from
	return s.emit(ctx, tx, cp.SandboxFacts(&before, &after))
}

func sandboxExists(ctx context.Context, tx pgx.Tx, id string) error {
	var exists bool
	return mapErr(tx.QueryRow(ctx, "SELECT true FROM sandboxes WHERE id = $1", id).Scan(&exists))
}

func (s *Store) PinSandbox(ctx context.Context, id string, pinned bool, limit int) error {
	if !pinned {
		return s.changeOne(ctx, "UPDATE sandboxes SET pinned = false, agreed_keep = 0 WHERE id = $1", id)
	}
	return s.inTx(ctx, func(tx pgx.Tx) error {
		var owner string
		if err := tx.QueryRow(ctx, "SELECT owner_id::text FROM sandboxes WHERE id = $1", id).Scan(&owner); err != nil {
			return mapErr(err)
		}
		if err := lockOwner(ctx, tx, owner); err != nil {
			return err
		}
		var others int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM sandboxes WHERE owner_id::text = $1 AND pinned AND id <> $2", owner, id).Scan(&others); err != nil {
			return err
		}
		if others >= limit {
			return cp.PinLimitError(limit)
		}
		// A que já está sendo apagada não tem mais volta.
		tag, err := tx.Exec(ctx, "UPDATE sandboxes SET pinned = true, agreed_keep = 0, delete_at = NULL, notice_at = NULL, notice_sent = false WHERE id = $1 AND state <> 'deleting'", id)
		if err != nil {
			return err
		}
		return s.changedFrom(ctx, tx, tag.RowsAffected(), "sandboxes", id)
	})
}

func (s *Store) SetSandboxKeepOn(ctx context.Context, id string, since time.Time, until *time.Time) error {
	return s.changeOne(ctx, "UPDATE sandboxes SET keep_on_since = $2, keep_on_until = $3 WHERE id = $1", id, since, until)
}

func (s *Store) SetSandboxSize(ctx context.Context, id, size string) error {
	return s.changeOne(ctx, "UPDATE sandboxes SET size = $2 WHERE id = $1", id, size)
}

func (s *Store) SetSandboxDocker(ctx context.Context, id string, docker bool) error {
	return s.changeOne(ctx, "UPDATE sandboxes SET docker = $2 WHERE id = $1", id, docker)
}

// SetSandboxBrowser guarda se o ambiente dela tem o navegador.
func (s *Store) SetSandboxBrowser(ctx context.Context, id string, browser bool) error {
	return s.changeOne(ctx, "UPDATE sandboxes SET browser = $2 WHERE id = $1", id, browser)
}

func (s *Store) SetSandboxWork(ctx context.Context, id string, work cp.WorkState) error {
	return s.changeOne(ctx, "UPDATE sandboxes SET work = $2 WHERE id = $1", id, string(work))
}

func (s *Store) SetSandboxAgreedKeep(ctx context.Context, id string, from, to int64) error {
	return s.changeOne(ctx, "UPDATE sandboxes SET agreed_keep = CASE WHEN agreed_keep = $2 AND NOT pinned THEN $3 ELSE agreed_keep END WHERE id = $1", id, from, to)
}

func (s *Store) SetSandboxRetention(ctx context.Context, id string, r cp.Retention) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		before, err := scanSandbox(tx.QueryRow(ctx, "SELECT "+sandboxCols+" FROM sandboxes WHERE id = $1 FOR UPDATE", id))
		if err != nil {
			return err
		}
		if before.State != cp.StateSuspended {
			return cp.ErrConflict
		}
		after, err := scanSandbox(tx.QueryRow(ctx, "UPDATE sandboxes SET delete_at = $2, notice_at = $3, notice_sent = $4 WHERE id = $1 RETURNING "+sandboxCols,
			id, r.DeleteAt, r.NoticeAt, r.NoticeSent))
		if err != nil {
			return err
		}
		return s.emit(ctx, tx, cp.ExpiringFacts(before.Retention, after))
	})
}

func (s *Store) ExpireSandbox(ctx context.Context, id string, seen cp.Expiry) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE sandboxes SET state = 'deleting', last_error = '', updated_at = now()
			WHERE id = $1 AND state = 'suspended' AND suspended_at IS NOT DISTINCT FROM $2 AND delete_at IS NOT DISTINCT FROM $3
			AND ($4 OR NOT pinned)`, id, seen.SuspendedAt, seen.DeleteAt, seen.PinnedToo)
		if err != nil {
			return err
		}
		return s.changedFrom(ctx, tx, tag.RowsAffected(), "sandboxes", id)
	})
}

func (s *Store) YieldReserve(ctx context.Context, id, pool string, from, to cp.SandboxState) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		var now string
		if err := tx.QueryRow(ctx, "SELECT pool FROM sandboxes WHERE id = $1 FOR UPDATE", id).Scan(&now); err != nil {
			return mapErr(err)
		}
		if now == "" || now != pool {
			return cp.ErrConflict
		}
		return s.changeState(ctx, tx, id, from, to, "", "")
	})
}

func (s *Store) WaitTask(ctx context.Context, id string, w cp.Wait) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		// Quem tenta e não acha vaga volta à fila: é a mesma espera, e um evento só.
		var queued bool
		if err := tx.QueryRow(ctx, "SELECT waiting_since IS NOT NULL FROM tasks WHERE id = $1 FOR UPDATE", id).Scan(&queued); err != nil {
			return mapErr(err)
		}
		t, err := scanTask(tx.QueryRow(ctx, `UPDATE tasks SET state = 'waiting', detail = $3, updated_at = now(), waiting_since = coalesce(waiting_since, now()),
			wait_reason = $4, asked_at = coalesce(asked_at, now()),
			asked_how = CASE WHEN $5 AND waiting_since IS NULL THEN '`+cp.AskedToGoOn+`' ELSE asked_how END,
			pending = CASE WHEN pending = '' OR $2 = '' THEN pending || $2 ELSE pending || E'\n\n' || $2 END WHERE id = $1 RETURNING `+taskCols, id, w.Pending, w.Detail, cmp.Or(w.Reason, cp.ReasonLimit), w.GoesOn))
		if err == nil {
			err = setTaskUsage(ctx, tx, id, t.State)
		}
		if err != nil || queued {
			return err
		}
		return s.emit(ctx, tx, cp.SlotFacts(t, w.Reason))
	})
}

// MarkBudgetTold registra o mês contado, se ele ainda não foi.
func (s *Store) MarkBudgetTold(ctx context.Context, id string, month time.Time) (bool, error) {
	tag, err := s.pool.Exec(ctx, "UPDATE tasks SET budget_told = $2 WHERE id = $1 AND state = 'waiting' AND (budget_told IS NULL OR budget_told < $2)", id, month)
	return tag.RowsAffected() == 1, err
}

// SetWaitingDetail troca o que a tarefa espera, se ela ainda espera.
func (s *Store) SetWaitingDetail(ctx context.Context, id, from string, to cp.Wait) (bool, error) {
	tag, err := s.pool.Exec(ctx, "UPDATE tasks SET detail = $3, wait_reason = $4, updated_at = now() WHERE id = $1 AND state = 'waiting' AND detail = $2", id, from, to.Detail, to.Reason)
	return tag.RowsAffected() == 1, err
}

// AddPending guarda mais um texto para a tarefa, se ela ainda espera.
func (s *Store) AddPending(ctx context.Context, id, text string) (bool, error) {
	tag, err := s.pool.Exec(ctx, `UPDATE tasks SET pending = CASE WHEN pending = '' THEN $2 ELSE pending || E'\n\n' || $2 END,
		restored = false, updated_at = now() WHERE id = $1 AND state = 'waiting'`, id, text)
	return tag.RowsAffected() == 1, err
}

// ConfirmWaiting deixa começar a que voltou de um backup.
func (s *Store) ConfirmWaiting(ctx context.Context, id string) (bool, error) {
	tag, err := s.pool.Exec(ctx, "UPDATE tasks SET restored = false, updated_at = now() WHERE id = $1 AND state = 'waiting' AND restored", id)
	return tag.RowsAffected() == 1, err
}

// CancelWaiting tira a tarefa da fila sem começar.
func (s *Store) CancelWaiting(ctx context.Context, id, detail string) (t cp.Task, err error) {
	err = s.inTx(ctx, func(tx pgx.Tx) error {
		t, err = scanTask(tx.QueryRow(ctx, `UPDATE tasks SET state = 'canceled', detail = $2, updated_at = now(), pending = '',
			waiting_since = NULL, budget_told = NULL, restored = false WHERE id = $1 AND state = 'waiting' RETURNING `+taskCols, id, detail))
		if err != nil {
			return err
		}
		if err := setTaskUsage(ctx, tx, id, t.State); err != nil {
			return err
		}
		return s.emit(ctx, tx, cp.TaskFacts(cp.TaskWaiting, t))
	})
	return t, err
}

func (s *Store) WaitingTasks(ctx context.Context) ([]cp.Task, error) {
	return s.collectTasks(ctx, "SELECT "+taskCols+" FROM tasks WHERE state = 'waiting' ORDER BY waiting_since, id")
}

func (s *Store) StartWaiting(ctx context.Context, id string) (t cp.Task, err error) {
	err = s.inTx(ctx, func(tx pgx.Tx) error {
		t, err = scanTask(tx.QueryRow(ctx, "UPDATE tasks SET state = 'starting', detail = '', updated_at = now() WHERE id = $1 AND state = 'waiting' RETURNING "+taskCols, id))
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE triggers SET turn_at = clock_timestamp() WHERE id = $1", t.TriggerID); err != nil {
			return err
		}
		return setTaskUsage(ctx, tx, id, t.State)
	})
	return t, err
}

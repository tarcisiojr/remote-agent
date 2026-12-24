package pgstore

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"remote-agents/internal/agenttoken"
	"remote-agents/internal/standby"
)

// cutTable guarda os acessos cortados, para o Relay que assume também os recusar.
const cutTable = `
CREATE TABLE IF NOT EXISTS relay_cuts (
	sandbox_id text PRIMARY KEY,
	before timestamptz NOT NULL,
	at timestamptz NOT NULL DEFAULT now())`

// cutLife é por quanto tempo um corte importa: depois disso, os tokens daquela época já
// venceram.
const cutLife = agenttoken.MaxAccessTTL + 2*agenttoken.Leeway

// RelayTurns é o registro da vez do Relay, que chega a ele pelo control plane (ADR 0062). As
// conexões são só dele: um Relay insistente não atrasa a renovação do control plane.
type RelayTurns struct{ *Turns }

// OpenRelayTurns abre o registro da vez do Relay e o cria se faltar.
func OpenRelayTurns(ctx context.Context, url string, ttl time.Duration, log *slog.Logger) (*RelayTurns, error) {
	t, err := openTurnsOf(ctx, url, ttl, log, true)
	if err != nil {
		return nil, err
	}
	return &RelayTurns{t}, nil
}

// Current é a vez como está e quantas reservas podem assumir.
func (t *RelayTurns) Current(ctx context.Context) (turn standby.Turn, reserves int, err error) {
	err = t.pool.QueryRow(ctx, `SELECT epoch, beat, holder, since, released,
			(SELECT count(*) FROM relay_reserves WHERE id <> holder AND seen_at > now() - make_interval(secs => $1))
		FROM relay_turn`, t.present()).Scan(&turn.Epoch, &turn.Beat, &turn.Holder, &turn.Since, &turn.Released, &reserves)
	return turn, reserves, err
}

// Cut registra que os tokens da sandbox emitidos até before não valem mais.
func (t *RelayTurns) Cut(ctx context.Context, sandboxID string, before time.Time) error {
	return pgx.BeginFunc(ctx, t.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "DELETE FROM relay_cuts WHERE at < now() - make_interval(secs => $1)", cutLife.Seconds()); err != nil {
			return err
		}
		before = before.Truncate(time.Millisecond) // como o Relay o recebe
		_, err := tx.Exec(ctx, `INSERT INTO relay_cuts (sandbox_id, before) VALUES ($1, $2)
			ON CONFLICT (sandbox_id) DO UPDATE SET before = greatest(relay_cuts.before, excluded.before), at = now()`, sandboxID, before)
		return err
	})
}

// Cuts são os cortes que ainda importam, ou só os do último prazo da vez: quem a renova já
// recebeu os outros.
func (t *RelayTurns) Cuts(ctx context.Context, recent bool) (map[string]time.Time, error) {
	since := cutLife
	if recent {
		since = t.ttl
	}
	rows, err := t.pool.Query(ctx, "SELECT sandbox_id, before FROM relay_cuts WHERE at > now() - make_interval(secs => $1)", since.Seconds())
	if err != nil {
		return nil, err
	}
	out := map[string]time.Time{}
	var id string
	var before time.Time
	_, err = pgx.ForEachRow(rows, []any{&id, &before}, func() error { out[id] = before; return nil })
	return out, err
}

// leaveRelayTurn registra que ninguém disputa a vez do Relay: a opção foi desligada.
func leaveRelayTurn(ctx context.Context, pool *pgxpool.Pool) error {
	var exists bool
	if err := pool.QueryRow(ctx, "SELECT to_regclass('relay_turn') IS NOT NULL").Scan(&exists); err != nil || !exists {
		return err
	}
	_, err := pool.Exec(ctx, "UPDATE relay_turn SET epoch = epoch + 1, beat = beat + 1, holder = '', since = now(), released = false")
	return err
}

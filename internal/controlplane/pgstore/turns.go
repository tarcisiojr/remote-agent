package pgstore

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"remote-agents/internal/standby"
)

// Este arquivo guarda de quem é a vez entre as réplicas do control plane (ADR 0058) e
// impede que uma réplica fora dela grave no banco.
//
// A vez do Relay (ADR 0062) fica ao lado, em tabelas próprias: ver relayturns.go.
//
// As tabelas não são uma migração: só a ativa migra, e a eleição vem antes. Elas só existem
// onde a reserva já foi ligada.

const (
	// turnLock é a classe das travas consultivas das conexões da ativa; o objeto é o número
	// da vez.
	turnLock = 7_266_101
	// turnSetupLock serializa a criação das tabelas.
	turnSetupLock = 7_266_102

	// Os nomes das conexões das réplicas que disputam a vez. As de uma versão que não a
	// conhece ficam com o nome que CP_DATABASE_URL der, em geral nenhum.
	turnsApp  = "remote-agents-turns"
	activeApp = "remote-agents-active"
	besideApp = "remote-agents-command"
)

const turnTables = `
CREATE TABLE IF NOT EXISTS platform_turn (
	single boolean PRIMARY KEY DEFAULT true CHECK (single),
	epoch integer NOT NULL DEFAULT 0,
	beat bigint NOT NULL DEFAULT 0,
	holder text NOT NULL DEFAULT '',
	since timestamptz NOT NULL DEFAULT now(),
	renewed_at timestamptz NOT NULL DEFAULT now(),
	released boolean NOT NULL DEFAULT false,
	-- Quem estava no ar não conhecia a vez: antes de tomá-la, confere-se se ele parou.
	unaware boolean NOT NULL DEFAULT true);
CREATE TABLE IF NOT EXISTS platform_reserves (
	id text PRIMARY KEY,
	started_at timestamptz NOT NULL DEFAULT now(),
	ready boolean NOT NULL,
	seen_at timestamptz NOT NULL DEFAULT now());
INSERT INTO platform_turn DEFAULT VALUES ON CONFLICT DO NOTHING`

// fenceWarn é depois de quanto tempo uma barreira que não se confirma vai para os registros,
// e fenceRepeat, de quanto em quanto tempo volta a eles.
const (
	fenceWarn   = 3 * time.Second
	fenceRepeat = 30 * time.Second
)

// Turns é o registro da vez. Implementa standby.Ledger, com conexões próprias: a barreira
// que encerra as da ativa não as alcança.
type Turns struct {
	pool *pgxpool.Pool
	// relay diz que a vez é a do Relay, e não a de quem usa este banco.
	relay bool
	// legacy é o nome das conexões de quem não conhece a vez.
	legacy string
	ttl    time.Duration
	log    *slog.Logger
}

// present é por quantos segundos uma reserva conta depois da última consulta dela. Segue o
// prazo da vez, como o intervalo entre as consultas.
func (t *Turns) present() float64 { return (t.ttl * 2 / 3).Seconds() }

var _ standby.Ledger = (*Turns)(nil)

// OpenTurns abre o registro da vez e o cria se faltar.
func OpenTurns(ctx context.Context, url string, ttl time.Duration, log *slog.Logger) (*Turns, error) {
	return openTurnsOf(ctx, url, ttl, log, false)
}

func openTurnsOf(ctx context.Context, url string, ttl time.Duration, log *slog.Logger, relay bool) (*Turns, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("conectando ao Postgres: %w", err)
	}
	t := &Turns{relay: relay, legacy: cfg.ConnConfig.RuntimeParams["application_name"], ttl: ttl, log: log}
	cfg.ConnConfig.RuntimeParams["application_name"] = turnsApp
	cfg.MaxConns, cfg.MinConns = 2, 0
	if t.pool, err = pgxpool.NewWithConfig(ctx, cfg); err != nil {
		return nil, fmt.Errorf("conectando ao Postgres: %w", err)
	}
	if err := t.setup(ctx); err != nil {
		t.pool.Close()
		return nil, err
	}
	return t, nil
}

// errPooled é um intermediário entre a plataforma e o Postgres.
var errPooled = errors.New("com mais de uma réplica, CP_DATABASE_URL precisa ir direto ao Postgres: " +
	"um intermediário como o PgBouncer troca as conexões entre si, e a trava que impede duas ativas não valeria")

func (t *Turns) setup(ctx context.Context) error {
	return t.pool.AcquireFunc(ctx, func(c *pgxpool.Conn) error {
		var pid uint32
		if err := c.QueryRow(ctx, "SELECT pg_backend_pid()").Scan(&pid); err != nil {
			return fmt.Errorf("conectando ao Postgres: %w", err)
		}
		if pid != c.Conn().PgConn().PID() {
			return errPooled
		}
		return pgx.BeginFunc(ctx, c, func(tx pgx.Tx) error {
			var ready bool
			if err := tx.QueryRow(ctx, t.sql("SELECT to_regclass('platform_turn') IS NOT NULL AND to_regclass('platform_reserves') IS NOT NULL")).Scan(&ready); err != nil || ready {
				return err
			}
			if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", turnSetupLock); err != nil {
				return err
			}
			tables := t.sql(turnTables)
			if t.relay {
				tables += ";" + cutTable
			}
			_, err := tx.Exec(ctx, tables)
			return err
		})
	})
}

// sql é a consulta nas tabelas desta vez.
func (t *Turns) sql(query string) string {
	if t.relay {
		return strings.NewReplacer("platform_turn", "relay_turn", "platform_reserves", "relay_reserves").Replace(query)
	}
	return query
}

// Close libera as conexões.
func (t *Turns) Close() { t.pool.Close() }

// Able diz se esta versão pode assumir o banco como ele está.
func (t *Turns) Able(ctx context.Context) error {
	known, err := embeddedSums()
	if err != nil {
		return err
	}
	return pgx.BeginTxFunc(ctx, t.pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var migrated bool
		if err := tx.QueryRow(ctx, "SELECT to_regclass('schema_migrations') IS NOT NULL").Scan(&migrated); err != nil || !migrated {
			return err
		}
		applied, err := readSums(ctx, tx)
		if err != nil {
			return err
		}
		return checkApplied(applied, known)
	})
}

// Watch implementa standby.Ledger.
func (t *Turns) Watch(ctx context.Context, id string, ready bool) (turn standby.Turn, ahead int, err error) {
	if _, err := t.pool.Exec(ctx, t.sql("INSERT INTO platform_reserves (id, ready) VALUES ($1, $2) ON CONFLICT (id) DO UPDATE SET seen_at = now(), ready = $2"), id, ready); err != nil {
		return turn, 0, err
	}
	var unaware bool
	err = t.pool.QueryRow(ctx, t.sql(`SELECT epoch, beat, holder, since, released, unaware,
			(SELECT count(*) FROM platform_reserves r, platform_reserves me WHERE me.id = $1 AND r.id <> $1 AND r.id <> holder
				AND r.seen_at > now() - make_interval(secs => $2) AND (r.ready, r.started_at, r.id) > (me.ready, me.started_at, me.id))
		FROM platform_turn`), id, t.present()).Scan(&turn.Epoch, &turn.Beat, &turn.Holder, &turn.Since, &turn.Released, &unaware, &ahead)
	if err != nil {
		return turn, 0, err
	}
	if t.relay {
		return turn, ahead, nil // um Relay que não conhece a vez não usa o banco: ver relayturn.Clear
	}
	if !unaware {
		// Uma versão que não conhece a vez pode ter voltado depois de uma que conhecia.
		if unaware, err = t.beatenWithoutTurn(ctx); err != nil {
			return turn, 0, err
		}
	}
	if !unaware {
		return turn, ahead, nil
	}
	turn.Released = false // o prazo inteiro, para uma conexão que caiu ter tempo de voltar
	var strangers int
	if err := t.pool.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity
		WHERE datname = current_database() AND usename = current_user AND backend_type = 'client backend' AND application_name = $1`, t.legacy).Scan(&strangers); err != nil {
		return turn, 0, err
	}
	if strangers > 0 {
		turn.Blocked = "uma versão da plataforma sem reserva ainda usa o banco; a troca acontece quando ela parar"
	}
	return turn, ahead, nil
}

// beatenWithoutTurn diz se alguém trabalhou depois da última renovação da vez. Toda versão
// bate o relógio do uso a cada minuto, e quem está na vez a renova muito antes disso.
func (t *Turns) beatenWithoutTurn(ctx context.Context) (beaten bool, err error) {
	var exists bool
	if err := t.pool.QueryRow(ctx, "SELECT to_regclass('usage_clock') IS NOT NULL").Scan(&exists); err != nil || !exists {
		return false, err
	}
	err = t.pool.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM usage_clock, platform_turn WHERE beat_at > renewed_at + make_interval(secs => $1))", t.ttl.Seconds()).Scan(&beaten)
	return beaten, err
}

// Take implementa standby.Ledger.
func (t *Turns) Take(ctx context.Context, seen standby.Turn, id string) (turn standby.Turn, err error) {
	err = pgx.BeginFunc(ctx, t.pool, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, t.sql(`UPDATE platform_turn SET epoch = epoch + 1, beat = beat + 1, holder = $3, since = now(), renewed_at = now(), released = false, unaware = false
			WHERE epoch = $1 AND beat = $2 RETURNING epoch, beat, holder, since`), seen.Epoch, seen.Beat, id).Scan(&turn.Epoch, &turn.Beat, &turn.Holder, &turn.Since)
		if errors.Is(err, pgx.ErrNoRows) {
			// Pode ser o mesmo pedido outra vez: o id é de uma partida só. Repetido, ele renova
			// a vez: quem a recebe conta o prazo a partir daqui, e a reserva também precisa.
			err = tx.QueryRow(ctx, t.sql(`UPDATE platform_turn SET beat = beat + 1, renewed_at = now()
				WHERE epoch = $1 + 1 AND holder = $2 AND NOT released RETURNING epoch, beat, holder, since`), seen.Epoch, id).Scan(&turn.Epoch, &turn.Beat, &turn.Holder, &turn.Since)
			if errors.Is(err, pgx.ErrNoRows) {
				return standby.ErrLost
			}
			return err
		}
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, t.sql("DELETE FROM platform_reserves WHERE id = $1 OR seen_at < now() - interval '1 hour'"), id)
		return err
	})
	return turn, err
}

// Renew implementa standby.Ledger. Quem está na vez não conta como a própria reserva: a
// última consulta dele pode chegar por uma réplica lenta depois de ele a tomar.
func (t *Turns) Renew(ctx context.Context, mine standby.Turn) (reserves int, err error) {
	err = t.pool.QueryRow(ctx, t.sql(`UPDATE platform_turn SET beat = beat + 1, renewed_at = now() WHERE epoch = $1 AND holder = $2
		RETURNING (SELECT count(*) FROM platform_reserves WHERE id <> $2 AND seen_at > now() - make_interval(secs => $3))`), mine.Epoch, mine.Holder, t.present()).Scan(&reserves)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, standby.ErrLost
	}
	return reserves, err
}

// Release implementa standby.Ledger.
func (t *Turns) Release(ctx context.Context, mine standby.Turn) error {
	tag, err := t.pool.Exec(ctx, t.sql("UPDATE platform_turn SET beat = beat + 1, released = true WHERE epoch = $1 AND holder = $2"), mine.Epoch, mine.Holder)
	if err == nil && tag.RowsAffected() == 0 {
		return standby.ErrLost
	}
	return err
}

// Fence encerra as conexões das vezes anteriores e só volta quando não sobra nenhuma. Uma
// conexão da ativa pega a trava antes de conferir a vez: se a conferência passou, a trava já
// existia quando o número mudou, e é vista aqui.
func (t *Turns) Fence(ctx context.Context, epoch int32) error {
	return waitGone(ctx, t.log, func(ctx context.Context) (left int, err error) {
		err = t.pool.QueryRow(ctx, `SELECT count(pg_terminate_backend(pid)) FROM pg_locks
			WHERE locktype = 'advisory' AND database = (SELECT oid FROM pg_database WHERE datname = current_database())
				AND classid = $1 AND objsubid = 2 AND objid < $2::int8::oid`, turnLock, int64(epoch)).Scan(&left)
		return left, err
	})
}

// waitGone repete end até não sobrar conexão da réplica anterior. Enquanto sobra, a
// plataforma fica parada, e os registros precisam dizer por quê.
func waitGone(ctx context.Context, log *slog.Logger, end func(context.Context) (left int, err error)) error {
	started, warn := time.Now(), fenceWarn
	for {
		left, err := end(ctx)
		if err != nil {
			return fmt.Errorf("encerrando as conexões da réplica anterior: %w", err)
		}
		if left == 0 {
			return nil
		}
		if waited := time.Since(started); waited >= warn {
			log.Warn("ninguém atende: a réplica anterior ainda tem conexões com o banco, e esta só começa quando elas terminarem", "conexoes", left, "espera", waited.Round(time.Second))
			warn += fenceRepeat
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("a réplica anterior ainda tem %d conexões com o banco: %w", left, ctx.Err())
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// OpenActive é Open para quem está na vez epoch, depois de Fence. As conexões abrem por
// dial, param de valer quando outra réplica toma a vez, e uma nova não abre depois disso.
func OpenActive(ctx context.Context, url string, epoch int32, dial func(standby.Dial) standby.Dial) (*Store, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("conectando ao Postgres: %w", err)
	}
	cfg.ConnConfig.RuntimeParams["application_name"] = activeApp
	next := standby.Dial(cfg.ConnConfig.DialFunc)
	cfg.ConnConfig.DialFunc = pgconn.DialFunc(dial(func(ctx context.Context, network, addr string) (net.Conn, error) { return next(ctx, network, addr) }))
	cfg.AfterConnect = func(ctx context.Context, c *pgx.Conn) error {
		var locked, current bool
		if err := c.QueryRow(ctx, "SELECT pg_try_advisory_lock_shared($1, $2)", int32(turnLock), epoch).Scan(&locked); err != nil {
			return err
		}
		// Outra consulta, com outra fotografia: ela precisa ver a troca que a trava não viu.
		if err := c.QueryRow(ctx, "SELECT epoch = $1 FROM platform_turn", epoch).Scan(&current); err != nil {
			return err
		}
		if !locked || !current {
			return standby.ErrLost
		}
		return nil
	}
	return openPool(ctx, cfg)
}

// leaveTurn registra que quem usa o banco agora não disputa a vez: a opção foi desligada.
// Quem a tinha não consegue mais renová-la.
func leaveTurn(ctx context.Context, pool *pgxpool.Pool) error {
	if err := leaveRelayTurn(ctx, pool); err != nil {
		return err
	}
	var exists bool
	if err := pool.QueryRow(ctx, "SELECT to_regclass('platform_turn') IS NOT NULL").Scan(&exists); err != nil || !exists {
		return err
	}
	_, err := pool.Exec(ctx, "UPDATE platform_turn SET epoch = epoch + 1, beat = beat + 1, holder = '', since = now(), unaware = true")
	return err
}

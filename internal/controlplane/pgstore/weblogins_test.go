package pgstore

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// Quem estava conectado continua, com o prazo que tinha, e o tempo sem uso conta da
// atualização.
func TestMigracaoDosLoginsComBancoPopulado(t *testing.T) {
	ctx := context.Background()
	url := databaseUntil(t, "migrations/0068_zzz.sql")
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	const ana = "11111111-1111-1111-1111-111111111111"
	expires := time.Now().Add(5 * time.Hour).Truncate(time.Second)
	_, err1 := conn.Exec(ctx, "INSERT INTO users (id, subject, email, name, role) VALUES ('"+ana+"', 'kc|ana', 'ana@example.com', 'Ana', 'dev')")
	_, err2 := conn.Exec(ctx, "INSERT INTO web_sessions (token_hash, user_id, expires_at) VALUES ($1, $3, $4), ($2, $3, $4)", hashToken("um"), hashToken("dois"), ana, expires)
	conn.Close(ctx)
	if err := errors.Join(err1, err2); err != nil {
		t.Fatal(err)
	}
	s, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	one, err1 := s.FindWebLogin(ctx, "um")
	two, err2 := s.FindWebLogin(ctx, "dois")
	if err := errors.Join(err1, err2); err != nil {
		t.Fatal(err)
	}
	if one.ID == "" || one.ID == two.ID || !one.ExpiresAt.Equal(expires) || !one.CreatedAt.Equal(expires.Add(-12*time.Hour)) || time.Since(one.LastSeenAt) > time.Minute {
		t.Errorf("%+v %+v", one, two)
	}
}

// Encerrar os logins de alguém não pode ler os de todo mundo.
func TestLoginsDaPessoaUsamOIndice(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, databaseUntil(t, "migrations/9999.sql"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// Com poucas linhas, o banco leria a tabela inteira de qualquer jeito.
		if _, err := tx.Exec(ctx, "SET LOCAL enable_seqscan = off"); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, "EXPLAIN SELECT 1 FROM web_sessions WHERE user_id::text = 'x'")
		if err != nil {
			return err
		}
		plan, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if !strings.Contains(strings.Join(plan, "\n"), "web_sessions_user_idx") {
			t.Errorf("sem o índice: %s", plan)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

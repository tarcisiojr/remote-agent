package pgstore

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	cp "remote-agents/internal/controlplane"
)

// Numa instalação em uso, só quem está com o navegador aberto tem uma data de
// login: a de quando entrou. Os outros precisam entrar antes de um token valer.
func TestMigracaoDosTokensComBancoPopulado(t *testing.T) {
	ctx := context.Background()
	url := databaseUntil(t, "migrations/0033_contas_de_codigo.sql")
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	const ana, bia, lia = "11111111-1111-1111-1111-111111111111", "22222222-2222-2222-2222-222222222222", "33333333-3333-3333-3333-333333333333"
	entered := time.Now().Add(-2 * time.Hour).Truncate(time.Second)
	_, err1 := conn.Exec(ctx, `
		INSERT INTO users (id, subject, email, name, role) VALUES
			('`+ana+`', 'kc|ana', 'ana@example.com', 'Ana', 'dev'), ('`+bia+`', 'kc|bia', 'bia@example.com', 'Bia', 'dev'),
			('`+lia+`', 'local|lia@example.com', 'lia@example.com', 'Lia', 'dev')`)
	_, err2 := conn.Exec(ctx, "INSERT INTO web_sessions (token_hash, user_id, expires_at) VALUES ('a', $1, $3), ('b', $1, $4), ('c', $2, $3)",
		ana, lia, entered.Add(12*time.Hour), entered.Add(11*time.Hour))
	conn.Close(ctx)
	if err := errors.Join(err1, err2); err != nil {
		t.Fatal(err)
	}
	s, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	for id, want := range map[string]time.Time{ana: entered, bia: {}, lia: {}} {
		if u, err := s.GetUser(ctx, id); err != nil || !u.LastLoginAt.Equal(want) {
			t.Errorf("%s: %v, esperado %v (%v)", u.Name, u.LastLoginAt, want, err)
		}
	}
	if p, err := s.APITokenPolicy(ctx); err != nil || p != cp.DefaultAPITokenPolicy || p.LoginDays != 30 {
		t.Errorf("regras: %+v %v", p, err)
	}
}

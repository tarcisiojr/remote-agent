package storetest

import (
	"context"
	"crypto/rand"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

// NewDatabase cria um banco vazio no Postgres de RA_TEST_DATABASE_URL e devolve o
// endereço dele. Sem a variável, pula o teste. O banco sai no fim.
func NewDatabase(t *testing.T) string {
	t.Helper()
	base := os.Getenv("RA_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("RA_TEST_DATABASE_URL não definida")
	}
	// Sem a porta, o pgx usaria a 5432: o banco do ambiente local de quem roda.
	if u, err := url.Parse(base); err != nil || u.Port() == "" {
		t.Fatal("RA_TEST_DATABASE_URL precisa ser um endereço postgres:// com a porta")
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx)
	// Sorteado: dois testes paralelos podem ler o mesmo instante no relógio.
	name := "ra_test_" + strings.ToLower(rand.Text())
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c, err := pgx.Connect(ctx, base)
		if err == nil {
			_, _ = c.Exec(ctx, "DROP DATABASE "+name+" WITH (FORCE)")
			c.Close(ctx)
		}
	})
	cfg, err := pgx.ParseConfig(base)
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("postgres://%s:%s@%s:%d/%s?sslmode=disable", cfg.User, cfg.Password, cfg.Host, cfg.Port, name)
}

package pgstore

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"

	cp "remote-agents/internal/controlplane"
)

// Quem já usava a plataforma fica com a importação pendente, e os recursos
// antigos sem uma conta escolhida.
func TestMigracaoDasContasComBancoPopulado(t *testing.T) {
	ctx := context.Background()
	url := databaseUntil(t, "migrations/0032_times.sql")
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	const ana = "11111111-1111-1111-1111-111111111111"
	_, err = conn.Exec(ctx, `
		INSERT INTO users (id, subject, email, name, role) VALUES ('`+ana+`', 'ana', 'ana@example.com', 'Ana', 'dev');
		INSERT INTO sandboxes (id, owner_id, blueprint, repo_url, branch, save_wip, state) VALUES ('sbx-1', '`+ana+`', 'linux', 'https://gitlab.com/a/b', '', false, 'running');
		INSERT INTO triggers (id, provider, owner_id, repo_url, label, blueprint, permission_mode, secret_hash) VALUES ('trg-1', 'gitlab', '`+ana+`', 'https://gitlab.com/a/b', 'agent', 'linux', 'autonomous', '')`)
	conn.Close(ctx)
	if err != nil {
		t.Fatal(err)
	}
	s, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	_, err1 := s.UpsertUser(ctx, cp.User{Subject: "bia", Email: "bia@example.com", Name: "Bia"})
	pending, err2 := s.PendingImports(ctx)
	sb, err3 := s.GetSandbox(ctx, "sbx-1")
	tr, err4 := s.GetTrigger(ctx, "trg-1")
	if err := errors.Join(err1, err2, err3, err4); err != nil || len(pending) != 1 || pending[0] != ana || sb.ConnectionID != "" || tr.ConnectionID != "" {
		t.Fatalf("%v %+v %+v %v", pending, sb, tr, err)
	}
	if err := s.FinishImport(ctx, ana); err != nil {
		t.Fatal(err)
	}
	if pending, _ := s.PendingImports(ctx); len(pending) != 0 {
		t.Errorf("ainda pendente: %v", pending)
	}
}

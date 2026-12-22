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

// Quem já tem contas fica igual depois da 0045, também num banco que não passou
// pelas migrações de outras frentes que têm número menor.
func TestMigracaoDasContasDeTimeComBancoPopulado(t *testing.T) {
	ctx := context.Background()
	url := databaseUntil(t, "migrations/0040_z.sql")
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	const ana = "11111111-1111-1111-1111-111111111111"
	_, err = conn.Exec(ctx, `
		INSERT INTO users (id, subject, email, name, role) VALUES ('`+ana+`', 'ana', 'ana@example.com', 'Ana', 'dev');
		INSERT INTO teams (id, name, policy) VALUES ('web', 'Web', '{}');
		INSERT INTO team_members (team_id, user_id, role) VALUES ('web', '`+ana+`', 'member');
		INSERT INTO git_connections (id, owner_id, provider, name, base_url, username, is_default, repositories) VALUES
			('con-1', '`+ana+`', 'gitlab', 'Trabalho', 'https://gitlab.com', 'ana', true, '{"all":true,"only":[]}');
		INSERT INTO sandboxes (id, owner_id, team_id, blueprint, repo_url, branch, save_wip, state) VALUES ('sbx-1', '`+ana+`', 'web', 'linux', 'https://gitlab.com/a/b', '', false, 'running');
		INSERT INTO repo_bases (volume, owner_id, repo, blueprint_id, created_at, used_at) VALUES ('v', '`+ana+`', 'a/b', 'linux', now(), now())`)
	conn.Close(ctx)
	if err != nil {
		t.Fatal(err)
	}
	s, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	c, err1 := s.GetConnection(ctx, "con-1")
	sb, err2 := s.GetSandbox(ctx, "sbx-1")
	bases, err3 := s.ListRepoBases(ctx)
	if err := errors.Join(err1, err2, err3); err != nil || c.OwnerID != ana || c.TeamID != "" || !c.Default || sb.ConnectionID != "" || len(bases) != 1 || bases[0].TeamConnectionID != "" {
		t.Fatalf("%+v %+v %+v %v", c, sb, bases, err)
	}
	for name, holder := range map[string]string{"sem titular": "NULL, NULL", "com dois": "'" + ana + "', 'web'"} {
		_, err := s.pool.Exec(ctx, `INSERT INTO git_connections (id, owner_id, team_id, provider, name, base_url, username, repositories)
			VALUES ('x', `+holder+`, 'gitlab', 'X', 'https://gitlab.com', 'x', '{}')`)
		if err == nil {
			t.Errorf("%s: a conta foi aceita", name)
		}
	}
	// A conta do time fica quando quem a cadastrou deixa de existir.
	bot := cp.Connection{ID: "bot", TeamID: "web", CreatedBy: ana, Provider: "gitlab", Name: "Robô", BaseURL: "https://gitlab.com", Username: "bot", Repositories: cp.AllRepos}
	if err := s.CreateConnection(ctx, bot, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, "UPDATE git_connections SET created_by = NULL WHERE id = 'bot'"); err != nil {
		t.Fatal(err)
	}
	if got, err := s.GetConnection(ctx, "bot"); err != nil || got.CreatedBy != "" {
		t.Errorf("%+v %v", got, err)
	}
}

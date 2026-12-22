package pgstore

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"

	cp "remote-agents/internal/controlplane"
)

// Um banco em uso chega à 0038 com tudo em "todos": ninguém ganha nem perde.
func TestMigracaoDosRepositoriosComBancoPopulado(t *testing.T) {
	ctx := context.Background()
	url := databaseUntil(t, "migrations/0034_tokens_de_api.sql")
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	const ana = "11111111-1111-1111-1111-111111111111"
	_, err = conn.Exec(ctx, `
		INSERT INTO users (id, subject, email, name, role) VALUES ('`+ana+`', 'kc|ana', 'ana@example.com', 'Ana', 'dev');
		INSERT INTO teams (id, name, policy) VALUES ('team-1', 'Web', '{}');
		INSERT INTO git_connections (id, owner_id, provider, name, base_url, username, scopes, is_default) VALUES
			('con-1', '`+ana+`', 'gitlab', 'Trabalho', 'https://gitlab.com', 'ana', '{acme}', true)`)
	conn.Close(ctx)
	if err != nil {
		t.Fatal(err)
	}
	s, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	org, err1 := s.OrganizationRepos(ctx)
	team, err2 := s.TeamRepos(ctx, "team-1")
	c, err3 := s.GetConnection(ctx, "con-1")
	for name, got := range map[string]struct {
		rule cp.RepoRule
		err  error
	}{"organização": {org, err1}, "time": {team, err2}, "conta": {c.Repositories, err3}} {
		if got.err != nil || !got.rule.Equal(cp.AllRepos) || got.rule.Only == nil {
			t.Errorf("%s: %+v %v", name, got.rule, got.err)
		}
	}
	// Uma conta gravada sem dizer os repositórios falha, em vez de liberar todos.
	_, err = s.pool.Exec(ctx, `INSERT INTO git_connections (id, owner_id, provider, name, base_url, username) VALUES ('con-2', '`+ana+`', 'gitlab', 'Outra', 'https://gitlab.com', 'ana')`)
	if err == nil {
		t.Error("a conta sem lista foi aceita")
	}
}

package pgstore

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"

	cp "remote-agents/internal/controlplane"
)

// Quem não aceita skills pessoais não passa a aceitar servidores pessoais ao atualizar, e
// quem já tinha escolhido as regras continua com regras válidas.
func TestMigracaoDosServidoresMCP(t *testing.T) {
	ctx := context.Background()
	url := databaseUntil(t, "migrations/0074_z.sql")
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	const rules = `{"personalSkills": false, "commands": true, "maxFileKb": 256, "maxFiles": 50, "maxSkills": 7, "maxLevelKb": 1024, "personalPlaybooks": false, "maxPlaybooks": 50}`
	_, err = conn.Exec(ctx, `
		UPDATE organization SET profile_policy = '`+rules+`';
		INSERT INTO teams (id, name, policy, profile_policy) VALUES
			('aberto', 'Aberto', '{}', '{"personalSkills": true, "commands": true}'), ('fechado', 'Fechado', '{}', '{"personalSkills": false, "commands": true}')`)
	conn.Close(ctx)
	if err != nil {
		t.Fatal(err)
	}
	s, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	org, err := s.ProfilePolicy(ctx)
	if err != nil || org.PersonalMCP || org.MaxSkills != 7 || org.MaxMCPServers != 10 || org.MaxMCPKB != 1024 || org.MCPSeconds != 60 || org.Check() != nil {
		t.Errorf("organização: %+v %v", org, err)
	}
	for id, want := range map[string]bool{"aberto": true, "fechado": false} {
		if got, err := s.TeamProfilePolicy(ctx, id); err != nil || got.PersonalMCP != want || got.PersonalSkills != want {
			t.Errorf("%s: %+v %v", id, got, err)
		}
	}
	if fresh := databaseUntil(t, ""); fresh != "" {
		n, err := Open(ctx, fresh)
		if err != nil {
			t.Fatal(err)
		}
		defer n.Close()
		if got, err := n.ProfilePolicy(ctx); err != nil || got != cp.DefaultProfilePolicy {
			t.Errorf("instalação nova: %+v %v", got, err)
		}
	}
}

package pgstore

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"

	cp "remote-agents/internal/controlplane"
)

// As regras gravadas antes dos playbooks não os proíbem, e o que já existia continua.
func TestMigracaoDosPlaybooksComBancoPopulado(t *testing.T) {
	ctx := context.Background()
	url := databaseUntil(t, "migrations/0071_z.sql")
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	const ana = "11111111-1111-1111-1111-111111111111"
	_, err = conn.Exec(ctx, `
		INSERT INTO users (id, subject, email, name, role) VALUES ('`+ana+`', 'ana', 'ana@example.com', 'Ana', 'dev');
		UPDATE organization SET profile_policy = '{"commands": true, "maxFiles": 7, "maxSkills": 3, "maxFileKb": 9, "maxLevelKb": 11, "personalSkills": false}';
		INSERT INTO teams (id, name, policy, profile_policy) VALUES ('com', 'Com', '{}', '{"commands": true, "personalSkills": false}'), ('sem', 'Sem', '{}', DEFAULT);
		INSERT INTO triggers (id, provider, owner_id, repo_url, label, blueprint, permission_mode, secret_hash, instructions) VALUES ('trg-1', 'gitlab', '`+ana+`', 'https://gitlab.com/a/b', 'agent', 'linux', 'autonomous', '', 'soltas')`)
	conn.Close(ctx)
	if err != nil {
		t.Fatal(err)
	}
	s, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	org, err1 := s.ProfilePolicy(ctx)
	with, err2 := s.TeamProfilePolicy(ctx, "com")
	without, err3 := s.TeamProfilePolicy(ctx, "sem")
	tr, err4 := s.GetTrigger(ctx, "trg-1")
	if err := errors.Join(err1, err2, err3, err4); err != nil {
		t.Fatal(err)
	}
	if want := (cp.ProfilePolicy{Commands: true, MaxFiles: 7, MaxSkills: 3, MaxFileKB: 9, MaxLevelKB: 11, PersonalPlaybooks: true, MaxPlaybooks: 50,
		MaxMCPServers: 10, MaxMCPKB: 1024, MCPSeconds: 60}); org != want {
		t.Errorf("organização: %+v", org)
	}
	if with != (cp.TeamProfilePolicy{Commands: true, PersonalPlaybooks: true, MCPLogins: true}) || without != cp.DefaultTeamProfilePolicy {
		t.Errorf("times: %+v %+v", with, without)
	}
	if tr.Instructions != "soltas" || tr.Playbook != nil {
		t.Errorf("gatilho: %+v", tr)
	}
}

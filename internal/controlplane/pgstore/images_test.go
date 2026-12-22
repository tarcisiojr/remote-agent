package pgstore

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"

	cp "remote-agents/internal/controlplane"
)

// Um banco da 0.1 chega às assinaturas com as imagens dele à espera de adoção, e a
// política gravada só para quem já usava.
func TestMigracaoDasImagens(t *testing.T) {
	ctx := context.Background()
	url := databaseUntil(t, "migrations/0049_quem_acionou_a_tarefa.sql")
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	_, err = conn.Exec(ctx, `
		INSERT INTO users (subject, email, name, role) VALUES ('a', 'ana@example.com', 'Ana', 'admin');
		UPDATE organization SET policy = '{"maintainersEdit": true}';
		INSERT INTO blueprint_versions (blueprint_id, version, devcontainer, image, status) VALUES
			('linux', 1, '{}', '', 'ready'), ('linux', 2, '{}', 'img:2', 'ready'), ('linux', 3, '{}', 'img:3', 'failed');
		INSERT INTO blueprints (id, name, image, source) VALUES ('snap', 's', 'img:2', 'snapshot');
		INSERT INTO custom_agents (id, agent) VALUES ('acme', '{"id": "acme", "image": "agent:1"}'), ('beta', '{"id": "beta"}');
		INSERT INTO sandboxes (id, owner_id, blueprint, state) SELECT 'sbx-antiga', id, 'linux', 'running' FROM users`)
	conn.Close(ctx)
	if err != nil {
		t.Fatal(err)
	}
	s, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	versions, err := s.ImageVersions(ctx)
	if err != nil || len(versions) != 2 || versions[0].Proof.Adoptable || !versions[1].Proof.Adoptable {
		t.Errorf("só as prontas são adotadas: %+v %v", versions, err)
	}
	if list, err := s.ListBlueprints(ctx); err != nil || !list[0].Proof.Adoptable || list[0].Proof.Signature != nil {
		t.Errorf("salvos: %+v %v", list, err)
	}
	if agents, err := s.CustomAgents(ctx); err != nil || !agents[0].Proof.Adoptable || agents[1].Proof.Adoptable {
		t.Errorf("agentes: %+v %v", agents, err)
	}
	if sb, err := s.GetSandbox(ctx, "sbx-antiga"); err != nil || sb.ImageDigest != "" || sb.State != cp.StateRunning {
		t.Errorf("sandbox: %+v %v", sb, err)
	}
	var policy string
	if err := s.pool.QueryRow(ctx, "SELECT policy->'blueprints'->>'blockFrom' FROM organization WHERE policy->>'maintainersEdit' = 'true'").Scan(&policy); err != nil || policy != "never" {
		t.Errorf("quem já usa só é avisado: %q %v", policy, err)
	}
}

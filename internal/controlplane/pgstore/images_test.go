package pgstore

import (
	"context"
	"strings"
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

// Uma instalação pode já ter a 0052 e a 0053 quando a 0051 chegar. Em qualquer ordem, o
// banco termina igual e com os dados no lugar.
func TestMigracoesDaMesmaVersaoEmQualquerOrdem(t *testing.T) {
	const images, handoffs, budgets = "migrations/0051_imagens_verificadas.sql", "migrations/0052_passar_adiante.sql", "migrations/0053_preco_e_orcamento.sql"
	ctx := context.Background()
	want := ""
	for _, order := range [][3]string{
		{images, handoffs, budgets}, {images, budgets, handoffs}, {handoffs, images, budgets},
		{handoffs, budgets, images}, {budgets, images, handoffs}, {budgets, handoffs, images},
	} {
		name := ""
		for _, m := range order {
			name += strings.TrimPrefix(m, "migrations/")[:4] + " "
		}
		t.Run(name, func(t *testing.T) {
			url := databaseUntil(t, "migrations/0050_sugerir_na_sessao.sql")
			conn := connect(t, url)
			execSQL(t, conn, `
				ALTER TABLE schema_migrations ADD COLUMN IF NOT EXISTS sha256 text;
				INSERT INTO users (subject, email, name, role) VALUES ('a', 'ana@example.com', 'Ana', 'admin'), ('b', 'bia@example.com', 'Bia', 'dev');
				UPDATE organization SET policy = '{"maintainersEdit": true}';
				INSERT INTO teams (id, name, policy) VALUES ('web', 'Web', '{}');
				INSERT INTO blueprints (id, name, image, source) VALUES ('snap', 's', 'img:2', 'snapshot');
				INSERT INTO sandboxes (id, owner_id, blueprint, state) SELECT 'sbx-antiga', id, 'linux', 'running' FROM users WHERE subject = 'a'`)
			known, err := embeddedSums()
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range order[:2] { // a última chega com a partida
				if err := pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error { return applyMigration(ctx, tx, m) }); err != nil {
					t.Fatal(err)
				}
				execSQL(t, conn, "UPDATE schema_migrations SET sha256 = $2 WHERE name = $1", m, known[m])
				if m == handoffs { // já em uso quando as outras chegam
					execSQL(t, conn, `INSERT INTO handoffs (id, sandbox_id, owner_id, user_id, title, branch, commit_id, summary, created_at, expires_at)
						SELECT 'hof', 'sbx-antiga', a.id, b.id, 't', 'b', 'c', 's', now(), now() + interval '1 day' FROM users a, users b WHERE a.subject = 'a' AND b.subject = 'b'`)
				}
				if m == budgets {
					execSQL(t, conn, "INSERT INTO team_budgets (team_id, amount) VALUES ('web', 5)")
				}
			}
			open(t, url)
			open(t, url) // a segunda partida não muda nada
			checkMigrated(t, conn)
			var policy, schema string
			var adoptable bool
			err = conn.QueryRow(ctx, `SELECT (SELECT policy->'blueprints'->>'blockFrom' FROM organization WHERE policy->>'maintainersEdit' = 'true'),
				(SELECT adoptable FROM blueprints WHERE id = 'snap'),
				(SELECT string_agg(concat_ws(' ', table_name, column_name, data_type, is_nullable, column_default), E'\n' ORDER BY table_name, column_name)
					FROM information_schema.columns WHERE table_schema = 'public')`).Scan(&policy, &adoptable, &schema)
			if err != nil || policy != "never" || !adoptable {
				t.Fatalf("política %q, à espera de adoção %v: %v", policy, adoptable, err)
			}
			if want == "" {
				want = schema
			}
			if schema != want {
				t.Errorf("o banco terminou diferente:\n%s", schema)
			}
			var kept int
			if err := conn.QueryRow(ctx, "SELECT (SELECT count(*) FROM handoffs) + (SELECT count(*) FROM team_budgets)").Scan(&kept); err != nil {
				t.Fatal(err)
			}
			before := 0
			for _, m := range order[:2] {
				if m != images {
					before++
				}
			}
			if kept != before {
				t.Errorf("sobraram %d linhas de %d", kept, before)
			}
		})
	}
}

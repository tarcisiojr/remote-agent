package pgstore

import (
	"bytes"
	"context"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"

	"remote-agents/internal/controlplane/storetest"
)

// connect abre uma conexão direta, sem passar pelas migrações.
func connect(t *testing.T, url string) *pgx.Conn {
	t.Helper()
	conn, err := pgx.Connect(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close(context.Background()) })
	return conn
}

func execSQL(t *testing.T, conn *pgx.Conn, sql string, args ...any) {
	t.Helper()
	if _, err := conn.Exec(context.Background(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

// contents devolve o esquema e os dados do banco inteiro.
func contents(t *testing.T, conn *pgx.Conn) string {
	t.Helper()
	var all string
	if err := conn.QueryRow(context.Background(), "SELECT database_to_xml_and_xmlschema(true, false, '')::text").Scan(&all); err != nil {
		t.Fatal(err)
	}
	return all
}

// checkMigrated confere que o banco tem todas as migrações, com a soma de cada uma.
func checkMigrated(t *testing.T, conn *pgx.Conn) {
	t.Helper()
	known, err := embeddedSums()
	if err != nil {
		t.Fatal(err)
	}
	rows, err := conn.Query(context.Background(), "SELECT name, coalesce(sha256, '') FROM schema_migrations")
	if err != nil {
		t.Fatal(err)
	}
	total := 0
	var name, sum string
	if _, err := pgx.ForEachRow(rows, []any{&name, &sum}, func() error {
		total++
		if sum == "" || sum != known[name] {
			t.Errorf("%s: soma %q, esperava %q", name, sum, known[name])
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if total != len(known) {
		t.Errorf("%d migrações no banco, esperava %d", total, len(known))
	}
}

func open(t *testing.T, url string) {
	t.Helper()
	s, err := Open(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
}

// checkRefused confere que o control plane não sobe, explica por quê e deixa o
// banco como estava.
func checkRefused(t *testing.T, url string, conn *pgx.Conn, mentions ...string) {
	t.Helper()
	before := contents(t, conn)
	s, err := Open(context.Background(), url)
	if err == nil {
		s.Close()
		t.Fatal("esperava a recusa do banco")
	}
	for _, want := range append(mentions, "O banco não foi alterado", "docs/operations/versoes.md") {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("a mensagem não cita %q: %v", want, err)
		}
	}
	if contents(t, conn) != before {
		t.Error("a recusa mudou o banco")
	}
}

func TestMigracoesGuardamASoma(t *testing.T) {
	url := storetest.NewDatabase(t)
	open(t, url)
	conn := connect(t, url)
	checkMigrated(t, conn)

	before := contents(t, conn)
	open(t, url)
	if contents(t, conn) != before {
		t.Error("subir de novo na mesma versão mudou o banco")
	}
}

// Um banco de antes de a soma existir, como o de um backup antigo, ganha a
// coluna, as somas e o que faltava.
func TestBancoSemASomaEhAtualizado(t *testing.T) {
	for _, last := range []string{"", "migrations/0031_reservas.sql", "migrations/9999"} {
		url := databaseUntil(t, last)
		open(t, url)
		checkMigrated(t, connect(t, url))
	}
}

// Quem já tem a coluna não espera por quem está lendo a tabela, como um pg_dump.
func TestSubirNaoEsperaUmaCopiaEmAndamento(t *testing.T) {
	url := storetest.NewDatabase(t)
	open(t, url)
	conn := connect(t, url)
	execSQL(t, conn, "BEGIN")
	execSQL(t, conn, "LOCK TABLE schema_migrations IN ACCESS SHARE MODE")
	open(t, url+"&lock_timeout=2000")
}

func TestBancoMaisNovoEhRecusado(t *testing.T) {
	// A 0032 está pendente: ela também não pode ser aplicada.
	url := databaseUntil(t, "migrations/0031_reservas.sql")
	conn := connect(t, url)
	execSQL(t, conn, "INSERT INTO schema_migrations (name) VALUES ('migrations/9998_futura.sql'), ('migrations/9999_mais_nova.sql')")
	checkRefused(t, url, conn, "a última migração dele é migrations/9999_mais_nova.sql", "migrations/9998_futura.sql")

	// O mesmo num banco que já tem as somas.
	url = storetest.NewDatabase(t)
	open(t, url)
	conn = connect(t, url)
	execSQL(t, conn, "INSERT INTO schema_migrations (name, sha256) VALUES ('migrations/9999_mais_nova.sql', 'abc')")
	checkRefused(t, url, conn, "migrations/9999_mais_nova.sql")
}

func TestMigracaoEditadaDepoisDeAplicadaEhRecusada(t *testing.T) {
	url := storetest.NewDatabase(t)
	open(t, url)
	conn := connect(t, url)
	execSQL(t, conn, "UPDATE schema_migrations SET sha256 = 'abc' WHERE name = 'migrations/0003_temas.sql'")
	// Uma pendente não é aplicada antes da recusa.
	execSQL(t, conn, "DELETE FROM schema_migrations WHERE name = 'migrations/0032_times.sql'")
	checkRefused(t, url, conn, "migrations/0003_temas.sql")
}

// Duas mudanças prontas em paralelo podem chegar fora da ordem dos números: quem
// já tem as seguintes recebe a que falta, sem perder o que há no banco.
func TestMigracaoQueChegaDepoisDasSeguintes(t *testing.T) {
	url := storetest.NewDatabase(t)
	open(t, url)
	conn := connect(t, url)
	execSQL(t, conn, `INSERT INTO teams (id, name, policy) VALUES ('team-1', 'Web', '{"maintainersEdit": true}')`)
	before := contents(t, conn)
	// A 0050 e a 0066 mudam a tabela da 0044: sem uma, as outras também faltam.
	execSQL(t, conn, "DROP TABLE session_suggestions, session_shares")
	execSQL(t, conn, "DELETE FROM schema_migrations WHERE name IN ('migrations/0044_compartilhar_sessao.sql', 'migrations/0050_sugerir_na_sessao.sql', 'migrations/0066_partes_do_convite.sql')")
	open(t, url)
	checkMigrated(t, conn)
	// Só a data em que ela foi aplicada muda.
	date := regexp.MustCompile("<applied_at>[^<]*</applied_at>")
	rows := func(s string) []string { return slices.Sorted(strings.Lines(date.ReplaceAllString(s, ""))) }
	if !slices.Equal(rows(before), rows(contents(t, conn))) {
		t.Error("o banco ficou diferente do que recebeu tudo em ordem")
	}
}

func TestReplicasIniciandoJuntas(t *testing.T) {
	for name, url := range map[string]string{
		"banco novo":   storetest.NewDatabase(t),
		"banco antigo": databaseUntil(t, "migrations/0031_reservas.sql"),
	} {
		t.Run(name, func(t *testing.T) {
			var wg sync.WaitGroup
			for range 4 {
				wg.Go(func() {
					s, err := Open(context.Background(), url)
					if err != nil {
						t.Error(err)
						return
					}
					s.Close()
				})
			}
			wg.Wait()
			checkMigrated(t, connect(t, url))
		})
	}
}

func TestSomaIgnoraOFimDeLinha(t *testing.T) {
	sql, err := migrations.ReadFile("migrations/0001_inicial.sql")
	if err != nil {
		t.Fatal(err)
	}
	unix := bytes.ReplaceAll(sql, []byte("\r\n"), []byte("\n"))
	windows := bytes.ReplaceAll(unix, []byte("\n"), []byte("\r\n"))
	if migrationSum(unix) != migrationSum(windows) {
		t.Error("o fim de linha do Windows mudou a soma")
	}
	if migrationSum(unix) == migrationSum(append(unix, ' ')) {
		t.Error("um conteúdo diferente deu a mesma soma")
	}
}

// As sandboxes de antes da 0041 ganham a tarefa mais recente ligada a elas.
func TestOrigemDasSandboxesQueJaExistiam(t *testing.T) {
	url := databaseUntil(t, "migrations/0040")
	conn := connect(t, url)
	execSQL(t, conn, `WITH u AS (INSERT INTO users (subject, email, name, role) VALUES ('s', 'a@x.com', 'Ana', 'dev') RETURNING id),
		g AS (INSERT INTO triggers (id, owner_id, repo_url, label, blueprint, permission_mode, secret_hash) SELECT 'trg', id, 'r', 'l', 'b', 'x', 'h' FROM u RETURNING id)
		INSERT INTO sandboxes (id, owner_id, blueprint, state) SELECT x, u.id, 'b', 'running' FROM u, g, unnest(ARRAY['sbx-tarefa', 'sbx-pessoa']) x`)
	execSQL(t, conn, `INSERT INTO tasks (id, trigger_id, owner_id, sandbox_id, project, issue_iid, issue_url, title, branch, state, created_at)
		SELECT 'tsk-' || n, 'trg', owner_id, id, 'a/b', n, '', '', 'b' || n, 'done', now() + n * interval '1 minute' FROM sandboxes, generate_series(1, 2) n WHERE id = 'sbx-tarefa'`)
	open(t, url)
	var got string
	if err := conn.QueryRow(context.Background(), "SELECT string_agg(id || '=' || origin_task, ' ' ORDER BY id) FROM sandboxes").Scan(&got); err != nil || got != "sbx-pessoa= sbx-tarefa=tsk-2" {
		t.Errorf("%q %v", got, err)
	}
}

// Quem já aplicou a 0042, de uma versão intermediária, ganha a 0041 depois e
// chega ao mesmo banco de quem começou do zero.
func TestAutoriaEntraDepoisDaCredencialDoAgentd(t *testing.T) {
	ctx := context.Background()
	columns := func(url string) (out string) {
		t.Helper()
		if err := connect(t, url).QueryRow(ctx, `SELECT string_agg(concat_ws(' ', table_name, column_name, data_type, is_nullable, column_default), E'\n' ORDER BY table_name, column_name)
			FROM information_schema.columns WHERE table_schema = 'public'`).Scan(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	late := databaseUntil(t, "migrations/0040")
	if err := pgx.BeginFunc(ctx, connect(t, late), func(tx pgx.Tx) error {
		return applyMigration(ctx, tx, "migrations/0042_credencial_do_agentd.sql")
	}); err != nil {
		t.Fatal(err)
	}
	fresh := storetest.NewDatabase(t)
	for _, url := range []string{late, fresh} {
		open(t, url)
		checkMigrated(t, connect(t, url))
	}
	if got, want := columns(late), columns(fresh); got != want || !strings.Contains(want, "sandboxes origin_task") {
		t.Errorf("os bancos diferem:\n%s\n---\n%s", got, want)
	}
}

// Quem atualiza continua com as tarefas recebendo o que recebiam; o que nasce depois, não.
func TestTarefasQueJaExistiamSeguemComTodasAsVariaveis(t *testing.T) {
	url := databaseUntil(t, "migrations/0072_zzz")
	conn := connect(t, url)
	execSQL(t, conn, `WITH u AS (INSERT INTO users (subject, email, name, role) VALUES ('s', 'a@x.com', 'Ana', 'dev') RETURNING id),
		g AS (INSERT INTO triggers (id, owner_id, repo_url, label, blueprint, permission_mode, secret_hash) SELECT 'trg', id, 'r', 'l', 'b', 'x', 'h' FROM u RETURNING id)
		INSERT INTO sandboxes (id, owner_id, blueprint, state, origin_task, pool)
		SELECT v.id, u.id, 'b', 'running', v.task, v.pool FROM u, g,
			(VALUES ('sbx-pessoa', '', ''), ('sbx-reserva', '', 'trg'), ('sbx-tarefa', 'tsk', '')) v(id, task, pool)`)
	open(t, url)
	var boxes, trigger string
	err := conn.QueryRow(context.Background(), `SELECT string_agg(id || '=' || coalesce(own_variables->>'mode', 'pessoa') || cardinality(freed_variables), ' ' ORDER BY id),
		(SELECT own_variables::text FROM triggers) FROM sandboxes`).Scan(&boxes, &trigger)
	if err != nil || boxes != "sbx-pessoa=pessoa0 sbx-reserva=all0 sbx-tarefa=all0" || trigger != `{"mode": "all", "unreviewed": true}` {
		t.Errorf("%q %q %v", boxes, trigger, err)
	}
	execSQL(t, conn, `INSERT INTO triggers (id, owner_id, repo_url, label, blueprint, permission_mode, secret_hash) SELECT 'novo', id, 'r2', 'l', 'b', 'x', 'h' FROM users`)
	if err := conn.QueryRow(context.Background(), "SELECT own_variables->>'mode' FROM triggers WHERE id = 'novo'").Scan(&trigger); err != nil || trigger != "none" {
		t.Errorf("um novo: %q %v", trigger, err)
	}
}

// A restauração de um pacote de antes da escolha cria as colunas, fechadas: a migração não as reabre.
func TestAMigracaoRespeitaOQueARestauracaoFechou(t *testing.T) {
	url := databaseUntil(t, "migrations/0072_zzz")
	conn := connect(t, url)
	execSQL(t, conn, `ALTER TABLE triggers ADD COLUMN own_variables jsonb NOT NULL DEFAULT '{"mode": "none"}'`)
	execSQL(t, conn, `ALTER TABLE sandboxes ADD COLUMN own_variables jsonb`)
	execSQL(t, conn, `WITH u AS (INSERT INTO users (subject, email, name, role) VALUES ('s', 'a@x.com', 'Ana', 'dev') RETURNING id),
		g AS (INSERT INTO triggers (id, owner_id, repo_url, label, blueprint, permission_mode, secret_hash) SELECT 'trg', id, 'r', 'l', 'b', 'x', 'h' FROM u)
		INSERT INTO sandboxes (id, owner_id, blueprint, state, origin_task, own_variables) SELECT 'sbx', id, 'b', 'running', 'tsk', '{"mode": "none"}' FROM u`)
	open(t, url)
	var modes string
	if err := conn.QueryRow(context.Background(), "SELECT t.own_variables::text || s.own_variables::text FROM triggers t, sandboxes s").Scan(&modes); err != nil || modes != `{"mode": "none"}{"mode": "none"}` {
		t.Errorf("%s %v", modes, err)
	}
}

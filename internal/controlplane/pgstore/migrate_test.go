package pgstore

import (
	"bytes"
	"context"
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

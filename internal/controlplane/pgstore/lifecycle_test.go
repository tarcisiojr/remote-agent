package pgstore

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"

	cp "remote-agents/internal/controlplane"
)

// Uma instalação em uso não muda ao receber a 0035: nada é apagado, limitado ou
// redimensionado, e quem já ajustou os limites fica com os seus.
func TestMigracaoDaEconomiaComBancoPopulado(t *testing.T) {
	ctx := context.Background()
	url := databaseUntil(t, "migrations/0034_tokens_de_api.sql")
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	const ana = "11111111-1111-1111-1111-111111111111"
	_, err = conn.Exec(ctx, `
		INSERT INTO users (id, subject, email, name, role) VALUES ('`+ana+`', 'kc|ana', 'ana@example.com', 'Ana', 'dev');
		INSERT INTO sandboxes (id, owner_id, blueprint, state, updated_at) VALUES
			('sbx-on', '`+ana+`', 'linux', 'running', now()), ('sbx-off', '`+ana+`', 'linux', 'suspended', now() - interval '90 days');
		INSERT INTO platform_limits (limits) VALUES ('{"idleSuspend": 0, "doneSuspend": 60, "doneKeep": 0, "sandboxesPerUser": 7, "notesPerHour": 5, "eventsPerHour": 5}')`)
	conn.Close(ctx)
	if err != nil {
		t.Fatal(err)
	}
	s, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	l, err := s.Limits(ctx)
	if err != nil || l.IdleSuspend != 0 || l.SandboxesPerUser != 7 || l.KeepSuspended != 0 || l.RunningPerUser != 0 || l.KeepOnMax != 28800 || l.PinnedPerUser != 3 || len(l.Sizes) != 0 {
		t.Fatalf("limites: %+v %v", l, err)
	}
	off, err := s.GetSandbox(ctx, "sbx-off")
	if err != nil || off.SuspendedAt == nil || !off.SuspendedAt.Equal(off.UpdatedAt) || off.DeleteAt != nil || off.Work != "" || off.Size != "" {
		t.Fatalf("suspensa: %+v %v", off, err)
	}
	if on, err := s.GetSandbox(ctx, "sbx-on"); err != nil || on.State != cp.StateRunning || on.SuspendedAt != nil {
		t.Fatalf("ligada: %+v %v", on, err)
	}
}

// Quem já esperava antes da fila nova diz na lista o que espera, e não só o limite da pessoa.
func TestMotivoDeQuemJaEsperava(t *testing.T) {
	ctx := context.Background()
	url := databaseUntil(t, "migrations/0069_z.sql")
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	const ana = "11111111-1111-1111-1111-111111111111"
	_, err = conn.Exec(ctx, `
		INSERT INTO users (id, subject, email, name, role) VALUES ('`+ana+`', 'kc|ana', 'ana@example.com', 'Ana', 'dev');
		INSERT INTO triggers (id, provider, owner_id, repo_url, label, blueprint, secret_hash, permission_mode) VALUES ('trg', 'gitlab', '`+ana+`', 'https://git.example.com/acme/api', 'agent', 'linux', 'h', '');
		INSERT INTO tasks (id, trigger_id, owner_id, project, issue_iid, issue_url, title, branch, state, detail, waiting_since)
		SELECT 'tsk-' || n, 'trg', '`+ana+`', 'acme/api', n, '', 't', 'b' || n, 'waiting', d, now() - interval '1 day'
		FROM unnest(ARRAY['na fila do quadro: começa sozinha, na ordem dos cartões', 'esperando uma vaga no time: o limite dele é de 2 sandboxes ligadas ao mesmo tempo',
			'esperando o orçamento do time: volta em 1º de janeiro, ou quando a administração aumentar']) WITH ORDINALITY AS x(d, n)`)
	conn.Close(ctx)
	if err != nil {
		t.Fatal(err)
	}
	s, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	for iid, want := range map[int]string{1: cp.ReasonLimit, 2: cp.ReasonTeamLimit, 3: cp.ReasonTeamBudget} {
		if got, err := s.FindTaskByIssue(ctx, "trg", iid); err != nil || got.Reason != want || got.AskedAt == nil || !got.AskedAt.Equal(*got.Since) {
			t.Errorf("%d: %+v %v", iid, got, err)
		}
	}
}

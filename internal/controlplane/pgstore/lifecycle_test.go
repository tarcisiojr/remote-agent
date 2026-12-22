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

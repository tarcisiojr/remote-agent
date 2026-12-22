package pgstore

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	cp "remote-agents/internal/controlplane"
)

// As sandboxes de uma instalação em uso continuam com o token de 30 dias que
// têm, contados do container de agora. Quem já mudou outro limite segue com a
// validade da instalação.
func TestMigracaoDaCredencialComBancoPopulado(t *testing.T) {
	ctx := context.Background()
	url := databaseUntil(t, "migrations/0041")
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	const ana = "11111111-1111-1111-1111-111111111111"
	_, err = conn.Exec(ctx, `
		INSERT INTO users (id, subject, email, name, role) VALUES ('`+ana+`', 'kc|ana', 'ana@example.com', 'Ana', 'dev');
		INSERT INTO sandboxes (id, owner_id, blueprint, state, created_at) VALUES
			('sbx-nova', '`+ana+`', 'linux', 'running', now() - interval '1 day'),
			('sbx-velha', '`+ana+`', 'linux', 'suspended', now() - interval '40 days'),
			('sbx-refeita', '`+ana+`', 'linux', 'suspended', now() - interval '40 days');
		INSERT INTO audit_log (actor_id, actor, action, target, at) VALUES ('`+ana+`', 'Ana', 'sandbox.recover', 'sbx-refeita', now() - interval '5 days');
		INSERT INTO platform_limits (limits) VALUES ('{"idleSuspend": 0, "sandboxesPerUser": 7}')`)
	conn.Close(ctx)
	if err != nil {
		t.Fatal(err)
	}
	s, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	for id, days := range map[string]int{"sbx-nova": 29, "sbx-velha": -10, "sbx-refeita": 25} {
		c, err := s.AgentCredential(ctx, id)
		want := time.Now().Add(time.Duration(days) * 24 * time.Hour)
		if err != nil || c.BootExpires.Sub(want).Abs() > 2*time.Hour || c.RenewedAt != nil || c.Revoked || c.Generation != 0 {
			t.Errorf("%s: %+v %v", id, c, err)
		}
	}
	if l, err := s.Limits(ctx); err != nil || l.AgentTokenTTL != 0 || l.SandboxesPerUser != 7 {
		t.Errorf("limites: %+v %v", l, err)
	}
	if err := s.UpdateAgentCredential(ctx, "sbx-velha", func(c cp.AgentCredential) cp.AgentCredential { c.Generation = 1; return c }); err != nil {
		t.Error(err)
	}
}

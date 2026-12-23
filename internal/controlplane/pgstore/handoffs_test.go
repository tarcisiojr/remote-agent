package pgstore

import (
	"context"
	"errors"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
)

// Sair do time trava o membro e depois apaga a oferta. O aceite segue a mesma ordem:
// na inversa, um espera pelo outro, e o banco leva um segundo para desfazer um deles.
func TestAceiteESaidaDoTimeSemImpasse(t *testing.T) {
	ctx := context.Background()
	s := newStore(t).(*Store)
	ana, _ := s.UpsertUser(ctx, cp.User{Subject: "a", Email: "a", Name: "a"})
	bia, _ := s.UpsertUser(ctx, cp.User{Subject: "b", Email: "b", Name: "b"})
	now := time.Now()
	err := errors.Join(
		s.CreateTeam(ctx, cp.Team{ID: "web", Name: "Web"}),
		s.AddMember(ctx, "web", ana.ID, cp.TeamMember),
		s.AddMember(ctx, "web", bia.ID, cp.TeamMember),
		s.CreateSandbox(ctx, cp.Sandbox{ID: "sbx-a", OwnerID: ana.ID, TeamID: "web", Blueprint: "linux", State: cp.StateRunning}, cp.Quota{}),
		s.PutHandoff(ctx, cp.Handoff{ID: "hof", SandboxID: "sbx-a", OwnerID: ana.ID, UserID: bia.ID, TeamID: "web", Title: "t", Branch: "b", Commit: "c", Summary: "s", CreatedAt: now, ExpiresAt: now.Add(time.Hour)}),
	)
	if err != nil {
		t.Fatal(err)
	}
	// A primeira metade de RemoveMember.
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, "SELECT 1 FROM team_members WHERE team_id = 'web' AND user_id = $1 FOR UPDATE", bia.ID); err != nil {
		t.Fatal(err)
	}
	accepted := make(chan error, 1)
	go func() {
		accepted <- s.AcceptHandoff(ctx, "hof", now, cp.Sandbox{ID: "sbx-b", OwnerID: bia.ID, TeamID: "web", Blueprint: "linux", State: cp.StateProvisioning}, cp.SandboxBrief{FromID: ana.ID, FromName: "a", Text: "s", CreatedAt: now}, cp.Quota{})
	}()
	waiting(t, s, 1)
	// A segunda: a oferta tem de estar livre, sem espera.
	if _, err := tx.Exec(ctx, "SET LOCAL lock_timeout = '200ms'"); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, "DELETE FROM team_members WHERE team_id = 'web' AND user_id = $1", bia.ID); err != nil {
		t.Fatalf("sair do time esperou pelo aceite: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Errorf("saída do time: %v", err)
	}
	if err := <-accepted; !errors.Is(err, cp.ErrHandoffGone) {
		t.Errorf("aceite depois da saída: %v", err)
	}
}

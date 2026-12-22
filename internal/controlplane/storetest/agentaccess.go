package storetest

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
)

func testAgentCredential(t *testing.T, s cp.Store) {
	ctx := context.Background()
	u, _ := s.UpsertUser(ctx, cp.User{Subject: "cred", Email: "cred@x.com", Name: "Cris", Role: cp.RoleDev})
	for _, id := range []string{"sbx-cred", "sbx-cred2"} {
		if err := s.CreateSandbox(ctx, cp.Sandbox{ID: id, OwnerID: u.ID, Blueprint: "linux", State: cp.StateRunning}, cp.Quota{}); err != nil {
			t.Fatal(err)
		}
	}
	if c, err := s.AgentCredential(ctx, "sbx-cred"); err != nil || c.Generation != 0 || c.Current != "" {
		t.Errorf("sem credencial ainda: %+v %v", c, err)
	}
	same := func(c cp.AgentCredential) cp.AgentCredential { return c }
	if err := s.UpdateAgentCredential(ctx, "sbx-outra", same); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("sandbox que não existe: %v", err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	want := cp.AgentCredential{Current: "a", Pending: "b", Held: []string{"c", "d"}, Generation: 7, Start: 6, Revoked: true, RenewedAt: &now, BootExpires: now.Add(time.Hour), BootKey: "k1", BootSince: &now}
	if err := s.UpdateAgentCredential(ctx, "sbx-cred", func(cp.AgentCredential) cp.AgentCredential { return want }); err != nil {
		t.Fatal(err)
	}
	got, err := s.AgentCredential(ctx, "sbx-cred")
	if err != nil || got.RenewedAt == nil || !got.RenewedAt.Equal(now) || !got.BootExpires.Equal(want.BootExpires) || got.BootSince == nil || !got.BootSince.Equal(now) {
		t.Fatalf("%+v %v", got, err)
	}
	got.RenewedAt, got.BootExpires, got.BootSince = want.RenewedAt, want.BootExpires, want.BootSince
	if !reflect.DeepEqual(got, want) {
		t.Errorf("guardou %+v", got)
	}

	// Só quem não tem a chave a recebe.
	if err := s.UpdateAgentCredential(ctx, "sbx-cred2", func(c cp.AgentCredential) cp.AgentCredential { c.BootExpires = now; return c }); err != nil {
		t.Fatal(err)
	}
	if err := s.AdoptBootTokens(ctx, "k2"); err != nil {
		t.Fatal(err)
	}
	for id, key := range map[string]string{"sbx-cred": "k1", "sbx-cred2": "k2"} {
		if c, _ := s.AgentCredential(ctx, id); c.BootKey != key {
			t.Errorf("%s: chave %q", id, c.BootKey)
		}
	}

	// Trocas ao mesmo tempo acontecem uma depois da outra: nenhuma se perde.
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			if err := s.UpdateAgentCredential(ctx, "sbx-cred2", func(c cp.AgentCredential) cp.AgentCredential { c.Generation++; return c }); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if c, _ := s.AgentCredential(ctx, "sbx-cred2"); c.Generation != 10 {
		t.Errorf("geração: %d", c.Generation)
	}
	// A credencial vai embora com a sandbox.
	if err := s.DeleteSandbox(ctx, "sbx-cred"); err != nil {
		t.Fatal(err)
	}
	if c, err := s.AgentCredential(ctx, "sbx-cred"); err != nil || c.Generation != 0 {
		t.Errorf("apagada: %+v %v", c, err)
	}

	tr := cp.Trigger{ID: "trg-hash", OwnerID: u.ID, Provider: cp.ProviderGitLab, RepoURL: "https://gitlab.com/a/b", Blueprint: "linux", SecretHash: "velho"}
	if err := s.CreateTrigger(ctx, tr); err != nil {
		t.Fatal(err)
	}
	if err := s.SetTriggerSecretHash(ctx, tr.ID, "novo"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetTrigger(ctx, tr.ID); got.SecretHash != "novo" {
		t.Errorf("hash do gatilho: %q", got.SecretHash)
	}
}

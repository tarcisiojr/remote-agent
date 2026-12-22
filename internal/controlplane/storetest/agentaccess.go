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
	want := cp.AgentCredential{Current: "a", Pending: "b", Held: []string{"c", "d"}, Generation: 7, Start: 6, Revoked: true, RenewedAt: &now, BootExpires: now.Add(time.Hour), BootKey: "k1", BootSince: &now, Repeats: 2, RepeatedAt: &now}
	if err := s.UpdateAgentCredential(ctx, "sbx-cred", func(cp.AgentCredential) cp.AgentCredential { return want }); err != nil {
		t.Fatal(err)
	}
	got, err := s.AgentCredential(ctx, "sbx-cred")
	if err != nil || got.RenewedAt == nil || !got.RenewedAt.Equal(now) || !got.BootExpires.Equal(want.BootExpires) || got.BootSince == nil || !got.BootSince.Equal(now) || got.RepeatedAt == nil || !got.RepeatedAt.Equal(now) {
		t.Fatalf("%+v %v", got, err)
	}
	got.RenewedAt, got.BootExpires, got.BootSince, got.RepeatedAt = want.RenewedAt, want.BootExpires, want.BootSince, want.RepeatedAt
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
	if got, _ := s.GetTrigger(ctx, tr.ID); got.SecretDrawn {
		t.Error("o segredo de um gatilho novo sai da chave")
	}
	if err := s.MarkSecretDrawn(ctx, tr.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetTrigger(ctx, tr.ID); !got.SecretDrawn || got.SecretHash != "velho" {
		t.Errorf("gatilho de segredo sorteado: %+v", got)
	}
	if err := s.MarkSecretDrawn(ctx, "trg-nenhum"); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("gatilho que não existe: %v", err)
	}

	if got, err := s.KeyFingerprint(ctx); err != nil || got != "" {
		t.Errorf("banco novo: %q %v", got, err)
	}
	for _, fingerprint := range []string{"f1", "f2"} {
		if err := s.SetKeyFingerprint(ctx, fingerprint); err != nil {
			t.Fatal(err)
		}
		if got, err := s.KeyFingerprint(ctx); err != nil || got != fingerprint {
			t.Errorf("impressão da chave: %q %v", got, err)
		}
	}
}

package controlplane_test

import (
	"context"
	"errors"
	"testing"

	cp "remote-agents/internal/controlplane"
)

func TestWebhookSecret(t *testing.T) {
	a := setupAuto(t, fakeAccounts{username: "ana"})
	ctx := context.Background()
	for _, repo := range []string{"https://github.com/grupo/api", "https://gitlab.com/grupo/api"} {
		tr, created, err := a.auto.CreateTrigger(ctx, a.ana, cp.CreateTriggerRequest{RepoURL: repo, Blueprint: "linux-claude"})
		if err != nil {
			t.Fatal(err)
		}
		if _, secret, err := a.auto.WebhookSecret(ctx, a.ana, tr.ID); err != nil || secret != created {
			t.Errorf("%s: o dono deveria rever o mesmo segredo: %v", repo, err)
		}
		// Nem um administrador vê: o segredo permite agir com a conta do dono.
		other := cp.User{ID: "outra", Role: cp.RoleAdmin}
		if _, _, err := a.auto.WebhookSecret(ctx, other, tr.ID); !errors.Is(err, cp.ErrNotFound) {
			t.Errorf("%s: segredo mostrado a outra pessoa: %v", repo, err)
		}
	}
}

package automation_test

import (
	"context"
	"errors"
	"testing"

	"remote-agents/internal/controlplane/cptest"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/automation"
)

func TestWebhookSecret(t *testing.T) {
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	ctx := context.Background()
	for _, repo := range []string{"https://github.com/grupo/api", "https://gitlab.com/grupo/api"} {
		tr, created, err := a.Auto.CreateTrigger(ctx, a.Ana, automation.CreateTriggerRequest{RepoURL: repo, Blueprint: "linux-claude"})
		if err != nil {
			t.Fatal(err)
		}
		if _, secret, err := a.Auto.WebhookSecret(ctx, a.Ana, tr.ID); err != nil || secret != created {
			t.Errorf("%s: o dono deveria rever o mesmo segredo: %v", repo, err)
		}
		// Nem um administrador vê: o segredo permite agir com a conta do dono.
		other := cp.User{ID: "outra", Role: cp.RoleAdmin}
		if _, _, err := a.Auto.WebhookSecret(ctx, other, tr.ID); !errors.Is(err, cp.ErrNotFound) {
			t.Errorf("%s: segredo mostrado a outra pessoa: %v", repo, err)
		}
	}
}

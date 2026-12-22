package automation

import (
	"context"
	"fmt"

	cp "remote-agents/internal/controlplane"
)

// WebhookSecret devolve o gatilho e o segredo do webhook para o dono configurar
// o servidor de código. Só o dono pode: com o segredo, dá para forjar eventos
// que fazem o agente agir com a conta dele.
func (a *Service) WebhookSecret(ctx context.Context, user cp.User, id string) (cp.Trigger, string, error) {
	t, err := a.trigger(ctx, user, cp.ReadTriggerSecret, id)
	if err != nil {
		return cp.Trigger{}, "", err
	}
	secret := a.hookSecret(id)
	// Gatilhos antigos do GitLab têm um segredo sorteado, guardado só como hash.
	if t.Provider == cp.ProviderGitLab && hashSecret(secret) != t.SecretHash {
		return cp.Trigger{}, "", fmt.Errorf("%w: o token deste gatilho não pode mais ser mostrado; remova o gatilho e crie outro", cp.ErrInvalidInput)
	}
	a.svc.Audit(ctx, user, "trigger.secret", id, "")
	return t, secret, nil
}

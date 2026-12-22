package automation

import (
	"context"
	"errors"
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

// AdoptKeys passa os gatilhos ao segredo da chave atual, enquanto a anterior ainda
// é aceita. Sem isso, o hash guardado manteria valendo o segredo de uma chave que
// já saiu. Os sorteados não derivam de chave nenhuma e ficam como estão.
func (a *Service) AdoptKeys(ctx context.Context) error {
	if len(a.keys.Previous) == 0 {
		return nil
	}
	triggers, err := a.store.ListTriggers(ctx, cp.Everything)
	if err != nil {
		return err
	}
	for _, t := range triggers {
		secrets := a.hookSecrets(t.ID)
		if t.SecretHash != hashSecret(secrets[1]) {
			continue
		}
		if err := a.store.SetTriggerSecretHash(ctx, t.ID, hashSecret(secrets[0])); err != nil && !errors.Is(err, cp.ErrNotFound) {
			return err
		}
	}
	return nil
}

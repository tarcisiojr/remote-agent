package automation

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"strings"

	cp "remote-agents/internal/controlplane"
)

// WebhookSecret devolve o gatilho e o segredo do webhook para o dono configurar
// o servidor de código. Só o dono pode: com o segredo, dá para forjar eventos
// que fazem o agente agir com a conta dele.
func (a *Service) WebhookSecret(ctx context.Context, user cp.User, id string) (cp.Trigger, string, error) {
	t, err := a.ownTrigger(ctx, user, id)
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

// VerifyHook confere o segredo enviado pelo GitLab em tempo constante.
func (a *Service) VerifyHook(ctx context.Context, triggerID, secret string) (cp.Trigger, error) {
	t, err := a.store.GetTrigger(ctx, triggerID)
	if err != nil {
		return cp.Trigger{}, cp.ErrNotFound
	}
	if t.Provider != cp.ProviderGitLab || subtle.ConstantTimeCompare([]byte(hashSecret(secret)), []byte(t.SecretHash)) != 1 {
		return cp.Trigger{}, cp.ErrForbidden
	}
	return t, nil
}

// VerifySignature confere a assinatura do GitHub (X-Hub-Signature-256) sobre o corpo.
func (a *Service) VerifySignature(ctx context.Context, triggerID string, body []byte, signature string) (cp.Trigger, error) {
	t, err := a.store.GetTrigger(ctx, triggerID)
	if err != nil || t.Provider != cp.ProviderGitHub {
		return cp.Trigger{}, cp.ErrNotFound
	}
	got, err := hex.DecodeString(strings.TrimPrefix(signature, "sha256="))
	mac := hmac.New(sha256.New, []byte(a.hookSecret(t.ID)))
	mac.Write(body)
	if err != nil || !hmac.Equal(got, mac.Sum(nil)) {
		return cp.Trigger{}, cp.ErrForbidden
	}
	return t, nil
}

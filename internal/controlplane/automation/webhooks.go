package automation

import (
	"context"
	"errors"
	"fmt"
	"slices"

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
	if drawnSecret(t) { // só há o hash dele
		return cp.Trigger{}, "", fmt.Errorf("%w: o token deste gatilho não pode mais ser mostrado; remova o gatilho e crie outro", cp.ErrInvalidInput)
	}
	a.svc.Audit(ctx, user, "trigger.secret", id, "")
	return t, a.hookSecret(id), nil
}

// drawnSecret diz se o segredo do gatilho é um sorteado, dos gatilhos antigos do
// GitLab. O hash dos outros não serve para nada: quem os confere é a chave.
func drawnSecret(t cp.Trigger) bool { return t.SecretDrawn && t.SecretHash != "" }

// AdoptKeys compara a chave de agora com a da última partida. O segredo dos
// gatilhos sai da chave, então o de uma que não está mais na configuração já não
// é aceito; aqui o administrador fica sabendo do que falta fazer.
func (a *Service) AdoptKeys(ctx context.Context) error {
	last, err := a.store.KeyFingerprint(ctx)
	if err != nil {
		return err
	}
	current, previous := a.keys.Fingerprints()
	switch last {
	case current:
		return nil
	case "":
		err = a.markDrawnSecrets(ctx)
	case previous:
		a.log.InfoContext(ctx, "a AGENT_KEY mudou, e a anterior ainda é aceita; troque o segredo dos webhooks antes de retirá-la")
		a.svc.Audit(ctx, cp.Platform, "platform.key_changed", "AGENT_KEY", "a anterior ainda é aceita")
	default:
		a.log.WarnContext(ctx, "a AGENT_KEY mudou sem a anterior em AGENT_KEY_PREVIOUS: os webhooks com o segredo antigo são recusados até o dono de cada gatilho copiar o novo. Se a chave não vazou, ponha a antiga em AGENT_KEY_PREVIOUS e reinicie, para aceitá-los enquanto isso")
		a.svc.Audit(ctx, cp.Platform, "platform.key_changed", "AGENT_KEY", "sem a anterior: os webhooks com o segredo antigo são recusados")
	}
	if err != nil {
		return err
	}
	return a.store.SetKeyFingerprint(ctx, current)
}

// markDrawnSecrets separa, na primeira partida que confere a chave, os segredos
// sorteados dos que saem dela. Depois disso, um hash que não confere é só o de uma
// chave que saiu.
func (a *Service) markDrawnSecrets(ctx context.Context) error {
	triggers, err := a.store.ListTriggers(ctx, cp.Everything)
	if err != nil {
		return err
	}
	for _, t := range triggers {
		derived := slices.ContainsFunc(a.hookSecrets(t.ID), func(secret string) bool { return hashSecret(secret) == t.SecretHash })
		if t.Provider != cp.ProviderGitLab || t.SecretHash == "" || derived {
			continue
		}
		a.log.WarnContext(ctx, "o segredo deste gatilho do GitLab não sai da AGENT_KEY de agora e continua aceito: ele é antigo ou de uma chave trocada antes desta versão. Se ela vazou, apague o gatilho e crie outro", "gatilho", t.ID)
		if err := a.store.MarkSecretDrawn(ctx, t.ID); err != nil && !errors.Is(err, cp.ErrNotFound) {
			return err
		}
	}
	return nil
}

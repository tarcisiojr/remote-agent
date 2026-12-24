package main

import (
	"context"
	"errors"
	"log/slog"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/access"
	"remote-agents/internal/controlplane/notify"
	"remote-agents/internal/controlplane/pgstore"
	"remote-agents/internal/controlplane/secrets"
)

// command roda uma tarefa de quem cuida do servidor, em vez de atender a plataforma.
func command(log *slog.Logger, args []string) error {
	if len(args) != 2 || args[0] != "second-factor-reset" {
		return errors.New("uso: controlplane second-factor-reset <e-mail>")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	store, err := pgstore.OpenBeside(ctx, must("CP_DATABASE_URL"))
	if err != nil {
		return err
	}
	defer store.Close()
	vault := secrets.NewStore(secrets.NewVault(must("CP_OPENBAO_URL"), must("OPENBAO_TOKEN")))
	return resetSecondFactor(ctx, log, store, vault, args[1])
}

// resetSecondFactor zera o segundo fator de uma conta com senha: é a saída de quem é o único
// administrador e perdeu o celular e os códigos.
func resetSecondFactor(ctx context.Context, log *slog.Logger, store cp.Store, vault *secrets.Store, email string) error {
	logins := access.New(storeAudit{store, log}, store, vault)
	chat := notify.New(vault)
	logins.Notify = func(userID, text string) {
		if err := chat.Notify(ctx, userID, text); err != nil {
			log.Warn("aviso não entregue", "usuario", userID, "erro", err)
		}
	}
	if err := logins.ResetFactorOnServer(ctx, email); err != nil {
		return err
	}
	log.Info("segundo fator zerado; os logins da pessoa foram encerrados")
	return nil
}

// storeAudit registra na auditoria sem o resto da plataforma no ar.
type storeAudit struct {
	store cp.Store
	log   *slog.Logger
}

func (a storeAudit) Audit(ctx context.Context, actor cp.User, action, target, detail string) {
	if err := a.store.AppendAudit(ctx, cp.NewAudit(actor, action, target, detail)); err != nil {
		a.log.Error("falha ao registrar auditoria", "acao", action, "erro", err)
	}
}

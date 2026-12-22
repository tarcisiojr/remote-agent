package connections

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/scm"
)

// importedID é o id da conta que veio do formato antigo. É sempre o mesmo para
// a pessoa e o servidor: importar de novo não cria outra.
func importedID(ownerID, provider string) string {
	sum := sha256.Sum256([]byte("conta:" + ownerID + ":" + provider))
	return fmt.Sprintf("con-%x", sum[:8])
}

// Import traz para o formato novo a conta única que cada pessoa tinha por
// servidor. Pode parar em qualquer ponto e recomeçar: cada passo confere o que
// já foi feito, e a pessoa só deixa de estar pendente no fim.
func (s *Service) Import(ctx context.Context) error {
	people, err := s.store.PendingImports(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, id := range people {
		err := s.importPerson(ctx, id)
		if errors.Is(err, cp.ErrSecretsUnavailable) {
			return errors.Join(append(errs, err)...) // com o cofre fora, as outras também falhariam
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("contas de %s: %w", id, err))
		}
	}
	return errors.Join(errs...)
}

// KeepImporting repete Import a cada interval até nada ficar pendente.
func (s *Service) KeepImporting(ctx context.Context, interval time.Duration) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(interval):
		}
		err := s.Import(ctx)
		if err == nil {
			s.log.Info("contas de código importadas")
			return
		}
		s.log.Warn("as contas de código antigas ainda não foram importadas; vou tentar de novo", "erro", err)
	}
}

func (s *Service) importPerson(ctx context.Context, ownerID string) error {
	defer s.lock(ownerID)()
	for _, p := range s.scm {
		if err := s.importAccount(ctx, ownerID, p.ID); err != nil {
			return err
		}
	}
	if err := s.bindOld(ctx, ownerID); err != nil {
		return err
	}
	return s.store.FinishImport(ctx, ownerID)
}

// importAccount cria o registro, copia o token e só então apaga o antigo.
func (s *Service) importAccount(ctx context.Context, ownerID, provider string) error {
	old, err := s.vault.LegacyAccount(ctx, ownerID, provider)
	if err != nil {
		return fmt.Errorf("%w: %w", cp.ErrSecretsUnavailable, err)
	}
	if old.Token == "" {
		return nil
	}
	c, err := s.store.GetConnection(ctx, importedID(ownerID, provider))
	if errors.Is(err, cp.ErrNotFound) {
		c, err = s.importRecord(ctx, old.Connection)
	}
	if err != nil {
		return err
	}
	// Se a pessoa já trocou o token da conta importada, o novo fica.
	token, err := s.vault.ConnectionToken(ctx, c)
	if err == nil && token == "" {
		err = s.vault.SetConnectionToken(ctx, c, old.Token)
	}
	if err == nil {
		err = s.vault.DeleteLegacyAccount(ctx, ownerID, provider)
	}
	if err != nil {
		return fmt.Errorf("%w: %w", cp.ErrSecretsUnavailable, err)
	}
	return nil
}

func (s *Service) importRecord(ctx context.Context, c cp.Connection) (cp.Connection, error) {
	c.ID, c.BaseURL = importedID(c.OwnerID, c.Provider), scm.NormalizeBaseURL(c.BaseURL)
	var err error
	if c.Name, err = s.name(ctx, c, ""); err != nil {
		return cp.Connection{}, err
	}
	if err := s.store.CreateConnection(ctx, c, 0); err != nil {
		return cp.Connection{}, err
	}
	s.audit.Audit(ctx, cp.Platform, "connection.import", c.ID, describe(c))
	return s.store.GetConnection(ctx, c.ID)
}

// bindOld liga os gatilhos e as sandboxes antigos à conta que já usavam. Só
// quando há uma única do servidor: com mais, escolher seria adivinhar.
func (s *Service) bindOld(ctx context.Context, ownerID string) error {
	conns, err := s.store.ListConnections(ctx, ownerID)
	if err != nil {
		return err
	}
	only := func(repoURL string) (cp.Connection, bool) {
		var found cp.Connection
		n := 0
		for _, c := range conns {
			if scm.SameHost(repoURL, c.BaseURL) {
				found, n = c, n+1
			}
		}
		return found, n == 1
	}
	sandboxes, triggers, err := s.resources(ctx, ownerID)
	if err != nil {
		return err
	}
	var errs []error
	for _, t := range triggers {
		c, ok := only(t.RepoURL)
		// Um gatilho de repositório só usa contas do servidor que o aciona.
		_, fromRepo := s.scm.ByID(t.Provider)
		if ok && t.ConnectionID == "" && (!fromRepo || t.Provider == c.Provider) {
			errs = append(errs, alreadyBound(s.store.SetTriggerConnection(ctx, t.ID, "", c.ID)))
		}
	}
	for _, sb := range sandboxes {
		if c, ok := only(sb.RepoURL); ok && sb.ConnectionID == "" {
			errs = append(errs, alreadyBound(s.store.SetSandboxConnection(ctx, sb.ID, "", c.ID)))
		}
	}
	return errors.Join(errs...)
}

// alreadyBound aceita o recurso que alguém já ligou a uma conta, ou apagou.
func alreadyBound(err error) error {
	if errors.Is(err, cp.ErrConflict) || errors.Is(err, cp.ErrNotFound) {
		return nil
	}
	return err
}

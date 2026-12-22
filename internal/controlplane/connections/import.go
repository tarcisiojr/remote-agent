package connections

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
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
		if err == nil {
			continue
		}
		errs = append(errs, fmt.Errorf("contas de %s: %w", id, err))
		// O segredo ilegível de uma pessoa não segura as outras. Com o cofre todo
		// fora, cada uma só somaria mais uma espera.
		if errors.Is(err, cp.ErrSecretsUnavailable) {
			if err := s.vault.Reachable(ctx); err != nil {
				return errors.Join(append(errs, err)...)
			}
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
			s.log.InfoContext(ctx, "contas de código importadas")
			return
		}
		s.log.WarnContext(ctx, "as contas de código antigas ainda não foram importadas; vou tentar de novo", "erro", err)
	}
}

// importPerson copia os tokens, liga o que é antigo às contas e só então apaga o
// formato antigo: até lá, é ele que diz em que servidor cada conta estava.
func (s *Service) importPerson(ctx context.Context, ownerID string) error {
	defer s.lock(ownerID)()
	for _, p := range s.scm {
		old, err := s.vault.LegacyAccount(ctx, ownerID, p.ID)
		if err != nil {
			return fmt.Errorf("%w: %w", cp.ErrSecretsUnavailable, err)
		}
		if old.Token == "" {
			continue
		}
		if err := s.importAccount(ctx, old); err != nil {
			return err
		}
		if err := s.bindOld(ctx, old.Connection); err != nil {
			return err
		}
		if err := s.vault.DeleteLegacyAccount(ctx, ownerID, p.ID); err != nil {
			return fmt.Errorf("%w: %w", cp.ErrSecretsUnavailable, err)
		}
	}
	return s.store.FinishImport(ctx, ownerID)
}

// importAccount cria o registro e copia o token.
func (s *Service) importAccount(ctx context.Context, old cp.GitAccount) error {
	c, err := s.store.GetConnection(ctx, importedID(old.OwnerID, old.Provider))
	if errors.Is(err, cp.ErrNotFound) {
		c, err = s.importRecord(ctx, old.Connection)
	}
	if err != nil {
		return err
	}
	if c.BaseURL != scm.NormalizeBaseURL(old.BaseURL) || !strings.EqualFold(c.Username, old.Username) {
		// A pessoa confirmou que a conta passaria a ser outra: o token antigo não
		// serve para ela, nem pode ir ao servidor novo.
		s.log.WarnContext(ctx, "token antigo descartado: a conta importada já é de outro usuário ou servidor", "conexao", c.ID)
		s.audit.Audit(ctx, cp.Platform, "connection.import", c.ID, fmt.Sprintf("token de %s em %s descartado; a conta já é %s", old.Username, scm.Host(old.BaseURL), describe(c)))
		return nil
	}
	// Se a pessoa já trocou o token da conta importada, o novo fica.
	token, err := s.vault.ConnectionToken(ctx, c)
	if err == nil && token == "" {
		err = s.vault.SetConnectionToken(ctx, c, old.Token)
	}
	if err != nil {
		return fmt.Errorf("%w: %w", cp.ErrSecretsUnavailable, err)
	}
	return nil
}

func (s *Service) importRecord(ctx context.Context, c cp.Connection) (cp.Connection, error) {
	c.ID, c.BaseURL = importedID(c.OwnerID, c.Provider), scm.NormalizeBaseURL(c.BaseURL)
	c.Repositories = cp.AllRepos // era assim no formato antigo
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

// bindOld liga à conta importada os gatilhos e as sandboxes que já usavam old.
// Vale mesmo que a pessoa tenha conectado outra no servidor, ou mudado esta:
// então eles pedem uma escolha, em vez de trocar de identidade.
func (s *Service) bindOld(ctx context.Context, old cp.Connection) error {
	sandboxes, triggers, err := s.resources(ctx, old.OwnerID)
	if err != nil {
		return err
	}
	id := importedID(old.OwnerID, old.Provider)
	var errs []error
	for _, t := range triggers {
		// Um gatilho de repositório só usa contas do servidor que o aciona.
		if t.ConnectionID == "" && scm.SameHost(t.RepoURL, old.BaseURL) && cp.CheckTriggerServer(s.scm, t.Provider, old) == nil {
			errs = append(errs, alreadyBound(s.store.SetTriggerConnection(ctx, t.ID, "", id)))
		}
	}
	for _, sb := range sandboxes {
		if sb.ConnectionID == "" && scm.SameHost(sb.RepoURL, old.BaseURL) {
			errs = append(errs, alreadyBound(s.store.SetSandboxConnection(ctx, sb.ID, "", id)))
		}
	}
	return errors.Join(errs...)
}

// dropLegacy termina com o formato antigo da conta c, que está sendo apagada.
// Senão, uma importação ainda pendente a traria de volta, ou deixaria o que a
// usava passar a outra conta.
func (s *Service) dropLegacy(ctx context.Context, c cp.Connection) error {
	old, err := s.vault.LegacyAccount(ctx, c.OwnerID, c.Provider)
	if err == nil && old.Token != "" {
		if err := s.bindOld(ctx, old.Connection); err != nil {
			return err
		}
		err = s.vault.DeleteLegacyAccount(ctx, c.OwnerID, c.Provider)
	}
	if err != nil {
		return fmt.Errorf("%w: %w", cp.ErrSecretsUnavailable, err)
	}
	return nil
}

// alreadyBound aceita o recurso que alguém já ligou a uma conta, ou apagou.
func alreadyBound(err error) error {
	if errors.Is(err, cp.ErrConflict) || errors.Is(err, cp.ErrNotFound) {
		return nil
	}
	return err
}

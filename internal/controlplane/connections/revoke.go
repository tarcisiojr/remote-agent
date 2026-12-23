package connections

import (
	"context"
	"errors"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/scm"
)

// O que houve com o acesso no servidor de código quando a conta foi apagada.
const (
	// RevocationDone indica que o servidor não aceita mais os tokens.
	RevocationDone = "revoked"
	// RevocationFailed indica que o servidor não confirmou: a pessoa precisa
	// revogar a aplicação nele.
	RevocationFailed = "failed"
	// RevocationManual é a do token pessoal, que só a pessoa revoga.
	RevocationManual = "manual"
)

// Disconnected é o que resta fazer depois de apagar a conta.
type Disconnected struct {
	Revocation string `json:"revocation"`
}

const revokeLimit = 20 * time.Second

// grantOf são os tokens da conta, se ela tem uma autorização e o cofre responde:
// servem para revogá-la, e a falta deles não impede de apagar nem de trocar. Os de
// uma cópia restaurada não voltam: a plataforma de origem ainda os usa.
func (s *Service) grantOf(ctx context.Context, c cp.Connection) cp.CodeGrant {
	if c.Auth != cp.AuthOAuth || c.Reconnect == cp.ReconnectRestored {
		return cp.CodeGrant{}
	}
	g, err := s.grant(ctx, c)
	if err != nil {
		s.log.WarnContext(ctx, "o cofre não devolveu a autorização a revogar", "conexao", c.ID, "erro", err)
	}
	return g
}

// revoke encerra a autorização no servidor de código. Só não dá erro com a prova de
// que ela acabou: a recusa de uma renovação pode ser só de um token já gasto.
func (s *Service) revoke(ctx context.Context, c cp.Connection, g cp.CodeGrant) error {
	if g.Access == "" {
		return errors.New("a plataforma não tem mais os tokens desta autorização")
	}
	ctx, cancel := context.WithTimeout(ctx, revokeLimit)
	defer cancel()
	p, app, err := s.credentials(ctx, g.AppID)
	if err != nil {
		return err
	}
	grant := scm.Grant{Access: g.Access, Refresh: g.Refresh}
	if !s.oauth.Now().Before(g.ExpiresAt) && g.Refresh != "" {
		// O GitHub só revoga com um acesso que ainda valha.
		if grant, err = p.OAuth.Renew(ctx, app, g.Refresh); err != nil && !errors.Is(err, scm.ErrNoExpiry) {
			return err
		}
	}
	// Outra conta pode usar a mesma autorização, ou não se sabe de quem ela é: nesses
	// casos só saem estes tokens.
	used, err := s.store.GrantInUse(ctx, g.AppID, c.Username)
	if err != nil {
		return err
	}
	return p.OAuth.Revoke(ctx, app, grant, c.Username != "" && !used)
}

// revokeLater encerra em segundo plano a autorização que foi trocada ou não
// chegou a valer.
func (s *Service) revokeLater(ctx context.Context, c cp.Connection, g cp.CodeGrant) {
	if g.Access == "" {
		return
	}
	s.oauth.work.Go(func() {
		if err := s.revoke(context.WithoutCancel(ctx), c, g); err != nil {
			s.log.WarnContext(ctx, "uma autorização sem uso continua no servidor de código", "conexao", c.ID, "erro", err)
		}
	})
}

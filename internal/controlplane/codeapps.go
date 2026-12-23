package controlplane

import (
	"context"
	"fmt"
	"time"

	"remote-agents/internal/controlplane/scm"
)

// CodeApp é a aplicação OAuth que quem administra cadastrou num servidor de
// código. O segredo fica só no cofre e não volta por nenhuma rota.
type CodeApp struct {
	ID       string `json:"id"`
	Provider string `json:"provider"`
	BaseURL  string `json:"baseUrl"`
	ClientID string `json:"clientId"`
	// Slug é o nome do GitHub App no endereço dele; vazio no GitLab.
	Slug      string    `json:"slug"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// InstallURL é onde se escolhem os repositórios do GitHub App; vazio sem o nome dele.
func (a CodeApp) InstallURL() string { return scm.InstallURL(a.BaseURL, a.Slug) }

// CodeAppStore guarda as aplicações, sem os segredos.
type CodeAppStore interface {
	// CodeApps traz as aplicações por endereço.
	CodeApps(ctx context.Context) ([]CodeApp, error)
	// CreateCodeApp devolve ErrConflict se o servidor já tem uma.
	CreateCodeApp(ctx context.Context, a CodeApp) error
	// SetCodeAppSlug troca o nome do App; ErrNotFound se a aplicação não existe.
	SetCodeAppSlug(ctx context.Context, id, slug string) error
	// DeleteCodeApp apaga a aplicação e marca as contas dela com ReconnectAppGone.
	// Devolve o dono de cada uma.
	DeleteCodeApp(ctx context.Context, id string) ([]string, error)
	// CodeAppUses é quantas contas cada aplicação autorizou.
	CodeAppUses(ctx context.Context) (map[string]int, error)
	// SetReconnect marca que a conta precisa de outra autorização, e diz se mudou:
	// só na primeira vez, e só se ela ainda é da aplicação appID.
	SetReconnect(ctx context.Context, connectionID, appID, reason string) (bool, error)
	// GrantInUse diz se alguma conta usa a autorização da aplicação por username.
	GrantInUse(ctx context.Context, appID, username string) (bool, error)
}

// CodeGrant são os tokens de uma conta conectada por uma aplicação.
type CodeGrant struct {
	// AppID é a aplicação que os recebeu: só ela os renova.
	AppID   string
	Access  string
	Refresh string
	// RenewAt é quando renovar, com folga antes de ExpiresAt.
	RenewAt, ExpiresAt time.Time
}

// Formas de credencial de uma conta.
const (
	AuthToken = "token"
	AuthOAuth = "oauth"
)

// Motivos de uma conta precisar de outra autorização.
const (
	// ReconnectRefused indica que o servidor recusou a renovação: a pessoa revogou
	// o acesso, ele venceu, ou a plataforma caiu depois de gastar o token.
	ReconnectRefused = "refused"
	// ReconnectAppGone indica que a aplicação foi apagada da plataforma.
	ReconnectAppGone = "app_gone"
	// ReconnectRestored indica que a conta voltou de um backup.
	ReconnectRestored = "restored"
)

// AccountReconnect indica uma conta que precisa de outra autorização.
const AccountReconnect = "connection_reconnect"

// ReconnectNeeded é o erro de quem usa uma conta que precisa de outra
// autorização. Como em TokenMissing, não diz o nome dela.
func ReconnectNeeded(c Connection) error {
	why := map[string]string{
		ReconnectAppGone:  "a aplicação que a autorizava foi apagada",
		ReconnectRestored: "a plataforma foi restaurada de um backup",
	}[c.Reconnect]
	if why == "" {
		why = "o acesso venceu ou foi revogado"
	}
	return &AccountMissingError{c.Provider, AccountReconnect, fmt.Sprintf("a conta de código usada aqui precisa ser conectada de novo em %s (%s); quem é dono dela faz isso em Configurações → Contas de código", scm.Host(c.BaseURL), why)}
}

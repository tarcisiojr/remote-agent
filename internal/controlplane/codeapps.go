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
	Slug string `json:"slug"`
	// HasKey diz que o cofre tem a chave privada do GitHub App: com ela, um time usa a
	// instalação do App como robô.
	HasKey    bool      `json:"hasKey"`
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
	// SetCodeAppKey marca que a aplicação tem a chave privada, com o nome que o servidor
	// disse que ela tem; ErrNotFound se ela não existe.
	SetCodeAppKey(ctx context.Context, id, slug string) error
	// DeleteCodeApp apaga a aplicação, marca as contas dela com ReconnectAppGone e as
	// devolve.
	DeleteCodeApp(ctx context.Context, id string) ([]Connection, error)
	// CodeAppUses é quantas contas cada aplicação autorizou.
	CodeAppUses(ctx context.Context) (map[string]int, error)
	// SetReconnect marca que a conta precisa de outra autorização, e diz se mudou:
	// só na primeira vez, e só se ela ainda é da aplicação appID.
	SetReconnect(ctx context.Context, connectionID, appID, reason string) (bool, error)
	// AppRobots são as contas de time por App instalado, de todos os times.
	AppRobots(ctx context.Context) ([]Connection, error)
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
	// AuthInstallation é a de um GitHub App instalado, só em conta de time. Ela não tem
	// credencial guardada: a chave do App pede um token para cada repositório.
	AuthInstallation = "installation"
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
	// ReconnectSuspended indica que a instalação do App foi suspensa no servidor.
	ReconnectSuspended = "suspended"
	// ReconnectRemoved indica que o App foi desinstalado.
	ReconnectRemoved = "removed"
	// ReconnectRenamed indica que o App mudou de nome: a conta agiria como outro usuário.
	ReconnectRenamed = "renamed"
)

// AccountReconnect indica uma conta que precisa de outra autorização.
const AccountReconnect = "connection_reconnect"

// ReconnectNeeded é o erro de quem usa uma conta que precisa de outra
// autorização. Como em TokenMissing, não diz o nome dela.
func ReconnectNeeded(c Connection) error {
	if c.Auth == AuthInstallation {
		return &AccountMissingError{c.Provider, AccountReconnect, fmt.Sprintf("a conta do time em %s parou: %s; quem cuida do time a retoma em Times", scm.Host(c.BaseURL), StoppedInstallation(c.Reconnect))}
	}
	why := map[string]string{
		ReconnectAppGone:  "a aplicação que a autorizava foi apagada",
		ReconnectRestored: "a plataforma foi restaurada de um backup",
	}[c.Reconnect]
	if why == "" {
		why = "o acesso venceu ou foi revogado"
	}
	return &AccountMissingError{c.Provider, AccountReconnect, fmt.Sprintf("a conta de código usada aqui precisa ser conectada de novo em %s (%s); quem é dono dela faz isso em Configurações → Contas de código", scm.Host(c.BaseURL), why)}
}

// StoppedInstallation diz por que uma conta por App instalado parou.
func StoppedInstallation(reason string) string {
	switch reason {
	case ReconnectSuspended:
		return "a instalação do App foi suspensa no servidor"
	case ReconnectRemoved:
		return "o App foi desinstalado no servidor"
	case ReconnectRenamed:
		return "o App mudou de nome, e ela agiria como outro usuário"
	case ReconnectAppGone:
		return "a aplicação dela foi apagada da plataforma"
	case ReconnectRestored:
		return "a plataforma foi restaurada de um backup, e falta alguém confirmar a instalação"
	}
	return "a instalação do App não vale mais"
}

// RepoNotInstalled é o erro de quem usa a conta por App num repositório que a
// instalação deixou de alcançar. Os outros repositórios da conta continuam.
func RepoNotInstalled(c Connection, repoURL string) error {
	return &AccountMissingError{c.Provider, AccountOutside, fmt.Sprintf("a instalação do App não alcança mais %s; quem administra o repositório em %s pode incluí-lo de novo nela. Se ele foi apagado e criado de novo, quem cuida do time precisa confirmar a instalação em Times", RepoName(repoURL), scm.Host(c.BaseURL))}
}

// RepoReplaced é o erro de quem usa a conta por App num caminho que não é mais o do
// repositório que alguém provou administrar.
func RepoReplaced(c Connection, repoURL string) error {
	return &AccountMissingError{c.Provider, AccountOutside, fmt.Sprintf("%s mudou de nome ou de dono, ou é outro repositório no mesmo endereço; quem cuida do time precisa confirmar a instalação em Times, provando de novo que o administra", RepoName(repoURL))}
}

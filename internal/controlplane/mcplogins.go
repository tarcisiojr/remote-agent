package controlplane

import (
	"context"
	"slices"
	"strings"
	"time"
)

// Este arquivo diz o que é a conexão de uma pessoa a um servidor MCP que pede o login de cada
// uma (ADR 0061). Os tokens ficam só no cofre.

// De onde vem a credencial de um servidor MCP.
const (
	MCPHeaders = "headers"
	MCPOAuth   = "oauth"
)

const (
	maxMCPScopes    = 100
	maxMCPScopeSize = 200
)

// CleanMCPScopes deixa só as permissões bem escritas (RFC 6749, 3.3), sem repetir, até o limite.
// O que vem de um servidor aparece na tela e vai numa URL.
func CleanMCPScopes(list []string) []string {
	out := []string{}
	for _, s := range list {
		bad := func(r rune) bool { return r <= ' ' || r > '~' || r == '"' || r == '\\' }
		if s != "" && len(s) <= maxMCPScopeSize && !strings.ContainsFunc(s, bad) && !slices.Contains(out, s) && len(out) < maxMCPScopes {
			out = append(out, s)
		}
	}
	return out
}

// Por que uma conexão espera a pessoa autorizar de novo.
const (
	// MCPLoginRefused é a renovação que o servidor de login recusou.
	MCPLoginRefused = "refused"
	// MCPLoginExpired é o acesso que venceu, sem como renovar.
	MCPLoginExpired = "expired"
	// MCPLoginClient é o cadastro da plataforma que mudou ou deixou de valer.
	MCPLoginClient = "client"
	// MCPLoginUnsaved é a autorização que o cofre não guardou.
	MCPLoginUnsaved = "unsaved"
)

// MCPProblemClient é o client informado que o servidor de login passou a recusar.
const MCPProblemClient = "client"

// MCPLogin é a conexão de uma pessoa a um servidor MCP. Ela é só dela: vale nas sandboxes de
// que ela é dona.
type MCPLogin struct {
	ID       string
	ServerID string
	UserID   string
	// URL e Issuer são o endereço e o servidor de login de quando ela autorizou: para outros,
	// a conexão não vale.
	URL, Issuer string
	// Scopes é o que ela autorizou; Wanted, o que faltou num uso.
	Scopes, Wanted []string
	// Reconnect é por que ela precisa autorizar de novo; vazio, não precisa.
	Reconnect string
	// EndsAt é quando o acesso acaba, se não há como renová-lo.
	EndsAt *time.Time
	// Unattended é a escolha da pessoa de usá-la nas tarefas sem ninguém por perto.
	Unattended           bool
	CreatedAt, UpdatedAt time.Time
}

// Serves diz se a conexão é deste endereço e deste servidor de login.
func (l MCPLogin) Serves(s MCPServer) bool {
	return s.Auth == MCPOAuth && l.ServerID == s.ID && l.URL == s.URL && l.Issuer != "" && l.Issuer == s.Issuer
}

// MCPApp é a plataforma cadastrada num servidor de login. Só vale nele.
type MCPApp struct {
	ID, Secret string
	// Issuer é o servidor de login; vazio num client informado e ainda não aprovado.
	Issuer string
	// Method é como ela se identifica nos pedidos de token.
	Method string
	// Callback é o endereço de retorno do cadastro automático.
	Callback string
	// ExpiresAt é quando o segredo vence; zero, não vence.
	ExpiresAt time.Time
}

// MCPGrant são os tokens de uma conexão, com os endereços do servidor que os deu: eles só
// voltam para lá.
type MCPGrant struct {
	Access, Refresh string
	// RenewAt e ExpiresAt são zero se o servidor não disse quanto o acesso vale.
	RenewAt, ExpiresAt time.Time
	ClientID, Resource string
	TokenURL           string
	// RevokeURL é vazio se ele não oferece revogação.
	RevokeURL string
}

// MCPLoginStore guarda as conexões, sem os tokens. Um servidor apagado leva as dele.
type MCPLoginStore interface {
	// MCPLogins são as de uma pessoa, e MCPServerLogins, as de um servidor, da mais antiga
	// para a mais nova.
	MCPLogins(ctx context.Context, userID string) ([]MCPLogin, error)
	MCPServerLogins(ctx context.Context, serverID string) ([]MCPLogin, error)
	// GetMCPLogin devolve ErrNotFound se a pessoa não se conectou.
	GetMCPLogin(ctx context.Context, serverID, userID string) (MCPLogin, error)
	// PutMCPLogin cria a conexão ou troca a que a pessoa tem no servidor, que continua com o
	// id e a data dela. ErrNotFound se o servidor não existe.
	PutMCPLogin(ctx context.Context, l MCPLogin) error
	DeleteMCPLogin(ctx context.Context, id string) error
}

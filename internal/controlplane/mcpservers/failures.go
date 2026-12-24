package mcpservers

import (
	"errors"

	"remote-agents/internal/controlplane/mcpauth"
)

// Por que o login de um servidor não serve.
const (
	ReasonLoginDown     Reason = "login_unreachable"
	ReasonNoLogin       Reason = "login_none"
	ReasonLoginResource Reason = "login_resource"
	ReasonLoginMetadata Reason = "login_metadata"
	ReasonLoginPKCE     Reason = "login_pkce"
	// ReasonLoginOrigin é a página de login em outra origem, sem dizer na volta quem respondeu.
	ReasonLoginOrigin Reason = "login_origin"
	// ReasonLoginClient é o servidor de login que não cadastra a plataforma sozinho, ou recusou.
	ReasonLoginClient Reason = "login_client"
	// ReasonLoginChanged é o servidor que passou a indicar um login que ninguém aprovou.
	ReasonLoginChanged Reason = "login_changed"
	// ReasonScope é a permissão que faltou no login da pessoa.
	ReasonScope Reason = "scope"
)

// loginReasons são as falhas da descoberta.
var loginReasons = map[error]Reason{
	mcpauth.ErrUnreachable: ReasonLoginDown, mcpauth.ErrNoLogin: ReasonNoLogin, mcpauth.ErrResource: ReasonLoginResource,
	mcpauth.ErrMetadata: ReasonLoginMetadata, mcpauth.ErrPKCE: ReasonLoginPKCE, mcpauth.ErrRegistration: ReasonLoginClient,
	mcpauth.ErrOrigin: ReasonLoginOrigin,
}

// loginFailure traduz uma falha da descoberta.
func loginFailure(err error) *Failure {
	for known, reason := range loginReasons {
		if errors.Is(err, known) {
			return &Failure{Reason: reason, cause: err}
		}
	}
	return &Failure{Reason: ReasonLoginMetadata, cause: err}
}

// hold é por que o login da pessoa não é usado agora, como o agente o lê.
type hold string

func (h hold) Error() string { return string(h) }

const whereToConnect = "Configurações → Perfis e skills → Servidores MCP"

const (
	holdNone    hold = "a pessoa ainda não conectou a conta dela neste servidor MCP; peça a ela que escolha Conectar em " + whereToConnect
	holdAgain   hold = "a pessoa precisa autorizar de novo o acesso a este servidor MCP; peça a ela que abra " + whereToConnect
	holdLent    hold = "outra pessoa conduz ou já conduziu esta sandbox, e o login neste servidor MCP é só do dono; ele continua valendo numa sandbox nova"
	holdTasks   hold = "o dono não liberou o login dele neste servidor MCP para tarefas que rodam sem ninguém por perto"
	holdClient  hold = "o servidor de login não aceita mais o cadastro da plataforma neste servidor MCP; quem cuida dele já foi avisado"
	holdRenewal hold = "não foi possível renovar agora o acesso a este servidor MCP; tente de novo daqui a pouco"
)

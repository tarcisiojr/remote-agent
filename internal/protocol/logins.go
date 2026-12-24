package protocol

// LoginsCommand é o comando do agentd que diz de que conta é cada login guardado numa pasta.
// A plataforma o roda num container só dela: o que uma sandbox diria não vale.
const LoginsCommand = "logins"

// SavedLogin é o login de um agente no volume da pessoa. Nunca traz token nem senha.
type SavedLogin struct {
	Agent string `json:"agent"`
	// Account é o id da conta; vazio, há um login e não dá para dizer de quem é.
	Account string `json:"account,omitempty"`
}

// Package claudecode reúne o que a plataforma sabe sobre o Claude Code: como
// reconhecer e montar a linha de comando dele e as variáveis que ele lê. É usado
// pelo control plane, que escolhe o comando, e pelo agentd, que o completa.
package claudecode

import (
	"encoding/json"
	"regexp"
	"strings"

	"remote-agents/internal/shell"
)

// Binary é o executável do Claude Code.
const Binary = "claude"

// Variáveis de ambiente lidas pelo Claude Code.
const (
	// EnvConfigDir é a pasta de configuração e histórico.
	EnvConfigDir = "CLAUDE_CONFIG_DIR"
	// EnvLoginDir é a pasta do login. A variável não é documentada: se deixar de
	// valer, o login passa a ser por sandbox, sem abrir o resto da pasta.
	EnvLoginDir = "CLAUDE_SECURESTORAGE_CONFIG_DIR"
)

// LoginFile é o arquivo do login, em EnvLoginDir.
const LoginFile = ".credentials.json"

var uuid = regexp.MustCompile(`^[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$`)

// Account é o oauthAccount da configuração, com os ids que o arquivo de login traz; nil, ele
// não os diz. Sem a organização, o Claude Code não reconhece uma conta Team ou Enterprise e,
// a cada configuração nova, para e pede que alguém aprove as regras que ela distribui.
func Account(login []byte) map[string]string {
	var file struct {
		OAuth struct {
			Account      string `json:"accountUuid"`
			Organization string `json:"organizationUuid"`
		} `json:"claudeAiOauth"`
	}
	if json.Unmarshal(login, &file) != nil || !uuid.MatchString(file.OAuth.Organization) {
		return nil
	}
	out := map[string]string{"organizationUuid": file.OAuth.Organization}
	if uuid.MatchString(file.OAuth.Account) {
		out["accountUuid"] = file.OAuth.Account
	}
	return out
}

// LoginAccount é a conta do arquivo de login, "organização" ou "organização/conta"; vazia, ele
// não a diz. found é falso se ninguém entrou. O id não é prova: quem escreve o arquivo escolhe
// o que ele diz, e o token pode ser de outra conta.
func LoginAccount(login []byte) (account string, found bool) {
	var file struct {
		OAuth json.RawMessage `json:"claudeAiOauth"`
	}
	if json.Unmarshal(login, &file) != nil {
		return "", true // há algo ali, e não se sabe o quê
	}
	if len(file.OAuth) == 0 || string(file.OAuth) == "null" {
		return "", false
	}
	ids := Account(login)
	if ids == nil {
		return "", true
	}
	account = ids["organizationUuid"]
	if person := ids["accountUuid"]; person != "" {
		account += "/" + person
	}
	return strings.ToLower(account), true
}

// Modos de permissão.
const (
	ModeBypass  = "bypassPermissions"
	ModeDefault = "default"
)

var permissionModes = map[string]bool{ModeBypass: true, "acceptEdits": true, "auto": true, ModeDefault: true}

// ValidPermissionMode informa se o modo é aceito numa tarefa autônoma.
func ValidPermissionMode(mode string) bool { return permissionModes[mode] }

// Is informa se o comando abre o Claude Code.
func Is(command string) bool {
	fields := strings.Fields(command)
	return len(fields) > 0 && fields[0] == Binary
}

// Attach abre, num terminal, um agente em segundo plano.
func Attach(id string) string { return Binary + " attach " + id }

// Starts informa se o comando começa uma conversa. "attach" liga a um agente já
// aberto, que tem a própria configuração.
func Starts(command string) bool {
	fields := strings.Fields(command)
	return Is(command) && (len(fields) < 2 || fields[1] != "attach")
}

// Command monta a linha que abre o Claude Code com o prompt. conversation é a
// opção que escolhe a conversa (NewConversation ou Resume); vazia, ele cria uma.
func Command(permissionMode, conversation, prompt string) string {
	return WithPrompt(strings.TrimSpace(Binary+" "+Options(permissionMode, conversation)), prompt)
}

// Options são as opções de uma tarefa: a conversa (NewConversation ou Resume)
// e o modo de permissão. Vão no fim do comando, que pode ser um launcher.
func Options(permissionMode, conversation string) string {
	var parts []string
	if conversation != "" {
		parts = append(parts, conversation)
	}
	if ValidPermissionMode(permissionMode) && permissionMode != ModeDefault {
		parts = append(parts, "--permission-mode", permissionMode)
	}
	return strings.Join(parts, " ")
}

// WithPrompt acrescenta a primeira mensagem ao comando. Ela vai entre aspas
// ANSI-C ($'...') para caber numa linha do shell.
func WithPrompt(command, prompt string) string { return shell.WithMessage(command, prompt) }

// WithoutPrompt devolve o comando sem a primeira mensagem.
func WithoutPrompt(command string) string {
	base, _, _ := strings.Cut(strings.TrimSpace(command), " $'")
	return base
}

// NewConversation é a opção que começa uma conversa com este id.
func NewConversation(id string) string { return "--session-id=" + id }

// Resume é a opção que continua a conversa deste id.
func Resume(id string) string { return "--resume=" + id }

// Continue é a opção que retoma a conversa mais recente da pasta.
const Continue = "--continue"

// WithOption põe uma opção logo depois do executável, antes do prompt.
func WithOption(command, option string) string {
	return Binary + " " + option + strings.TrimPrefix(strings.TrimSpace(command), Binary)
}

// Autonomous diz se quem abriu a sessão dispensou as aprovações. O prompt vem
// entre aspas, no fim, e não conta.
func Autonomous(command string) bool {
	options, _, _ := strings.Cut(command, "'")
	return strings.Contains(strings.Join(strings.Fields(options), " "), "--permission-mode "+ModeBypass)
}

package controlplane

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/http/httpguts"

	"remote-agents/internal/protocol"
)

// MCPServer é um servidor MCP de um perfil. O agente nunca o alcança direto: a plataforma
// leva os pedidos e acrescenta os cabeçalhos, cujo valor fica só no cofre (ADR 0051).
type MCPServer struct {
	ID string `json:"id"`
	ProfileRef
	// Name é como o agente o vê.
	Name        string `json:"name"`
	Description string `json:"description"`
	URL         string `json:"url"`
	// Auth é de onde vem a credencial: MCPHeaders, a do cadastro, ou MCPOAuth, o login de cada
	// pessoa (ADR 0061).
	Auth string `json:"auth"`
	// Headers são só os nomes dos cabeçalhos que a plataforma acrescenta.
	Headers []string `json:"headers"`
	// Scopes são as permissões a pedir no login; vazia, as que o servidor disser.
	Scopes []string `json:"scopes"`
	// ClientID é a plataforma no servidor de login, se alguém a cadastrou lá à mão. O segredo
	// fica só no cofre.
	ClientID string `json:"clientId,omitempty"`
	// HasSecret diz que o client tem um segredo, mesmo que o cofre o tenha perdido.
	HasSecret bool `json:"hasSecret"`
	// Issuer é o servidor de login que quem cuida deste aprovou. Sem ele, ninguém se conecta.
	Issuer string `json:"issuer,omitempty"`
	// LoginHost é o endereço da página de login aprovada. LoginResource é para o que o acesso
	// vale, se for mais que este servidor.
	LoginHost     string `json:"loginHost,omitempty"`
	LoginResource string `json:"loginResource,omitempty"`
	// LoginProblem é por que os logins não se renovam, quando só quem cuida do servidor resolve:
	// MCPProblemClient. Só SetMCPLoginProblem o muda.
	LoginProblem string `json:"loginProblem,omitempty"`
	// Tools são as ferramentas permitidas; vazia, todas.
	Tools   []string `json:"tools"`
	Enabled bool     `json:"enabled"`
	// Unattended o entrega também às tarefas que rodam sem ninguém por perto.
	Unattended bool `json:"unattended"`
	// Ready diz que o cofre confirmou os cabeçalhos. Sem isso, nenhuma sandbox o recebe.
	Ready bool `json:"ready"`
	// Seen é o resumo de cada ferramenta na última vez em que alguém conferiu o servidor.
	Seen map[string]string `json:"-"`
	// Changed são as ferramentas novas ou diferentes desde então.
	Changed []string `json:"changed"`
	// Noticed diz que alguém já foi avisado: só um teste libera outro aviso.
	Noticed bool `json:"-"`
	// Version começa em 1 e sobe a cada mudança salva por uma pessoa.
	Version   int       `json:"version"`
	SavedBy   string    `json:"-"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// Holder é o titular, para o cofre: o nível com o id do time ou da pessoa.
func (s MCPServer) Holder() string { return string(s.Level) + ":" + s.TeamID + s.OwnerID }

// Origin é o servidor a que os cabeçalhos pertencem.
func (s MCPServer) Origin() string {
	u, err := url.Parse(s.URL)
	if err != nil {
		return ""
	}
	return u.Scheme + "://" + strings.TrimSuffix(strings.ToLower(u.Host), ":443") // a porta do https, escrita ou não
}

// Host é o destino, como nas listas da rede.
func (s MCPServer) Host() string {
	u, err := url.Parse(s.URL)
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

// Allows diz se a ferramenta está entre as permitidas.
func (s MCPServer) Allows(tool string) bool {
	return len(s.Tools) == 0 || slices.Contains(s.Tools, tool)
}

// ManageMCP é a ação de quem cadastra, muda e apaga servidores neste nível. Eles levam
// credenciais: num time, é quem cuida delas, e não quem edita as skills.
func (r ProfileRef) ManageMCP() Action {
	switch r.Level {
	case ProfileOrg:
		return ManageOrgMCP
	case ProfileTeam:
		return ManageTeamMCP
	}
	return ManageOwnMCP
}

// DeleteMCP é a ação de quem apaga servidores deste nível: nos pessoais, também quem deixou de
// operar agentes.
func (r ProfileRef) DeleteMCP() Action {
	if r.Level == ProfilePerson {
		return DeleteOwnMCP
	}
	return r.ManageMCP()
}

const (
	maxMCPName        = 32
	maxMCPDescription = 300
	maxMCPURL         = 1000
	maxMCPHeaders     = 8
	maxMCPTools       = 200
)

// mcpTool é o nome de uma ferramenta no protocolo.
var mcpTool = regexp.MustCompile(`^[A-Za-z0-9_./-]{1,128}$`)

// ValidMCPTool confere o nome de uma ferramenta.
func ValidMCPTool(name string) bool { return mcpTool.MatchString(name) }

// ownMCPHeaders são os cabeçalhos que a plataforma escreve ou que mudam a conexão.
var ownMCPHeaders = []string{
	"accept", "connection", "content-encoding", "content-length", "content-type", "cookie", "expect", "host", "keep-alive",
	"last-event-id", "origin", "te", "trailer", "transfer-encoding", "upgrade",
}

// ValidMCPHeader diz se a plataforma pode acrescentar o cabeçalho.
func ValidMCPHeader(name string) bool {
	low := strings.ToLower(name)
	return httpguts.ValidHeaderFieldName(name) && len(name) <= 100 && !slices.Contains(ownMCPHeaders, low) &&
		!strings.HasPrefix(low, "mcp-") && !strings.HasPrefix(low, "proxy-")
}

// Check confere o que a pessoa escreveu.
func (s MCPServer) Check() error {
	bad := func(format string, args ...any) error {
		return fmt.Errorf("%w: "+format, append([]any{ErrInvalidInput}, args...)...)
	}
	switch {
	case len(s.Name) > maxMCPName || !protocol.ValidMCPServerName(s.Name):
		return bad("o nome usa letras minúsculas, números e hífens, até %d, e não pode ser o das ferramentas da plataforma", maxMCPName)
	case strings.TrimSpace(s.Description) == "" || utf8.RuneCountInString(s.Description) > maxMCPDescription || strings.ContainsFunc(s.Description, unicode.IsControl):
		return bad("descreva o servidor numa linha de até %d caracteres", maxMCPDescription)
	case s.Auth != MCPHeaders && s.Auth != MCPOAuth:
		return bad("auth é %s ou %s", MCPHeaders, MCPOAuth)
	case s.Auth == MCPOAuth && len(s.Headers) > 0:
		return bad("um servidor com o login de cada pessoa não leva cabeçalhos")
	case s.Auth != MCPOAuth && (len(s.Scopes) > 0 || s.ClientID != ""):
		return bad("as permissões e o client são só de um servidor com o login de cada pessoa")
	case len(CleanMCPScopes(s.Scopes)) != len(s.Scopes):
		return bad("são até %d permissões, sem espaços e sem repetir", maxMCPScopes)
	case len(s.ClientID) > maxMCPURL || strings.ContainsFunc(s.ClientID, func(r rune) bool { return r <= ' ' || r > '~' }):
		return bad("o client não pode ter espaços nem passar de %d caracteres", maxMCPURL)
	case len(s.Headers) > maxMCPHeaders:
		return bad("são até %d cabeçalhos", maxMCPHeaders)
	case len(s.Tools) > maxMCPTools:
		return bad("são até %d ferramentas na lista", maxMCPTools)
	}
	seen := map[string]bool{}
	for _, name := range s.Headers {
		if !ValidMCPHeader(name) || seen[strings.ToLower(name)] {
			return bad("o cabeçalho %q não pode ser usado, ou está repetido", name)
		}
		seen[strings.ToLower(name)] = true
	}
	for _, tool := range s.Tools {
		if !ValidMCPTool(tool) {
			return bad("%q não é o nome de uma ferramenta", tool)
		}
	}
	return s.checkURL()
}

func (s MCPServer) checkURL() error {
	u, err := url.Parse(s.URL)
	switch {
	case err != nil || len(s.URL) > maxMCPURL || u.Scheme != "https" || u.Hostname() == "":
		return fmt.Errorf("%w: o endereço precisa começar com https:// e ter até %d caracteres", ErrInvalidInput, maxMCPURL)
	case u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "":
		// O endereço aparece para quem recebe o servidor.
		return fmt.Errorf("%w: o endereço não pode ter usuário, senha nem parâmetros; a credencial vai num cabeçalho", ErrInvalidInput)
	}
	if _, err := NormalizeHost(u.Hostname()); err != nil || strings.HasPrefix(u.Hostname(), ".") {
		return fmt.Errorf("%w: use o nome do servidor no endereço, e não um IP", ErrInvalidInput)
	}
	return nil
}

// ErrMCPLimit recusa mais um servidor num perfil que está no limite.
var ErrMCPLimit = fmt.Errorf("%w: o perfil está no limite de servidores MCP; apague um que não se usa", ErrConflict)

// MCPServerStore guarda os servidores, sem o valor dos cabeçalhos.
type MCPServerStore interface {
	// MCPServers traz os dos perfis, por nome.
	MCPServers(ctx context.Context, refs []ProfileRef) ([]MCPServer, error)
	GetMCPServer(ctx context.Context, id string) (MCPServer, error)
	// CreateMCPServer grava um servidor novo. Devolve ErrMCPLimit se o perfil já tem limit
	// deles, ErrConflict se o nome já existe nele e ErrNotFound se o time não existe.
	CreateMCPServer(ctx context.Context, s MCPServer, limit int) error
	// UpdateMCPServer troca tudo, menos o perfil, a data de criação e LoginProblem.
	UpdateMCPServer(ctx context.Context, s MCPServer) error
	// ReadyMCPServer diz que o cofre tem os cabeçalhos, e sobe a versão: a mudança está salva.
	ReadyMCPServer(ctx context.Context, id string) error
	// SetMCPServerTools guarda o resumo das ferramentas, as que mudaram e se alguém foi avisado.
	SetMCPServerTools(ctx context.Context, id string, seen map[string]string, changed []string, noticed bool) error
	// SetMCPLoginProblem guarda LoginProblem, e devolve falso se já era este ou se o servidor não
	// existe: de várias chamadas juntas, só uma vê a mudança.
	SetMCPLoginProblem(ctx context.Context, id, problem string) (bool, error)
	DeleteMCPServer(ctx context.Context, id string) error
}

package scm

import (
	"context"
	"net/http"
	"slices"
)

// Identificadores dos servidores conhecidos.
const (
	GitLab = "gitlab"
	GitHub = "github"
)

// Client fala com a API de um servidor de código com o token de uma pessoa.
// base é o endereço do servidor da conta dela.
type Client interface {
	BoardClient
	ReviewClient
	ChecksClient
	// CurrentUser devolve o usuário dono do token (valida o token).
	CurrentUser(ctx context.Context, base, token string) (string, error)
	// CreateMergeRequest abre o MR ou PR sempre como rascunho.
	CreateMergeRequest(ctx context.Context, base, token, project string, mr MergeRequest) (CreatedMR, error)
	CommentIssue(ctx context.Context, base, token, project string, iid int, text string) error
	// GetIssue lê a issue com os comentários mais recentes.
	GetIssue(ctx context.Context, base, token, project string, iid int) (Issue, error)
	// ClosingChanges são os MRs ou PRs abertos que fecham a issue. Um servidor que não sabe
	// dizer responde nenhum.
	ClosingChanges(ctx context.Context, base, token, project string, iid int) ([]ClosingChange, error)
	UpdateIssue(ctx context.Context, base, token, project string, iid int, change IssueChange) error
	CommentMergeRequest(ctx context.Context, base, token, project string, iid int, text string) error
	// LabelMergeRequest põe uma label no MR ou PR.
	LabelMergeRequest(ctx context.Context, base, token, project string, iid int, label string) error
	// MergeRequestBranch devolve o branch de origem, ou vazio se ele não é do projeto.
	MergeRequestBranch(ctx context.Context, base, token, project string, iid int) (string, error)
	// OpenChanges traz os MRs ou PRs abertos que saem do branch, do mais novo para o mais
	// antigo. O de um fork vem marcado.
	OpenChanges(ctx context.Context, base, token, project, branch string) ([]Change, error)
	// DefaultBranch devolve o branch padrão, ou vazio se o repositório ainda não
	// tem nenhum. Se o servidor não o disser, é um erro.
	DefaultBranch(ctx context.Context, base, token, project string) (string, error)
	// MoveIssue põe o cartão da issue na coluna dos quadros do projeto e devolve
	// os quadros onde ele mudou. Coluna que não existe é *ColumnError.
	MoveIssue(ctx context.Context, base, token, project string, iid int, column string) ([]string, error)
	// SearchRepositories procura entre os repositórios que o token alcança.
	SearchRepositories(ctx context.Context, base, token string, q RepoQuery) (RepoPage, error)
	// Permissions confere o que o token permite. repos são repositórios em que
	// a pessoa usa a plataforma, para as permissões que valem por repositório.
	Permissions(ctx context.Context, base, token string, repos []string) (TokenReport, error)
}

// HookSecret é o que a plataforma sabe do segredo de um webhook.
type HookSecret struct {
	Value string
	// Hash é o do segredo mostrado na criação. Gatilhos antigos têm um sorteado,
	// de que só o hash foi guardado.
	Hash string
}

// Provider é um servidor de código que a plataforma conhece. Para acrescentar
// um, basta um pacote que devolva este valor e a entrada dele no Registry.
type Provider struct {
	// ID aparece nas rotas, nos códigos de erro, na auditoria e no cofre.
	ID   string
	Name string
	// BaseURL é o endereço sugerido ao conectar a conta.
	BaseURL string
	// PublicURL é o servidor público, reconhecido mesmo com outro BaseURL.
	PublicURL string
	// GitUser é o usuário que acompanha o token no git.
	GitUser string
	// Change e Mark são como o servidor chama o pedido de revisão: "MR" e "!".
	Change, Mark string
	// CreateAction é a ação registrada na auditoria ao abrir um pedido.
	CreateAction string

	Client Client
	// OAuth conecta uma conta sem a pessoa colar um token.
	OAuth OAuth
	// Installations são as contas por App instalado; nil, o servidor não as tem.
	Installations Installations
	// GitAccess diz o que o git precisa numa leitura ou num push com uma conta por
	// App, e References acha o token. Ver ResolveGit.
	GitAccess  func(push bool) RepoAccess
	References *References
	// Images publica imagens nos MRs; nil, o servidor não tem uma API documentada para
	// isso, e NoImages diz à pessoa por quê e o que fazer.
	Images   ImageClient
	NoImages string
	// PollBoards indica que o servidor não avisa quando um cartão muda de coluna:
	// a plataforma consulta o quadro.
	PollBoards bool
	// VerifyHook confere quem chamou o webhook.
	VerifyHook func(secret HookSecret, header http.Header, body []byte) bool
	// ParseHook devolve *IssueEvent, *NoteEvent, *CloseEvent, *ChangeEvent,
	// *CheckEvent ou nil, para os eventos que não interessam.
	ParseHook func(header http.Header, body []byte) (any, error)
}

// Hosts informa se o repositório fica no endereço sugerido ou no público.
func (p Provider) Hosts(repoURL string) bool {
	return SameHost(repoURL, p.BaseURL) || SameHost(repoURL, p.PublicURL)
}

// ResolveGit devolve o token que o git usa no projeto: o próprio, ou o do
// repositório, se ele é a referência de uma conta por App.
func (p Provider) ResolveGit(ctx context.Context, token, project string, push bool) (string, error) {
	if p.References == nil {
		return token, nil
	}
	return p.References.Resolve(ctx, token, project, p.GitAccess(push))
}

// GitRefused confere a conta por App depois de o servidor negar uma chamada do git.
func (p Provider) GitRefused(ctx context.Context, token, project string, push bool) error {
	if p.References == nil {
		return nil
	}
	return p.References.Refused(ctx, token, project, p.GitAccess(push))
}

// Registry são os servidores conhecidos. O primeiro vale na dúvida.
type Registry []Provider

// ByID acha um servidor pelo identificador.
func (r Registry) ByID(id string) (Provider, bool) {
	i := slices.IndexFunc(r, func(p Provider) bool { return p.ID == id })
	if i < 0 {
		return Provider{}, false
	}
	return r[i], true
}

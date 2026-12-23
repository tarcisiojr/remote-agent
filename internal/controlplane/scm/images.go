package scm

import (
	"context"
	"errors"
	"slices"
)

// Este arquivo tem o que se usa para publicar uma imagem num MR ou PR.

// Audience é quem consegue ver uma imagem enviada a um projeto.
type Audience string

// Do mais fechado ao mais aberto.
const (
	AudienceProject  Audience = "project"  // quem vê o projeto
	AudienceInternal Audience = "internal" // quem tem conta no servidor
	AudienceLink     Audience = "link"     // quem tiver o endereço dela, mesmo sem conta
	AudiencePublic   Audience = "public"   // qualquer pessoa
)

// audiences vai do mais fechado ao mais aberto.
var audiences = []Audience{AudienceProject, AudienceInternal, AudienceLink, AudiencePublic}

// Wider diz se a é mais aberta que o que a pessoa leu. Uma leitura vazia ou desconhecida não
// autoriza nenhuma.
func (a Audience) Wider(read Audience) bool {
	return slices.Index(audiences, read) < 0 || !slices.Contains(audiences, a) || slices.Index(audiences, a) > slices.Index(audiences, read)
}

// Who diz quem é, para uma frase.
func (a Audience) Who() string {
	switch a {
	case AudienceProject:
		return "quem tem acesso ao repositório"
	case AudienceInternal:
		return "quem tem conta no servidor de código"
	case AudienceLink:
		return "quem tiver o endereço da imagem, mesmo sem conta"
	}
	return "qualquer pessoa na internet"
}

// ErrUploadAddress indica que o servidor recebeu a imagem e devolveu um endereço que a
// plataforma não reconhece: ele não vai para o texto de um comentário.
var ErrUploadAddress = errors.New("o servidor devolveu um endereço de imagem inesperado")

// Image é uma imagem a enviar. Quem a monta já conferiu o conteúdo e escolheu o nome.
type Image struct {
	Name, MediaType string
	Data            []byte
}

// ImageClient envia imagens pela API documentada do servidor.
type ImageClient interface {
	// ImageAudience diz quem veria uma imagem enviada ao projeto agora.
	ImageAudience(ctx context.Context, base, token, project string) (Audience, error)
	// UploadImage envia a imagem e devolve o endereço dela para o Markdown do projeto.
	UploadImage(ctx context.Context, base, token, project string, img Image) (string, error)
	// DropImage apaga do servidor a imagem enviada, se o token puder.
	DropImage(ctx context.Context, base, token, project, address string) error
	// OpenChanges traz os MRs abertos que saem do branch, do mais novo para o mais antigo.
	OpenChanges(ctx context.Context, base, token, project, branch string) ([]Change, error)
	// ChangePath é o caminho da página de um MR, sem a barra do começo.
	ChangePath(project string, iid int) string
	// Mentions diz se algum comentário do MR traz o texto. Se não deu para ler todos, é um erro.
	Mentions(ctx context.Context, base, token, project string, iid int, text string) (bool, error)
}

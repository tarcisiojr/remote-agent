package scm

import (
	"context"
	"errors"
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
}

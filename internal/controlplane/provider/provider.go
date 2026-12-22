// Package provider define como o control plane cria e controla sandboxes
// (ComputeProvider) e traz a implementação para Docker, usada no ambiente local.
package provider

import (
	"context"
	"errors"

	"remote-agents/internal/protocol"
)

// ErrNotFound indica container ou volume inexistente.
var ErrNotFound = errors.New("recurso não encontrado no provider")

// ErrInUse indica um recurso do qual um container ainda depende.
var ErrInUse = errors.New("recurso em uso no provider")

// ErrDockerUnavailable indica um ambiente sem isolamento por microVM: dar
// Docker à sandbox nele abriria caminho até o host.
var ErrDockerUnavailable = errors.New("este ambiente não oferece Docker dentro da sandbox: exige isolamento por microVM")

// ErrCredentialsFound indica credenciais no workspace que viraria blueprint.
var ErrCredentialsFound = errors.New("o workspace contém arquivos de credencial")

// Spec descreve uma sandbox a ser criada.
type Spec struct {
	SandboxID string
	OwnerID   string
	Image     string
	// HelperImage roda as cópias de volume: sempre a da plataforma, nunca a
	// do blueprint, que a equipe pode alterar.
	HelperImage string
	Env         map[string]string
	MemoryMB    int
	// CPUs é o máximo de processadores que a sandbox ocupa.
	CPUs int
	// DiskGB limita o workspace e, com Docker, o disco dele, metade cada um.
	// Zero usa o padrão do provider.
	DiskGB int
	// Docker pede um Docker próprio da sandbox, na mesma microVM.
	Docker  bool
	Network string
	// WorkspaceVolume guarda o código da sandbox (um por sandbox).
	WorkspaceVolume string
	WorkspaceMount  string
	// HomeVolume guarda a configuração e o histórico do client (um por sandbox):
	// hooks e plugins gravados numa sandbox não podem rodar em outra.
	HomeVolume string
	HomeMount  string
	// LoginVolume guarda só o login do client: é o mesmo em todas as sandboxes
	// do usuário, para ele entrar uma vez só.
	LoginVolume string
	LoginMount  string
	// TemplateVolume, se definido, é copiado para o workspace na criação
	// (blueprint configurado).
	TemplateVolume string
	// Agents são os agentes cadastrados instalados, cada um montado só para
	// leitura em protocol.AgentsDir/<ID>, sem que o blueprint mude.
	Agents []AgentImage
}

// AgentImage é a imagem com a instalação de um agente cadastrado.
type AgentImage struct {
	ID    string
	Image string
}

// agentMount é onde a imagem do agente aparece na sandbox.
func agentMount(a AgentImage) string { return protocol.AgentsDir + "/" + a.ID }

// Size são os recursos de uma sandbox que já existe.
type Size struct {
	MemoryMB int
	CPUs     int
	// Docker diz que ela divide os recursos com o Docker dela.
	Docker bool
}

// Provider cria e controla sandboxes num tipo de infraestrutura.
type Provider interface {
	// Create cria e inicia a sandbox e devolve a referência do provider.
	Create(ctx context.Context, spec Spec) (string, error)
	// Start religa a sandbox. size muda os recursos dela antes de ligar; o valor
	// zero os deixa como estão.
	Start(ctx context.Context, ref string, size Size) error
	Stop(ctx context.Context, ref string) error
	// Delete remove o container (os volumes ficam; ver DeleteVolume).
	Delete(ctx context.Context, ref string) error
	DeleteVolume(ctx context.Context, name string) error
	Running(ctx context.Context, ref string) (bool, error)
	// InstantCopy informa se CopyVolume e SnapshotVolume são instantâneas e não
	// duplicam os dados no disco.
	InstantCopy() bool
	// CopyVolume copia o conteúdo de um volume para outro.
	CopyVolume(ctx context.Context, image, from, to string) error
	// SnapshotVolume copia um workspace para um volume de blueprint, recusando
	// com ErrCredentialsFound se houver arquivos de credencial conhecidos.
	SnapshotVolume(ctx context.Context, image, from, to string) error
}

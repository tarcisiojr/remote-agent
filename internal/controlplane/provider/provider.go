// Package provider define como o control plane cria e controla sandboxes
// (ComputeProvider) e traz a implementação para Docker, usada no ambiente local.
package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"remote-agents/internal/protocol"
	"remote-agents/internal/shell"
)

// ErrNotFound indica container ou volume inexistente.
var ErrNotFound = errors.New("recurso não encontrado no provider")

// ErrVolumeMissing recusa usar um volume que deveria existir e não existe mais:
// criar outro, vazio, faria o trabalho perdido passar por guardado.
var ErrVolumeMissing = errors.New("o volume não existe mais")

// ErrVolumeReplaced é ErrVolumeMissing com outro volume no lugar, que nasceu vazio.
var ErrVolumeReplaced = fmt.Errorf("%w: o que há no lugar nasceu vazio", ErrVolumeMissing)

// ErrVolumeDoubt recusa um volume que pode ter nascido vazio no lugar do
// original. Ele não é apagado: quem administra a plataforma precisa conferi-lo.
var ErrVolumeDoubt = errors.New(VolumeDoubtText + "; quem administra a plataforma precisa conferir o que há nele antes, porque a próxima tentativa pode usá-lo como está, mesmo vazio")

// VolumeDoubtText é o começo de ErrVolumeDoubt, que fica no banco e pelo qual o
// control plane e a interface (volumeInDoubt) o reconhecem: não pode mudar.
const VolumeDoubtText = "não dá para saber se o volume é o original"

// ErrOtherLogin recusa apagar um login que já é de outra conta.
var ErrOtherLogin = errors.New("o login guardado já é de outra conta")

// ErrLoginNotOwned: o login guardado é de outro usuário do sistema, e a limpeza não o alcança.
var ErrLoginNotOwned = errors.New("o login guardado é de outro usuário do sistema")

// ErrRemoving indica um volume que ainda existe, mas já está sendo removido.
var ErrRemoving = errors.New("o volume está sendo removido; tente de novo em instantes")

// ErrNameTaken indica que o nome da sandbox está com um recurso que não é dela.
var ErrNameTaken = errors.New("já existe no provider um recurso com o nome desta sandbox que não é dela")

// ErrInUse indica um recurso do qual um container ainda depende.
var ErrInUse = errors.New("recurso em uso no provider")

// ErrDockerUnavailable indica um ambiente sem isolamento por microVM: dar
// Docker à sandbox nele abriria caminho até o host.
var ErrDockerUnavailable = errors.New("este ambiente não oferece Docker dentro da sandbox: exige isolamento por microVM")

// ErrCredentialsFound indica credenciais no workspace que viraria blueprint.
var ErrCredentialsFound = errors.New("o workspace contém arquivos de credencial")

// ErrNoSpace recusa uma cópia que não caberia no disco, antes de ela começar.
var ErrNoSpace = errors.New("não há espaço em disco para copiar o workspace")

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
	// do usuário, para ele entrar uma vez só. Vazio, a sandbox fica sem ele.
	LoginVolume string
	LoginMount  string
	// TemplateVolume, se definido, é copiado para o workspace na criação
	// (blueprint configurado).
	TemplateVolume string
	// TemplateRoom é quantas cópias do TemplateVolume precisam caber no disco para a
	// sandbox nascer, onde ele é um só para tudo; zero não confere.
	TemplateRoom int
	// Agents são os agentes cadastrados instalados, cada um montado só para
	// leitura em protocol.AgentsDir/<ID>, sem que o blueprint mude.
	Agents []AgentImage
	// Browser é a imagem do navegador, montada em protocol.BrowserDir; vazia, a sandbox
	// não o tem.
	Browser string
}

// AgentImage é a imagem com a instalação de um agente cadastrado.
type AgentImage struct {
	ID    string
	Image string
}

// imageMount é uma imagem montada só para leitura na sandbox.
type imageMount struct{ name, image, path string }

// imageMounts são as imagens que a sandbox monta: a de cada agente e a do navegador.
func (s Spec) imageMounts() []imageMount {
	var mounts []imageMount
	for _, a := range s.Agents {
		mounts = append(mounts, imageMount{"agent-" + a.ID, a.Image, protocol.AgentsDir + "/" + a.ID})
	}
	if s.Browser != "" {
		mounts = append(mounts, imageMount{"browser", s.Browser, protocol.BrowserDir})
	}
	return mounts
}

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
	// Recreate refaz a sandbox que não existe mais no provider sobre os volumes que
	// ficaram, e a inicia. Ao contrário de Create, nunca copia nada para o workspace
	// (TemplateVolume é ignorado) nem o cria: sem ele, devolve ErrVolumeMissing
	// e não o deixa vazio no lugar. Se ela já foi refeita, usa a que existe; se o nome está com
	// um recurso alheio, devolve ErrNameTaken.
	Recreate(ctx context.Context, spec Spec) (string, error)
	// Find acha a sandbox pelo nome, para quando a referência dela não chegou a ser
	// guardada. ErrNotFound se não há nenhuma, e ErrNameTaken se é de outro.
	Find(ctx context.Context, sandboxID string) (string, error)
	// Start religa a sandbox. size muda os recursos dela antes de ligar; o valor
	// zero os deixa como estão.
	Start(ctx context.Context, ref string, size Size) error
	Stop(ctx context.Context, ref string) error
	// Delete remove o container (os volumes ficam; ver DeleteVolume).
	Delete(ctx context.Context, ref string) error
	DeleteVolume(ctx context.Context, name string) error
	// VolumeExists só diz false quando o provider respondeu que o volume não existe.
	// O que está sendo removido devolve ErrRemoving, e o que nasceu vazio no lugar
	// dele, ErrVolumeReplaced.
	VolumeExists(ctx context.Context, name string) (bool, error)
	Running(ctx context.Context, ref string) (bool, error)
	// Stopped diz se a sandbox está desligada. A que está subindo, ou se
	// recuperando de uma queda, não está. ErrNotFound é a que não existe mais.
	Stopped(ctx context.Context, ref string) (bool, error)
	// InstantCopy informa se CopyVolume e SnapshotVolume são instantâneas e não
	// duplicam os dados no disco.
	InstantCopy() bool
	// CopyVolume copia o conteúdo de um volume para outro. Como SnapshotVolume,
	// devolve ErrVolumeMissing se a origem não existe.
	CopyVolume(ctx context.Context, image, from, to string) error
	// SnapshotVolume copia um workspace para um volume de blueprint, recusando
	// com ErrCredentialsFound se houver credenciais conhecidas, também na configuração
	// do git, e com ErrNoSpace se ele não cabe. Numa falha, o destino é removido.
	SnapshotVolume(ctx context.Context, image, from, to string) error
	// VolumeSize é o disco de um volume, em bytes: o que ele ocupa ou, no Kubernetes, o
	// que ele reserva. Mede na hora, e pode demorar.
	VolumeSize(ctx context.Context, image, name string) (int64, error)
	// SavedLogins diz de que conta é cada login guardado no volume da pessoa, lido num
	// container da plataforma, sem rede e fora das sandboxes. Sem o volume, não há nenhum.
	SavedLogins(ctx context.Context, image, volume string) ([]protocol.SavedLogin, error)
	// EraseLogin apaga do volume o login do agente, se ele ainda é da conta de login; senão,
	// ErrOtherLogin. Devolve ErrLoginNotOwned se não tem permissão para apagá-lo.
	EraseLogin(ctx context.Context, image, volume string, login protocol.SavedLogin) error
}

// loginsTimeout é quanto se espera pela leitura ou pela limpeza dos logins. Cobre baixar a
// imagem da plataforma num nó novo.
const loginsTimeout = 2 * time.Minute

const loginsScript = "exec " + agentdPath + " " + protocol.LoginsCommand + " /from"

// eraseLoginScript confere a conta e apaga, no mesmo container.
func eraseLoginScript(login protocol.SavedLogin) string {
	return "exec " + agentdPath + " " + protocol.EraseLoginCommand + " /to " + shell.Quote(login.Agent) + " " + shell.Quote(login.Account)
}

// parseLogins lê a saída de loginsScript.
func parseLogins(code int, out []byte) ([]protocol.SavedLogin, error) {
	var logins []protocol.SavedLogin
	if code != 0 {
		return nil, fmt.Errorf("a leitura dos logins terminou com código %d", code)
	}
	if err := json.Unmarshal(out, &logins); err != nil {
		return nil, fmt.Errorf("lendo de que conta são os logins: %w", err)
	}
	return logins, nil
}

func erased(code int, err error) error {
	switch {
	case err != nil || code == 0:
		return err
	case code == protocol.OtherLoginExit:
		return ErrOtherLogin
	case code == protocol.LoginNotOwnedExit:
		return ErrLoginNotOwned
	}
	return fmt.Errorf("a limpeza do login terminou com código %d", code)
}

// size são os recursos que a Spec pede.
func (s Spec) size() Size { return Size{MemoryMB: s.MemoryMB, CPUs: s.CPUs, Docker: s.Docker} }

// exists interpreta a leitura de um recurso: só ErrNotFound quer dizer que ele
// não existe.
func exists(err error) (bool, error) {
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

// requireVolume recusa o volume que não existe.
func requireVolume(ctx context.Context, p Provider, name string) error {
	found, err := p.VolumeExists(ctx, name)
	if err == nil && !found {
		return fmt.Errorf("%w: %s", ErrVolumeMissing, name)
	}
	return err
}

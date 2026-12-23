package scm

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"time"
)

// AppKey é o que assina os pedidos em nome do próprio App.
type AppKey struct {
	BaseURL  string
	ClientID string
	// PEM é a chave privada, como o servidor a entrega.
	PEM string
}

var (
	// ErrBadKey indica uma chave privada que não é uma chave RSA em PEM.
	ErrBadKey = errors.New("a chave privada não é o arquivo .pem que o servidor gera")
	// ErrOutside indica um repositório que a instalação não alcança.
	ErrOutside = errors.New("o repositório não está na instalação do App")
	// ErrReplaced indica um caminho que não é mais o do repositório pedido pelo número.
	ErrReplaced = errors.New("o repositório mudou de nome ou de dono")
)

// Permissions são as permissões de um App: o nome de cada uma e "read", "write" ou "admin".
type Permissions map[string]string

// covers diz se p tem name pelo menos no nível pedido.
func (p Permissions) covers(name, level string) bool {
	rank := map[string]int{"read": 1, "write": 2, "admin": 3}
	return rank[p[name]] >= rank[level]
}

// BotSuffix termina o login com que um App escreve no servidor.
const BotSuffix = "[bot]"

// Installation é um App instalado numa conta ou organização.
type Installation struct {
	ID int64
	// Account é o login de onde ele está instalado.
	Account string
	// Personal diz que Account é uma pessoa, e não uma organização.
	Personal bool
	// AppSlug é o nome do App no endereço dele, com que ele escreve no servidor.
	AppSlug     string
	Suspended   bool
	Permissions Permissions
}

// Login é o usuário com que o App escreve no servidor.
func (in Installation) Login() string { return in.AppSlug + BotSuffix }

// RepoToken é um token de uma instalação, só para um repositório.
type RepoToken struct {
	Value     string
	ExpiresAt time.Time
}

// PersonRepo é um repositório de uma instalação, com o acesso de uma pessoa a ele.
type PersonRepo struct {
	// ID é o número do repositório no servidor: ele não muda com o nome, e outro
	// repositório criado no mesmo caminho tem outro.
	ID   int64
	Path string
	// Admin diz que a pessoa administra o repositório.
	Admin bool
}

// RepoAccess são as permissões de uma operação num repositório.
type RepoAccess struct {
	Need Permissions
	// Want entra só se a instalação a tem.
	Want Permissions
}

// Grantable é o que pedir a uma instalação que tem has, e o que falta a ela de Need.
func (a RepoAccess) Grantable(has Permissions) (ask Permissions, missing []string) {
	ask = Permissions{}
	for name, level := range a.Need {
		if has.covers(name, level) {
			ask[name] = level
		} else {
			missing = append(missing, name)
		}
	}
	for name, level := range a.Want {
		if has.covers(name, level) {
			ask[name] = level
		}
	}
	return ask, missing
}

// Installations são as operações de um App instalado. Só o GitHub as tem.
type Installations interface {
	// AppSlug confere a chave e devolve o nome do App. ErrBadKey, ela nem é uma chave.
	AppSlug(ctx context.Context, key AppKey) (string, error)
	// Installation lê uma instalação do App; um 404 é a que não existe mais.
	Installation(ctx context.Context, key AppKey, id int64) (Installation, error)
	// RepoToken pede um token para um repositório da instalação e só com as
	// permissões dadas. O repositório é o de número repo, que precisa estar em project.
	// ErrOutside, ela não o alcança; ErrReplaced, ele está em outro caminho.
	RepoToken(ctx context.Context, key AppKey, id, repo int64, project string, ask Permissions) (RepoToken, error)
	// RevokeRepoToken encerra o token antes da hora.
	RevokeRepoToken(ctx context.Context, base, token string) error
	// PersonInstallations são as instalações do App que a pessoa do token alcança.
	PersonInstallations(ctx context.Context, base, token string) ([]Installation, error)
	// PersonRepos são os repositórios da instalação que a pessoa alcança, uma página
	// de cada vez; more diz se há outra.
	PersonRepos(ctx context.Context, base, token string, id int64, page int) (repos []PersonRepo, more bool, err error)
	// InstallationReport diz o que a instalação permite. outside são os repositórios em uso que ela não alcança.
	InstallationReport(in Installation, outside []string) TokenReport
}

// refPrefix começa as referências; nenhum servidor emite um token assim.
const refPrefix = "ref-instalacao-"

// NewRef escreve a referência de uma conta por App. Ela ocupa o lugar do token em
// quem usa a conta, e não vale nada fora deste processo.
func NewRef(random string) string { return refPrefix + random }

// IsRef diz se o que está no lugar do token é uma referência.
func IsRef(token string) bool { return strings.HasPrefix(token, refPrefix) }

// Resolver troca referências por tokens de verdade.
type Resolver interface {
	// Resolve devolve o token do repositório com as permissões da operação.
	Resolve(ctx context.Context, ref, project string, access RepoAccess) (string, error)
	// Refused confere a conta depois de o servidor negar uma operação. O erro é o
	// motivo, se ele é da instalação; nil, é da própria operação.
	Refused(ctx context.Context, ref, project string, access RepoAccess) error
	// Report diz o que a instalação da conta permite.
	Report(ctx context.Context, ref string, repos []string) (TokenReport, error)
}

// References liga o conector a quem resolve as referências, que nasce depois dele.
type References struct{ resolver atomic.Pointer[Resolver] }

// NewReferences cria o References. Até Use, nenhuma referência vale.
func NewReferences() *References { return &References{} }

// Use diz quem resolve as referências.
func (r *References) Use(resolver Resolver) { r.resolver.Store(&resolver) }

var errNoResolver = errors.New("esta plataforma não usa contas por instalação de App")

func (r *References) get() (Resolver, error) {
	if resolver := r.resolver.Load(); resolver != nil {
		return *resolver, nil
	}
	return nil, errNoResolver
}

// Resolve devolve o token como veio, se ele não é uma referência.
func (r *References) Resolve(ctx context.Context, token, project string, access RepoAccess) (string, error) {
	if !IsRef(token) {
		return token, nil
	}
	resolver, err := r.get()
	if err != nil {
		return "", err
	}
	return resolver.Resolve(ctx, token, project, access)
}

// Refused só confere as contas por App; ver Resolver.
func (r *References) Refused(ctx context.Context, token, project string, access RepoAccess) error {
	resolver, err := r.get()
	if !IsRef(token) || err != nil {
		return nil
	}
	return resolver.Refused(ctx, token, project, access)
}

// Report é o relatório de uma referência.
func (r *References) Report(ctx context.Context, ref string, repos []string) (TokenReport, error) {
	resolver, err := r.get()
	if err != nil {
		return TokenReport{}, err
	}
	return resolver.Report(ctx, ref, repos)
}

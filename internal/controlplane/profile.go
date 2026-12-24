package controlplane

import (
	"context"
	"fmt"
	"time"
)

// ProfileLevel é de quem é um perfil: a organização, um time ou uma pessoa.
type ProfileLevel string

// Níveis, na ordem em que valem: o de cima prevalece.
const (
	ProfileOrg    ProfileLevel = "organization"
	ProfileTeam   ProfileLevel = "team"
	ProfilePerson ProfileLevel = "person"
)

// ProfileRef aponta um perfil. TeamID e OwnerID só vêm no nível deles.
type ProfileRef struct {
	Level   ProfileLevel `json:"level"`
	TeamID  string       `json:"teamId,omitempty"`
	OwnerID string       `json:"-"`
}

// Resource descreve o perfil para a autorização.
func (r ProfileRef) Resource() Resource { return Resource{TeamID: r.TeamID, OwnerID: r.OwnerID} }

// ProfileAccess diz o que se quer fazer num perfil; a ação depende do nível.
type ProfileAccess int

// O que se faz num perfil.
const (
	ReadProfile ProfileAccess = iota
	WriteProfile
	RemoveFromProfile
)

// Action é a ação de authz.go para este nível.
func (r ProfileRef) Action(access ProfileAccess) Action {
	switch r.Level {
	case ProfileOrg:
		return [...]Action{ViewOrgProfile, EditOrgProfile, EditOrgProfile}[access]
	case ProfileTeam:
		return [...]Action{ViewTeamProfile, EditTeamProfile, EditTeamProfile}[access]
	}
	return [...]Action{ViewProfile, EditProfile, DeleteProfile}[access]
}

// Tipos de item de um perfil.
const (
	ProfileInstructions = "instructions"
	ProfileSkill        = "skill"
	// ProfileMCP só aparece no que uma sandbox recebeu: o cadastro é MCPServer.
	ProfileMCP = "mcp"
)

// InstructionsFile é o arquivo único do item de instruções.
const InstructionsFile = "instructions.md"

// ProfileItem são as instruções, uma skill ou um playbook de um perfil, na versão em vigor.
type ProfileItem struct {
	ID string `json:"id"`
	ProfileRef
	Kind        string `json:"kind"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Enabled     bool   `json:"enabled"`
	// Required impede que as pessoas dispensem a skill. Não vale na pessoal.
	Required bool `json:"required"`
	// Commands diz que a skill traz script ou comando que roda sozinho.
	Commands bool              `json:"commands"`
	Version  int               `json:"version"`
	Hash     string            `json:"hash"`
	Size     int               `json:"size"`
	AuthorID string            `json:"authorId"`
	SavedAt  time.Time         `json:"savedAt"`
	Files    map[string]string `json:"files,omitempty"`
	// Uses é quantas vezes o playbook foi usado, sem dizer por quem.
	Uses int64 `json:"uses,omitempty"`
}

// ProfileVersion é uma versão guardada, sem o conteúdo.
type ProfileVersion struct {
	Version  int       `json:"version"`
	Name     string    `json:"name"`
	Hash     string    `json:"hash"`
	Size     int       `json:"size"`
	Commands bool      `json:"commands"`
	AuthorID string    `json:"authorId"`
	SavedAt  time.Time `json:"savedAt"`
}

// ProfilePolicy são as regras da organização para os perfis.
type ProfilePolicy struct {
	// PersonalSkills deixa cada pessoa levar as próprias skills às sandboxes dela.
	PersonalSkills bool `json:"personalSkills"`
	// Commands aceita skills com scripts ou com comandos que rodam sozinhos.
	Commands bool `json:"commands"`
	// MaxFileKB, MaxFiles, MaxSkills e MaxLevelKB limitam cada arquivo, os
	// arquivos de uma skill e, em cada perfil, as skills e o tamanho total.
	MaxFileKB  int `json:"maxFileKb"`
	MaxFiles   int `json:"maxFiles"`
	MaxSkills  int `json:"maxSkills"`
	MaxLevelKB int `json:"maxLevelKb"`
	// PersonalPlaybooks deixa cada pessoa ter os próprios playbooks.
	PersonalPlaybooks bool `json:"personalPlaybooks"`
	// MaxPlaybooks limita os playbooks de cada perfil. Eles não vão às sandboxes: não
	// contam no tamanho.
	MaxPlaybooks int `json:"maxPlaybooks"`
	// PersonalMCP deixa cada pessoa cadastrar servidores MCP para as sandboxes dela.
	PersonalMCP bool `json:"personalMcp"`
	// MCPLogins aceita no catálogo servidores que pedem o login de cada pessoa. Nasce desligada:
	// com ela, a plataforma guarda tokens de contas pessoais.
	MCPLogins bool `json:"mcpLogins"`
	// MaxMCPServers limita os servidores de cada perfil; MaxMCPKB e MCPSeconds, o tamanho e a
	// demora de cada resposta de um deles.
	MaxMCPServers int `json:"maxMcpServers"`
	MaxMCPKB      int `json:"maxMcpKb"`
	MCPSeconds    int `json:"mcpSeconds"`
}

// DefaultProfilePolicy vale antes de alguém a configurar. Comandos nascem
// desligados: rodam com a conta de quem usa a skill.
var DefaultProfilePolicy = ProfilePolicy{PersonalSkills: true, MaxFileKB: 256, MaxFiles: 50, MaxSkills: 30, MaxLevelKB: 1024, PersonalPlaybooks: true, MaxPlaybooks: 50,
	PersonalMCP: true, MaxMCPServers: 10, MaxMCPKB: 1024, MCPSeconds: 60}

// Check confere os limites.
func (p ProfilePolicy) Check() error {
	for _, l := range []struct {
		name            string
		value, min, max int
	}{
		{"o tamanho de cada arquivo, em KB,", p.MaxFileKB, 16, 1024},
		{"o número de arquivos por skill", p.MaxFiles, 1, 200},
		{"o número de skills por perfil", p.MaxSkills, 1, 100},
		// Três perfis neste teto cabem em protocol.MaxProfileSize: é o limite do pacote.
		{"o tamanho de cada perfil, em KB,", p.MaxLevelKB, 64, 4096},
		{"o número de playbooks por perfil", p.MaxPlaybooks, 1, 200},
		{"o número de servidores MCP por perfil", p.MaxMCPServers, 1, 50},
		{"o tamanho de cada resposta de um servidor MCP, em KB,", p.MaxMCPKB, 16, 8192},
		{"o tempo de cada pedido a um servidor MCP, em segundos,", p.MCPSeconds, 5, 600},
	} {
		if l.value < l.min || l.value > l.max {
			return fmt.Errorf("%w: %s vai de %d a %d", ErrInvalidInput, l.name, l.min, l.max)
		}
	}
	return nil
}

// TeamProfilePolicy é a escolha do time, que só restringe a da organização.
type TeamProfilePolicy struct {
	PersonalSkills bool `json:"personalSkills"`
	Commands       bool `json:"commands"`
	// PersonalPlaybooks deixa usar os pessoais no que é do time.
	PersonalPlaybooks bool `json:"personalPlaybooks"`
	PersonalMCP       bool `json:"personalMcp"`
	// MCPLogins deixa usar no que é do time os servidores com o login de cada pessoa.
	MCPLogins bool `json:"mcpLogins"`
}

// DefaultTeamProfilePolicy é a do time que só segue a organização.
var DefaultTeamProfilePolicy = TeamProfilePolicy{PersonalSkills: true, Commands: true, PersonalPlaybooks: true, PersonalMCP: true, MCPLogins: true}

// Restrict aplica a escolha do time sobre as regras da organização.
func (p ProfilePolicy) Restrict(team TeamProfilePolicy) ProfilePolicy {
	p.PersonalSkills = p.PersonalSkills && team.PersonalSkills
	p.Commands = p.Commands && team.Commands
	p.PersonalPlaybooks = p.PersonalPlaybooks && team.PersonalPlaybooks
	p.PersonalMCP = p.PersonalMCP && team.PersonalMCP
	p.MCPLogins = p.MCPLogins && team.MCPLogins
	return p
}

// EffectiveProfilePolicy são as regras da organização com a escolha do time, se houver.
func EffectiveProfilePolicy(ctx context.Context, store ProfilePolicies, teamID string) (ProfilePolicy, error) {
	policy, err := store.ProfilePolicy(ctx)
	if err != nil || teamID == "" {
		return policy, err
	}
	team, err := store.TeamProfilePolicy(ctx, teamID)
	return policy.Restrict(team), err
}

// ProfilePolicies são as regras gravadas.
type ProfilePolicies interface {
	ProfilePolicy(ctx context.Context) (ProfilePolicy, error)
	TeamProfilePolicy(ctx context.Context, teamID string) (TeamProfilePolicy, error)
}

// ProfileLayer registra um item entregue a uma sandbox.
type ProfileLayer struct {
	Level   ProfileLevel `json:"level"`
	Kind    string       `json:"kind"`
	ItemID  string       `json:"itemId"`
	Name    string       `json:"name"`
	Version int          `json:"version"`
	Hash    string       `json:"hash"`
}

// SandboxProfile é o que uma sandbox buscou e o que ela disse ter aplicado.
type SandboxProfile struct {
	SandboxID string
	// Offered é o último pacote que ela buscou; Applied, o último em vigor nela.
	OfferedHash, AppliedHash     string
	OfferedLayers, AppliedLayers []ProfileLayer
	// Error é o que falhou na última tentativa.
	Error     string
	AppliedAt time.Time
	// MCP diz que o programa da sandbox conhece os servidores MCP.
	MCP bool
	// FailureAuditedAt é a última falha que entrou na auditoria.
	FailureAuditedAt time.Time
}

// Recusas da gravação de um item.
var (
	ErrProfileStale = fmt.Errorf("%w: alguém salvou outra versão enquanto isso; reveja-a antes de salvar", ErrConflict)
	ErrProfileFull  = fmt.Errorf("%w: o perfil passaria do limite de tamanho, de skills ou de playbooks", ErrInvalidInput)
)

// ProfileStore guarda as instruções e as skills dos perfis.
type ProfileStore interface {
	ProfilePolicies
	SetProfilePolicy(ctx context.Context, p ProfilePolicy) error
	SetTeamProfilePolicy(ctx context.Context, teamID string, p TeamProfilePolicy) error
	// ListProfileItems traz os itens dos perfis, as instruções antes e as skills
	// por nome. O conteúdo só vem com files.
	ListProfileItems(ctx context.Context, refs []ProfileRef, files bool) ([]ProfileItem, error)
	// GetProfileItem traz o conteúdo da versão; zero é a em vigor.
	GetProfileItem(ctx context.Context, id string, version int) (ProfileItem, error)
	// ProfileVersions traz as guardadas, a mais recente primeiro.
	ProfileVersions(ctx context.Context, id string) ([]ProfileVersion, error)
	// SaveProfileItem grava item.Version e a põe em vigor: 1 cria o item, e as
	// outras seguem a anterior. Devolve ErrProfileStale se ela não for a seguinte,
	// ErrConflict se o nome já existir no perfil e ErrProfileFull se ele passar
	// de limits. A conferência e a gravação são uma coisa só.
	SaveProfileItem(ctx context.Context, item ProfileItem, limits ProfilePolicy) error
	SetProfileItemState(ctx context.Context, id string, enabled, required bool) error
	DeleteProfileItem(ctx context.Context, id string) error
	// DismissedProfileItems são as skills que a pessoa dispensou.
	DismissedProfileItems(ctx context.Context, userID string) ([]string, error)
	DismissProfileItem(ctx context.Context, userID, id string, dismissed bool) error
	// SandboxProfile devolve ErrNotFound se a sandbox nunca buscou um perfil.
	SandboxProfile(ctx context.Context, sandboxID string) (SandboxProfile, error)
	SetSandboxProfile(ctx context.Context, p SandboxProfile) error
}

// KeptProfileVersions é quantas versões de cada item ficam guardadas.
const KeptProfileVersions = 20

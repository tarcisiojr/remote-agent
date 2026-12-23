package controlplane

import (
	"slices"
	"strings"
)

// Este arquivo diz o que cada escopo de um token de API libera. O escopo só
// reduz: quem decide se a pessoa pode é authz.go, e Can exige os dois.

// Scope é o que um token de API pode alcançar: um recurso e um nível.
type Scope string

// Escopos. Os de escrita incluem a leitura do mesmo recurso.
const (
	SandboxesRead   Scope = "sandboxes:read"
	SandboxesWrite  Scope = "sandboxes:write"
	TasksRead       Scope = "tasks:read"
	TriggersRead    Scope = "triggers:read"
	TriggersWrite   Scope = "triggers:write"
	SchedulesRead   Scope = "schedules:read"
	SchedulesWrite  Scope = "schedules:write"
	BlueprintsRead  Scope = "blueprints:read"
	BlueprintsWrite Scope = "blueprints:write"
	MemoriesRead    Scope = "memories:read"
	MemoriesWrite   Scope = "memories:write"
	ProfileRead     Scope = "profile:read"
	ProfileWrite    Scope = "profile:write"
	AuditRead       Scope = "audit:read"
	// AuditExport não vem com AuditRead: levar a auditoria inteira é mais que lê-la.
	AuditExport Scope = "audit:export"
	UsageRead   Scope = "usage:read"
)

// Scopes são todos os escopos, na ordem em que aparecem para a pessoa.
var Scopes = []Scope{
	SandboxesRead, SandboxesWrite, TasksRead, TriggersRead, TriggersWrite, SchedulesRead, SchedulesWrite,
	BlueprintsRead, BlueprintsWrite, MemoriesRead, MemoriesWrite, ProfileRead, ProfileWrite, AuditRead, AuditExport, UsageRead,
}

// Covers diz se quem tem s pode o que need pede.
func (s Scope) Covers(need Scope) bool {
	if s == need {
		return true
	}
	resource, writes := strings.CutSuffix(string(s), ":write")
	return writes && string(need) == resource+":read"
}

// TokenUse é o token de API com que um pedido chegou.
type TokenUse struct {
	ID     string
	Name   string
	Scopes []Scope
}

// Has diz se o token tem o escopo, ou um que o inclua.
func (t TokenUse) Has(need Scope) bool {
	return slices.ContainsFunc(t.Scopes, func(s Scope) bool { return s.Covers(need) })
}

// anyWrite são os escopos de quem cria recursos com agentes.
var anyWrite = []Scope{SandboxesWrite, TriggersWrite, SchedulesWrite, BlueprintsWrite, MemoriesWrite}

// actionScopes diz com qual escopo um token faz cada ação; um deles basta. Ação
// fora daqui é negada a todo token.
var actionScopes = map[Action][]Scope{
	ReadAudit:   {AuditRead},
	ExportAudit: {AuditExport},
	// Um escopo só: quem decide de quem é o uso é a permissão da pessoa.
	ReadUsage:     {UsageRead},
	ViewTeamUsage: {UsageRead},
	ViewOwnUsage:  {UsageRead},

	ViewSandboxCost: {UsageRead},

	// Criar passa por aqui, seja qual for o recurso: a rota diz qual é.
	UseAgents:     anyWrite,
	ShareWithTeam: anyWrite,

	ViewSandbox:    {SandboxesRead},
	ReadActivity:   {SandboxesRead},
	ReadWorkspace:  {SandboxesRead},
	RenameSandbox:  {SandboxesWrite},
	SuspendSandbox: {SandboxesWrite},
	ResumeSandbox:  {SandboxesWrite},
	DeleteSandbox:  {SandboxesWrite},
	OpenSandbox:    {SandboxesWrite},
	KeepSandbox:    {SandboxesWrite},

	// No agendamento, valem os schedules:* de mesmo nível (scopesFor).
	ViewTrigger:   {TriggersRead},
	EditTrigger:   {TriggersWrite},
	DeleteTrigger: {TriggersWrite},
	RunTrigger:    {TriggersWrite},
	LendTrigger:   {TriggersWrite},

	ViewTask: {TasksRead},
	// Quem apaga o gatilho pelo token já leva as tarefas dele.
	CancelTask: {TriggersWrite},

	// Quem cria algo a partir de um blueprint precisa enxergá-lo. A lista de
	// blueprints continua pedindo blueprints:read, na rota.
	ViewBlueprint:   {BlueprintsRead, SandboxesWrite, TriggersWrite, SchedulesWrite},
	EditBlueprint:   {BlueprintsWrite},
	DeleteBlueprint: {BlueprintsWrite},

	ViewMemory:   {MemoriesRead},
	EditMemory:   {MemoriesWrite},
	DeleteMemory: {MemoriesWrite},

	// Só o perfil da própria pessoa: os do time e da organização ficam de fora,
	// porque o que entra neles roda com a conta de outras pessoas.
	ViewProfile:   {ProfileRead},
	EditProfile:   {ProfileWrite},
	DeleteProfile: {ProfileWrite},
}

// scopesFor são os escopos que liberam a ação no recurso.
func scopesFor(action Action, res Resource) []Scope {
	scopes := actionScopes[action]
	if !res.Schedule || len(scopes) != 1 {
		return scopes
	}
	switch scopes[0] {
	case TriggersRead:
		return []Scope{SchedulesRead}
	case TriggersWrite:
		return []Scope{SchedulesWrite}
	}
	return scopes
}

// inScope diz se o token com que a pessoa chegou alcança a ação. Quem entrou
// pelo navegador não tem token, e nada o reduz.
func inScope(user User, action Action, res Resource) bool {
	return user.Token == nil || slices.ContainsFunc(scopesFor(action, res), user.Token.Has)
}

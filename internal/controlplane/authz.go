package controlplane

import "slices"

// Este arquivo é o único lugar que decide se uma pessoa pode fazer uma ação
// num recurso. As regras são dados (rules): quem precisa decidir pergunta com
// Can ou Authorize, e nunca compara papel nem dono por conta própria.

// Action é algo que uma pessoa pede para fazer.
type Action string

// Ações da organização.
const (
	ManageAccess  Action = "access:manage"
	ManageAgents  Action = "agents:manage"
	ManageLimits  Action = "limits:manage"
	ManageNetwork Action = "network:manage"
	ManageThemes  Action = "themes:manage"
	ReadAudit     Action = "audit:read"
	// UseAnyImage deixa um blueprint usar uma imagem que ninguém liberou ainda.
	UseAnyImage Action = "images:any"
)

// Ações nos recursos das pessoas.
const (
	ViewSandbox    Action = "sandbox:view"
	RenameSandbox  Action = "sandbox:rename"
	SuspendSandbox Action = "sandbox:suspend"
	ResumeSandbox  Action = "sandbox:resume"
	DeleteSandbox  Action = "sandbox:delete"
	// ReadActivity mostra a que a sandbox está ligada e o que aconteceu nela.
	ReadActivity Action = "sandbox:activity"
	// OpenSandbox dá acesso ao que está dentro: sessões, terminal, anexos,
	// mudanças e cópia do workspace.
	OpenSandbox Action = "sandbox:open"
	// PreviewSandbox abre no navegador as portas da sandbox.
	PreviewSandbox Action = "sandbox:preview"

	ViewTrigger   Action = "trigger:view"
	EditTrigger   Action = "trigger:edit"
	DeleteTrigger Action = "trigger:delete"
	// RunTrigger executa agora um agendamento.
	RunTrigger Action = "trigger:run"
	// ReadTriggerSecret mostra o segredo com que se assinam os eventos.
	ReadTriggerSecret Action = "trigger:secret"

	ViewTask Action = "task:view"

	ViewBlueprint   Action = "blueprint:view"
	EditBlueprint   Action = "blueprint:edit"
	DeleteBlueprint Action = "blueprint:delete"

	ViewMemory   Action = "memory:view"
	EditMemory   Action = "memory:edit"
	DeleteMemory Action = "memory:delete"
)

// Relation é o que liga a pessoa ao recurso; uma ação é liberada por relações.
type Relation string

// Relações.
const (
	IsOrgAdmin Relation = "admin"
	IsOwner    Relation = "owner"
	// IsAnyone vale para o recurso aberto a toda a organização.
	IsAnyone Relation = "anyone"
)

// rules diz quais relações liberam cada ação. Ação fora daqui é negada.
var rules = map[Action][]Relation{
	ManageAccess:  {IsOrgAdmin},
	ManageAgents:  {IsOrgAdmin},
	ManageLimits:  {IsOrgAdmin},
	ManageNetwork: {IsOrgAdmin},
	ManageThemes:  {IsOrgAdmin},
	ReadAudit:     {IsOrgAdmin},
	UseAnyImage:   {IsOrgAdmin},

	ViewSandbox:    {IsOwner, IsOrgAdmin},
	RenameSandbox:  {IsOwner, IsOrgAdmin},
	SuspendSandbox: {IsOwner, IsOrgAdmin},
	ResumeSandbox:  {IsOwner, IsOrgAdmin},
	DeleteSandbox:  {IsOwner, IsOrgAdmin},
	ReadActivity:   {IsOwner, IsOrgAdmin},
	OpenSandbox:    {IsOwner, IsOrgAdmin},
	PreviewSandbox: {IsOwner},

	ViewTrigger:       {IsOwner},
	EditTrigger:       {IsOwner},
	DeleteTrigger:     {IsOwner, IsOrgAdmin},
	RunTrigger:        {IsOwner},
	ReadTriggerSecret: {IsOwner},

	ViewTask: {IsOwner, IsOrgAdmin},

	ViewBlueprint:   {IsOwner, IsAnyone},
	EditBlueprint:   {IsOwner, IsOrgAdmin},
	DeleteBlueprint: {IsOwner, IsOrgAdmin},

	ViewMemory:   {IsOwner},
	EditMemory:   {IsOwner},
	DeleteMemory: {IsOwner},
}

// Resource é o que a decisão precisa saber de um recurso. O valor zero é a
// própria organização.
type Resource struct {
	OwnerID string
	// Open marca o que toda a organização usa.
	Open bool
}

// Organization é o recurso das ações da organização.
var Organization = Resource{}

// Resource descreve a sandbox para a autorização.
func (sb Sandbox) Resource() Resource { return Resource{OwnerID: sb.OwnerID} }

// Resource descreve o gatilho ou agendamento para a autorização.
func (t Trigger) Resource() Resource { return Resource{OwnerID: t.OwnerID} }

// Resource descreve a nota para a autorização.
func (m Memory) Resource() Resource { return Resource{OwnerID: m.OwnerID} }

// Resource descreve o blueprint para a autorização. Os do catálogo são da
// organização: não têm dono.
func (b Blueprint) Resource() Resource {
	r := Resource{Open: !b.Private}
	if b.Source == BlueprintSnapshot {
		r.OwnerID = b.CreatedBy
	}
	return r
}

// relations diz o que liga a pessoa ao recurso.
func relations(user User, res Resource) []Relation {
	var out []Relation
	if user.Role == RoleAdmin {
		out = append(out, IsOrgAdmin)
	}
	if user.ID != "" && res.OwnerID == user.ID {
		out = append(out, IsOwner)
	}
	if res.Open {
		out = append(out, IsAnyone)
	}
	return out
}

// Can diz se a pessoa pode fazer a ação no recurso.
func Can(user User, action Action, res Resource) bool {
	allowed := rules[action]
	return slices.ContainsFunc(relations(user, res), func(r Relation) bool { return slices.Contains(allowed, r) })
}

// Authorize é Can com o erro da recusa. O recurso de outra pessoa responde
// como se não existisse; as ações da organização dizem que falta permissão.
func Authorize(user User, action Action, res Resource) error {
	switch {
	case Can(user, action, res):
		return nil
	case res.OwnerID != "":
		return ErrNotFound
	}
	return ErrForbidden
}

// ReachesAll diz se a ação vale para os recursos de qualquer pessoa.
func ReachesAll(user User, action Action) bool { return Can(user, action, Organization) }

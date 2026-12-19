// Package controlplane contém o domínio e a orquestração da plataforma:
// usuários, blueprints, ciclo de vida das sandboxes, auditoria e as portas
// (interfaces) para persistência, provisionamento, secrets e o Relay.
package controlplane

import (
	"context"
	"errors"
	"time"
)

// Erros de domínio, traduzidos pela API em status HTTP.
var (
	ErrNotFound          = errors.New("não encontrado")
	ErrConflict          = errors.New("conflito")
	ErrForbidden         = errors.New("sem permissão")
	ErrInvalidInput      = errors.New("entrada inválida")
	ErrInvalidTransition = errors.New("transição de estado inválida")
)

// Role é o papel do usuário na plataforma.
type Role string

const (
	RoleAdmin Role = "admin"
	RoleDev   Role = "dev"
)

// User é uma pessoa autenticada pelo SSO.
type User struct {
	ID        string    `json:"id"`
	Subject   string    `json:"-"`
	Email     string    `json:"email"`
	Name      string    `json:"name"`
	Role      Role      `json:"role"`
	CreatedAt time.Time `json:"createdAt"`
}

// IsAdmin informa se o usuário tem papel de administrador.
func (u User) IsAdmin() bool { return u.Role == RoleAdmin }

// Blueprint descreve como uma sandbox nasce: imagem, comando inicial das
// sessões, contexto entregue ao agente e, opcionalmente, um workspace já
// configurado (snapshot), no estilo "machine setup" do Devin.
type Blueprint struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Image       string `json:"image"`
	SessionInit string `json:"sessionInit"`
	Context     string `json:"-"`
	MemoryMB    int    `json:"memoryMb"`
	// TemplateVolume é o volume com o workspace configurado (só em snapshots).
	TemplateVolume string    `json:"-"`
	Source         string    `json:"source"` // "builtin" ou "snapshot"
	CreatedBy      string    `json:"createdBy,omitempty"`
	CreatedAt      time.Time `json:"createdAt"`
}

// Fontes de blueprint.
const (
	BlueprintBuiltin  = "builtin"
	BlueprintSnapshot = "snapshot"
)

// Sandbox é um ambiente de execução de um usuário.
type Sandbox struct {
	ID          string       `json:"id"`
	OwnerID     string       `json:"ownerId"`
	Blueprint   string       `json:"blueprint"`
	RepoURL     string       `json:"repoUrl,omitempty"`
	Branch      string       `json:"branch,omitempty"`
	State       SandboxState `json:"state"`
	ProviderRef string       `json:"-"`
	LastError   string       `json:"lastError,omitempty"`
	CreatedAt   time.Time    `json:"createdAt"`
	UpdatedAt   time.Time    `json:"updatedAt"`
}

// AuditEntry registra uma ação relevante, para rastreabilidade.
type AuditEntry struct {
	ID      int64     `json:"id"`
	At      time.Time `json:"at"`
	ActorID string    `json:"actorId"`
	Actor   string    `json:"actor"`
	Action  string    `json:"action"`
	Target  string    `json:"target"`
	Detail  string    `json:"detail,omitempty"`
}

// Store é a persistência do control plane.
type Store interface {
	UpsertUser(ctx context.Context, u User) (User, error)
	GetUser(ctx context.Context, id string) (User, error)

	CreateWebSession(ctx context.Context, token, userID string, expires time.Time) error
	WebSessionUser(ctx context.Context, token string, now time.Time) (User, error)
	DeleteWebSession(ctx context.Context, token string) error

	CreateSandbox(ctx context.Context, s Sandbox) error
	GetSandbox(ctx context.Context, id string) (Sandbox, error)
	// ListSandboxes devolve as sandboxes do dono; ownerID vazio devolve todas.
	ListSandboxes(ctx context.Context, ownerID string) ([]Sandbox, error)
	UpdateSandbox(ctx context.Context, id string, state SandboxState, providerRef, lastError string) error
	DeleteSandbox(ctx context.Context, id string) error

	CreateBlueprint(ctx context.Context, b Blueprint) error
	ListBlueprints(ctx context.Context) ([]Blueprint, error)
	DeleteBlueprint(ctx context.Context, id string) error

	AppendAudit(ctx context.Context, e AuditEntry) error
	ListAudit(ctx context.Context, limit int) ([]AuditEntry, error)
}

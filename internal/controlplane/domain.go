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

	// ExternalRole indica que o provedor de login define o papel.
	ExternalRole bool `json:"-"`
	// Disabled impede a pessoa de entrar e os agentes dela de iniciar tarefas.
	Disabled           bool `json:"-"`
	MustChangePassword bool `json:"-"`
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
	// Setup é o script rodado a cada início da sandbox, antes das sessões.
	Setup    string `json:"-"`
	MemoryMB int    `json:"memoryMb"`
	// CPUs, MemoryMB e DiskGB em zero usam o padrão da plataforma.
	CPUs   int `json:"cpus"`
	DiskGB int `json:"diskGb"`
	// Docker dá à sandbox um Docker só dela; exige isolamento por microVM.
	Docker bool `json:"docker,omitempty"`
	// TemplateVolume é o volume com o workspace configurado (só em snapshots).
	TemplateVolume string `json:"-"`
	Source         string `json:"source"` // "builtin" ou "snapshot"
	// Private marca o blueprint que um agente criou sozinho: só o dono o vê, e o
	// modo automático só o usa em Repo.
	Private bool   `json:"private,omitempty"`
	Repo    string `json:"repo,omitempty"`
	// Version é a versão editada em vigor; 0 se nunca foi editado.
	Version   int       `json:"version,omitempty"`
	CreatedBy string    `json:"createdBy,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
}

// Fontes de blueprint.
const (
	BlueprintBuiltin  = "builtin"
	BlueprintSnapshot = "snapshot"
)

// Estados de uma versão de blueprint.
const (
	VersionBuilding = "building"
	VersionReady    = "ready"
	VersionFailed   = "failed"
)

// BlueprintVersion é uma edição de um blueprint. Vale a mais recente que
// estiver pronta: uma imagem que não constrói não afeta quem usa o blueprint.
type BlueprintVersion struct {
	BlueprintID  string    `json:"-"`
	Version      int       `json:"version"`
	Devcontainer string    `json:"devcontainer"`
	Dockerfile   string    `json:"dockerfile"`
	Image        string    `json:"-"`
	Status       string    `json:"status"`
	Log          string    `json:"log,omitempty"`
	Author       string    `json:"author"`
	CreatedAt    time.Time `json:"createdAt"`
}

// BlueprintProposal é um blueprint sugerido pelo agente de uma sandbox, à
// espera da aprovação do dono dela: um novo, a partir do workspace, ou, com
// BlueprintID, uma mudança nos arquivos de um que já existe.
type BlueprintProposal struct {
	ID          string `json:"id"`
	SandboxID   string `json:"sandboxId"`
	Name        string `json:"name"`
	Description string `json:"description"`
	// Context são as instruções que todo agente do blueprint receberia.
	Context string `json:"context"`
	// Setup é o script de preparação; vazio mantém o do blueprint de origem.
	Setup string `json:"setup"`

	BlueprintID  string `json:"blueprintId,omitempty"`
	BaseVersion  int    `json:"baseVersion,omitempty"` // versão que o agente leu
	Devcontainer string `json:"devcontainer,omitempty"`
	Dockerfile   string `json:"dockerfile,omitempty"`

	CreatedAt time.Time `json:"createdAt"`
}

// Sandbox é um ambiente de execução de um usuário.
type Sandbox struct {
	ID        string `json:"id"`
	OwnerID   string `json:"ownerId"`
	Title     string `json:"title,omitempty"` // do que se trata, para reconhecer na lista
	Blueprint string `json:"blueprint"`
	RepoURL   string `json:"repoUrl,omitempty"`
	Branch    string `json:"branch,omitempty"`
	// TitleByUser impede o agente de trocar o título que a pessoa escolheu.
	TitleByUser bool `json:"-"`
	// SaveWIP envia o trabalho não commitado a um branch do repositório quando
	// a sandbox para. Desligado por padrão: o repositório pode ser público.
	SaveWIP     bool         `json:"saveWip,omitempty"`
	State       SandboxState `json:"state"`
	ProviderRef string       `json:"-"`
	LastError   string       `json:"lastError,omitempty"`
	CreatedAt   time.Time    `json:"createdAt"`
	UpdatedAt   time.Time    `json:"updatedAt"`
}

// Theme é um tema instalado pela empresa. O manifesto é só dado: o CSS é
// sempre gerado pelo pacote themes a partir dos tokens validados.
type Theme struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Title       string    `json:"title"`
	Version     string    `json:"version"`
	ProductName string    `json:"productName"`
	Manifest    []byte    `json:"-"`
	Active      bool      `json:"active"`
	CreatedBy   string    `json:"createdBy"`
	CreatedAt   time.Time `json:"createdAt"`
}

// AuditEntry registra uma ação relevante, para rastreabilidade.
type AuditEntry struct {
	ID      string    `json:"id"`
	At      time.Time `json:"at"`
	ActorID string    `json:"actorId"`
	Actor   string    `json:"actor"`
	Action  string    `json:"action"`
	Target  string    `json:"target"`
	Detail  string    `json:"detail,omitempty"`
}

// Trigger liga eventos de um repositório (ex.: issue com label) a tarefas
// autônomas executadas nas sandboxes do dono do gatilho.
type Trigger struct {
	ID             string `json:"id"`
	Provider       string `json:"provider"` // ProviderGitLab, ProviderGitHub ou uma ferramenta (toolhook)
	Name           string `json:"name"`     // só nos gatilhos de ferramentas
	OwnerID        string `json:"ownerId"`
	RepoURL        string `json:"repoUrl"`
	Label          string `json:"label"`
	Blueprint      string `json:"blueprint"`
	PermissionMode string `json:"permissionMode"`
	SecretHash     string `json:"-"`
	// AllowedUsers são as contas do servidor que também acionam o gatilho. O
	// agente age sempre com a conta do dono, que é quem as escolhe.
	AllowedUsers []string `json:"allowedUsers"`
	// Instructions dizem ao agente o que fazer ao receber um evento.
	Instructions string `json:"instructions"`
	// Listen diz o que aciona o agente: ListenMention, ListenTask ou ListenAll.
	Listen string `json:"listen"`
	// Mention é a marca dos comentários, só com ListenMention.
	Mention   string    `json:"mention"`
	CreatedAt time.Time `json:"createdAt"`
	// LastEvent diz o que aconteceu com o último evento recebido.
	LastEvent   string     `json:"lastEvent"`
	LastEventAt *time.Time `json:"lastEventAt"`
	// Cron, TimeZone e NextRunAt são das tarefas agendadas. Sem NextRunAt, a
	// tarefa está pausada.
	Cron      string     `json:"-"`
	TimeZone  string     `json:"-"`
	NextRunAt *time.Time `json:"-"`
}

// O que aciona o agente num gatilho de repositório.
const (
	ListenMention = "mention" // a label e os comentários que começam com a marca
	ListenTask    = "task"    // a label e todo comentário da tarefa
	ListenAll     = "all"     // toda issue e todo comentário: o agente decide se age
)

// Servidores que disparam tarefas.
const (
	ProviderGitLab = "gitlab"
	ProviderGitHub = "github"
)

// Estados de uma tarefa autônoma.
const (
	TaskStarting = "starting" // criando a sandbox e a sessão
	TaskRunning  = "running"  // o agente está trabalhando
	TaskFailed   = "failed"
	TaskDone     = "done" // o MR foi aceito
	// TaskStopped não é gravado: a sandbox da tarefa foi apagada.
	TaskStopped = "stopped"
)

// Task é uma execução autônoma disparada por um evento.
type Task struct {
	ID        string `json:"id"`
	TriggerID string `json:"triggerId"`
	OwnerID   string `json:"ownerId"`
	SandboxID string `json:"sandboxId"`
	Session   string `json:"session"`
	Project   string `json:"project"`
	IssueIID  int    `json:"issueIid"`
	IssueURL  string `json:"issueUrl"`
	Title     string `json:"title"`
	Branch    string `json:"branch"`
	State     string `json:"state"`
	Detail    string `json:"detail,omitempty"`
	// EventKey identifica o evento de ferramenta que abriu a tarefa.
	EventKey  string    `json:"-"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// Store é a persistência do control plane.
type Store interface {
	// UpsertUser registra quem entrou por um provedor. Papel vazio mantém o que
	// a pessoa já tem (dev, se for nova).
	UpsertUser(ctx context.Context, u User) (User, error)
	ListUsers(ctx context.Context) ([]User, error)
	// CreateLocalUser cria uma conta com senha provisória; ErrConflict se existir.
	CreateLocalUser(ctx context.Context, u User, hash string) (User, error)
	// LocalUser devolve a conta própria e o hash da senha.
	LocalUser(ctx context.Context, subject string) (User, string, error)
	// SetPassword troca a senha de uma conta própria e encerra as sessões dela.
	SetPassword(ctx context.Context, userID, hash string, mustChange bool) error
	// SetUserAccess muda papel e bloqueio; bloquear encerra as sessões.
	SetUserAccess(ctx context.Context, userID string, role Role, disabled bool) error

	LocalLogin(ctx context.Context) (bool, error)
	SetLocalLogin(ctx context.Context, on bool) error
	PutLoginProvider(ctx context.Context, p LoginProvider) error
	ListLoginProviders(ctx context.Context) ([]LoginProvider, error)
	DeleteLoginProvider(ctx context.Context, id string) error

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
	// RepoBlueprint é o que o modo automático usa no repositório da pessoa;
	// ErrNotFound se nada foi definido.
	RepoBlueprint(ctx context.Context, ownerID, repo string) (string, error)
	// ListRepoBases devolve as bases de repositório, da mais nova para a mais antiga.
	ListRepoBases(ctx context.Context) ([]RepoBase, error)
	// SaveRepoBase cria a base ou atualiza o uso dela.
	SaveRepoBase(ctx context.Context, b RepoBase) error
	DeleteRepoBase(ctx context.Context, volume string) error
	SetRepoBlueprint(ctx context.Context, ownerID, repo, blueprintID string) error
	DeleteBlueprint(ctx context.Context, id string) error

	// CreateBlueprintVersion devolve ErrConflict se o número já existir.
	CreateBlueprintVersion(ctx context.Context, v BlueprintVersion) error
	// ListBlueprintVersions traz as mais recentes primeiro.
	ListBlueprintVersions(ctx context.Context, blueprintID string) ([]BlueprintVersion, error)
	// ReadyBlueprintVersions devolve a versão em vigor de cada blueprint
	// editado, sem o log.
	ReadyBlueprintVersions(ctx context.Context) ([]BlueprintVersion, error)
	UpdateBlueprintVersion(ctx context.Context, blueprintID string, version int, status, log string) error
	// DeleteBlueprintVersions apaga todas as edições do blueprint.
	DeleteBlueprintVersions(ctx context.Context, blueprintID string) error
	// FailBuildingVersions marca como falhas as construções interrompidas.
	FailBuildingVersions(ctx context.Context, log string) error

	// PutProposal guarda a proposta da sandbox, no lugar da anterior.
	PutProposal(ctx context.Context, p BlueprintProposal) error
	// ListProposals devolve as propostas das sandboxes do dono.
	ListProposals(ctx context.Context, ownerID string) ([]BlueprintProposal, error)
	DeleteProposal(ctx context.Context, id string) error

	MemoryEnabled(ctx context.Context, userID string) (bool, error)
	SetMemoryEnabled(ctx context.Context, userID string, on bool) error
	// CreateMemory e UpdateMemory devolvem ErrConflict se o título já existir
	// no mesmo repositório. UpdateMemory não troca o repositório.
	CreateMemory(ctx context.Context, m Memory) error
	UpdateMemory(ctx context.Context, m Memory) error
	// ListMemories agrupa por repositório, com as mais recentes primeiro.
	ListMemories(ctx context.Context, ownerID string) ([]Memory, error)
	DeleteMemory(ctx context.Context, ownerID, id string) error

	AppendAudit(ctx context.Context, e AuditEntry) error
	// PageAudit filtra por actorId, actor, action, target e at.
	PageAudit(ctx context.Context, q PageQuery) ([]AuditEntry, error)

	CreateTheme(ctx context.Context, t Theme) error
	GetTheme(ctx context.Context, id string) (Theme, error)
	// ActiveTheme devolve ErrNotFound quando vale o tema padrão.
	ActiveTheme(ctx context.Context) (Theme, error)
	// ListThemes traz os mais recentes primeiro.
	ListThemes(ctx context.Context) ([]Theme, error)
	// ActivateTheme troca o tema ativo; id vazio volta ao padrão.
	ActivateTheme(ctx context.Context, id string) error
	// DeleteTheme devolve ErrConflict se o tema estiver ativo.
	DeleteTheme(ctx context.Context, id string) error

	SetSandboxTitle(ctx context.Context, id, title string, byUser bool) error
	// ListLinks traz os vínculos da sandbox; PutLink cria ou atualiza pelo
	// endereço, e SetLinkState vale para todas as sandboxes da pessoa.
	ListLinks(ctx context.Context, sandboxID string) ([]Link, error)
	PutLink(ctx context.Context, sandboxID string, l Link) error
	SetLinkState(ctx context.Context, ownerID, url, state string) error
	// TargetAudit é a auditoria só destes alvos, a mais recente primeiro.
	TargetAudit(ctx context.Context, targets []string, limit int) ([]AuditEntry, error)

	// Limits devolve nil quando valem os padrões, e SetLimits com nil volta a eles.
	Limits(ctx context.Context) (*Limits, error)
	SetLimits(ctx context.Context, l *Limits) error

	CreateTrigger(ctx context.Context, t Trigger) error
	GetTrigger(ctx context.Context, id string) (Trigger, error)
	ListTriggers(ctx context.Context, ownerID string) ([]Trigger, error)
	SetTriggerUsers(ctx context.Context, id string, users []string) error
	SetTriggerInstructions(ctx context.Context, id, text string) error
	SetTriggerListen(ctx context.Context, id, listen, mention string) error
	// SetTriggerEvent guarda o resultado do último evento recebido.
	SetTriggerEvent(ctx context.Context, id, result string) error
	DeleteTrigger(ctx context.Context, id string) error
	// UpdateSchedule grava o que a pessoa edita numa tarefa agendada.
	UpdateSchedule(ctx context.Context, t Trigger) error
	// DueSchedules traz as tarefas agendadas vencidas.
	DueSchedules(ctx context.Context, now time.Time) ([]Trigger, error)
	// AdvanceSchedule muda a próxima execução se ela ainda for from; devolve
	// false quando outro processo chegou antes ou a pessoa mudou a tarefa.
	AdvanceSchedule(ctx context.Context, id string, from, to time.Time) (bool, error)

	CreateTask(ctx context.Context, t Task) error
	UpdateTask(ctx context.Context, id, sandboxID, session, state, detail string) error
	// FindTaskByBranch acha a tarefa de um gatilho pelo branch de trabalho.
	FindTaskByBranch(ctx context.Context, triggerID, branch string) (Task, error)
	// FindTaskByIssue acha a tarefa de uma issue (evita disparos repetidos).
	FindTaskByIssue(ctx context.Context, triggerID string, issueIID int) (Task, error)
	// TriggerTasksSince traz as tarefas de um gatilho criadas depois de since.
	TriggerTasksSince(ctx context.Context, triggerID string, since time.Time) ([]Task, error)
	ListTasks(ctx context.Context, ownerID string) ([]Task, error)
	// PageTasks filtra por state, sandboxId, triggerId, project, title e
	// createdAt; dono vazio traz as de todos. Uma tarefa em andamento cuja
	// sandbox não existe mais vem como TaskStopped.
	PageTasks(ctx context.Context, ownerID string, q PageQuery) ([]Task, error)
	// DoneTasks traz as tarefas concluídas cuja sandbox ainda existe.
	DoneTasks(ctx context.Context) ([]Task, error)
}

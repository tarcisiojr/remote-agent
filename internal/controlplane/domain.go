// Package controlplane contém o domínio comum da plataforma e o ciclo de vida
// das sandboxes: tipos, erros, máquina de estados, limites, auditoria e as
// portas (interfaces) para persistência, provisionamento, segredos e o Relay.
//
// Cada outro assunto tem um pacote próprio, que depende deste e nunca o
// contrário: access, automation, blueprints e memory.
package controlplane

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"remote-agents/internal/controlplane/scm"
	"remote-agents/internal/controlplane/toolhook"
)

// Erros de domínio, traduzidos pela API em status HTTP.
var (
	ErrNotFound          = errors.New("não encontrado")
	ErrConflict          = errors.New("conflito")
	ErrForbidden         = errors.New("sem permissão")
	ErrInvalidInput      = errors.New("entrada inválida")
	ErrInvalidTransition = errors.New("transição de estado inválida")

	// ErrLoginEnded indica que o login no navegador venceu ou foi encerrado.
	ErrLoginEnded = errors.New("o login acabou; entre de novo")
	// ErrLastAdmin e ErrNotInTeam detalham os erros acima.
	ErrLastAdmin = fmt.Errorf("%w: a plataforma ficaria sem nenhum administrador com acesso", ErrConflict)
	ErrNotInTeam = fmt.Errorf("%w: esse time não existe ou a pessoa não faz parte dele", ErrInvalidInput)
)

// Role é o papel do usuário na plataforma.
type Role string

const (
	RoleAdmin Role = "admin"
	// RoleAuditor só lê a auditoria e o uso: não opera agentes.
	RoleAuditor Role = "auditor"
	RoleDev     Role = "dev"
)

// ValidRole diz se o papel existe.
func ValidRole(r Role) bool { return r == RoleAdmin || r == RoleAuditor || r == RoleDev }

// User é uma pessoa autenticada pelo SSO.
type User struct {
	ID        string    `json:"id"`
	Subject   string    `json:"-"`
	Email     string    `json:"email"`
	Name      string    `json:"name"`
	Role      Role      `json:"role"`
	CreatedAt time.Time `json:"createdAt"`

	// ExternalRole indica que o provedor de login define o papel. Com AdminGroup, só enquanto o
	// grupo responde por ele: ver LoginGroups.GivesAdmin.
	ExternalRole bool `json:"-"`
	// AdminGroup é o provedor cujo grupo, por SCIM, a fez administradora: sair dele a rebaixa.
	AdminGroup string `json:"-"`
	// Disabled impede a pessoa de entrar e os agentes dela de iniciar tarefas.
	Disabled bool `json:"-"`
	// BlockedByAdmin e BlockedByProvider dizem quem a bloqueou: cada um só desfaz o seu.
	BlockedByAdmin     bool `json:"-"`
	BlockedByProvider  bool `json:"-"`
	MustChangePassword bool `json:"-"`
	// LastLoginAt é a última vez que um provedor de login a reconheceu; zero, se
	// a plataforma não sabe. Nas contas com senha, fica vazio.
	LastLoginAt time.Time `json:"-"`
	// SecondFactor diz que a conta própria tem um segundo fator valendo.
	SecondFactor bool `json:"-"`
	// Teams são os times da pessoa.
	Teams []Membership `json:"-"`
	// Token é o token de API com que ela fez este pedido; nil, entrou pelo
	// navegador. Não vai ao banco.
	Token *TokenUse `json:"-"`
}

// Blueprint descreve como uma sandbox nasce: imagem, comando inicial das
// sessões, contexto entregue ao agente e, opcionalmente, um workspace já
// configurado (snapshot), no estilo "machine setup" do Devin.
type Blueprint struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Image       string `json:"image"`
	// Proof e ImageSource são o digest e a assinatura de Image e o resumo dos
	// arquivos de que ela saiu.
	Proof       ImageProof `json:"-"`
	ImageSource string     `json:"-"`
	SessionInit string     `json:"sessionInit"`
	Context     string     `json:"-"`
	// Setup é o script rodado a cada início da sandbox, antes das sessões.
	Setup string `json:"-"`
	// Checks são os comandos que conferem uma versão nova numa sandbox de teste.
	Checks   []string `json:"-"`
	MemoryMB int      `json:"memoryMb"`
	// CPUs, MemoryMB e DiskGB em zero usam o padrão da plataforma.
	CPUs   int `json:"cpus"`
	DiskGB int `json:"diskGb"`
	// Size é o tamanho do catálogo que o blueprint pede. Se ele não for
	// permitido, valem CPUs e MemoryMB.
	Size string `json:"size,omitempty"`
	// Docker dá à sandbox um Docker só dela; exige isolamento por microVM.
	Docker bool `json:"docker,omitempty"`
	// Browser dá ao agente um navegador sem tela, para ver e testar a aplicação.
	Browser bool `json:"browser,omitempty"`
	// TemplateVolume é o volume com o workspace configurado (só em snapshots).
	TemplateVolume string `json:"-"`
	Source         string `json:"source"` // "builtin" ou "snapshot"
	// Private restringe o blueprint ao dono e, se houver, ao time. Com Repo, um
	// agente o criou sozinho, e o modo automático só o usa nesse repositório.
	Private bool   `json:"private,omitempty"`
	TeamID  string `json:"teamId,omitempty"`
	Repo    string `json:"repo,omitempty"`
	// OriginTeam é o time de onde veio o workspace: uma cópia não fica mais
	// aberta do que a origem, nem depois que ela ou o time acabam.
	OriginTeam string `json:"-"`
	// AccountTeam é o time cuja conta de código leu o workspace: ver
	// Sandbox.AccountTeam. Só quem é dele agora usa o blueprint (UsableBy).
	AccountTeam string `json:"-"`
	// Network é a lista de destinos com que ele nasce; nil é a da organização. Só
	// CreateBlueprint a lê: depois, quem sabe dela é NetworkListStore.
	Network []string `json:"-"`
	// Version é a versão editada em vigor; 0 se nunca foi editado.
	Version   int       `json:"version,omitempty"`
	CreatedBy string    `json:"createdBy,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
}

// Origin é o time a que o workspace do blueprint pertence, se for de um.
func (b Blueprint) Origin() string { return cmp.Or(b.TeamID, b.OriginTeam) }

// ManyTeams é a origem de um workspace que juntou o de mais de um time. Nenhum
// time tem esse id: as cópias ficam só com a pessoa.
const ManyTeams = "*"

// JoinOrigins é a origem de um workspace feito de dois; vazio é de nenhum time.
func JoinOrigins(a, b string) string {
	if a != "" && b != "" && a != b {
		return ManyTeams
	}
	return cmp.Or(a, b)
}

// ReadWith anota que o conteúdo da sandbox passa a ser também do time cuja conta
// ela usa; vazio, a conta é da pessoa, e o que já era do time continua sendo.
func (sb *Sandbox) ReadWith(teamID string) {
	sb.OriginTeam, sb.AccountTeam = JoinOrigins(sb.OriginTeam, teamID), JoinOrigins(sb.AccountTeam, teamID)
}

// Fontes de blueprint.
const (
	BlueprintBuiltin  = "builtin"
	BlueprintSnapshot = "snapshot"
)

// AutoBlueprint deixa a plataforma escolher: o que o agente definiu para o
// repositório ou, sem isso, o primeiro do catálogo.
const AutoBlueprint = "auto"

// Auditor registra quem fez o quê.
type Auditor interface {
	Audit(ctx context.Context, actor User, action, target, detail string)
}

// Estados de uma versão de blueprint.
const (
	VersionBuilding = "building"
	// VersionScanning é a construída que espera a verificação, porque as regras impedem
	// imagens; VersionBlocked, a que elas impediram.
	VersionScanning = "scanning"
	VersionBlocked  = "blocked"
	// VersionTesting é a que espera o teste de uma sandbox, e VersionRejected, a que não
	// passou nele.
	VersionTesting  = "testing"
	VersionRejected = "rejected"
	VersionReady    = "ready"
	VersionFailed   = "failed"
)

// BlueprintVersion é uma edição de um blueprint. Vale a mais recente que
// estiver pronta: uma imagem que não constrói não afeta quem usa o blueprint.
type BlueprintVersion struct {
	BlueprintID  string     `json:"-"`
	Version      int        `json:"version"`
	Devcontainer string     `json:"devcontainer"`
	Dockerfile   string     `json:"dockerfile"`
	Image        string     `json:"-"`
	Proof        ImageProof `json:"-"`
	// Check é o que se sabe da imagem dela; nil enquanto não há uma.
	Check  *ImageView `json:"imageCheck,omitempty"`
	Status string     `json:"status"`
	Log    string     `json:"log,omitempty"`
	Author string     `json:"author"`
	// NeedsTest é decidido ao salvar: desligar o teste depois não a publica.
	NeedsTest bool `json:"-"`
	// Automatic é a que a manutenção fez, com os mesmos arquivos da que valia.
	Automatic bool `json:"automatic,omitempty"`
	// Workspace é o volume que ela pôs para valer; vazio, vale o do blueprint.
	Workspace string    `json:"-"`
	CreatedAt time.Time `json:"createdAt"`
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
	ID      string `json:"id"`
	OwnerID string `json:"ownerId"`
	// TeamID é o time que vê a sandbox; vazio, ela é pessoal.
	TeamID    string `json:"teamId,omitempty"`
	Title     string `json:"title,omitempty"` // do que se trata, para reconhecer na lista
	Blueprint string `json:"blueprint"`
	RepoURL   string `json:"repoUrl,omitempty"`
	Branch    string `json:"branch,omitempty"`
	// TitleByUser impede o agente de trocar o título que a pessoa escolheu.
	TitleByUser bool `json:"-"`
	// SaveWIP envia o trabalho não commitado a um branch do repositório quando
	// a sandbox para. Desligado por padrão: o repositório pode ser público.
	SaveWIP bool `json:"saveWip,omitempty"`
	// Pool é o gatilho de que a sandbox é reserva: clonada e preparada à
	// espera de uma tarefa. Reservas não aparecem na lista da pessoa.
	Pool string `json:"-"`
	// ConnectionID é a conta de código que a sandbox usa sempre (Connection).
	// Vazio nas que nasceram sem uma: vale a regra automática.
	ConnectionID string `json:"-"`
	// OriginTeam é o time a que o conteúdo do workspace pertence, se veio do
	// blueprint de um: ver JoinOrigins. Acompanha a sandbox até o fim.
	OriginTeam string `json:"originTeam,omitempty"`
	// AccountTeam é o time com cuja conta de código o workspace foi ou pode ter
	// sido lido. Não some quando a sandbox troca de conta: o conteúdo continua lá.
	AccountTeam string `json:"accountTeam,omitempty"`
	// OriginTask é a tarefa que abriu a sandbox; vazio, foi a pessoa. Fica quando
	// a tarefa ou o gatilho dela são apagados.
	OriginTask  string       `json:"-"`
	State       SandboxState `json:"state"`
	ProviderRef string       `json:"-"`
	// LastError é por que ela falhou. Rodando, é o que se perdeu ao
	// recriá-la. Ao retomar, continua o de antes até ela ligar.
	LastError string    `json:"lastError,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
	// Size é o tamanho escolhido no catálogo; vazio, o do blueprint. Vale ao
	// criar e ao retomar.
	Size string `json:"size,omitempty"`
	// Docker diz se o ambiente dela tem Docker: o blueprint pode mudar depois. nil
	// é o das sandboxes de antes de isso ser guardado.
	Docker *bool `json:"-"`
	// Browser diz se o ambiente dela tem o navegador, que também não muda com o blueprint.
	Browser bool `json:"-"`
	// CPUs e MemoryMB são o que ela reservou da última vez que ligou, para medir o
	// uso; 0 é "ainda não se sabe".
	CPUs     int `json:"-"`
	MemoryMB int `json:"-"`
	// WebEditorCPUs e WebEditorMemoryMB são o que o editor no navegador aberto nela reserva.
	WebEditorCPUs     int `json:"-"`
	WebEditorMemoryMB int `json:"-"`
	// Pinned impede a plataforma de apagá-la sozinha.
	Pinned bool `json:"pinned,omitempty"`
	// KeepOnUntil impede a suspensão por falta de uso até esta hora.
	KeepOnUntil *time.Time `json:"keepOnUntil,omitempty"`
	// KeepOnSince é quando o dono pediu: o prazo máximo conta daí.
	KeepOnSince *time.Time `json:"-"`
	// SuspendedAt é quando ela foi suspensa; nil se está ligada.
	SuspendedAt *time.Time `json:"suspendedAt,omitempty"`
	// Work é o que se sabia do trabalho não enviado quando ela foi suspensa.
	Work WorkState `json:"-"`
	// AgreedKeep é o prazo das concluídas (Limits.DoneKeep) que já valia quando
	// ela foi suspensa com a tarefa concluída, em segundos. Só ele dispensa o aviso; 0 nunca dispensa.
	AgreedKeep int64 `json:"-"`
	Retention
	// ImageDigest é o conteúdo da imagem com que ela foi pedida; vazio, se não foi
	// construída aqui.
	ImageDigest string `json:"-"`
	// NetworkLimit é o que ela não pode ultrapassar na internet, mesmo depois de o
	// agente trocar de blueprint: nil é sem limite, e vazio é nada além do agente.
	NetworkLimit []string `json:"-"`
	// NetworkLimitExact são os nomes do limite que quem administra liberou por inteiro: só
	// eles levam à rede interna. O que veio da lista de um blueprint não está aqui.
	NetworkLimitExact []string `json:"-"`
	// OwnVariables são as variáveis do dono que ela recebe, se um gatilho ou agendamento a
	// abriu: a escolha dele ao nascer, que depois muda como diz FollowVariables. nil é a que a
	// pessoa abriu, que recebe todas.
	OwnVariables *VariableChoice `json:"-"`
	// FreedVariables são as que o dono liberou depois, só nela.
	FreedVariables []string `json:"-"`
}

// Retention é a exclusão marcada de uma sandbox suspensa. Retomá-la a desfaz.
type Retention struct {
	// DeleteAt é a data prometida ao dono; nil se não está marcada.
	DeleteAt *time.Time `json:"-"`
	// NoticeAt é quando o aviso foi registrado. Sem DeleteAt, foi o de que ela
	// fica por ter trabalho não enviado.
	NoticeAt *time.Time `json:"-"`
	// NoticeSent diz que o aviso também saiu no canal do dono.
	NoticeSent bool `json:"-"`
}

// WorkState é o que se sabe do trabalho de uma sandbox que não está em nenhum
// repositório remoto. Vazio: nunca se perguntou.
type WorkState string

const (
	WorkClean   WorkState = "clean"   // tudo enviado
	WorkUnsent  WorkState = "unsent"  // há mudança ou commit só nela
	WorkUnknown WorkState = "unknown" // ela não respondeu
)

// Memory é uma nota de aprendizado dos agentes. As que um agente escreve são
// sempre pessoais: podem vir de conteúdo não confiável, e não devem chegar aos
// agentes de outra pessoa. As de um time são escritas por gente.
type Memory struct {
	ID      string `json:"id"`
	OwnerID string `json:"ownerId"`
	TeamID  string `json:"teamId,omitempty"`
	// Repo é o repositório da nota (servidor/grupo/projeto); vazio vale para todos.
	Repo    string `json:"repo"`
	Title   string `json:"title"`
	Summary string `json:"summary"`
	Content string `json:"content,omitempty"`
	// ByAgent diz se a versão atual foi escrita por um agente.
	ByAgent   bool      `json:"byAgent"`
	SandboxID string    `json:"sandboxId,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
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
	// DetailHidden diz que há um detalhe, e que só o dono o lê.
	DetailHidden bool `json:"detailHidden,omitempty"`
	// TokenID e TokenName dizem com qual token de API a ação foi feita; vazios,
	// foi pelo navegador ou por um agente.
	TokenID   string `json:"tokenId,omitempty"`
	TokenName string `json:"tokenName,omitempty"`
}

// Trigger liga eventos de um repositório (ex.: issue com label) a tarefas
// autônomas executadas nas sandboxes do dono do gatilho.
type Trigger struct {
	ID       string `json:"id"`
	Provider string `json:"provider"` // ProviderGitLab, ProviderGitHub ou uma ferramenta (toolhook)
	Name     string `json:"name"`     // só nos gatilhos de ferramentas
	OwnerID  string `json:"ownerId"`
	TeamID   string `json:"teamId,omitempty"` // time que o vê; vazio, é pessoal
	RepoURL  string `json:"repoUrl"`
	// ConnectionID é a conta, do dono ou do time, que o gatilho e as sandboxes
	// dele usam.
	// Como em Sandbox, vazio é a regra automática.
	ConnectionID string `json:"-"`
	Label        string `json:"label"`
	Blueprint    string `json:"blueprint"`
	// Agent é o agente homologado que executa as tarefas; vazio, o padrão da
	// sandbox (o do blueprint ou o da plataforma).
	Agent          string `json:"agent"`
	PermissionMode string `json:"permissionMode"`
	SecretHash     string `json:"-"`
	// SecretDrawn diz que o segredo foi sorteado, antes de eles saírem da chave da
	// plataforma. Só nesse caso o hash vale.
	SecretDrawn bool `json:"-"`
	// OldSecret diz que o evento de agora chegou com o segredo da chave anterior.
	OldSecret bool `json:"-"`
	// AllowedUsers são as contas do servidor que também acionam o gatilho. Só o
	// dono as escolhe: quem elas acionam age por ele.
	AllowedUsers []string `json:"allowedUsers"`
	// Instructions dizem ao agente o que fazer ao receber um evento.
	Instructions string `json:"instructions"`
	// Playbook é de onde as instruções saíram; nil, alguém as escreveu.
	Playbook *TriggerPlaybook `json:"playbook"`
	// Listen diz o que aciona o agente: ListenMention, ListenTask ou ListenAll.
	Listen string `json:"listen"`
	// Mention é a marca dos comentários, só com ListenMention.
	Mention string `json:"mention"`
	// Warm é quantas sandboxes de reserva o gatilho mantém (0 a MaxWarm).
	Warm int `json:"warm"`
	// WaitDays é por quantos dias uma tarefa dele espera na fila (1 a MaxWaitDays).
	WaitDays int `json:"waitDays"`
	// TurnAt é quando a última tarefa dele saiu da fila para começar; nil, nenhuma saiu.
	TurnAt    *time.Time `json:"-"`
	CreatedAt time.Time  `json:"createdAt"`
	// LastEvent diz o que aconteceu com o último evento recebido.
	LastEvent   string     `json:"lastEvent"`
	LastEventAt *time.Time `json:"lastEventAt"`
	// Flow acompanha as tarefas pelo quadro do git; nil, não acompanha.
	Flow *Flow `json:"flow"`
	// FlowError diz o que impede o fluxo de andar e o que fazer.
	FlowError string `json:"flowError"`
	// Review liga o revisor de MRs e PRs; nil, desligado.
	Review *TriggerReview `json:"review"`
	// Fix liga a correção do CI dos MRs e PRs das tarefas; nil, desligada.
	Fix *TriggerFix `json:"fix"`
	// Prints deixa o agente publicar prints no MR das tarefas; nil, desligado.
	Prints *TriggerPrints `json:"prints"`
	// OwnVariables são as variáveis do dono que as sandboxes das tarefas recebem. A API
	// mostra os nomes só a ele.
	OwnVariables VariableChoice `json:"-"`
	// Cron, TimeZone e NextRunAt são das tarefas agendadas. Sem NextRunAt, a
	// tarefa está pausada.
	Cron      string     `json:"-"`
	TimeZone  string     `json:"-"`
	NextRunAt *time.Time `json:"-"`
}

// IsTool diz se o gatilho recebe eventos de uma ferramenta, e não de um repositório.
func (t Trigger) IsTool() bool {
	return slices.Contains([]string{toolhook.Grafana, toolhook.Datadog, toolhook.Custom}, t.Provider)
}

// IsSchedule diz se quem aciona o gatilho é o relógio.
func (t Trigger) IsSchedule() bool { return t.Provider == ProviderSchedule }

// O que aciona o agente num gatilho de repositório.
const (
	ListenMention = "mention" // a label e os comentários que começam com a marca
	ListenTask    = "task"    // a label e todo comentário da tarefa
	ListenAll     = "all"     // toda issue e todo comentário: o agente decide se age
)

// Servidores que disparam tarefas.
const (
	ProviderGitLab = scm.GitLab
	ProviderGitHub = scm.GitHub
	// ProviderSchedule marca os gatilhos acionados pelo relógio.
	ProviderSchedule = "schedule"
)

// Estados de uma tarefa autônoma.
const (
	TaskWaiting  = "waiting"  // espera uma vaga, do dono ou do time, ou a verba do time
	TaskStarting = "starting" // criando a sandbox e a sessão
	TaskRunning  = "running"  // o agente está trabalhando
	TaskFailed   = "failed"
	TaskDone     = "done" // o MR foi aceito
	// TaskCanceled saiu da fila sem começar: alguém a cancelou, o prazo venceu ou o pedido
	// deixou de valer.
	TaskCanceled = "canceled"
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
	EventKey string `json:"-"`
	// Pending é o que falta dizer ao agente, guardado enquanto a tarefa espera
	// uma vaga.
	Pending string `json:"-"`
	// BudgetTold é o mês da verba do time cuja falta já foi contada, nesta espera, ao dono
	// e na issue.
	BudgetTold *time.Time `json:"-"`
	// RequestedBy é o usuário do servidor de código que acionou a tarefa por
	// último; vazio num agendamento ou evento, que ninguém pediu na hora.
	RequestedBy string `json:"-"`
	TaskWait
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

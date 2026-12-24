package controlplane

import (
	"context"
	"time"
)

// A persistência é dividida por assunto. Quem usa declara só o que precisa,
// compondo estas interfaces ou escolhendo métodos delas.

// UserStore guarda as pessoas e a senha das contas próprias.
type UserStore interface {
	// UpsertUser registra quem entrou por um provedor. Papel vazio mantém o que
	// a pessoa já tem (dev, se for nova). O último administrador com acesso
	// continua administrador, mesmo que o provedor diga outra coisa.
	UpsertUser(ctx context.Context, u User) (User, error)
	GetUser(ctx context.Context, id string) (User, error)
	ListUsers(ctx context.Context) ([]User, error)
	// CreateLocalUser cria uma conta com senha provisória; ErrConflict se existir.
	CreateLocalUser(ctx context.Context, u User, hash string) (User, error)
	// LocalUser devolve a conta própria e o hash da senha.
	LocalUser(ctx context.Context, subject string) (User, string, error)
	// SetPassword troca a senha de uma conta própria e encerra os logins dela, prontos ou não.
	// dropTokens apaga também os tokens de API; devolve quantos eram.
	SetPassword(ctx context.Context, userID, hash string, mustChange, dropAccess bool) (DroppedAccess, error)
	// SetUserAccess muda o papel e o bloqueio da administração, que encerra as sessões; o do
	// provedor (BlockedByProvider) fica como está. Devolve
	// ErrConflict se a plataforma ficaria sem nenhum administrador com acesso.
	SetUserAccess(ctx context.Context, userID string, role Role, disabled bool) error
}

// RepoRuleStore guarda em quais repositórios a organização e os times deixam os
// agentes trabalharem. É separado do nome e das regras deles: quem muda uma
// coisa não regrava a outra. A lista da conta de código está nela.
type RepoRuleStore interface {
	OrganizationRepos(ctx context.Context) (RepoRule, error)
	SetOrganizationRepos(ctx context.Context, old, r RepoRule) error
	// TeamRepos e SetTeamRepos devolvem ErrNotFound se o time não existe.
	TeamRepos(ctx context.Context, teamID string) (RepoRule, error)
	SetTeamRepos(ctx context.Context, teamID string, old, r RepoRule) error
}

// TeamStore guarda a organização, os times e quem faz parte deles.
type TeamStore interface {
	Organization(ctx context.Context) (Organization, error)
	SetOrganization(ctx context.Context, o Organization) error
	// SecurityRules são todas as regras de segurança da organização, lidas de uma vez.
	SecurityRules(ctx context.Context) (SecurityRules, error)
	// SetSecurityRules as troca, todas ou nenhuma. Devolve ErrPolicyChanged se a
	// revisão guardada não é mais seen. audit é gravada junto: não há mudança sem rastro.
	SetSecurityRules(ctx context.Context, r SecurityRules, seen string, audit AuditEntry) error
	// CreateTeam e UpdateTeam devolvem ErrConflict se o nome já existir.
	CreateTeam(ctx context.Context, t Team) error
	UpdateTeam(ctx context.Context, t Team) error
	GetTeam(ctx context.Context, id string) (Team, error)
	// ListTeams traz os times por nome.
	ListTeams(ctx context.Context) ([]Team, error)
	// DeleteTeam apaga o time; os recursos dele voltam a ser pessoais do dono.
	DeleteTeam(ctx context.Context, id string) error
	// ListMembers traz os membros por nome.
	ListMembers(ctx context.Context, teamID string) ([]Member, error)
	// AddMember põe a pessoa no time; ErrConflict se ela já está nele.
	AddMember(ctx context.Context, teamID, userID string, role TeamRole) error
	// SetMemberRole muda o papel de quem está no time; ErrNotFound se já saiu. Quem veio de
	// um grupo passa a ser como quem foi incluído à mão.
	SetMemberRole(ctx context.Context, teamID, userID string, role TeamRole) error
	// RemoveMember tira a pessoa do time; os recursos dela que estavam nele
	// voltam a ser pessoais.
	RemoveMember(ctx context.Context, teamID, userID string) error
	// PutGroupMember põe no time, ou muda o papel de, quem um grupo do provedor de login
	// colocou. ErrConflict se a pessoa foi incluída à mão: ela não muda. ErrNotFound se o grupo
	// não a põe mais ali.
	PutGroupMember(ctx context.Context, teamID, userID, provider string, role TeamRole) error
	// RemoveGroupMember é RemoveMember só para quem ainda está no time pelo grupo do
	// provedor; ErrNotFound para os outros, e para quem os grupos do SCIM ainda mantêm nele.
	RemoveGroupMember(ctx context.Context, teamID, userID, provider string) error
	// UnsureGroups anota que o último login da pessoa não trouxe os grupos do provedor.
	UnsureGroups(ctx context.Context, userID, provider string) error
}

// LoginGroupStore guarda que grupo de cada provedor de login dá que time.
type LoginGroupStore interface {
	// LoginGroups devolve as regras do provedor; quem nunca as teve recebe as vazias.
	LoginGroups(ctx context.Context, provider string) (LoginGroups, error)
	// PutLoginGroups as troca, para o provedor como ele é agora, e apaga o problema anotado.
	// Com Revision, só se ainda forem as que a pessoa viu: senão, ErrPolicyChanged, e também se
	// um grupo recebido que ela escolheu agora não existe mais com aquele nome. No SCIM, quem
	// fica sem ligação continua no time, sem confirmação.
	// ErrNotFound se um time não existe.
	PutLoginGroups(ctx context.Context, g LoginGroups) error
	// NoteGroupsProblem anota por que os grupos não foram lidos. Diz se é hora de avisar quem
	// administra: o último aviso foi até since.
	NoteGroupsProblem(ctx context.Context, provider, problem string, at, since time.Time) (notify bool, err error)
	// ClearGroupsProblem apaga a anotação, porque um login trouxe os grupos.
	ClearGroupsProblem(ctx context.Context, provider string) error
}

// LoginStore guarda as formas de entrar na plataforma.
type LoginStore interface {
	LocalLogin(ctx context.Context) (bool, error)
	SetLocalLogin(ctx context.Context, on bool) error
	PutLoginProvider(ctx context.Context, p LoginProvider) error
	ListLoginProviders(ctx context.Context) ([]LoginProvider, error)
	// DeleteLoginProvider apaga também as regras dos grupos e o SCIM dele.
	DeleteLoginProvider(ctx context.Context, id string) error
}

// WebSessionStore guarda os logins em andamento.
type WebSessionStore interface {
	CreateWebLogin(ctx context.Context, token string, l WebLogin) error
	// RenewWebLogin troca o cookie e os prazos do login l.ID, que continua o mesmo.
	RenewWebLogin(ctx context.Context, token string, l WebLogin) error
	// FindWebLogin acha o login pelo valor do cookie, valha ele ou não. Quem confere os
	// prazos é o pacote access.
	FindWebLogin(ctx context.Context, token string) (SignedIn, error)
	// GetWebLogin é FindWebLogin pelo id.
	GetWebLogin(ctx context.Context, id string) (SignedIn, error)
	// ListWebLogins traz os da pessoa, do usado por último ao mais antigo.
	ListWebLogins(ctx context.Context, userID string) ([]WebLogin, error)
	// TouchWebLogin anota o uso; a data nunca volta.
	TouchWebLogin(ctx context.Context, id string, at time.Time) error
	// DeleteWebLogins encerra os da pessoa que têm um dos ids, e devolve quantos eram.
	DeleteWebLogins(ctx context.Context, userID string, ids []string) (int, error)
	// SweepWebLogins apaga os que as regras não deixam mais valer, de todos.
	SweepWebLogins(ctx context.Context, p LoginPolicy, now time.Time) error
}

// SecondFactorStore guarda o segundo fator das contas próprias e os logins à espera dele.
type SecondFactorStore interface {
	// SecondFactor devolve o fator que vale; ErrNotFound, a pessoa não tem.
	SecondFactor(ctx context.Context, userID string) (SecondFactor, error)
	// PendingFactor devolve o que a pessoa começou a ligar e ainda não confirmou.
	PendingFactor(ctx context.Context, userID string) (SecondFactor, error)
	// PutPendingFactor guarda um por confirmar, no lugar do anterior, e devolve o id deste.
	PutPendingFactor(ctx context.Context, f SecondFactor) (replaced string, err error)
	// TryFactor conta uma tentativa (FactorTries.Next) e devolve a conta. É uma coisa só:
	// pedidos simultâneos contam cada um a sua.
	TryFactor(ctx context.Context, id string, now time.Time) (FactorTries, error)
	// UseFactorStep gasta o código de um passo e zera as tentativas. Devolve ErrConflict se
	// este passo, ou um depois dele, já foi usado.
	UseFactorStep(ctx context.Context, id string, step int64) error
	// ActivateFactor troca o fator da pessoa, os códigos de recuperação e, se pedido, a senha, e apaga os
	// tokens; encerra os logins dela, prontos ou não. Devolve quantos tokens eram, e
	// ErrConflict se o fator que vale não é o que a pessoa provou ter (SecondFactor.Replaces).
	ActivateFactor(ctx context.Context, a FactorActivation) (DroppedAccess, error)
	// SetRecoveryCodes troca os códigos de recuperação de quem tem o fator.
	SetRecoveryCodes(ctx context.Context, factorID string, hashes []string) error
	// UseRecoveryCode gasta um código, zera as tentativas e diz quantos restam; ErrNotFound, ele não vale.
	UseRecoveryCode(ctx context.Context, userID, hash string) (left int, err error)
	// DeleteFactors apaga os fatores da pessoa e os códigos, e devolve os ids, para o cofre.
	// Com endLogins, encerra também os logins dela; sem, eles deixam de contar como provados.
	DeleteFactors(ctx context.Context, userID string, endLogins bool) ([]string, error)

	CreateLoginStep(ctx context.Context, token string, s LoginStep) error
	// TryLoginStep conta uma tentativa no login à espera e o devolve; ErrNotFound, ele não
	// existe, venceu ou já gastou as most tentativas.
	TryLoginStep(ctx context.Context, token string, now time.Time, most int) (LoginStep, error)
	// GetLoginStep é TryLoginStep sem contar.
	GetLoginStep(ctx context.Context, token string, now time.Time) (LoginStep, error)
	// EndLoginStep o gasta: só um de dois pedidos simultâneos consegue; o outro recebe
	// ErrNotFound.
	EndLoginStep(ctx context.Context, token string) error
	// SweepLoginSteps apaga os vencidos.
	SweepLoginSteps(ctx context.Context, now time.Time) error
}

// SandboxStore guarda as sandboxes.
type SandboxStore interface {
	// CreateSandbox devolve ErrConflict se o dono já tiver quota.Owned sandboxes
	// e RunningLimitError se tiver quota.Running ligadas. A conferência e a
	// criação são uma coisa só. A quota do time (TeamBudget.Running) vale sempre,
	// aqui, em ResumeSandbox e em ClaimWarmSandbox: TeamRunningLimitError.
	CreateSandbox(ctx context.Context, s Sandbox, quota Quota) error
	// ResumeSandbox passa a sandbox de from para StateResuming, como
	// UpdateSandbox, se o dono tiver menos que running ligadas; 0 não limita.
	// LastError fica como está: ele diz o que se perdeu, se algo se perdeu.
	ResumeSandbox(ctx context.Context, id string, from SandboxState, running int) error
	GetSandbox(ctx context.Context, id string) (Sandbox, error)
	ListSandboxes(ctx context.Context, reach Reach) ([]Sandbox, error)
	// UpdateSandbox passa a sandbox de from para to. Devolve ErrConflict se ela
	// não estiver mais em from: outra operação chegou antes. Suspender marca
	// SuspendedAt, encerra KeepOnUntil e esquece o que se sabia do trabalho; retomar desfaz a exclusão marcada.
	UpdateSandbox(ctx context.Context, id string, from, to SandboxState, providerRef, lastError string) error
	SetSandboxTitle(ctx context.Context, id, title string, byUser bool) error
	// SetSandboxConnection troca a conta de código de from para to. Não conta
	// como atividade: UpdatedAt decide quando suspender e apagar. Devolve
	// ErrConflict se ela não for mais from.
	SetSandboxConnection(ctx context.Context, id, from, to string) error
	// ClaimWarmSandbox tira da reserva do gatilho pool a sandbox mais antiga do
	// blueprint e da conta de código, ligada ou desligada. Duas tarefas nunca
	// pegam a mesma; sem reserva, devolve ErrNotFound. A que ficou no time que o
	// gatilho tinha antes não serve. Ela passa a contar nas ligadas do dono, que
	// são no máximo running; 0 não limita.
	ClaimWarmSandbox(ctx context.Context, pool, blueprint, connectionID string, running int) (Sandbox, error)
	DeleteSandbox(ctx context.Context, id string) error
	// PinSandbox fixa ou solta a sandbox. Fixar desfaz a exclusão marcada e
	// devolve ErrConflict se o dono já tiver limit fixadas.
	PinSandbox(ctx context.Context, id string, pinned bool, limit int) error
	// SetSandboxKeepOn adia a suspensão por falta de uso; nil volta à regra.
	// since é quando o dono pediu.
	SetSandboxKeepOn(ctx context.Context, id string, since time.Time, until *time.Time) error
	SetSandboxSize(ctx context.Context, id, size string) error
	// SetSandboxDocker guarda se o ambiente que se cria para ela tem Docker.
	SetSandboxDocker(ctx context.Context, id string, docker bool) error
	// SetSandboxBrowser guarda se o ambiente que se refaz para ela tem o navegador.
	SetSandboxBrowser(ctx context.Context, id string, browser bool) error
	// SetSandboxWork guarda o que a sandbox respondeu. Suspender a marca antes
	// como WorkUnknown: sem resposta, é o que fica.
	SetSandboxWork(ctx context.Context, id string, work WorkState) error
	// SetSandboxAgreedKeep troca AgreedKeep de from para to. Se ele não for mais
	// from, ou se ela estiver fixada, nada muda.
	SetSandboxAgreedKeep(ctx context.Context, id string, from, to int64) error
	// SetSandboxRetention marca a exclusão de uma sandbox suspensa. Devolve
	// ErrConflict se ela não estiver mais suspensa.
	SetSandboxRetention(ctx context.Context, id string, r Retention) error
	// ExpireSandbox passa a StateDeleting a sandbox que ainda está como foi lida.
	// Devolve ErrConflict se ela foi retomada, fixada ou remarcada.
	ExpireSandbox(ctx context.Context, id string, seen Expiry) error
	// YieldReserve é UpdateSandbox para a que ainda é reserva de pool. Devolve
	// ErrConflict se uma tarefa a pegou.
	YieldReserve(ctx context.Context, id, pool string, from, to SandboxState) error
}

// AgentCredentialStore guarda como cada agentd entra na plataforma.
type AgentCredentialStore interface {
	// AgentCredential devolve o valor zero se a sandbox ainda não tem uma.
	AgentCredential(ctx context.Context, sandboxID string) (AgentCredential, error)
	// UpdateAgentCredential troca a credencial pelo que change devolver, sem que
	// outra troca aconteça no meio. Devolve ErrNotFound se a sandbox não existe.
	// change não pode usar o banco.
	UpdateAgentCredential(ctx context.Context, sandboxID string, change func(AgentCredential) AgentCredential) error
	// AdoptBootTokens diz com que chave foram assinados os tokens de ambiente que
	// ainda não a informam: os de antes da renovação.
	AdoptBootTokens(ctx context.Context, keyID string) error
}

// PlatformKeyStore lembra com que chave a plataforma subiu da última vez.
type PlatformKeyStore interface {
	// KeyFingerprint devolve a impressão guardada; vazia se ainda não há uma.
	KeyFingerprint(ctx context.Context) (string, error)
	SetKeyFingerprint(ctx context.Context, fingerprint string) error
}

// Expiry é a sandbox suspensa como estava quando se decidiu apagá-la.
type Expiry struct {
	SuspendedAt, DeleteAt *time.Time
	// PinnedToo apaga a fixada: a política não deixa mais fixar.
	PinnedToo bool
}

// Wait é o que uma tarefa espera na fila.
type Wait struct {
	// Pending é o que falta dizer ao agente.
	Pending string
	// Detail é o que a tela mostra, e Reason, o motivo no evento de quem entra na fila
	// agora; vazio, é o limite da pessoa.
	Detail, Reason string
	// GoesOn diz que quem entra na fila agora é um trabalho que já andava, e não um pedido
	// (AskedToGoOn).
	GoesOn bool
}

// Quota é quantas sandboxes uma pessoa pode ter e quantas ligadas; 0 não limita.
type Quota struct {
	Owned, Running int
	// Reserve é a criação de uma reserva da automação: conta as outras reservas e
	// deixa uma vaga livre. Para a pessoa, as reservas não contam: elas cedem.
	Reserve bool
	// Extra é quantas cabem no time além da quota dele, que quem guarda conhece: a
	// troca liga a nova antes de a anterior sair. Owned e Running já a trazem.
	Extra int
}

// LinkStore guarda a que cada sandbox está ligada.
type LinkStore interface {
	// ListLinks traz os vínculos da sandbox; PutLink cria ou atualiza pelo
	// endereço, e SetLinkState vale para todas as sandboxes da pessoa.
	ListLinks(ctx context.Context, sandboxID string) ([]Link, error)
	PutLink(ctx context.Context, sandboxID string, l Link) error
	SetLinkState(ctx context.Context, ownerID, url, state string) error
}

// RepoBaseStore guarda os workspaces prontos de cada repositório.
type RepoBaseStore interface {
	// ListRepoBases devolve as bases de repositório, da mais nova para a mais antiga.
	ListRepoBases(ctx context.Context) ([]RepoBase, error)
	// SaveRepoBase cria a base ou atualiza o uso dela.
	SaveRepoBase(ctx context.Context, b RepoBase) error
	DeleteRepoBase(ctx context.Context, volume string) error
}

// BlueprintStore guarda os blueprints salvos, as edições e as propostas.
type BlueprintStore interface {
	CreateBlueprint(ctx context.Context, b Blueprint) error
	ListBlueprints(ctx context.Context) ([]Blueprint, error)
	// DeleteBlueprint anota o workspace dele em OldWorkspaces, para ser apagado.
	DeleteBlueprint(ctx context.Context, id string) error
	// RepoBlueprint é o que o modo automático usa no repositório da pessoa;
	// ErrNotFound se nada foi definido.
	RepoBlueprint(ctx context.Context, ownerID, repo string) (string, error)
	SetRepoBlueprint(ctx context.Context, ownerID, repo, blueprintID string) error
	// CreateBlueprintVersion devolve ErrConflict se o número já existir.
	CreateBlueprintVersion(ctx context.Context, v BlueprintVersion) error
	// ListBlueprintVersions traz as mais recentes primeiro, sem o log.
	ListBlueprintVersions(ctx context.Context, blueprintID string) ([]BlueprintVersion, error)
	// BlueprintVersionLog é a saída da construção de uma versão; vazio, se ela não existe.
	BlueprintVersionLog(ctx context.Context, blueprintID string, version int) (string, error)
	// ReadyBlueprintVersions devolve a versão em vigor de cada blueprint
	// editado, sem o log.
	ReadyBlueprintVersions(ctx context.Context) ([]BlueprintVersion, error)
	// SaveBuild grava a situação, a saída e a prova de uma construção, e diz se gravou:
	// só se a versão ainda está sendo construída com a mesma imagem. Depois de um
	// cancelamento ou de uma restauração, o número pode ser de outra.
	SaveBuild(ctx context.Context, v BlueprintVersion) (bool, error)
	// ImageVersions são as versões que têm imagem, de todos os blueprints, sem o log.
	ImageVersions(ctx context.Context) ([]BlueprintVersion, error)
	// SetBlueprintProof troca a prova da imagem da versão ou, com version 0, do
	// blueprint salvo.
	SetBlueprintProof(ctx context.Context, blueprintID string, version int, p ImageProof) error
	// SetVersionStatus troca a situação da versão, se ela ainda é from, e diz se trocou.
	SetVersionStatus(ctx context.Context, blueprintID string, version int, from, to string) (bool, error)
	// ImageScans são as verificações de todas as imagens, sem as falhas.
	ImageScans(ctx context.Context) ([]ImageScan, error)
	// ImageFindings são as falhas de um conteúdo; vazio, se ele não foi verificado.
	ImageFindings(ctx context.Context, digest string) ([]ImageFinding, error)
	// SaveImageScan grava a verificação no lugar da anterior e atende o pedido dela.
	SaveImageScan(ctx context.Context, scan ImageScan) error
	// RequestImageScan pede de novo uma verificação guardada.
	RequestImageScan(ctx context.Context, digest string, at time.Time) error
	DeleteImageScan(ctx context.Context, digest string) error
	CreateImageException(ctx context.Context, e ImageException) error
	// ImageExceptions são todas, da mais nova para a mais antiga, com as que não valem mais.
	ImageExceptions(ctx context.Context) ([]ImageException, error)
	// RevokeImageException encerra uma exceção em vigor; ErrNotFound se não há.
	RevokeImageException(ctx context.Context, id, by string, at time.Time) error
	// MarkImageException guarda que o autor foi avisado ou, com closed, que ela venceu.
	// Só a primeira vez devolve true.
	MarkImageException(ctx context.Context, id string, closed bool) (bool, error)
	// DeleteAutomaticVersions apaga essas versões do blueprint; as que uma pessoa salvou ficam.
	DeleteAutomaticVersions(ctx context.Context, blueprintID string, versions []int) error
	// DeleteBlueprintVersions apaga todas as edições do blueprint.
	DeleteBlueprintVersions(ctx context.Context, blueprintID string) error
	// FailBuildingVersions marca como falhas as construções interrompidas.
	FailBuildingVersions(ctx context.Context, log string) error
	// PutProposal guarda a proposta da sandbox, no lugar da anterior.
	PutProposal(ctx context.Context, p BlueprintProposal) error
	// ListProposals devolve as propostas das sandboxes do dono.
	ListProposals(ctx context.Context, ownerID string) ([]BlueprintProposal, error)
	DeleteProposal(ctx context.Context, id string) error
}

// MemoryStore guarda as notas dos agentes.
type MemoryStore interface {
	MemoryEnabled(ctx context.Context, userID string) (bool, error)
	SetMemoryEnabled(ctx context.Context, userID string, on bool) error
	// CreateMemory e UpdateMemory devolvem ErrConflict se o título já existir
	// no mesmo repositório. UpdateMemory não troca o repositório.
	CreateMemory(ctx context.Context, m Memory) error
	UpdateMemory(ctx context.Context, m Memory) error
	// ListMemories agrupa por repositório, com as mais recentes primeiro.
	ListMemories(ctx context.Context, reach Reach) ([]Memory, error)
	GetMemory(ctx context.Context, id string) (Memory, error)
	DeleteMemory(ctx context.Context, ownerID, id string) error
}

// AuditStore guarda a auditoria.
type AuditStore interface {
	AppendAudit(ctx context.Context, e AuditEntry) error
	// PageAudit filtra por actorId, actor, action, target e at.
	PageAudit(ctx context.Context, q PageQuery) ([]AuditEntry, error)
	// TargetAudit é a auditoria só destes alvos, a mais recente primeiro.
	TargetAudit(ctx context.Context, targets []string, limit int) ([]AuditEntry, error)
}

// ThemeStore guarda os temas instalados.
type ThemeStore interface {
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
}

// ConnectionStore guarda as contas de código das pessoas e dos times, sem os
// tokens. O titular de cada uma é a pessoa (OwnerID) ou o time (TeamID).
type ConnectionStore interface {
	// ConnectionReader traz as contas por nome.
	ConnectionReader
	GetConnection(ctx context.Context, id string) (Connection, error)
	// PersonalConnectionExists diz se alguém conectou como pessoal a conta deste
	// usuário no servidor.
	PersonalConnectionExists(ctx context.Context, baseURL, username string) (bool, error)
	// CreateConnection devolve ErrConflict se o id ou o nome já existir no
	// titular, ou se ele já tiver limit contas (0 não limita), e ErrNotFound se o
	// time não existe. A primeira de um servidor nasce como a padrão dele; uma
	// padrão nova tira a anterior.
	CreateConnection(ctx context.Context, c Connection, limit int) error
	// UpdateConnection troca old por c. Devolve ErrConflict se a conta mudou
	// desde que old foi lida. Ao mudar de servidor, só segue padrão se não
	// houver outra conta lá.
	UpdateConnection(ctx context.Context, old, c Connection) error
	DeleteConnection(ctx context.Context, id string) error
	// FinishImport registra que as contas antigas da pessoa foram importadas.
	FinishImport(ctx context.Context, userID string) error
}

// LimitStore guarda os tempos e limites do administrador.
type LimitStore interface {
	// Limits devolve nil quando valem os padrões, e SetLimits com nil volta a eles.
	Limits(ctx context.Context) (*Limits, error)
	SetLimits(ctx context.Context, l *Limits) error
}

// AgentStore guarda os agentes homologados pelo administrador.
type AgentStore interface {
	// AgentSettings devolve nil quando valem os da instalação, e SetAgentSettings
	// com nil volta a eles.
	AgentSettings(ctx context.Context) (*AgentSettings, error)
	SetAgentSettings(ctx context.Context, a *AgentSettings) error
	// CustomAgents são os agentes cadastrados pelo administrador.
	CustomAgents(ctx context.Context) ([]Agent, error)
	// SaveCustomAgent cria ou substitui o agente com o mesmo id.
	SaveCustomAgent(ctx context.Context, a Agent) error
	// SetAgentProof troca a prova da imagem do agente; ErrNotFound se a dele já é outra.
	SetAgentProof(ctx context.Context, id, image string, p ImageProof) error
	// DeleteCustomAgent devolve ErrNotFound se ele não existir.
	DeleteCustomAgent(ctx context.Context, id string) error
	// AgentLeftovers são as imagens de agentes trocadas ou apagadas que uma
	// sandbox ainda usava: saem quando ninguém mais as usa.
	AgentLeftovers(ctx context.Context) ([]string, error)
	AddAgentLeftover(ctx context.Context, image string) error
	DeleteAgentLeftover(ctx context.Context, image string) error
}

// TriggerStore guarda os gatilhos e as tarefas agendadas.
type TriggerStore interface {
	CreateTrigger(ctx context.Context, t Trigger) error
	GetTrigger(ctx context.Context, id string) (Trigger, error)
	ListTriggers(ctx context.Context, reach Reach) ([]Trigger, error)
	SetTriggerUsers(ctx context.Context, id string, users []string) error
	// SetTriggerInstructions troca, juntos, as instruções e o playbook de onde saíram (nil, nenhum).
	// ErrConflict se o playbook ou a versão não são mais os de old.
	SetTriggerInstructions(ctx context.Context, old Trigger, text string, p *TriggerPlaybook) error
	SetTriggerListen(ctx context.Context, id, listen, mention string) error
	SetTriggerAgent(ctx context.Context, id, agent string) error
	SetTriggerWarm(ctx context.Context, id string, warm int) error
	// SetTriggerWaitDays muda por quantos dias as tarefas dele esperam.
	SetTriggerWaitDays(ctx context.Context, id string, days int) error
	// SetTriggerConnection troca a conta de código de from para to, junto com as
	// reservas e as sandboxes das tarefas que a seguiam no mesmo repositório.
	// A reserva que nasceu sem conta não a segue. Devolve ErrConflict se ela não
	// for mais from.
	SetTriggerConnection(ctx context.Context, id, from, to string) error
	// SetTriggerEvent guarda o resultado do último evento recebido.
	SetTriggerEvent(ctx context.Context, id, result string) error
	// MarkSecretDrawn diz que o segredo do gatilho foi sorteado: não sai da chave
	// da plataforma, e só o hash dele o confere.
	MarkSecretDrawn(ctx context.Context, id string) error
	DeleteTrigger(ctx context.Context, id string) error
	// UpdateSchedule grava o que a pessoa edita numa tarefa agendada: troca old
	// por t. Devolve ErrConflict se o time, o repositório, a conta de código, o
	// blueprint ou o modo de permissão não são mais os de old. As sandboxes das
	// execuções acompanham o time e a conta, como em SetTriggerConnection.
	UpdateSchedule(ctx context.Context, old, t Trigger) error
	// DueSchedules traz as tarefas agendadas vencidas.
	DueSchedules(ctx context.Context, now time.Time) ([]Trigger, error)
	// AdvanceSchedule muda a próxima execução se ela ainda for from; devolve
	// false quando outro processo chegou antes ou a pessoa mudou a tarefa.
	AdvanceSchedule(ctx context.Context, id string, from, to time.Time) (bool, error)
}

// TaskStore guarda as tarefas autônomas.
type TaskStore interface {
	CreateTask(ctx context.Context, t Task) error
	GetTask(ctx context.Context, id string) (Task, error)
	// UpdateTask com uma sandbox a liga à tarefa, que vira a origem dela.
	UpdateTask(ctx context.Context, id, sandboxID, session, state, detail string) error
	// SetTaskAsk guarda o último pedido de trabalho na tarefa. Na fila, só muda quem pediu e
	// quando, e a hora nunca volta: o que se confere ao começar continua sendo o do pedido que
	// a pôs lá.
	SetTaskAsk(ctx context.Context, id string, ask TaskAsk) error
	// TaskRequester é quem a acionou por último; vazio, ninguém pediu na hora.
	TaskRequester(ctx context.Context, id string) (string, error)
	// FindTaskByBranch acha a tarefa de um gatilho pelo branch de trabalho.
	FindTaskByBranch(ctx context.Context, triggerID, branch string) (Task, error)
	// FindTaskByIssue acha a tarefa de uma issue (evita disparos repetidos).
	FindTaskByIssue(ctx context.Context, triggerID string, issueIID int) (Task, error)
	// TriggerTasksSince traz as tarefas de um gatilho criadas depois de since.
	TriggerTasksSince(ctx context.Context, triggerID string, since time.Time) ([]Task, error)
	// StartingTasks traz as tarefas que ainda estão abrindo.
	StartingTasks(ctx context.Context) ([]Task, error)
	// WaitTask põe a tarefa na fila. Quem já esperava mantém o lugar, e o texto novo
	// vai depois do que já estava guardado. Pending some quando ela começa ou falha.
	WaitTask(ctx context.Context, id string, w Wait) error
	// MarkBudgetTold registra que a falta da verba de month foi contada, se a tarefa
	// ainda espera. Só devolve true a quem registrou, uma vez por mês; quando ela
	// começa ou termina, a marca some.
	MarkBudgetTold(ctx context.Context, id string, month time.Time) (bool, error)
	// SetWaitingDetail troca o que a tarefa espera, do texto from para o de to, se ela ainda
	// espera. Só devolve true a quem trocou.
	SetWaitingDetail(ctx context.Context, id, from string, to Wait) (bool, error)
	// AddPending guarda mais um texto para a tarefa que espera, e a confirma, se ela voltou de
	// um backup. false diz que ela não espera mais, e nada foi guardado.
	AddPending(ctx context.Context, id, text string) (bool, error)
	// ConfirmWaiting deixa começar a tarefa que voltou de um backup. false, ela não esperava
	// por isso.
	ConfirmWaiting(ctx context.Context, id string) (bool, error)
	// CancelWaiting tira a tarefa da fila sem começar, com o motivo. Só um a leva, este ou
	// StartWaiting: ErrNotFound se ela não espera mais.
	CancelWaiting(ctx context.Context, id, detail string) (Task, error)
	// WaitingTasks traz as tarefas que esperam, da que espera há mais tempo.
	WaitingTasks(ctx context.Context) ([]Task, error)
	// StartWaiting tira a tarefa da espera e a devolve, e registra a vez do gatilho dela. Só um leva cada uma:
	// ErrNotFound se ela não espera mais. Pending fica até ela começar.
	StartWaiting(ctx context.Context, id string) (Task, error)
	// CountNote registra em now uma instrução para a tarefa e libera de novo as
	// ações na issue. Devolve false, sem registrar, se já houve limit na última hora.
	CountNote(ctx context.Context, taskID string, now time.Time, limit int) (bool, error)
	// CountIssueAction registra uma ação do agente na issue. Devolve false se ele
	// já fez limit desde a última instrução.
	CountIssueAction(ctx context.Context, taskID string, limit int) (bool, error)
	ListTasks(ctx context.Context, ownerID string) ([]Task, error)
	// PageTasks filtra por state, sandboxId, triggerId, project, title e
	// createdAt. As tarefas não têm time: do alcance, valem o dono e All. Uma
	// tarefa em andamento cuja sandbox não existe mais vem como TaskStopped.
	PageTasks(ctx context.Context, reach Reach, q PageQuery) ([]Task, error)
	// DoneTasks traz todas as tarefas concluídas cuja sandbox está ligada,
	// suspendendo ou suspensa.
	DoneTasks(ctx context.Context) ([]Task, error)
}

// PrintStore guarda os prints do navegador das sandboxes. Eles somem com a sandbox.
type PrintStore interface {
	// AddPrint guarda o print, com a miniatura, e apaga os mais antigos da sandbox, além de
	// keep; ErrNotFound se ela não existe.
	AddPrint(ctx context.Context, p Print, image, thumb []byte, keep int) error
	// Prints e PrintImage só trazem os tirados depois de since. A lista vai do mais novo
	// para o mais antigo.
	Prints(ctx context.Context, sandboxID string, since time.Time) ([]Print, error)
	PrintImage(ctx context.Context, sandboxID, id string, since time.Time) (Print, []byte, error)
	// PrintThumb traz a miniatura; vazia num print anterior a elas.
	PrintThumb(ctx context.Context, sandboxID, id string, since time.Time) ([]byte, error)
	DeletePrint(ctx context.Context, sandboxID, id string) error
	// MoveWork passa os prints de uma sandbox, o que foi publicado deles e os vínculos para a
	// que a substitui.
	MoveWork(ctx context.Context, from, to string) error
	// PrunePrints apaga os tirados até before nas sandboxes do time; vazio, nas pessoais.
	PrunePrints(ctx context.Context, teamID string, before time.Time) error
}

// Store é a persistência completa, que pgstore e memstore implementam. Só quem
// monta a aplicação e os testes dos stores dependem dela.
type Store interface {
	UserStore
	TeamStore
	RepoRuleStore
	LoginStore
	LoginGroupStore
	SecondFactorStore
	DirectoryStore
	DirectoryGroupStore
	WebSessionStore
	APITokenStore
	SandboxStore
	AgentCredentialStore
	PlatformKeyStore
	ShareStore
	SuggestionStore
	DriveStore
	HandoffStore
	SplitStore
	PrintStore
	PrintPostStore
	RecordingStore
	LinkStore
	AuthorshipStore
	RepoBaseStore
	BlueprintStore
	UpkeepStore
	MemoryStore
	ProfileStore
	PlaybookStore
	FirstPromptStore
	AuditStore
	ThemeStore
	ConnectionStore
	VariableStore
	MCPServerStore
	MCPLoginStore
	AgentLoginStore
	TaskVariableStore
	CodeAppStore
	LimitStore
	RetentionStore
	AgentStore
	NetworkStore
	NetworkListStore
	NetworkRequestStore
	TriggerStore
	TaskStore
	FlowStore
	ReviewStore
	FixStore
	WebhookStore
	UsageStore
	BudgetStore
	ImageCleanupStore
	ChatStore
}

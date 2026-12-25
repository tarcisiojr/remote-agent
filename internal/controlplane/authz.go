package controlplane

import (
	"fmt"
	"slices"
	"strings"
)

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
	// ManageOrganization muda o nome e as regras da organização.
	ManageOrganization Action = "organization:manage"
	// CreateTeam cria times; os outros verbos de time são sobre um time.
	CreateTeam Action = "teams:create"
	ReadAudit  Action = "audit:read"
	// ExportAudit leva a auditoria para fora, num arquivo.
	ExportAudit Action = "audit:export"
	// ManageRetention define por quanto tempo os registros ficam guardados, e vê quanto as
	// gravações de cada pessoa ocupam, sem o que há nelas.
	ManageRetention Action = "retention:manage"
	// ReadUsage vê o uso da organização e o de cada time.
	ReadUsage Action = "usage:read"
	// ManageBudgets muda o preço do que é reservado e a verba dos times.
	ManageBudgets Action = "budgets:manage"
	// ViewOwnUsage vê o próprio uso. O de outra pessoa ninguém vê.
	ViewOwnUsage Action = "usage:own"
	// UseAgents cria sandboxes, gatilhos, blueprints e notas.
	UseAgents Action = "agents:use"
	// UseAnyImage deixa um blueprint usar uma imagem que ninguém liberou ainda.
	UseAnyImage Action = "images:any"
	// ManageImageExceptions deixa usar por um prazo uma imagem que as regras impedem.
	ManageImageExceptions Action = "images:exceptions"
	// RotateSigningKey troca a chave que assina as imagens.
	RotateSigningKey Action = "images:signing_key"
	// CleanImages apaga na hora uma imagem sem uso e para o registry para recuperar o
	// disco.
	CleanImages Action = "images:clean"
	// ManageWebhooks muda as regras dos webhooks e cria os da organização, que
	// recebem eventos de todos.
	ManageWebhooks Action = "webhooks:manage"
	// ViewOrgProfile lê as instruções e skills da organização; EditOrgProfile as muda.
	ViewOrgProfile Action = "organization:profile"
	EditOrgProfile Action = "organization:profile_edit"
	// ManageOrgMCP cadastra os servidores MCP da organização, com a credencial de cada um.
	ManageOrgMCP Action = "organization:mcp_manage"
	// ManageChat liga os serviços de chat e guarda os segredos deles.
	ManageChat Action = "chat:manage"
)

// Ações num time.
const (
	ViewTeam Action = "team:view"
	// EditTeam muda o nome e as regras do time, e o apaga.
	EditTeam Action = "team:edit"
	// ManageMembers põe e tira pessoas do time e muda o papel delas.
	ManageMembers Action = "team:members"
	// ShareWithTeam põe um recurso próprio no time.
	ShareWithTeam Action = "team:share"
	// ManageTeamWebhooks cria webhooks que recebem eventos do time.
	ManageTeamWebhooks Action = "team:webhooks"
	// ViewTeamProfile lê as instruções e skills do time; EditTeamProfile as muda:
	// elas rodam com a conta de cada membro.
	ViewTeamProfile Action = "team:profile"
	EditTeamProfile Action = "team:profile_edit"
	// ViewTeamAccounts lista as contas de código do time, UseTeamAccount trabalha
	// com uma, e ManageTeamAccounts as cadastra, troca e apaga: é dar a todos do
	// time o que o token alcança.
	ViewTeamAccounts   Action = "team:accounts"
	UseTeamAccount     Action = "team:accounts_use"
	ManageTeamAccounts Action = "team:accounts_manage"
	// ViewTeamVariables lista os nomes das variáveis do time, e nunca um valor;
	// UseTeamVariables as recebe na sandbox do time, e ManageTeamVariables as guarda,
	// troca e apaga.
	ViewTeamVariables   Action = "team:variables"
	UseTeamVariables    Action = "team:variables_use"
	ManageTeamVariables Action = "team:variables_manage"
	// ManageTeamMCP cadastra os servidores MCP do time, com a credencial de cada um.
	ManageTeamMCP Action = "team:mcp_manage"
	// ViewTeamUsage vê o total do uso do time, sem dizer de quem é.
	ViewTeamUsage Action = "team:usage"
	// ViewTeamNetwork vê os destinos da internet liberados ao time, e
	// RequestTeamNetwork pede outros. Quem decide é ManageNetwork.
	ViewTeamNetwork    Action = "team:network"
	RequestTeamNetwork Action = "team:network_request"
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
	// ReadWorkspace mostra o que acontece dentro, sem mexer: as sessões, as portas
	// e as mudanças. O fim da tela de cada sessão pede OpenSandbox.
	ReadWorkspace Action = "sandbox:read"
	// OpenSandbox mexe no que está dentro: sessões, terminal, anexos e cópia do
	// workspace.
	OpenSandbox Action = "sandbox:open"
	// KeepSandbox fixa a sandbox e a mantém ligada: gasta o limite do dono.
	KeepSandbox Action = "sandbox:keep"
	// ShareSession convida outra pessoa para uma sessão da sandbox, e encerra o
	// convite. Quem recebe não alcança a sandbox: só WatchSession, no convite.
	ShareSession Action = "sandbox:share"
	// WatchSession mostra a tela da sessão, sem mexer nela.
	WatchSession Action = "shared-session:watch"
	// SuggestInput escreve uma sugestão para a sessão. Aceitar é ShareSession.
	SuggestInput Action = "shared-session:suggest"
	// ReadSharedChanges mostra as mudanças da sandbox, e ReadSharedAttachments, os anexos
	// da sessão, a quem o dono deixou. Nada disso deixa mudar.
	ReadSharedChanges     Action = "shared-session:changes"
	ReadSharedAttachments Action = "shared-session:attachments"
	// OpenSharedPreview usa a aplicação da porta que o dono escolheu mostrar.
	OpenSharedPreview Action = "shared-session:preview"
	// LendSession dá a quem acompanha a sessão o controle dela, e o retoma. DriveSession
	// digita nela, com a conta e os segredos do dono.
	LendSession  Action = "sandbox:lend"
	DriveSession Action = "shared-session:drive"
	// RecordSession liga e para a gravação de uma sessão da sandbox.
	RecordSession Action = "sandbox:record"
	// ViewRecording mostra que a gravação existe, com o tamanho e a data, ReadRecording abre o
	// conteúdo, e DeleteRecording a apaga.
	ViewRecording   Action = "recording:view"
	ReadRecording   Action = "recording:read"
	DeleteRecording Action = "recording:delete"
	// ViewSandboxCost diz quanto a sandbox custou: é o uso de uma pessoa.
	ViewSandboxCost Action = "sandbox:cost"
	// ViewSandboxNetwork mostra o que a rede recusou à sandbox.
	ViewSandboxNetwork Action = "sandbox:network"
	// ViewSandboxVariables mostra de onde vem cada variável da sandbox, sem o valor.
	ViewSandboxVariables Action = "sandbox:variables"
	// FreeSandboxVariable libera ao agente de uma tarefa uma variável do dono.
	FreeSandboxVariable Action = "sandbox:variables_free"
	// RequestNetworkHost pede um destino de fora da organização para um blueprint.
	RequestNetworkHost Action = "network:request"
	// HandOffSandbox oferece o trabalho da sandbox a outra pessoa, e cancela a oferta.
	HandOffSandbox Action = "sandbox:handoff"
	// ViewSplit mostra uma tarefa dividida, com o texto e o resumo de cada parte.
	ViewSplit Action = "split:view"
	// EditSplit a cria, confirma, refaz e reúne: as partes trabalham com a conta da pessoa.
	EditSplit Action = "split:edit"
	// EndSplit a cancela e apaga o registro dela.
	EndSplit Action = "split:end"

	// AnswerHandoff lê, aceita ou recusa uma oferta. Não alcança a sandbox de origem.
	AnswerHandoff Action = "handoff:answer"
	// PreviewSandbox abre no navegador as portas da sandbox.
	PreviewSandbox Action = "sandbox:preview"
	// ConnectEditor abre a sandbox no editor da pessoa, com um shell. Nenhum token de API pode.
	ConnectEditor Action = "sandbox:editor"
	// UseWebEditor abre o workspace da sandbox no editor do navegador. Nenhum token de API pode.
	UseWebEditor Action = "sandbox:web-editor"
	// ChooseSandboxAccount troca a conta de código com que a sandbox age.
	ChooseSandboxAccount Action = "sandbox:account"

	ViewTrigger   Action = "trigger:view"
	EditTrigger   Action = "trigger:edit"
	DeleteTrigger Action = "trigger:delete"
	// RunTrigger executa agora um agendamento.
	RunTrigger Action = "trigger:run"
	// LendTrigger muda o que decide onde a conta do dono é usada: quem mais
	// aciona o gatilho e, no agendamento, o repositório, o blueprint, o modo de
	// permissão e o time.
	LendTrigger Action = "trigger:lend"
	// ChooseTriggerAccount troca a conta de código com que o gatilho age.
	ChooseTriggerAccount Action = "trigger:account"
	// ChooseTriggerVariables diz que variáveis do dono as tarefas recebem, e vê os nomes.
	ChooseTriggerVariables Action = "trigger:variables"
	// ReadTriggerSecret mostra o segredo com que se assinam os eventos.
	ReadTriggerSecret Action = "trigger:secret"

	ViewTask Action = "task:view"
	// CancelTask tira da fila uma tarefa que ainda não começou. O recurso é o gatilho dela,
	// que diz de que time ela é. Quem pode cancelar também a vê na fila.
	CancelTask Action = "task:cancel"
	// FollowTask abre a sessão em que o agente trabalha na tarefa.
	FollowTask Action = "task:follow"

	ViewBlueprint Action = "blueprint:view"
	EditBlueprint Action = "blueprint:edit"
	// EditBlueprintNetwork muda os destinos do blueprint. É separada para que um token de
	// API que edita blueprints não afrouxe a rede.
	EditBlueprintNetwork Action = "blueprint:network"
	DeleteBlueprint      Action = "blueprint:delete"
	// LendBlueprint põe a própria conta de código na manutenção do blueprint.
	LendBlueprint Action = "blueprint:lend"

	ViewMemory   Action = "memory:view"
	EditMemory   Action = "memory:edit"
	DeleteMemory Action = "memory:delete"

	// As instruções e skills pessoais são só da pessoa, também para quem administra.
	ViewProfile   Action = "profile:view"
	EditProfile   Action = "profile:edit"
	DeleteProfile Action = "profile:delete"
	// ManageOwnMCP cadastra os servidores MCP da própria pessoa.
	ManageOwnMCP Action = "profile:mcp_manage"
	// DeleteOwnMCP apaga os servidores MCP da própria pessoa, com a credencial.
	DeleteOwnMCP Action = "profile:mcp_delete"
	// ManageAgentLogins vê de que conta é o login de cada agente da própria pessoa e responde se
	// foi ela que o trocou. Fora de scopes.go: um token de API, que um agente pode ter, não responde.
	ManageAgentLogins Action = "profile:agent_logins"
	// ConnectMCP autoriza a plataforma num servidor MCP com a conta da própria pessoa.
	ConnectMCP Action = "profile:mcp_connect"
	// DisconnectMCP vê e desfaz as conexões da própria pessoa.
	DisconnectMCP Action = "profile:mcp_disconnect"

	ViewConnection Action = "connection:view"
	// EditConnection muda uma conta de código, inclusive o token.
	EditConnection   Action = "connection:edit"
	DeleteConnection Action = "connection:delete"
	// RevokeToken apaga um token de API.
	RevokeToken Action = "token:revoke"

	ViewWebhook Action = "webhook:view"
	// EditWebhook muda o webhook, lê o endereço inteiro e o histórico, troca o
	// segredo e pede envios.
	EditWebhook   Action = "webhook:edit"
	DeleteWebhook Action = "webhook:delete"
)

// Relation é o que liga a pessoa ao recurso; uma ação é liberada por relações.
type Relation string

// Relações. Só quem opera agentes (admin ou dev) é dono ou membro de time para
// a autorização; o auditor tem relações próprias.
const (
	IsOrgAdmin Relation = "admin"
	IsAuditor  Relation = "auditor"
	IsDev      Relation = "dev"
	IsOwner    Relation = "owner"
	// IsFormerOwner é o dono que virou auditor: só encerra o que deixou.
	IsFormerOwner Relation = "former-owner"
	// IsMember vale também para os maintainers.
	IsMember     Relation = "member"
	IsMaintainer Relation = "maintainer"
	// IsEditor é o maintainer que a política deixa alterar recursos do time.
	IsEditor Relation = "editor"
	// IsGuest é quem o dono convidou para uma sessão, ou a quem ofereceu o trabalho.
	IsGuest Relation = "guest"
	// IsSuggester é o convidado de quem o dono quer ouvir sugestões.
	IsSuggester Relation = "suggester"
	// IsChangesReader, IsAttachmentsReader e IsPreviewGuest são o convidado a quem o dono
	// abriu essa parte.
	IsChangesReader     Relation = "changes-reader"
	IsAttachmentsReader Relation = "attachments-reader"
	IsPreviewGuest      Relation = "preview-guest"
	// IsDriver é o convidado que o dono deixou no controle da sessão.
	IsDriver Relation = "driver"
	// IsAnyone vale para o recurso aberto a toda a organização.
	IsAnyone Relation = "anyone"
)

// rules diz quais relações liberam cada ação. Ação fora daqui é negada.
var rules = map[Action][]Relation{
	ManageAccess:          {IsOrgAdmin},
	ManageAgents:          {IsOrgAdmin},
	ManageLimits:          {IsOrgAdmin},
	ManageNetwork:         {IsOrgAdmin},
	ManageOrganization:    {IsOrgAdmin},
	ManageThemes:          {IsOrgAdmin},
	CreateTeam:            {IsOrgAdmin},
	UseAnyImage:           {IsOrgAdmin},
	RotateSigningKey:      {IsOrgAdmin},
	ManageImageExceptions: {IsOrgAdmin},
	CleanImages:           {IsOrgAdmin},
	ReadAudit:             {IsOrgAdmin, IsAuditor},
	ExportAudit:           {IsOrgAdmin, IsAuditor},
	ManageRetention:       {IsOrgAdmin},
	ReadUsage:             {IsOrgAdmin, IsAuditor},
	ManageBudgets:         {IsOrgAdmin},
	UseAgents:             {IsOrgAdmin, IsDev},
	ManageWebhooks:        {IsOrgAdmin},
	ViewOrgProfile:        {IsOrgAdmin, IsAuditor, IsDev},
	EditOrgProfile:        {IsOrgAdmin},
	ManageOrgMCP:          {IsOrgAdmin},
	ManageChat:            {IsOrgAdmin},

	ViewTeam:      {IsOrgAdmin, IsMember},
	EditTeam:      {IsOrgAdmin},
	ManageMembers: {IsOrgAdmin, IsMaintainer},
	ShareWithTeam: {IsMember},
	// O administrador já alcança todos pelo perfil da organização.
	ViewTeamProfile: {IsOrgAdmin, IsMember},
	EditTeamProfile: {IsOrgAdmin, IsEditor},

	ManageTeamWebhooks: {IsMaintainer},
	ViewTeamUsage:      {IsOrgAdmin, IsAuditor, IsMaintainer},

	// O administrador cuida das contas de qualquer time, mas só usa as dos dele.
	ViewTeamAccounts:   {IsOrgAdmin, IsMember},
	UseTeamAccount:     {IsMember},
	ManageTeamAccounts: {IsOrgAdmin, IsMaintainer},

	// O administrador cuida das de qualquer time, mas só recebe as dos dele.
	ViewTeamVariables:   {IsOrgAdmin, IsMember},
	UseTeamVariables:    {IsMember},
	ManageTeamVariables: {IsOrgAdmin, IsMaintainer},
	ManageTeamMCP:       {IsOrgAdmin, IsMaintainer},

	ViewTeamNetwork:    {IsOrgAdmin, IsMember},
	RequestTeamNetwork: {IsMember},

	// O terminal carrega a conta e os segredos do dono: abrir é só dele. O
	// administrador vê que a sandbox existe, suspende e apaga. O maintainer
	// também para e apaga o que é do time; alterar ou pôr para rodar é agir com
	// a conta de outra pessoa, e depende da política (IsEditor).
	ViewSandbox:    {IsOwner, IsFormerOwner, IsMember, IsOrgAdmin},
	RenameSandbox:  {IsOwner, IsEditor},
	SuspendSandbox: {IsOwner, IsFormerOwner, IsMaintainer, IsOrgAdmin},
	ResumeSandbox:  {IsOwner, IsEditor},
	DeleteSandbox:  {IsOwner, IsFormerOwner, IsMaintainer, IsOrgAdmin},
	ReadActivity:   {IsOwner, IsMember},
	ReadWorkspace:  {IsOwner},
	OpenSandbox:    {IsOwner},
	KeepSandbox:    {IsOwner},
	PreviewSandbox: {IsOwner},
	ConnectEditor:  {IsOwner},
	UseWebEditor:   {IsOwner},
	ShareSession:   {IsOwner},
	WatchSession:   {IsGuest},
	SuggestInput:   {IsSuggester},
	LendSession:    {IsOwner},
	DriveSession:   {IsDriver},
	HandOffSandbox: {IsOwner},

	// A gravação é o terminal de alguém: nem quem administra a abre ou escolhe qual apagar.
	RecordSession:   {IsOwner},
	ViewRecording:   {IsOwner, IsFormerOwner},
	ReadRecording:   {IsOwner},
	DeleteRecording: {IsOwner, IsFormerOwner},

	ReadSharedChanges:     {IsChangesReader},
	ReadSharedAttachments: {IsAttachmentsReader},
	OpenSharedPreview:     {IsPreviewGuest},

	AnswerHandoff: {IsGuest},

	ViewSplit: {IsOwner, IsFormerOwner},
	EditSplit: {IsOwner},
	EndSplit:  {IsOwner, IsFormerOwner},

	// Ninguém escolhe a conta de outra pessoa, nem quem edita os recursos dela.
	ChooseSandboxAccount: {IsOwner},

	ViewTrigger:          {IsOwner, IsFormerOwner, IsMember},
	EditTrigger:          {IsOwner, IsEditor},
	DeleteTrigger:        {IsOwner, IsFormerOwner, IsMaintainer, IsOrgAdmin},
	RunTrigger:           {IsOwner, IsEditor},
	LendTrigger:          {IsOwner},
	ChooseTriggerAccount: {IsOwner},
	ReadTriggerSecret:    {IsOwner},
	// Nem quem administra: são os segredos de uma pessoa.
	ChooseTriggerVariables: {IsOwner},

	ViewTask:   {IsOwner, IsFormerOwner, IsOrgAdmin},
	FollowTask: {IsOwner},
	// Parar o que é do time não usa a conta de ninguém, como em DeleteTrigger.
	CancelTask: {IsOwner, IsFormerOwner, IsMaintainer, IsOrgAdmin},

	ViewBlueprint:        {IsOwner, IsFormerOwner, IsMember, IsAnyone},
	EditBlueprint:        {IsOwner, IsEditor, IsOrgAdmin},
	DeleteBlueprint:      {IsOwner, IsFormerOwner, IsMaintainer, IsOrgAdmin},
	EditBlueprintNetwork: {IsOwner, IsEditor, IsOrgAdmin},
	LendBlueprint:        {IsOwner, IsEditor, IsOrgAdmin},
	// Quem usa o blueprint pode pedir; quem só o vê, porque deixou de operar agentes, não.
	RequestNetworkHost: {IsOwner, IsMember, IsAnyone},

	ViewMemory:   {IsOwner, IsFormerOwner, IsMember},
	EditMemory:   {IsOwner, IsEditor},
	DeleteMemory: {IsOwner, IsFormerOwner, IsMaintainer},

	ViewOwnUsage:    {IsOwner, IsFormerOwner},
	ViewSandboxCost: {IsOwner},
	// Os destinos recusados contam o que a pessoa fez: nem quem administra os vê.
	ViewSandboxNetwork: {IsOwner},
	// Os nomes das variáveis pessoais são só da pessoa.
	ViewSandboxVariables: {IsOwner},
	FreeSandboxVariable:  {IsOwner},

	ViewProfile:       {IsOwner, IsFormerOwner},
	EditProfile:       {IsOwner},
	DeleteProfile:     {IsOwner, IsFormerOwner},
	ManageOwnMCP:      {IsOwner},
	DeleteOwnMCP:      {IsOwner, IsFormerOwner},
	ConnectMCP:        {IsOwner},
	ManageAgentLogins: {IsOwner},
	DisconnectMCP:     {IsOwner, IsFormerOwner},

	// Quem deixou de operar agentes ainda pode apagar os tokens que deixou.
	ViewConnection:   {IsOwner, IsFormerOwner},
	EditConnection:   {IsOwner},
	DeleteConnection: {IsOwner, IsFormerOwner},
	RevokeToken:      {IsOwner, IsFormerOwner, IsOrgAdmin},

	// O endereço e os corpos enviados são de quem criou. Quem responde pelo time
	// ou pela organização vê para onde os dados vão, e pode cortar.
	ViewWebhook:   {IsOwner, IsFormerOwner, IsMaintainer, IsOrgAdmin},
	EditWebhook:   {IsOwner},
	DeleteWebhook: {IsOwner, IsFormerOwner, IsMaintainer, IsOrgAdmin},
}

// Resource é o que a decisão precisa saber de um recurso. O valor zero é a
// própria organização.
type Resource struct {
	OwnerID string
	TeamID  string
	// GuestID é a pessoa de um convite ou de uma oferta.
	GuestID string
	// GuestByName diz que o dono convidou a pessoa, e não o time dela.
	GuestByName bool
	// GuestSuggests diz que o convite deixa sugerir.
	GuestSuggests bool
	// GuestReadsChanges, GuestReadsAttachments e GuestOpensPreview dizem o que o dono abriu
	// no convite.
	GuestReadsChanges, GuestReadsAttachments, GuestOpensPreview bool
	// GuestDrives diz que o convidado está no controle da sessão agora.
	GuestDrives bool
	// Open marca o que toda a organização usa.
	Open bool
	// Schedule separa o agendamento do gatilho, que têm as mesmas regras e
	// escopos de token diferentes.
	Schedule bool
}

// OrgWide é o recurso das ações da organização.
var OrgWide = Resource{}

// Resource descreve o time para a autorização.
func (t Team) Resource() Resource { return Resource{TeamID: t.ID} }

// Resource descreve a sandbox para a autorização.
func (sb Sandbox) Resource() Resource { return Resource{OwnerID: sb.OwnerID, TeamID: sb.TeamID} }

// Resource descreve o gatilho ou agendamento para a autorização.
func (t Trigger) Resource() Resource {
	return Resource{OwnerID: t.OwnerID, TeamID: t.TeamID, Schedule: t.IsSchedule()}
}

// Resource descreve a tarefa para a autorização. Ela é só do dono do gatilho.
func (t Task) Resource() Resource { return Resource{OwnerID: t.OwnerID} }

// Resource descreve a nota para a autorização.
func (m Memory) Resource() Resource { return Resource{OwnerID: m.OwnerID, TeamID: m.TeamID} }

// Resource descreve a conta de código para a autorização: só da pessoa ou
// do time. As ações são outras: connection:* na pessoal, team:accounts* na do time.
func (c Connection) Resource() Resource { return Resource{OwnerID: c.OwnerID, TeamID: c.TeamID} }

// Resource descreve o blueprint para a autorização. Os do catálogo são da
// organização: não têm dono.
func (b Blueprint) Resource() Resource {
	r := Resource{TeamID: b.TeamID, Open: !b.Private}
	if b.Source == BlueprintSnapshot {
		r.OwnerID = b.CreatedBy
	}
	return r
}

// UsableBy diz se a pessoa vê o blueprint e cria sandboxes com ele. O que foi lido
// com a conta de um time é só de quem é dele agora, mesmo para quem o criou.
func (b Blueprint) UsableBy(user User) bool {
	if !Can(user, ViewBlueprint, b.Resource()) {
		return false
	}
	user.Token = nil // ser do time não depende do escopo do token
	return CheckShare(user, b.AccountTeam) == nil
}

// relations diz o que liga a pessoa ao recurso.
func relations(user User, res Resource) []Relation {
	owns := user.ID != "" && res.OwnerID == user.ID
	switch user.Role {
	case RoleAuditor:
		if owns {
			return []Relation{IsAuditor, IsFormerOwner}
		}
		return []Relation{IsAuditor}
	case RoleAdmin, RoleDev:
	default:
		return nil
	}
	out := []Relation{IsDev}
	if user.Role == RoleAdmin {
		out[0] = IsOrgAdmin
	}
	if owns {
		out = append(out, IsOwner)
	}
	if res.GuestID != "" && res.GuestID == user.ID && canBeGuest(user, res.GuestByName) {
		out = append(out, IsGuest)
		if res.GuestSuggests {
			out = append(out, IsSuggester)
		}
		if res.GuestReadsChanges {
			out = append(out, IsChangesReader)
		}
		if res.GuestReadsAttachments {
			out = append(out, IsAttachmentsReader)
		}
		if res.GuestOpensPreview {
			out = append(out, IsPreviewGuest)
		}
		if res.GuestDrives {
			out = append(out, IsDriver)
		}
	}
	if res.Open {
		out = append(out, IsAnyone)
	}
	m, ok := user.membership(res.TeamID)
	if !ok {
		return out
	}
	out = append(out, IsMember)
	if m.Role == TeamMaintainer {
		out = append(out, IsMaintainer)
		if EffectiveRules(m.Org, &m.Team).MaintainersEdit.Value {
			out = append(out, IsEditor)
		}
	}
	return out
}

// canBeGuest diz a quem serve um convite. Quem administra a plataforma só vê a
// sessão de outra pessoa se o dono convidar pelo nome: o convite ao time não basta.
func canBeGuest(user User, byName bool) bool { return byName || user.Role != RoleAdmin }

// Can diz se a pessoa pode fazer a ação no recurso. Se ela chegou com um token
// de API, a ação também precisa estar nos escopos dele.
func Can(user User, action Action, res Resource) bool {
	if !inScope(user, action, res) {
		return false
	}
	allowed := rules[action]
	return slices.ContainsFunc(relations(user, res), func(r Relation) bool { return slices.Contains(allowed, r) })
}

// ErrTokenForbidden é a recusa do que a pessoa pode, mas o token dela não.
var ErrTokenForbidden = fmt.Errorf("%w: o token de API não pode fazer isso", ErrForbidden)

// Authorize é Can com o erro da recusa. O recurso de alguém ou de um time
// responde como se não existisse; as ações da organização dizem que falta
// permissão. Se só o token de API impede, a recusa diz isso: a pessoa pode.
func Authorize(user User, action Action, res Resource) error {
	person := user
	person.Token = nil
	switch {
	case Can(user, action, res):
		return nil
	case user.Token != nil && Can(person, action, res):
		return ErrTokenForbidden
	case res.OwnerID != "" || res.TeamID != "":
		return ErrNotFound
	}
	return ErrForbidden
}

// Allowed são as ações que a pessoa pode fazer no recurso, das que começam com
// kind (ex.: "sandbox:"). A interface mostra só o que está aqui.
func Allowed(user User, kind string, res Resource) []Action {
	out := []Action{}
	for action := range rules {
		if strings.HasPrefix(string(action), kind) && Can(user, action, res) {
			out = append(out, action)
		}
	}
	slices.Sort(out)
	return out
}

// OrgActions são as ações da organização que a pessoa pode fazer.
func OrgActions(user User) []Action { return Allowed(user, "", OrgWide) }

// Reach são os recursos que uma consulta alcança. O valor zero não alcança nada.
type Reach struct {
	All     bool
	OwnerID string
	TeamIDs []string
}

// Everything alcança os recursos de todos: é o trabalho da própria plataforma.
var Everything = Reach{All: true}

// OwnedBy alcança só os recursos da pessoa.
func OwnedBy(userID string) Reach { return Reach{OwnerID: userID} }

// Includes diz se o recurso está ao alcance.
func (r Reach) Includes(res Resource) bool {
	return r.All || r.OwnerID != "" && r.OwnerID == res.OwnerID || res.TeamID != "" && slices.Contains(r.TeamIDs, res.TeamID)
}

// ReachOf são os recursos em que a pessoa pode fazer a ação, pelas mesmas
// regras de Can.
func ReachOf(user User, action Action) Reach { return reachOf(user, action, false) }

// ReachOfSchedules é ReachOf para os agendamentos.
func ReachOfSchedules(user User, action Action) Reach { return reachOf(user, action, true) }

func reachOf(user User, action Action, schedule bool) Reach {
	const someone = "*" // dono que não é ninguém
	out := Reach{All: Can(user, action, Resource{OwnerID: someone, Schedule: schedule}), TeamIDs: []string{}}
	if Can(user, action, Resource{OwnerID: user.ID, Schedule: schedule}) {
		out.OwnerID = user.ID
	}
	for _, m := range user.Teams {
		if Can(user, action, Resource{OwnerID: someone, TeamID: m.TeamID, Schedule: schedule}) {
			out.TeamIDs = append(out.TeamIDs, m.TeamID)
		}
	}
	return out
}

// CheckUse confere se a pessoa pode criar um recurso, e pô-lo no time.
func CheckUse(user User, teamID string) error {
	if err := CheckOperator(user); err != nil {
		return err
	}
	return CheckShare(user, teamID)
}

// CheckOperator confere se a pessoa ainda pode ter agentes trabalhando com a
// conta dela: quem foi bloqueado ou virou auditor não pode.
func CheckOperator(user User) error {
	if user.Disabled {
		return fmt.Errorf("%w: o acesso de quem é dono do agente está bloqueado", ErrForbidden)
	}
	return Authorize(user, UseAgents, OrgWide)
}

// CheckShare confere se a pessoa pode pôr um recurso no time; vazio é pessoal.
// Um time de que ela não faz parte responde como um que não existe.
func CheckShare(user User, teamID string) error {
	if teamID == "" || Can(user, ShareWithTeam, Resource{TeamID: teamID}) {
		return nil
	}
	return ErrNotInTeam
}

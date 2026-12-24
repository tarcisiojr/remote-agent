package controlplane

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// Este arquivo tem o que se guarda de quem um provedor de login manda por SCIM, e a decisão
// de bloquear a conta (ADR 0059). O protocolo é do pacote scim.

const (
	// DirectoryTokenPrefix começa todo token do SCIM. Não se confunde com o de API.
	DirectoryTokenPrefix = "rsc_"
	// SubClaim é o campo do ID token que identifica a pessoa, e o padrão para achá-la.
	SubClaim = "sub"
	// DefaultMaxBlocks é quantas pessoas um provedor desliga por hora, de fábrica.
	DefaultMaxBlocks = 10
	// BrakeWindow é o período em que os desligamentos são contados.
	BrakeWindow = time.Hour
	// NoticeMemory é por quanto tempo se lembra que um aviso saiu.
	NoticeMemory = 7 * 24 * time.Hour
	// MaxDirectoryTokens é quantos tokens de um provedor valem ao mesmo tempo.
	MaxDirectoryTokens = 2
)

// ErrDirectoryBrake recusa um desligamento a mais do que o provedor pode fazer por hora.
var ErrDirectoryBrake = errors.New("este provedor já desligou o máximo de pessoas por hora")

// Directory é como um provedor de login avisa, por SCIM, quem entrou, mudou ou saiu.
type Directory struct {
	Provider string `json:"provider"`
	Enabled  bool   `json:"enabled"`
	// Claim é o campo do ID token que traz o externalId do SCIM: é assim que um login prova
	// de quem é a pessoa que o provedor mandou.
	Claim string `json:"claim"`
	// MaxBlocks é quantas pessoas o provedor desliga por hora; zero não limita.
	MaxBlocks int `json:"maxBlocksPerHour"`
	// MaxLeaves é quantas pessoas os grupos dele tiram de times por hora; zero não limita.
	MaxLeaves int `json:"maxLeavesPerHour"`
	// Stopped é por que o SCIM está parado, mesmo ligado: absent ou moved. Desligar o provedor
	// de login não o para: quem sai precisa continuar saindo.
	Stopped GroupsStop `json:"stopped,omitempty"`
	// Issuer é o endereço do provedor quando isto foi guardado.
	Issuer string `json:"-"`
	// LastChangeAt é quando chegou o último aviso; Problem, a última recusa.
	LastChangeAt *time.Time `json:"lastChangeAt,omitempty"`
	Problem      string     `json:"problem,omitempty"`
	ProblemAt    *time.Time `json:"problemAt,omitempty"`
}

// NewDirectory é o de quem nunca o ligou.
func NewDirectory(provider string) Directory {
	return Directory{Provider: provider, Claim: SubClaim, MaxBlocks: DefaultMaxBlocks, MaxLeaves: DefaultMaxLeaves}
}

// Judge preenche Stopped. issuer é o endereço do provedor agora; vazio, ele não existe.
func (d *Directory) Judge(issuer string) {
	switch {
	case issuer == "":
		d.Stopped = GroupsAbsent
	case d.Issuer != "" && d.Issuer != issuer:
		d.Stopped = GroupsMoved
	default:
		d.Stopped = ""
	}
}

// Active diz se o provedor pode mandar pessoas agora.
func (d Directory) Active() bool { return d.Enabled && d.Stopped == "" }

// DirectoryToken é a credencial de um provedor no SCIM. O valor só existe na criação.
type DirectoryToken struct {
	ID        string    `json:"id"`
	Provider  string    `json:"-"`
	Hint      string    `json:"hint"` // os 4 últimos caracteres
	CreatedAt time.Time `json:"createdAt"`
	// ExpiresAt ausente é um token que não vence.
	ExpiresAt *time.Time `json:"expiresAt,omitempty"`
	// LastUsedAt tem minutos de folga: não é gravado a cada pedido.
	LastUsedAt *time.Time `json:"lastUsedAt,omitempty"`
}

// Expired diz se o token já venceu.
func (t DirectoryToken) Expired(now time.Time) bool {
	return t.ExpiresAt != nil && !now.Before(*t.ExpiresAt)
}

// DirectoryUser é uma pessoa como o provedor a mandou.
type DirectoryUser struct {
	ID         string
	Provider   string
	ExternalID string
	UserName   string
	Profile    DirectoryProfile
	Active     bool
	// AccountID é a conta dela na plataforma; vazio até um login provar qual é.
	AccountID string
	// Conflict diz que mais de uma conta tem o identificador: a que já estava ligada continua,
	// e nenhuma outra é.
	Conflict bool
	// Restored diz que ela veio de um backup, e o provedor pode tê-la desligado depois: fica
	// desligada até ele a reenviar ou ela entrar por ele.
	Restored bool
	// BlockedAt é a última vez que um aviso do provedor tirou o acesso da conta. É o que o freio
	// conta: religar não o apaga.
	BlockedAt *time.Time
	// LeftAt é a última vez que um aviso do provedor tirou a pessoa de um time, para o freio dos
	// grupos: voltar não o apaga.
	LeftAt    *time.Time
	CreatedAt time.Time
	UpdatedAt time.Time
	// DeletedAt diz que o provedor a apagou. O registro fica para recusar o login dela.
	DeletedAt *time.Time
}

// DirectoryProfile é o nome e o e-mail que o provedor mandou. Os da conta vêm do login.
type DirectoryProfile struct {
	DisplayName string `json:"displayName,omitempty"`
	Formatted   string `json:"formatted,omitempty"`
	GivenName   string `json:"givenName,omitempty"`
	FamilyName  string `json:"familyName,omitempty"`
	Email       string `json:"email,omitempty"`
}

// Off diz se o provedor não quer mais esta pessoa na plataforma.
func (u DirectoryUser) Off() bool { return !u.Active || u.DeletedAt != nil }

// Confirm devolve a quem veio de um backup o que ela tinha: acabou de entrar pelo provedor.
func (u *DirectoryUser) Confirm() {
	if u.Restored && u.DeletedAt == nil {
		u.Active, u.Restored = true, false
	}
}

// DirectoryChange é o que um aviso do provedor, ou um login, mudou.
type DirectoryChange struct {
	Before, User DirectoryUser
	// Account é a conta ligada, como ficou; sem ID, não há uma.
	Account User
	// Blocked e Released dizem que a conta mudou agora.
	Blocked, Released bool
	// Refused diz que quem entrou tem o identificador de alguém que o provedor desligou, mas
	// não é a conta ligada: o login não vale.
	Refused bool
}

// DirectoryBlock decide se a conta acc muda por causa de u. recent são os desligamentos do
// provedor na última hora, e braked diz se eles contam: um login que descobre que a pessoa
// foi desligada não espera.
func DirectoryBlock(d Directory, u DirectoryUser, acc User, recent int, lastAdmin, braked bool) (block, release bool, err error) {
	switch {
	case u.Off() == acc.BlockedByProvider:
		return false, false, nil
	case !u.Off():
		return false, true, nil
	case lastAdmin:
		return false, false, ErrLastAdmin
	case braked && !acc.Disabled && d.MaxBlocks > 0 && recent >= d.MaxBlocks:
		return false, false, fmt.Errorf("%w (%d)", ErrDirectoryBrake, d.MaxBlocks)
	}
	return true, false, nil
}

// DirectoryProblem é por que uma pessoa pede a atenção de quem administra.
type DirectoryProblem string

const (
	// PersonWaiting: o provedor a mandou, e ela ainda não entrou.
	PersonWaiting DirectoryProblem = "waiting"
	// PersonConflict: mais de uma conta tem o identificador.
	PersonConflict DirectoryProblem = "conflict"
	// PersonLost: o provedor a desligou, e nenhuma conta foi achada para bloquear.
	PersonLost DirectoryProblem = "lost"
	// PersonRestored: veio de um backup e espera confirmação.
	PersonRestored DirectoryProblem = "restored"
	// PersonUnmanaged: entra por este provedor, mas ele não a mandou: não a desliga.
	PersonUnmanaged DirectoryProblem = "unmanaged"
	// PersonOtherAccount: o provedor a desligou, e outra conta com o mesmo e-mail continua ativa.
	PersonOtherAccount DirectoryProblem = "other_account"
)

// DirectoryAttention é uma pessoa que pede atenção.
type DirectoryAttention struct {
	Problem DirectoryProblem `json:"problem"`
	Name    string           `json:"name"`
	Email   string           `json:"email"`
	// UserID é a conta; vazio, não há uma.
	UserID string `json:"userId,omitempty"`
}

// DirectoryReview conta as pessoas que um provedor mandou.
type DirectoryReview struct {
	// Total e Off são quantas ele mandou, e quantas desligou.
	Total int `json:"total"`
	Off   int `json:"off"`
	// Attention são as que pedem alguém, só as primeiras de cada situação; Pending, quantas são.
	Attention []DirectoryAttention     `json:"attention"`
	Pending   map[DirectoryProblem]int `json:"pending"`
}

// DirectoryQuery acha pessoas de um provedor. Field vazio traz todas.
type DirectoryQuery struct {
	Field DirectoryField
	Value string
	// Limit zero só conta.
	Offset, Limit int
}

// DirectoryField é por onde se procura.
type DirectoryField string

// Os campos que os provedores usam na busca.
const (
	DirectoryByID         DirectoryField = "id"
	DirectoryByUserName   DirectoryField = "userName"
	DirectoryByExternalID DirectoryField = "externalId"
	// DirectoryByAccount é a conta na plataforma: só daqui de dentro, e traz também quem foi
	// apagada, porque é ela que explica o bloqueio.
	DirectoryByAccount DirectoryField = "account"
	// DirectoryByName é o nome de um grupo.
	DirectoryByName DirectoryField = "displayName"
)

// DirectoryStore guarda o SCIM de cada provedor de login. Quem muda uma pessoa muda a conta
// dela na mesma transação, e as mudanças de um provedor entram em fila.
type DirectoryStore interface {
	// Directory devolve NewDirectory se ninguém o ligou.
	Directory(ctx context.Context, provider string) (Directory, error)
	// PutDirectory guarda Enabled, Claim, MaxBlocks e MaxLeaves, para o provedor como ele é
	// agora, e apaga o problema. Se o endereço dele mudou, apaga as pessoas, os grupos, os tokens
	// e os avisos do anterior, e solta as ligações desses grupos.
	PutDirectory(ctx context.Context, d Directory) error
	// NoteDirectoryProblem anota a última recusa.
	NoteDirectoryProblem(ctx context.Context, provider, problem string, at time.Time) error
	// ClaimDirectoryNotice reserva um aviso: diz se o último igual, pela chave, foi até since.
	// Quem pergunta ao mesmo tempo não o ganha duas vezes.
	ClaimDirectoryNotice(ctx context.Context, provider, key string, at, since time.Time) (bool, error)

	// CreateDirectoryToken dá ao que já vale até until para acabar, e apaga os vencidos.
	// ErrConflict se já há MaxDirectoryTokens.
	CreateDirectoryToken(ctx context.Context, t DirectoryToken, secret string, until time.Time) error
	// FindDirectoryToken acha o token pelo valor, mesmo vencido.
	FindDirectoryToken(ctx context.Context, secret string) (DirectoryToken, error)
	// ListDirectoryTokens traz o mais novo primeiro.
	ListDirectoryTokens(ctx context.Context, provider string) ([]DirectoryToken, error)
	SetDirectoryTokenUsed(ctx context.Context, id string, at time.Time) error
	DeleteDirectoryToken(ctx context.Context, provider, id string) error

	// CreateDirectoryUser guarda quem o provedor mandou e acha a conta. ErrConflict se ele já
	// mandou alguém com o mesmo ExternalID ou UserName.
	CreateDirectoryUser(ctx context.Context, u DirectoryUser) (DirectoryChange, error)
	// ChangeDirectoryUser muda a pessoa com change e, na mesma transação, a conta dela. Um
	// erro de change, ErrLastAdmin ou ErrDirectoryBrake não mudam nada.
	ChangeDirectoryUser(ctx context.Context, provider, id string, at time.Time, change func(*DirectoryUser) error) (DirectoryChange, error)
	// FindDirectoryUsers traz as que não foram apagadas, pela ordem de criação, e quantas são.
	FindDirectoryUsers(ctx context.Context, provider string, q DirectoryQuery) ([]DirectoryUser, int, error)
	// MeetDirectory liga a conta que acabou de entrar à pessoa que o provedor mandou. key é o
	// que o login trouxe no campo combinado; vazio, ele não veio.
	MeetDirectory(ctx context.Context, provider, accountID, key string, at time.Time) (DirectoryChange, error)
	// ReviewDirectory conta as pessoas do provedor, com até limit de cada situação.
	ReviewDirectory(ctx context.Context, provider string, limit int) (DirectoryReview, error)
	// ManagedAccounts são as contas que um provedor desliga e religa: as das pessoas que ele
	// mandou, e as que ele bloqueou e depois apagou.
	ManagedAccounts(ctx context.Context, provider string) ([]string, error)
	// SweepDirectoryUsers apaga os registros de quem o provedor apagou e que não recusam mais
	// ninguém: os que outro substituiu, depois de at menos BrakeWindow, e os sem conta com mais
	// de keepFor ou além dos keep mais novos.
	SweepDirectoryUsers(ctx context.Context, provider string, at time.Time, keepFor time.Duration, keep int) error
	// ReleaseFromProvider desfaz o bloqueio de um provedor que não responde mais pela pessoa.
	ReleaseFromProvider(ctx context.Context, accountID string) error
}

// DirectoryGroupStore guarda os grupos que um provedor manda por SCIM. As mudanças dos grupos de
// um provedor entram em fila, que não é a das pessoas: um grupo grande não segura os logins.
type DirectoryGroupStore interface {
	// CreateDirectoryGroup guarda um grupo. ErrConflict se já há um com o nome ou o ExternalID.
	CreateDirectoryGroup(ctx context.Context, g DirectoryGroup) (DirectoryGroupChange, error)
	// ChangeDirectoryGroup muda o grupo com change; nil o apaga. Um erro de change ou
	// ErrLeavesBrake não mudam nada.
	ChangeDirectoryGroup(ctx context.Context, provider, id string, at time.Time, change func(*DirectoryGroup) error) (DirectoryGroupChange, error)
	// FindDirectoryGroups traz os grupos, pela ordem de criação, e quantos são. Só a busca pelo
	// ID traz os membros.
	FindDirectoryGroups(ctx context.Context, provider string, q DirectoryQuery) ([]DirectoryGroup, int, error)
	// ReceivedGroups traz os grupos por nome, com os membros contados.
	ReceivedGroups(ctx context.Context, provider string) ([]ReceivedGroup, error)
	// GroupStanding diz o que os grupos recebidos dão a uma conta agora.
	GroupStanding(ctx context.Context, provider, accountID string) (GroupStanding, error)
	// GroupGaps são as contas cujos times, ou papel, não são os que os grupos recebidos dão:
	// primeiro as que têm a mais. accountID vazio olha todas. Sem os grupos do SCIM valendo,
	// nenhuma.
	GroupGaps(ctx context.Context, provider, accountID string, limit int) ([]string, error)
	// SetGroupAdmin dá ou tira o papel de administrador pelo grupo do provedor, se ele ainda o
	// diz: senão, ErrNotFound. Quem deixa o papel vira desenvolvedor. ErrLastAdmin se não
	// sobraria ninguém que entre.
	SetGroupAdmin(ctx context.Context, accountID, provider string, admin bool) error
}

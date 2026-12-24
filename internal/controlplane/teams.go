package controlplane

import (
	"fmt"
	"slices"
	"time"
)

// TeamRole é o papel da pessoa num time.
type TeamRole string

const (
	// TeamMaintainer gerencia os membros, suspende e apaga os recursos do time
	// e, se a política deixar, os altera e executa.
	TeamMaintainer TeamRole = "maintainer"
	// TeamMember vê os recursos do time.
	TeamMember TeamRole = "member"
)

// ValidTeamRole diz se o papel de time existe.
func ValidTeamRole(r TeamRole) bool { return r == TeamMaintainer || r == TeamMember }

// TeamPolicy são as regras que a organização define e cada time pode apertar.
// MaintainersEdit é uma permissão: falso, ou ausente, é o mais restrito.
type TeamPolicy struct {
	// MaintainersEdit deixa os maintainers alterarem, retomarem e executarem os
	// recursos dos outros membros. É deixá-los fazer agentes agirem com a conta
	// do dono: as instruções mudadas rodam com ela.
	MaintainersEdit bool `json:"maintainersEdit"`
	// Sharing são as regras para compartilhar sessões (ver EffectiveSharing).
	Sharing Sharing `json:"sharing,omitzero"`
	// Limits aperta os tempos e tamanhos da organização, que ficam em Limits: na
	// política da organização, é vazio (ver EffectivePolicy).
	Limits TeamLimits `json:"limits,omitzero"`
	// NoWebhooks impede que o que é do time saia pelos webhooks dele e pelos
	// pessoais. É uma proibição, e não uma permissão, porque quem liga os webhooks
	// é a organização (WebhookPolicy): sem escolha do time, vale o que ela diz.
	NoWebhooks bool `json:"noWebhooks,omitempty"`
	// BoardMovers deixa um gatilho obedecer a quem move cartões no quadro do git,
	// mesmo fora da lista de quem o aciona. Só a organização permite.
	BoardMovers bool `json:"boardMovers,omitempty"`
	// NoBoardMovers é o time recusando o que a organização permite. É uma
	// proibição para que o time sem escolha siga a organização.
	NoBoardMovers bool `json:"noBoardMovers,omitempty"`
	// Authorship é o que aparece no git do que o agente faz (ver
	// EffectiveAuthorship).
	Authorship Authorship `json:"authorship,omitzero"`
	// TeamAccounts deixa os times terem contas de código, e TeamAccountsAnyRepo,
	// que a lista delas seja "todos". São permissões e só valem na organização:
	// ausentes, não deixam. NoTeamAccounts é como o time as recusa.
	TeamAccounts        bool `json:"teamAccounts,omitempty"`
	TeamAccountsAnyRepo bool `json:"teamAccountsAnyRepo,omitempty"`
	// PersonalTokensOff recusa token pessoal novo nas contas das pessoas: elas
	// conectam pela aplicação do servidor. Só a organização o liga.
	PersonalTokensOff bool `json:"personalTokensOff,omitempty"`
	NoTeamAccounts    bool `json:"noTeamAccounts,omitempty"`
	// Git é onde uma sandbox publica código (ver EffectiveGit).
	Git GitRules `json:"git,omitzero"`
	// Sandbox é o que uma sandbox pode ter (ver EffectiveSandbox).
	Sandbox SandboxRules `json:"sandbox,omitzero"`
	// Blueprints é o que impede uma imagem (ver EffectiveBlueprints).
	Blueprints BlueprintRules `json:"blueprints,omitzero"`
	// Review é o que o revisor de código pode fazer (ver EffectiveReview).
	Review ReviewRules `json:"review,omitzero"`
	// Fix é o que a correção do CI pode fazer (ver EffectiveFix).
	Fix FixRules `json:"fix,omitzero"`
	// Recording é a gravação das sessões (ver EffectiveRecording).
	Recording RecordingRules `json:"recording,omitzero"`
	// Split é o que se pode ao dividir uma tarefa entre agentes (ver EffectiveSplit).
	Split SplitRules `json:"split,omitzero"`
	// Login é por quanto tempo vale um login no navegador (ver EffectiveLogin). Só
	// existe na organização.
	Login LoginRules `json:"login,omitzero"`
}

// ErrPolicyChanged recusa uma mudança feita sobre um nome ou regras que não são
// mais os que se viu: gravá-la desfaria a de outra pessoa.
var ErrPolicyChanged = fmt.Errorf("%w: as regras mudaram desde que você as abriu; confira como estão e mude de novo", ErrConflict)

// Unrestricted é a escolha de um time que só segue a organização.
var Unrestricted = TeamPolicy{MaintainersEdit: true}

// Organization é a organização da instalação; há uma só.
type Organization struct {
	Name   string     `json:"name"`
	Policy TeamPolicy `json:"policy"`
	// Revision muda com o nome e as regras. Quem grava com ela só troca o que viu;
	// vazia, troca o que houver.
	Revision string `json:"revision"`
}

// DefaultOrganization é a organização antes de alguém a configurar.
var DefaultOrganization = Organization{Name: "Organização"}

// Team é um grupo de pessoas que compartilha recursos.
type Team struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Policy é a escolha do time; vale junto com a da organização (EffectiveRules).
	Policy TeamPolicy `json:"policy"`
	// Revision é como a da organização.
	Revision  string    `json:"revision"`
	Members   int       `json:"members"`
	CreatedAt time.Time `json:"createdAt"`
}

// Member é uma pessoa num time.
type Member struct {
	UserID string   `json:"userId"`
	Name   string   `json:"name"`
	Email  string   `json:"email"`
	Role   TeamRole `json:"role"`
	// FromGroup diz que um grupo do provedor de login a pôs no time, e Fixed, que ele ainda
	// responde por ela: só se muda lá. Ela deixa de ser fixa se a ligação acabou, se o
	// provedor foi desligado ou se o último login não trouxe os grupos.
	FromGroup bool `json:"fromGroup"`
	Fixed     bool `json:"fixed"`
	// Via são os nomes dos grupos que a mantêm no time, quando eles vêm do SCIM.
	Via []string `json:"via,omitempty"`
}

// Membership é o time visto da pessoa, com o que a autorização precisa saber.
type Membership struct {
	TeamID string   `json:"teamId"`
	Name   string   `json:"name"`
	Role   TeamRole `json:"role"`
	// FromGroup é o provedor de login cujo grupo a pôs no time; vazio, foi alguém.
	FromGroup string     `json:"fromGroup"`
	Org       TeamPolicy `json:"org"`
	Team      TeamPolicy `json:"team"`
}

func (u User) membership(teamID string) (Membership, bool) {
	i := slices.IndexFunc(u.Teams, func(m Membership) bool { return m.TeamID == teamID })
	if teamID == "" || i < 0 {
		return Membership{}, false
	}
	return u.Teams[i], true
}

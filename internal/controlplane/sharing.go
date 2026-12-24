package controlplane

import (
	"context"
	"fmt"
	"slices"
	"time"
)

// Este arquivo diz o que é um convite para acompanhar uma sessão, a política
// deles e quem pode receber um. O pacote sharing os cria e encerra.

// ShareLevel é o que o convidado pode fazer na sessão.
type ShareLevel string

// Níveis.
const (
	// ShareWatch só vê a tela.
	ShareWatch ShareLevel = "watch"
	// ShareSuggest também escreve sugestões, que só chegam ao agente se o dono aceitar.
	ShareSuggest ShareLevel = "suggest"
)

// ShareIDPrefix começa o id dos convites. O preview de um convite usa o id no endereço, onde
// o do dono usa o da sandbox: os prefixos não se confundem.
const ShareIDPrefix = "shr"

// SessionShare é o convite de uma pessoa para uma sessão. O convite a um time é
// um para cada pessoa que está nele na hora: quem entra depois não vê.
type SessionShare struct {
	ID        string
	SandboxID string
	Session   string
	OwnerID   string
	UserID    string
	// TeamID é o time que liga o dono ao convidado; vazio só se a organização
	// deixa convidar quem é de fora. O convite acaba se um dos dois sair dele.
	TeamID    string
	Level     ShareLevel
	CreatedAt time.Time
	ExpiresAt time.Time
	// SessionCreatedAt é quando a sessão nasceu, no relógio da sandbox. O nome se
	// repete: outra sessão com o mesmo não é a que foi compartilhada.
	SessionCreatedAt time.Time
	// ByName diz que o dono convidou esta pessoa, e não só o time dela. O convite
	// ao time não o desfaz.
	ByName bool
	// ChangesTeam e AttachmentsTeam são o time da sandbox quando o dono deixou ver as
	// mudanças e os anexos; nil, ele não deixou. A permissão não passa para outro time.
	ChangesTeam     *string
	AttachmentsTeam *string
	// PreviewTeam é o mesmo para o preview, que o dono abre numa porta só, a PreviewPort.
	PreviewTeam *string
	PreviewPort int
}

// SharePart é o que o dono pode abrir num convite além da tela da sessão, uma coisa de
// cada vez.
type SharePart string

// Partes.
const (
	// ShareChanges são as mudanças do workspace, que é um só na sandbox: também as das
	// outras sessões.
	ShareChanges SharePart = "changes"
	// ShareAttachments são os anexos enviados na sessão do convite.
	ShareAttachments SharePart = "attachments"
	// SharePreview é a aplicação que atende numa porta da sandbox. Ela roda com o que a
	// sandbox alcança, e o convidado age nela como o dono agiria.
	SharePreview SharePart = "preview"
)

// ShareParts são todas elas.
var ShareParts = []SharePart{ShareChanges, ShareAttachments, SharePreview}

func (s SessionShare) partTeam(p SharePart) *string {
	switch p {
	case ShareChanges:
		return s.ChangesTeam
	case ShareAttachments:
		return s.AttachmentsTeam
	}
	return s.PreviewTeam
}

// SetPart abre a parte no convite, com a sandbox no time, ou a fecha, com team nil. port é a
// do preview. changed diz se ela abriu, fechou ou trocou de porta.
func (s *SessionShare) SetPart(p SharePart, team *string, port int) (changed bool) {
	was, wasPort := s.Gives(p), s.PreviewPort
	switch p {
	case ShareChanges:
		s.ChangesTeam = team
	case ShareAttachments:
		s.AttachmentsTeam = team
	default:
		if team == nil {
			port = 0
		}
		s.PreviewTeam, s.PreviewPort = team, port
	}
	return was != (team != nil) || s.PreviewPort != wasPort
}

// Gives diz se o dono abriu a parte no convite.
func (s SessionShare) Gives(p SharePart) bool { return s.partTeam(p) != nil }

// Opens diz se o convite abre a parte agora: o dono a abriu, a sandbox continua no
// mesmo time e a política deixa.
func (s SessionShare) Opens(p SharePart, sb Sandbox, policy SharingPolicy) bool {
	team := s.partTeam(p)
	return team != nil && *team == sb.TeamID && policy.Part(p).Value
}

// Resource descreve o convite para a autorização.
func (s SessionShare) Resource() Resource {
	return Resource{OwnerID: s.OwnerID, GuestID: s.UserID, GuestByName: s.ByName, GuestSuggests: s.Level == ShareSuggest,
		GuestReadsChanges: s.Gives(ShareChanges), GuestReadsAttachments: s.Gives(ShareAttachments), GuestOpensPreview: s.Gives(SharePreview)}
}

// ShareFilter escolhe convites; campo vazio não filtra.
type ShareFilter struct {
	ID        string
	SandboxID string
	Session   string
	UserID    string
}

// ShareStore guarda os convites.
type ShareStore interface {
	// PutSessionShares grava os convites de uma sessão, todos ou nenhum. O de quem
	// já tem um troca o time e o prazo e mantém o id. As partes abertas só ficam se ele
	// ainda valia e a sessão é a mesma. Devolve ErrConflict se a
	// sessão passaria de limit convites, ErrNotFound se a sandbox não existe e
	// ErrNotInTeam se alguém saiu do time.
	PutSessionShares(ctx context.Context, shares []SessionShare, limit int) ([]SessionShare, error)
	// SetSharePart abre a parte no convite, com a sandbox no time, ou a fecha, com team
	// nil. port é a do preview, e zero nas outras. changed é o de SessionShare.SetPart.
	// ErrNotFound se o convite não existe.
	SetSharePart(ctx context.Context, id string, p SharePart, team *string, port int) (changed bool, err error)
	// SessionShares traz os convites, do mais antigo para o mais novo.
	SessionShares(ctx context.Context, f ShareFilter) ([]SessionShare, error)
	// DeleteSessionShares apaga e devolve os convites; um filtro vazio não apaga nada.
	DeleteSessionShares(ctx context.Context, f ShareFilter) ([]SessionShare, error)
}

// Prazos de um convite, em segundos.
const (
	MinShareSeconds     = 5 * 60
	MaxShareSeconds     = 7 * 24 * 3600
	defaultShareSeconds = 24 * 3600
)

// Sharing é o que a organização ou o time escolhe sobre compartilhar sessões.
// Campo ausente herda: no time, da organização; na organização, o padrão.
type Sharing struct {
	// Watch deixa o dono convidar alguém para acompanhar uma sessão.
	Watch *bool `json:"watch,omitempty"`
	// Suggest deixa o dono aceitar sugestões de quem acompanha.
	Suggest *bool `json:"suggest,omitempty"`
	// Handoff deixa o dono passar o trabalho de uma sandbox a outra pessoa.
	Handoff *bool `json:"handoff,omitempty"`
	// Changes deixa o dono mostrar as mudanças a quem acompanha.
	Changes *bool `json:"changes,omitempty"`
	// Attachments deixa o dono mostrar os anexos, que podem ter segredos.
	Attachments *bool `json:"attachments,omitempty"`
	// Preview deixa o dono abrir a quem acompanha a aplicação de uma porta. Só vale onde
	// SandboxRules.Preview também deixa.
	Preview *bool `json:"preview,omitempty"`
	// OutsideTeam deixa convidar, ou passar o trabalho, a quem não divide um time com
	// o dono.
	OutsideTeam *bool `json:"outsideTeam,omitempty"`
	// MaxSeconds é o maior prazo de um convite.
	MaxSeconds *int64 `json:"maxSeconds,omitempty"`
	// Drive deixa o dono dar o controle de uma sessão a quem a acompanha: a pessoa
	// digita com a conta e os segredos dele.
	Drive *bool `json:"drive,omitempty"`
	// DriveSeconds é o maior prazo do controle.
	DriveSeconds *int64 `json:"driveSeconds,omitempty"`
	// DriveIdleSeconds é quanto o dono pode ficar sem usar a plataforma antes de o
	// controle acabar.
	DriveIdleSeconds *int64 `json:"driveIdleSeconds,omitempty"`
	// ChatContent deixa o que se conversa nas sessões sair para os serviços de chat. Sem
	// ela, vai só o aviso com o link.
	ChatContent *bool `json:"chatContent,omitempty"`
}

// Check confere os valores.
func (s Sharing) Check() error {
	if s.MaxSeconds != nil && (*s.MaxSeconds < MinShareSeconds || *s.MaxSeconds > MaxShareSeconds) {
		return fmt.Errorf("%w: o prazo máximo para compartilhar vai de 5 minutos a 7 dias", ErrInvalidInput)
	}
	if s.DriveSeconds != nil && (*s.DriveSeconds < MinDriveSeconds || *s.DriveSeconds > MaxDriveSeconds) {
		return fmt.Errorf("%w: o prazo máximo para conduzir vai de 5 minutos a 1 hora", ErrInvalidInput)
	}
	if s.DriveIdleSeconds != nil && (*s.DriveIdleSeconds < MinDriveIdleSeconds || *s.DriveIdleSeconds > MaxDriveIdleSeconds) {
		return fmt.Errorf("%w: o controle espera pelo dono ausente de 3 a 15 minutos", ErrInvalidInput)
	}
	return nil
}

// SharingPolicy é o que vale para compartilhar, com a origem de cada valor.
type SharingPolicy struct {
	Watch Toggle `json:"watch"`
	// Suggest só tem efeito com Watch.
	Suggest Toggle `json:"suggest"`
	// Changes e Attachments são o que o dono pode oferecer, e só têm efeito com Watch.
	Changes     Toggle `json:"changes"`
	Attachments Toggle `json:"attachments"`
	// Preview também depende de SandboxPolicy.Preview; ver WithPreview.
	Preview Toggle `json:"preview"`
	// Handoff não depende de Watch, e MaxSeconds não vale para ele.
	Handoff     Toggle  `json:"handoff"`
	OutsideTeam Toggle  `json:"outsideTeam"`
	MaxSeconds  Setting `json:"maxSeconds"`
	// Drive só tem efeito com Watch, e só entre quem divide um time com o dono.
	Drive            Toggle  `json:"drive"`
	DriveSeconds     Setting `json:"driveSeconds"`
	DriveIdleSeconds Setting `json:"driveIdleSeconds"`
	// ChatContent não depende de Watch: a conversa é do próprio dono.
	ChatContent Toggle `json:"chatContent"`
}

// Part é a regra da parte.
func (p SharingPolicy) Part(part SharePart) Toggle {
	switch part {
	case ShareChanges:
		return p.Changes
	case ShareAttachments:
		return p.Attachments
	}
	return p.Preview
}

// WithPreview fecha o preview de quem acompanha onde a própria pessoa não abre o dela.
func (p SharingPolicy) WithPreview(own Toggle) SharingPolicy {
	if !own.Value {
		p.Preview = own
	}
	return p
}

// EffectiveSharing junta a organização e os times. Acompanhar, sugerir, mostrar as
// mudanças e passar adiante vêm ligados, só entre quem divide um time; acompanhar, por
// até um dia. Vêm desligados conduzir, o único que empresta a conta do dono, mostrar os
// anexos, que podem ter segredos, abrir o preview, que roda com o que a sandbox alcança, e
// levar a conversa para o chat, que a guarda fora da plataforma. O
// time desliga e encurta; o que ampliaria é ignorado.
func EffectiveSharing(org Sharing, teams ...Sharing) SharingPolicy {
	p := SharingPolicy{
		Watch: Toggle{true, FromInstallation}, Suggest: Toggle{true, FromInstallation}, Handoff: Toggle{true, FromInstallation},
		Changes: Toggle{true, FromInstallation}, Attachments: Toggle{false, FromInstallation}, Preview: Toggle{false, FromInstallation},
		OutsideTeam: Toggle{false, FromInstallation}, MaxSeconds: Setting{defaultShareSeconds, FromInstallation},
		Drive: Toggle{false, FromInstallation}, DriveSeconds: Setting{defaultDriveSeconds, FromInstallation},
		DriveIdleSeconds: Setting{defaultDriveIdleSeconds, FromInstallation}, ChatContent: Toggle{false, FromInstallation},
	}
	if org.Watch != nil {
		p.Watch = Toggle{*org.Watch, FromOrganization}
	}
	if org.Suggest != nil {
		p.Suggest = Toggle{*org.Suggest, FromOrganization}
	}
	if org.Handoff != nil {
		p.Handoff = Toggle{*org.Handoff, FromOrganization}
	}
	if org.Changes != nil {
		p.Changes = Toggle{*org.Changes, FromOrganization}
	}
	if org.Attachments != nil {
		p.Attachments = Toggle{*org.Attachments, FromOrganization}
	}
	if org.Preview != nil {
		p.Preview = Toggle{*org.Preview, FromOrganization}
	}
	if org.OutsideTeam != nil {
		p.OutsideTeam = Toggle{*org.OutsideTeam, FromOrganization}
	}
	if org.MaxSeconds != nil {
		p.MaxSeconds = Setting{*org.MaxSeconds, FromOrganization}
	}
	if org.Drive != nil {
		p.Drive = Toggle{*org.Drive, FromOrganization}
	}
	if org.DriveSeconds != nil {
		p.DriveSeconds = Setting{*org.DriveSeconds, FromOrganization}
	}
	if org.DriveIdleSeconds != nil {
		p.DriveIdleSeconds = Setting{*org.DriveIdleSeconds, FromOrganization}
	}
	if org.ChatContent != nil {
		p.ChatContent = Toggle{*org.ChatContent, FromOrganization}
	}
	for _, team := range teams {
		p.Watch, p.Suggest = onlyOff(p.Watch, team.Watch), onlyOff(p.Suggest, team.Suggest)
		p.Handoff, p.OutsideTeam = onlyOff(p.Handoff, team.Handoff), onlyOff(p.OutsideTeam, team.OutsideTeam)
		p.Changes, p.Attachments = onlyOff(p.Changes, team.Changes), onlyOff(p.Attachments, team.Attachments)
		p.Preview, p.ChatContent = onlyOff(p.Preview, team.Preview), onlyOff(p.ChatContent, team.ChatContent)
		p.MaxSeconds = atMost(p.MaxSeconds, team.MaxSeconds)
		p.Drive, p.DriveSeconds = onlyOff(p.Drive, team.Drive), atMost(p.DriveSeconds, team.DriveSeconds)
		p.DriveIdleSeconds = atMost(p.DriveIdleSeconds, team.DriveIdleSeconds)
	}
	return p
}

// ShareTeams são os times que mandam nos convites da sandbox: o dela e o de onde
// veio o que há no workspace.
func (sb Sandbox) ShareTeams() []string {
	return slices.Compact(slices.DeleteFunc([]string{sb.TeamID, sb.OriginTeam}, func(id string) bool { return id == "" }))
}

// ShareTeam é o time que liga o dono ao convidado na sandbox; vazio, com true, é
// quem está fora dele, se outside deixar. want exige um time. O que é de um time
// fica nele: outro time em comum não basta, e o que juntou vários (ManyTeams) não
// se compartilha.
func ShareTeam(sb Sandbox, owner, guest User, want string, outside bool) (string, bool) {
	both := func(team string) bool {
		_, o := owner.membership(team)
		_, g := guest.membership(team)
		return o && g
	}
	if want != "" && !both(want) {
		return "", false
	}
	ofTeam := sb.ShareTeams()
	for _, team := range ofTeam {
		if team == ManyTeams || !outside && !both(team) {
			return "", false
		}
	}
	candidates := append([]string{want}, ofTeam...)
	for _, m := range owner.Teams {
		candidates = append(candidates, m.TeamID)
	}
	if i := slices.IndexFunc(candidates, both); i >= 0 {
		return candidates[i], true
	}
	return "", outside
}

// UseSharing diz a quem encerra os convites que as sessões acabaram; session vazia
// são todas as da sandbox. Chame antes de começar a atender.
func (s *Service) UseSharing(ended func(ctx context.Context, sandboxID, session string) error) {
	s.sessionsEnded = ended
}

// endSessions encerra os convites das sessões e, se a sandbox está sendo apagada, a
// oferta do trabalho dela. Uma falha não impede o que as
// encerrou: o convite só vale para a sessão em que foi feito, e a conferência
// seguinte o apaga.
func (s *Service) endSessions(ctx context.Context, sandboxID, session string) {
	if s.sessionsEnded == nil {
		return
	}
	if err := s.sessionsEnded(ctx, sandboxID, session); err != nil {
		s.log.WarnContext(ctx, "os convites ou a oferta não foram encerrados", "sandbox", sandboxID, "sessao", session, "erro", err)
	}
}

// Until é até quando o convite vale: o prazo dele ou, se for antes, o máximo da
// política de agora.
func (s SessionShare) Until(p SharingPolicy) time.Time {
	limit := s.CreatedAt.Add(time.Duration(p.MaxSeconds.Value) * time.Second)
	if limit.Before(s.ExpiresAt) {
		return limit
	}
	return s.ExpiresAt
}

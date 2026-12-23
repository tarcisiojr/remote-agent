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
}

// Resource descreve o convite para a autorização.
func (s SessionShare) Resource() Resource {
	return Resource{OwnerID: s.OwnerID, GuestID: s.UserID, GuestByName: s.ByName, GuestSuggests: s.Level == ShareSuggest}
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
	// já tem um troca o time e o prazo e mantém o id. Devolve ErrConflict se a
	// sessão passaria de limit convites, ErrNotFound se a sandbox não existe e
	// ErrNotInTeam se alguém saiu do time.
	PutSessionShares(ctx context.Context, shares []SessionShare, limit int) ([]SessionShare, error)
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
}

// Check confere os valores.
func (s Sharing) Check() error {
	if s.MaxSeconds != nil && (*s.MaxSeconds < MinShareSeconds || *s.MaxSeconds > MaxShareSeconds) {
		return fmt.Errorf("%w: o prazo máximo para compartilhar vai de 5 minutos a 7 dias", ErrInvalidInput)
	}
	if s.DriveSeconds != nil && (*s.DriveSeconds < MinDriveSeconds || *s.DriveSeconds > MaxDriveSeconds) {
		return fmt.Errorf("%w: o prazo máximo para conduzir vai de 5 minutos a 1 hora", ErrInvalidInput)
	}
	return nil
}

// SharingPolicy é o que vale para compartilhar, com a origem de cada valor.
type SharingPolicy struct {
	Watch Toggle `json:"watch"`
	// Suggest só tem efeito com Watch.
	Suggest Toggle `json:"suggest"`
	// Handoff não depende de Watch, e MaxSeconds não vale para ele.
	Handoff     Toggle  `json:"handoff"`
	OutsideTeam Toggle  `json:"outsideTeam"`
	MaxSeconds  Setting `json:"maxSeconds"`
	// Drive só tem efeito com Watch, e só entre quem divide um time com o dono.
	Drive        Toggle  `json:"drive"`
	DriveSeconds Setting `json:"driveSeconds"`
}

// EffectiveSharing junta a organização e os times. Acompanhar, sugerir e passar
// adiante vêm ligados, só entre quem divide um time; acompanhar, por até um dia. Conduzir
// vem desligado: é o único que empresta a conta do dono. O time desliga e encurta; o que
// ampliaria é ignorado.
func EffectiveSharing(org Sharing, teams ...Sharing) SharingPolicy {
	p := SharingPolicy{
		Watch: Toggle{true, FromInstallation}, Suggest: Toggle{true, FromInstallation}, Handoff: Toggle{true, FromInstallation},
		OutsideTeam: Toggle{false, FromInstallation}, MaxSeconds: Setting{defaultShareSeconds, FromInstallation},
		Drive: Toggle{false, FromInstallation}, DriveSeconds: Setting{defaultDriveSeconds, FromInstallation},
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
	for _, team := range teams {
		p.Watch, p.Suggest = onlyOff(p.Watch, team.Watch), onlyOff(p.Suggest, team.Suggest)
		p.Handoff, p.OutsideTeam = onlyOff(p.Handoff, team.Handoff), onlyOff(p.OutsideTeam, team.OutsideTeam)
		p.MaxSeconds = atMost(p.MaxSeconds, team.MaxSeconds)
		p.Drive, p.DriveSeconds = onlyOff(p.Drive, team.Drive), atMost(p.DriveSeconds, team.DriveSeconds)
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

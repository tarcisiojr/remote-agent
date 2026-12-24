package controlplane

import (
	"cmp"
	"errors"
	"slices"
	"strings"
	"time"
)

// Este arquivo tem os grupos que um provedor de login manda por SCIM, e o que eles dão a cada
// pessoa (ADR 0063). O protocolo é do pacote scim, e quem põe e tira dos times, de access.

// DefaultMaxLeaves é quantas pessoas perdem um time por hora, por aviso de um provedor.
const DefaultMaxLeaves = 10

// ErrLeavesBrake recusa um aviso que tiraria de times mais pessoas do que o provedor pode por hora.
var ErrLeavesBrake = errors.New("este aviso tiraria pessoas demais dos times")

// DirectoryGroup é um grupo como o provedor o mandou.
type DirectoryGroup struct {
	ID         string
	Provider   string
	ExternalID string
	Name       string
	// Members são os IDs das pessoas, em ordem. O que não é de ninguém deste provedor fica: a
	// tela o mostra.
	Members   []string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// DirectoryGroupChange é o que um aviso mudou num grupo.
type DirectoryGroupChange struct {
	Before, Group  DirectoryGroup
	Added, Removed int
	// Leaving é quantas pessoas perdem um time, ou o papel de administrador, por causa dele.
	Leaving int
}

// MemberState é o que impede um membro de entrar no time do grupo.
type MemberState string

const (
	// MemberUnknown: não é uma pessoa que este provedor mandou.
	MemberUnknown MemberState = "unknown"
	// MemberConflict: mais de uma conta tem o identificador dela.
	MemberConflict MemberState = "conflict"
	// MemberOff: está desligada.
	MemberOff MemberState = "off"
	// MemberWaiting: ainda não entrou.
	MemberWaiting MemberState = "waiting"
)

// MemberIssue é um membro que não entra no time.
type MemberIssue struct {
	State MemberState `json:"state"`
	Name  string      `json:"name"`
}

// MaxMemberIssues é quantos deles a tela mostra por grupo.
const MaxMemberIssues = 5

// ReceivedGroup é um grupo recebido, para quem administra.
type ReceivedGroup struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Members int    `json:"members"`
	// Pending é quantos membros não entram, por motivo, e Issues, os primeiros deles.
	Pending map[MemberState]int `json:"pending"`
	Issues  []MemberIssue       `json:"issues"`
}

// StateOf diz o que impede u de entrar; vazio, nada.
func StateOf(u DirectoryUser) MemberState {
	switch {
	case u.ID == "" || u.DeletedAt != nil:
		return MemberUnknown
	case u.Conflict:
		return MemberConflict
	case u.Off():
		return MemberOff
	case u.AccountID == "":
		return MemberWaiting
	}
	return ""
}

// GroupStanding é o que os grupos recebidos dizem de uma conta agora.
type GroupStanding struct {
	// Known diz que o provedor mandou a pessoa. Sem isso, não se sabe de que grupos ela é.
	Known bool
	// Teams são os times que os grupos dão, com o papel.
	Teams map[string]TeamRole
	// Keep são os times em que ela fica, se já está, sem que um grupo a ponha: ninguém
	// conferiu a ligação, ou ela está no grupo, mas não pode entrar agora.
	Keep []string
	// Unsure são os times em que ela ficou quando alguém mudou as ligações: sai no próximo login.
	Unsure []string
	// Admin diz se está no grupo dos administradores; nil, o grupo não decide.
	Admin *bool
}

// Holds diz se a pessoa continua no time.
func (s GroupStanding) Holds(teamID string) bool {
	_, given := s.Teams[teamID]
	return given || slices.Contains(s.Keep, teamID)
}

// Standing aplica as ligações a u, que está nos grupos in. Um grupo com outro nome não é bem o
// que alguém ligou: quem está fica, quem saiu sai, e ninguém entra.
func (g LoginGroups) Standing(u DirectoryUser, in []DirectoryGroup) GroupStanding {
	s := GroupStanding{Known: u.ID != "" && u.DeletedAt == nil, Teams: map[string]TeamRole{}}
	if !s.Known {
		return s
	}
	find := func(id string) (DirectoryGroup, bool) {
		i := slices.IndexFunc(in, func(o DirectoryGroup) bool { return o.ID == id })
		if i < 0 {
			return DirectoryGroup{}, false
		}
		return in[i], true
	}
	may := StateOf(u) == ""
	for _, l := range g.Links {
		group, member := find(l.GroupID)
		switch {
		case l.GroupID != "" && !member:
		case l.GroupID == "" || !may || group.Name != l.Group:
			s.Keep = append(s.Keep, l.TeamID)
		case s.Teams[l.TeamID] != TeamMaintainer:
			s.Teams[l.TeamID] = l.Role
		}
	}
	if g.AdminGroupID != "" {
		if group, member := find(g.AdminGroupID); !member {
			s.Admin = new(false)
		} else if may && group.Name == g.AdminGroup {
			s.Admin = new(true)
		}
	}
	return s
}

// Name é como mostrar a pessoa.
func (u DirectoryUser) Name() string {
	p := u.Profile
	return cmp.Or(p.DisplayName, p.Formatted, strings.TrimSpace(p.GivenName+" "+p.FamilyName), u.UserName)
}

// Missing são os itens de a que b não tem; as duas em ordem.
func Missing(a, b []string) []string {
	out := []string{}
	for _, v := range a {
		if _, in := slices.BinarySearch(b, v); !in {
			out = append(out, v)
		}
	}
	return out
}

// CheckLeaves segura o aviso que tiraria gente demais dos times. recent são as pessoas que já
// saíram na última hora, sem contar as que sairiam agora.
func (d Directory) CheckLeaves(recent, leaving int) error {
	if leaving > 0 && d.MaxLeaves > 0 && recent+leaving > d.MaxLeaves {
		return ErrLeavesBrake
	}
	return nil
}

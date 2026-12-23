package controlplane

import (
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"time"
)

// SSOProvider é como as ligações de grupos chamam o SSO da instalação, que não está entre
// os provedores cadastrados. Não se confunde com um deles: o ID deles tem prefixo.
const SSOProvider = "sso"

// LoginGroups diz como os grupos de um provedor de login viram times. Só valem para quem
// entra por ele.
type LoginGroups struct {
	Provider string `json:"provider"`
	// Claim é o campo do token que traz os grupos; vazio, eles não valem.
	Claim string `json:"claim"`
	// AdminGroup é o grupo que dá o papel de administrador; vazio, nenhum dá.
	AdminGroup string      `json:"adminGroup"`
	Links      []GroupLink `json:"links"`
	// Stopped é por que os grupos estão parados, mesmo com o campo preenchido; vazio, valem.
	Stopped GroupsStop `json:"stopped,omitempty"`
	// Revision muda com as regras e com o provedor. Quem grava com ela só troca o que viu.
	Revision string `json:"revision"`
	// Issuer é o endereço do provedor quando as regras foram guardadas: um grupo de mesmo
	// nome em outro não é o que alguém ligou a um time.
	Issuer string `json:"-"`
	// Problem é por que os grupos de alguém não puderam ser lidos da última vez, e
	// ProblemAt, quando. Somem quando um login volta a trazê-los.
	Problem   string     `json:"problem,omitempty"`
	ProblemAt *time.Time `json:"problemAt,omitempty"`
}

// GroupsStop é por que os grupos de um provedor estão parados.
type GroupsStop string

const (
	// GroupsAbsent: a instalação não tem mais esse login.
	GroupsAbsent GroupsStop = "absent"
	// GroupsMoved: o provedor passou a ser outro, e ninguém conferiu as ligações.
	GroupsMoved GroupsStop = "moved"
	// GroupsDisabled: o provedor está desligado.
	GroupsDisabled GroupsStop = "disabled"
)

// Judge preenche Stopped e Revision. issuer é o endereço do provedor agora; vazio, ele não
// existe.
func (g *LoginGroups) Judge(issuer string, enabled bool) {
	g.Sort()
	switch {
	case issuer == "":
		g.Stopped = GroupsAbsent
	case g.Issuer != issuer && (g.Claim != "" || len(g.Links) > 0):
		g.Stopped = GroupsMoved
	case !enabled:
		g.Stopped = GroupsDisabled
	default:
		g.Stopped = ""
	}
	seen, _ := json.Marshal([]any{g.Claim, g.AdminGroup, g.Links, g.Issuer, issuer}) // só texto: não falha
	g.Revision = fmt.Sprintf("%x", sha256.Sum256(seen))[:32]
}

// Active diz se os grupos valem agora.
func (g LoginGroups) Active() bool { return g.Claim != "" && g.Stopped == "" }

// GroupLink põe num time quem está num grupo do provedor.
type GroupLink struct {
	Group  string   `json:"group"`
	TeamID string   `json:"teamId"`
	Role   TeamRole `json:"role"`
}

// Sort põe as ligações na ordem em que são guardadas e mostradas.
func (g LoginGroups) Sort() {
	slices.SortFunc(g.Links, func(a, b GroupLink) int {
		return cmp.Or(cmp.Compare(a.Group, b.Group), cmp.Compare(a.TeamID, b.TeamID))
	})
}

// Teams são os times que estes grupos dão, com o papel em cada um. Se dois grupos dão o
// mesmo time, vale o papel maior.
func (g LoginGroups) Teams(groups []string) map[string]TeamRole {
	out := map[string]TeamRole{}
	for _, l := range g.Links {
		if slices.Contains(groups, l.Group) && out[l.TeamID] != TeamMaintainer {
			out[l.TeamID] = l.Role
		}
	}
	return out
}

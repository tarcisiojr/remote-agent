package controlplane

import (
	"cmp"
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
	// Problem é por que os grupos de alguém não puderam ser lidos, e ProblemAt, quando.
	// Guardar as regras de novo os apaga.
	Problem   string     `json:"problem,omitempty"`
	ProblemAt *time.Time `json:"problemAt,omitempty"`
}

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

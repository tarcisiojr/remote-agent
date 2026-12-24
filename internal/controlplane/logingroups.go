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

// GroupSource é de onde vêm os grupos que valem para um provedor. É uma só: se o token e o
// SCIM discordassem, um login devolveria o time que o provedor acabou de tirar.
type GroupSource string

const (
	// GroupsFromLogin: o token de cada login, e valem a partir dele.
	GroupsFromLogin GroupSource = "login"
	// GroupsFromSCIM: o provedor avisa, e valem na hora. O token não conta.
	GroupsFromSCIM GroupSource = "scim"
)

// LoginGroups diz como os grupos de um provedor de login viram times. Só valem para quem
// entra por ele.
type LoginGroups struct {
	Provider string      `json:"provider"`
	Source   GroupSource `json:"source"`
	// Claim é o campo do token que traz os grupos; vazio, eles não valem.
	Claim string `json:"claim"`
	// AdminGroup é o grupo que dá o papel de administrador; vazio, nenhum dá.
	AdminGroup string `json:"adminGroup"`
	// AdminGroupID é, no SCIM, o grupo recebido que alguém escolheu; vazio, nenhum dá o papel.
	AdminGroupID string      `json:"adminGroupId,omitempty"`
	Links        []GroupLink `json:"links"`
	// SCIM diz se o provedor pode mandar grupos agora, e Received, os que mandou.
	SCIM     bool            `json:"scim"`
	Received []ReceivedGroup `json:"received"`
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
	// GroupsNoSCIM: os grupos vêm do SCIM, e ele está desligado.
	GroupsNoSCIM GroupsStop = "scim_off"
)

// Judge preenche Source, SCIM, Stopped e Revision. issuer é o endereço do provedor agora;
// vazio, ele não existe. d é o SCIM dele: desligar o login não o para, e nem os grupos dele.
func (g *LoginGroups) Judge(issuer string, enabled bool, d Directory) {
	g.Sort()
	g.Source, g.SCIM = cmp.Or(g.Source, GroupsFromLogin), d.Active()
	fromSCIM := g.Source == GroupsFromSCIM
	switch {
	case issuer == "":
		g.Stopped = GroupsAbsent
	case g.Issuer != issuer && (fromSCIM || g.Claim != "" || len(g.Links) > 0), fromSCIM && d.Stopped != "":
		g.Stopped = GroupsMoved
	case fromSCIM && !d.Enabled:
		g.Stopped = GroupsNoSCIM
	case !fromSCIM && !enabled:
		g.Stopped = GroupsDisabled
	default:
		g.Stopped = ""
	}
	seen, _ := json.Marshal([]any{g.Source, g.Claim, g.AdminGroup, g.AdminGroupID, g.Links, g.Issuer, issuer}) // só texto: não falha
	g.Revision = fmt.Sprintf("%x", sha256.Sum256(seen))[:32]
}

// Active diz se os grupos valem agora.
func (g LoginGroups) Active() bool {
	return g.Stopped == "" && (g.Source == GroupsFromSCIM || g.Claim != "")
}

// ActiveSCIM diz se os grupos valem agora e vêm do SCIM.
func (g LoginGroups) ActiveSCIM() bool { return g.Active() && g.Source == GroupsFromSCIM }

// GivesAdmin diz se um grupo do SCIM responde agora pelo papel de administrador de quem ele
// promoveu. Enquanto responde, só ele o tira; sem isso, voltam a mandar o login e quem administra.
func (g LoginGroups) GivesAdmin() bool { return g.ActiveSCIM() && g.AdminGroupID != "" }

// GroupLink põe num time quem está num grupo do provedor.
type GroupLink struct {
	Group string `json:"group"`
	// GroupID é, no SCIM, o grupo recebido que alguém escolheu com esse nome. Vazio, ninguém
	// escolheu, e o time fica como está.
	GroupID string   `json:"groupId,omitempty"`
	TeamID  string   `json:"teamId"`
	Role    TeamRole `json:"role"`
}

// Sort põe as ligações na ordem em que são guardadas e mostradas.
func (g LoginGroups) Sort() {
	slices.SortFunc(g.Links, func(a, b GroupLink) int {
		return cmp.Or(cmp.Compare(a.Group, b.Group), cmp.Compare(a.TeamID, b.TeamID))
	})
}

// Chosen são os grupos recebidos que now escolhe e old não tinha, com o nome que a pessoa viu.
func (g LoginGroups) Chosen(old LoginGroups) (ids, names []string) {
	had := map[[2]string]bool{{"", ""}: true, {old.AdminGroupID, old.AdminGroup}: true}
	for _, l := range old.Links {
		had[[2]string{l.GroupID, l.Group}] = true
	}
	ids, names = []string{}, []string{}
	for _, l := range append([]GroupLink{{GroupID: g.AdminGroupID, Group: g.AdminGroup}}, g.Links...) {
		if l.GroupID != "" && !had[[2]string{l.GroupID, l.Group}] {
			ids, names = append(ids, l.GroupID), append(names, l.Group)
		}
	}
	return ids, names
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

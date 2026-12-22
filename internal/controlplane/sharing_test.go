package controlplane

import (
	"errors"
	"testing"
	"time"
)

// Só quem foi convidado entra, e o convite não abre mais nada da sandbox.
func TestQuemEntraComUmConvite(t *testing.T) {
	for name, want := range map[string]struct{ byTeam, byName bool }{
		"membro": {true, true}, "de fora": {true, true}, "maintainer": {true, true},
		"admin": {false, true}, "auditor": {}, "papel desconhecido": {}, "ninguém": {},
	} {
		user := people[name]
		res := Resource{OwnerID: "eva", TeamID: "time", GuestID: user.ID}
		if got := Can(user, WatchSession, res); got != want.byTeam {
			t.Errorf("%s, pelo time: %v", name, got)
		}
		res.GuestByName = true
		if got := Can(user, WatchSession, res); got != want.byName {
			t.Errorf("%s, pelo nome: %v", name, got)
		}
		if Can(user, WatchSession, Resource{OwnerID: "eva", TeamID: "time", GuestByName: true}) {
			t.Errorf("%s entrou sem convite", name)
		}
		if err := Authorize(people["dona"], WatchSession, res); !errors.Is(err, ErrNotFound) && user.ID != "ana" {
			t.Errorf("convite de %s usado por outra pessoa: %v", name, err)
		}
		for action := range rules {
			if action != WatchSession && action != AnswerHandoff && Can(user, action, res) != Can(user, action, Resource{OwnerID: "eva", TeamID: "time"}) {
				t.Errorf("%s: o convite mudou %s", name, action)
			}
		}
	}
}

// Uma oferta é sempre pelo nome: quem administra a plataforma também recebe.
func TestQuemRespondeUmaOferta(t *testing.T) {
	for name, want := range map[string]bool{
		"membro": true, "de fora": true, "maintainer": true, "admin": true, "auditor": false, "papel desconhecido": false, "ninguém": false,
	} {
		user := people[name]
		if got := Can(user, AnswerHandoff, Handoff{OwnerID: "eva", UserID: user.ID}.Resource()); got != want {
			t.Errorf("%s: %v", name, got)
		}
		if Can(user, AnswerHandoff, Handoff{OwnerID: user.ID, UserID: "eva"}.Resource()) {
			t.Errorf("%s respondeu uma oferta que é de outra pessoa", name)
		}
	}
}

func TestPoliticaDeCompartilhar(t *testing.T) {
	yes, no := new(true), new(false)
	hour, day, week := new(int64(3600)), new(int64(86400)), new(int64(7*86400))
	installation, org, team := FromInstallation, FromOrganization, FromTeam
	for name, c := range map[string]struct {
		org  Sharing
		team []Sharing
		want SharingPolicy
	}{
		"de fábrica":       {Sharing{}, nil, SharingPolicy{Toggle{true, installation}, Toggle{true, installation}, Toggle{true, installation}, Toggle{false, installation}, Setting{86400, installation}}},
		"organização":      {Sharing{no, no, no, yes, week}, nil, SharingPolicy{Toggle{false, org}, Toggle{false, org}, Toggle{false, org}, Toggle{true, org}, Setting{7 * 86400, org}}},
		"time sem escolha": {Sharing{Watch: yes}, []Sharing{{}}, SharingPolicy{Toggle{true, org}, Toggle{true, installation}, Toggle{true, installation}, Toggle{false, installation}, Setting{86400, installation}}},
		"time restringe":   {Sharing{yes, yes, yes, yes, day}, []Sharing{{no, no, no, no, hour}}, SharingPolicy{Toggle{false, team}, Toggle{false, team}, Toggle{false, team}, Toggle{false, team}, Setting{3600, team}}},
		"time não amplia":  {Sharing{no, no, no, no, hour}, []Sharing{{yes, yes, yes, yes, week}}, SharingPolicy{Toggle{false, org}, Toggle{false, org}, Toggle{false, org}, Toggle{false, org}, Setting{3600, org}}},
		"o mais restrito de dois times": {Sharing{yes, yes, yes, yes, day}, []Sharing{{Watch: no}, {Suggest: no, Handoff: no, OutsideTeam: no, MaxSeconds: hour}},
			SharingPolicy{Toggle{false, team}, Toggle{false, team}, Toggle{false, team}, Toggle{false, team}, Setting{3600, team}}},
	} {
		if got := EffectiveSharing(c.org, c.team...); got != c.want {
			t.Errorf("%s: %+v", name, got)
		}
	}
	for seconds, ok := range map[int64]bool{MinShareSeconds - 1: false, MinShareSeconds: true, MaxShareSeconds: true, MaxShareSeconds + 1: false, 0: false} {
		if err := (Sharing{MaxSeconds: &seconds}).Check(); (err == nil) != ok {
			t.Errorf("prazo %d: %v", seconds, err)
		}
	}
	if err := (Sharing{}).Check(); err != nil {
		t.Error(err)
	}
}

func TestTimeQueLigaDonoEConvidado(t *testing.T) {
	in := func(id string, teams ...string) User {
		u := User{ID: id, Role: RoleDev}
		for _, team := range teams {
			u.Teams = append(u.Teams, Membership{TeamID: team, Role: TeamMember})
		}
		return u
	}
	owner := in("ana", "a", "b")
	for name, c := range map[string]struct {
		sb      Sandbox
		guest   User
		want    string
		outside bool
		team    string
		ok      bool
	}{
		"pessoal, com time em comum":    {Sandbox{}, in("bia", "b"), "", false, "b", true},
		"pessoal, sem time em comum":    {Sandbox{}, in("bia", "c"), "", false, "", false},
		"de fora, com a regra ligada":   {Sandbox{}, in("bia", "c"), "", true, "", true},
		"do time dela":                  {Sandbox{TeamID: "a"}, in("bia", "a", "b"), "", false, "a", true},
		"outro time em comum":           {Sandbox{TeamID: "a"}, in("bia", "b"), "", false, "", false},
		"conteúdo de outro time":        {Sandbox{TeamID: "a", OriginTeam: "b"}, in("bia", "a"), "", false, "", false},
		"conteúdo e time":               {Sandbox{TeamID: "a", OriginTeam: "b"}, in("bia", "a", "b"), "", false, "a", true},
		"conteúdo de vários times":      {Sandbox{OriginTeam: ManyTeams}, in("bia", "a", "b"), "", true, "", false},
		"o time pedido":                 {Sandbox{}, in("bia", "a", "b"), "b", false, "b", true},
		"o time pedido, sem ela":        {Sandbox{}, in("bia", "a"), "b", true, "", false},
		"conteúdo que o dono já deixou": {Sandbox{OriginTeam: "c"}, in("bia", "a", "c"), "", false, "", false},
	} {
		if team, ok := ShareTeam(c.sb, owner, c.guest, c.want, c.outside); team != c.team || ok != c.ok {
			t.Errorf("%s: %q %v", name, team, ok)
		}
	}
}

func TestPrazoSegueAPoliticaDeAgora(t *testing.T) {
	at := time.Now()
	share := SessionShare{CreatedAt: at, ExpiresAt: at.Add(2 * time.Hour)}
	for seconds, want := range map[int64]time.Duration{3600: time.Hour, 86400: 2 * time.Hour} {
		if got := share.Until(SharingPolicy{MaxSeconds: Setting{Value: seconds}}); !got.Equal(at.Add(want)) {
			t.Errorf("máximo de %d s: %v", seconds, got.Sub(at))
		}
	}
}

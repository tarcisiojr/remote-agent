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
	half, full, five, three := new(int64(1800)), new(int64(3600)), new(int64(300)), new(int64(180))
	closed := func(drive Toggle, seconds, idle, limit Setting, from PolicyOrigin) SharingPolicy {
		off := Toggle{false, from}
		return SharingPolicy{Watch: off, Suggest: off, Changes: off, Attachments: off, Preview: off, Handoff: off, OutsideTeam: off, ChatContent: off, Drive: drive, DriveSeconds: seconds, DriveIdleSeconds: idle, MaxSeconds: limit}
	}
	factory := SharingPolicy{
		Watch: Toggle{true, installation}, Suggest: Toggle{true, installation}, Handoff: Toggle{true, installation}, OutsideTeam: Toggle{false, installation},
		Changes: Toggle{true, installation}, Attachments: Toggle{false, installation}, Preview: Toggle{false, installation}, ChatContent: Toggle{false, installation},
		Drive: Toggle{false, installation}, DriveSeconds: Setting{1800, installation}, DriveIdleSeconds: Setting{300, installation}, MaxSeconds: Setting{86400, installation},
	}
	watchByOrg := factory
	watchByOrg.Watch = Toggle{true, org}
	open := Sharing{Watch: yes, Suggest: yes, Changes: yes, Attachments: yes, Preview: yes, ChatContent: yes, Handoff: yes, OutsideTeam: yes, Drive: yes, DriveSeconds: half, DriveIdleSeconds: five, MaxSeconds: day}
	shut := Sharing{Watch: no, Suggest: no, Changes: no, Attachments: no, Preview: no, ChatContent: no, Handoff: no, OutsideTeam: no, Drive: no, DriveSeconds: half, DriveIdleSeconds: five, MaxSeconds: hour}
	wide := open
	wide.DriveSeconds, wide.DriveIdleSeconds, wide.MaxSeconds = full, new(int64(900)), week
	short := shut
	short.DriveSeconds, short.DriveIdleSeconds = five, three
	for name, c := range map[string]struct {
		org  Sharing
		team []Sharing
		want SharingPolicy
	}{
		"de fábrica": {Sharing{}, nil, factory},
		"organização": {Sharing{Watch: no, Suggest: no, Changes: no, Attachments: no, Preview: no, ChatContent: no, Handoff: no, OutsideTeam: no, Drive: yes, DriveSeconds: full, DriveIdleSeconds: new(int64(900)), MaxSeconds: week}, nil,
			closed(Toggle{true, org}, Setting{3600, org}, Setting{900, org}, Setting{7 * 86400, org}, org)},
		"time sem escolha": {Sharing{Watch: yes}, []Sharing{{}}, watchByOrg},
		"time restringe":   {open, []Sharing{short}, closed(Toggle{false, team}, Setting{300, team}, Setting{180, team}, Setting{3600, team}, team)},
		"time não amplia":  {shut, []Sharing{wide}, closed(Toggle{false, org}, Setting{1800, org}, Setting{300, org}, Setting{3600, org}, org)},
		"o mais restrito de dois times": {open, []Sharing{{Watch: no, Drive: no, Changes: no}, {Suggest: no, Attachments: no, Preview: no, ChatContent: no, Handoff: no, OutsideTeam: no, DriveSeconds: five, DriveIdleSeconds: three, MaxSeconds: hour}},
			closed(Toggle{false, team}, Setting{300, team}, Setting{180, team}, Setting{3600, team}, team)},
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
	for seconds, ok := range map[int64]bool{MinDriveSeconds - 1: false, MinDriveSeconds: true, MaxDriveSeconds: true, MaxDriveSeconds + 1: false, 0: false} {
		if err := (Sharing{DriveSeconds: &seconds}).Check(); (err == nil) != ok {
			t.Errorf("prazo do controle %d: %v", seconds, err)
		}
	}
	for seconds, ok := range map[int64]bool{MinDriveIdleSeconds - 1: false, MinDriveIdleSeconds: true, MaxDriveIdleSeconds: true, MaxDriveIdleSeconds + 1: false, 0: false} {
		if err := (Sharing{DriveIdleSeconds: &seconds}).Check(); (err == nil) != ok {
			t.Errorf("espera pelo dono %d: %v", seconds, err)
		}
	}
	if err := (Sharing{}).Check(); err != nil {
		t.Error(err)
	}
}

// Conduzir pede o convite e o controle: o convite sozinho, por mais que deixe, não basta.
// E só o dono dá o controle.
func TestQuemConduz(t *testing.T) {
	for name, want := range map[string]bool{
		"membro": true, "de fora": true, "maintainer": true, "admin": true, "auditor": false, "papel desconhecido": false, "ninguém": false,
	} {
		user := people[name]
		res := SessionShare{OwnerID: "eva", UserID: user.ID, Level: ShareSuggest, ByName: true}.Resource()
		if Can(user, DriveSession, res) {
			t.Errorf("%s conduz sem ter o controle", name)
		}
		res.GuestDrives = true
		if got := Can(user, DriveSession, res); got != want {
			t.Errorf("%s, no controle: %v", name, got)
		}
		if Can(user, LendSession, res) {
			t.Errorf("%s dá o controle da sessão de outra pessoa", name)
		}
		if user.ID != people["dona"].ID && Can(people["dona"], DriveSession, res) {
			t.Errorf("outra pessoa conduz com o controle de %s", name)
		}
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

// Cada parte pede a permissão dela: nem o convite, nem a outra parte, nem o papel bastam.
func TestQuemVeUmaParte(t *testing.T) {
	actions := map[SharePart]Action{ShareChanges: ReadSharedChanges, ShareAttachments: ReadSharedAttachments, SharePreview: OpenSharedPreview}
	for name, want := range map[string]bool{
		"membro": true, "de fora": true, "maintainer": true, "admin": true, "auditor": false, "papel desconhecido": false, "ninguém": false,
	} {
		user := people[name]
		share := SessionShare{OwnerID: "eva", UserID: user.ID, Level: ShareSuggest, ByName: true}
		for _, part := range ShareParts {
			given := share
			given.SetPart(part, new(""), 3000)
			for other, action := range actions {
				if Can(user, action, share.Resource()) {
					t.Errorf("%s vê %s sem a permissão", name, other)
				}
				if got := Can(user, action, given.Resource()); got != (want && other == part) {
					t.Errorf("%s, com %s, vendo %s: %v", name, part, other, got)
				}
				if user.ID != people["dona"].ID && Can(people["dona"], action, given.Resource()) {
					t.Errorf("outra pessoa usa o convite de %s", name)
				}
			}
		}
	}
}

// A permissão é do time em que a sandbox estava, e da política de agora.
func TestOQueUmaParteAbre(t *testing.T) {
	on := EffectiveSharing(Sharing{Attachments: new(true), Preview: new(true)})
	for name, c := range map[string]struct {
		given  *string
		team   string
		policy SharingPolicy
		want   bool
	}{
		"fechada":                   {nil, "", on, false},
		"no mesmo time":             {new("a"), "a", on, true},
		"sem time":                  {new(""), "", on, true},
		"em outro time":             {new("a"), "b", on, false},
		"saiu do time":              {new("a"), "", on, false},
		"entrou num time":           {new(""), "a", on, false},
		"a política não deixa mais": {new("a"), "a", EffectiveSharing(Sharing{Changes: new(false)}), false},
	} {
		share := SessionShare{ChangesTeam: c.given, AttachmentsTeam: c.given, PreviewTeam: c.given}
		for _, part := range ShareParts {
			if got := share.Opens(part, Sandbox{TeamID: c.team}, c.policy); got != c.want {
				t.Errorf("%s, %s: %v", name, part, got)
			}
		}
	}
}

// Quem não abre o preview da própria sandbox também não o abre a outra pessoa.
func TestPreviewDependeDaRegraDasSandboxes(t *testing.T) {
	on := EffectiveSharing(Sharing{Preview: new(true)})
	if got := on.WithPreview(Toggle{true, FromInstallation}); got != on {
		t.Errorf("com a regra ligada: %+v", got.Preview)
	}
	if got := on.WithPreview(Toggle{false, FromTeam}).Preview; got != (Toggle{false, FromTeam}) {
		t.Errorf("com a regra desligada: %+v", got)
	}
}

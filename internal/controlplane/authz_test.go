package controlplane

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

// As pessoas da matriz, vistas de um recurso da Ana que está no time dela.
var people = map[string]User{
	"dona":         {ID: "ana", Role: RoleDev, Teams: inTeam(TeamMember, true, true)},
	"dona auditor": {ID: "ana", Role: RoleAuditor, Teams: inTeam(TeamMaintainer, true, true)},
	"membro":       {ID: "bia", Role: RoleDev, Teams: inTeam(TeamMember, true, true)},
	"maintainer":   {ID: "leo", Role: RoleDev, Teams: inTeam(TeamMaintainer, true, true)},
	// A organização ou o time tirou dos maintainers a edição dos recursos.
	"maintainer sem edição pela organização": {ID: "leo", Role: RoleDev, Teams: inTeam(TeamMaintainer, false, true)},
	"maintainer sem edição pelo time":        {ID: "leo", Role: RoleDev, Teams: inTeam(TeamMaintainer, true, false)},
	"maintainer de outro time":               {ID: "eva", Role: RoleDev, Teams: []Membership{{TeamID: "outro", Role: TeamMaintainer, Org: Unrestricted, Team: Unrestricted}}},
	"de fora":                                {ID: "gil", Role: RoleDev},
	"admin":                                  {ID: "ops", Role: RoleAdmin},
	"auditor":                                {ID: "aud", Role: RoleAuditor, Teams: inTeam(TeamMaintainer, true, true)},
	"papel desconhecido":                     {ID: "ana", Role: "root", Teams: inTeam(TeamMaintainer, true, true)},
	"ninguém":                                {},
}

func inTeam(role TeamRole, org, team bool) []Membership {
	return []Membership{{TeamID: "time", Role: role, Org: TeamPolicy{MaintainersEdit: org}, Team: TeamPolicy{MaintainersEdit: team}}}
}

const (
	owner       = "dona"
	former      = "dona auditor"
	members     = "membro,maintainer,maintainer sem edição pela organização,maintainer sem edição pelo time"
	maintainers = "maintainer,maintainer sem edição pela organização,maintainer sem edição pelo time"
	editors     = "maintainer"
	devs        = "dona," + members + ",maintainer de outro time,de fora"
)

// matrix é quem pode cada ação: num recurso da Ana em um time, e no mesmo
// recurso quando ele é pessoal. As da organização não têm recurso.
var matrix = map[Action]struct{ team, personal string }{
	ViewSandbox:    {join(owner, former, members, "admin"), join(owner, former, "admin")},
	RenameSandbox:  {join(owner, editors), owner},
	SuspendSandbox: {join(owner, former, maintainers, "admin"), join(owner, former, "admin")},
	ResumeSandbox:  {join(owner, editors), owner},
	DeleteSandbox:  {join(owner, former, maintainers, "admin"), join(owner, former, "admin")},
	ReadActivity:   {join(owner, members), owner},
	ReadWorkspace:  {owner, owner},
	OpenSandbox:    {owner, owner},
	KeepSandbox:    {owner, owner},
	PreviewSandbox: {owner, owner},
	ConnectEditor:  {owner, owner},
	UseWebEditor:   {owner, owner},
	ShareSession:   {owner, owner},
	LendSession:    {owner, owner},
	// Sem convite, ninguém: nem a dona, que tem o terminal dela.
	WatchSession: {},
	SuggestInput: {},
	DriveSession: {},

	ReadSharedChanges:     {},
	ReadSharedAttachments: {},
	OpenSharedPreview:     {},
	// Nem quem administra: a gravação é o terminal da dona.
	RecordSession:   {owner, owner},
	ReadRecording:   {owner, owner},
	ViewRecording:   {join(owner, former), join(owner, former)},
	DeleteRecording: {join(owner, former), join(owner, former)},
	// O mesmo com a oferta, que é de quem recebe.
	HandOffSandbox: {owner, owner},
	AnswerHandoff:  {},

	ChooseSandboxAccount: {owner, owner},

	ViewTrigger:            {join(owner, former, members), join(owner, former)},
	EditTrigger:            {join(owner, editors), owner},
	DeleteTrigger:          {join(owner, former, maintainers, "admin"), join(owner, former, "admin")},
	RunTrigger:             {join(owner, editors), owner},
	LendTrigger:            {owner, owner},
	ChooseTriggerAccount:   {owner, owner},
	ReadTriggerSecret:      {owner, owner},
	ChooseTriggerVariables: {owner, owner},

	ViewTask:   {join(owner, former, "admin"), join(owner, former, "admin")},
	FollowTask: {owner, owner},
	CancelTask: {join(owner, former, maintainers, "admin"), join(owner, former, "admin")},

	ViewSplit: {join(owner, former), join(owner, former)},
	EditSplit: {owner, owner},
	EndSplit:  {join(owner, former), join(owner, former)},

	ViewBlueprint:        {join(owner, former, members), join(owner, former)},
	EditBlueprint:        {join(owner, editors, "admin"), join(owner, "admin")},
	EditBlueprintNetwork: {join(owner, editors, "admin"), join(owner, "admin")},
	RequestNetworkHost:   {join(owner, members), owner},
	DeleteBlueprint:      {join(owner, former, maintainers, "admin"), join(owner, former, "admin")},
	LendBlueprint:        {join(owner, editors, "admin"), join(owner, "admin")},

	ViewMemory:   {join(owner, former, members), join(owner, former)},
	EditMemory:   {join(owner, editors), owner},
	DeleteMemory: {join(owner, former, maintainers), join(owner, former)},

	// Nem o maintainer, nem o administrador, nem o auditor: o uso é da pessoa.
	ViewOwnUsage: {join(owner, former), join(owner, former)},
	// Nem quem mais vê a sandbox: o custo dela é o uso da dona.
	ViewSandboxCost:    {owner, owner},
	ViewSandboxNetwork: {owner, owner},
	// Nem o maintainer: os nomes das variáveis pessoais são da pessoa.
	ViewSandboxVariables: {owner, owner},
	FreeSandboxVariable:  {owner, owner},

	// Nem o administrador: o perfil pessoal é só da pessoa.
	ViewProfile:   {join(owner, former), join(owner, former)},
	EditProfile:   {owner, owner},
	DeleteProfile: {join(owner, former), join(owner, former)},
	ManageOwnMCP:  {owner, owner}, DeleteOwnMCP: {join(owner, former), join(owner, former)},
	ManageAgentLogins: {owner, owner},
	ConnectMCP:        {owner, owner}, DisconnectMCP: {join(owner, former), join(owner, former)},

	ViewConnection:   {join(owner, former), join(owner, former)},
	EditConnection:   {owner, owner},
	DeleteConnection: {join(owner, former), join(owner, former)},
	RevokeToken:      {join(owner, former, "admin"), join(owner, former, "admin")},

	ViewWebhook:   {join(owner, former, maintainers, "admin"), join(owner, former, "admin")},
	EditWebhook:   {owner, owner},
	DeleteWebhook: {join(owner, former, maintainers, "admin"), join(owner, former, "admin")},
}

// teamMatrix é quem pode cada ação no próprio time.
var teamMatrix = map[Action]string{
	ViewTeam:      join(owner, members, "admin"),
	EditTeam:      "admin",
	ManageMembers: join(maintainers, "admin"),
	ShareWithTeam: join(owner, members),

	ManageTeamWebhooks: maintainers,
	ViewTeamUsage:      join(maintainers, "admin", "auditor", former),
	ViewTeamAccounts:   join(owner, members, "admin"),
	ViewTeamNetwork:    join(owner, members, "admin"),
	RequestTeamNetwork: join(owner, members),
	UseTeamAccount:     join(owner, members),
	ManageTeamAccounts: join(maintainers, "admin"),

	ViewTeamVariables:   join(owner, members, "admin"),
	UseTeamVariables:    join(owner, members),
	ManageTeamVariables: join(maintainers, "admin"),
	ManageTeamMCP:       join(maintainers, "admin"),
	ViewTeamProfile:     join(owner, members, "admin"),
	EditTeamProfile:     join(editors, "admin"),
}

var orgMatrix = map[Action]string{
	ManageAccess: "admin", ManageAgents: "admin", ManageLimits: "admin", ManageNetwork: "admin", ManageRetention: "admin",
	ManageOrganization: "admin", ManageThemes: "admin", CreateTeam: "admin", UseAnyImage: "admin", RotateSigningKey: "admin", ManageImageExceptions: "admin", CleanImages: "admin", ManageWebhooks: "admin",
	ReadAudit: join("admin", "auditor", former), ExportAudit: join("admin", "auditor", former),
	ReadUsage: join("admin", "auditor", former),

	ManageBudgets: "admin",

	UseAgents: join("admin", devs),

	ViewOrgProfile: join("admin", "auditor", former, devs), EditOrgProfile: "admin", ManageOrgMCP: "admin", ManageChat: "admin",
}

func join(who ...string) string { return strings.Join(who, ",") }

func checkRow(t *testing.T, action Action, where string, res Resource, allowed string) {
	t.Helper()
	list := slices.DeleteFunc(strings.Split(allowed, ","), func(name string) bool { return name == "" })
	for name, user := range people {
		want := slices.Contains(list, name)
		if got := Can(user, action, res); got != want {
			t.Errorf("%s, %s, %s: %v, esperado %v", action, where, name, got, want)
		}
		if (Authorize(user, action, res) == nil) != want {
			t.Errorf("%s, %s, %s: Authorize discorda de Can", action, where, name)
		}
	}
	for _, name := range list {
		if _, ok := people[name]; !ok {
			t.Errorf("%s: %q não está entre as pessoas da matriz", action, name)
		}
	}
}

// Papel x ação x recurso, por inteiro: uma ação nova sem linha aqui falha.
func TestMatrizDePermissoes(t *testing.T) {
	for action := range rules {
		row, resource := matrix[action]
		team, ofTeam := teamMatrix[action]
		org, ofOrg := orgMatrix[action]
		switch {
		case resource:
			checkRow(t, action, "no time", Resource{OwnerID: "ana", TeamID: "time"}, row.team)
			checkRow(t, action, "pessoal", Resource{OwnerID: "ana"}, row.personal)
		case ofTeam:
			checkRow(t, action, "time", Resource{TeamID: "time"}, team)
		case ofOrg:
			checkRow(t, action, "organização", OrgWide, org)
		default:
			t.Errorf("a ação %s não está na matriz", action)
		}
	}
	if n := len(matrix) + len(teamMatrix) + len(orgMatrix); n != len(rules) {
		t.Errorf("a matriz tem %d ações, e as regras, %d", n, len(rules))
	}
}

// O alcance de uma consulta é o mesmo que Can responderia item a item.
func TestAlcanceSegueAsRegras(t *testing.T) {
	resources := []Resource{{OwnerID: "ana"}, {OwnerID: "ana", TeamID: "time"}, {OwnerID: "gil"}, {OwnerID: "gil", TeamID: "outro"}, {OwnerID: "zoe", TeamID: "time"}}
	for name, user := range people {
		for _, action := range []Action{ViewSandbox, ViewTrigger, ViewMemory, ViewTask} {
			reach := ReachOf(user, action)
			for _, res := range resources {
				if got, want := reach.Includes(res), Can(user, action, res); got != want {
					t.Errorf("%s, %s em %+v: alcance %v, regra %v", name, action, res, got, want)
				}
			}
		}
	}
}

func TestBlueprintAbertoEDoCatalogo(t *testing.T) {
	builtin := Blueprint{Source: BlueprintBuiltin}.Resource()
	open := Blueprint{Source: BlueprintSnapshot, CreatedBy: "ana"}.Resource()
	for name, user := range people {
		uses := user.Role == RoleDev || user.Role == RoleAdmin
		if Can(user, ViewBlueprint, builtin) != uses {
			t.Errorf("%s no catálogo", name)
		}
		if want := uses || name == former; Can(user, ViewBlueprint, open) != want {
			t.Errorf("%s no blueprint aberto da Ana", name)
		}
		if want := name == "admin"; Can(user, EditBlueprint, builtin) != want {
			t.Errorf("%s editando o catálogo", name)
		}
	}
}

func TestErroDaRecusa(t *testing.T) {
	dev := people["de fora"]
	for _, res := range []Resource{{OwnerID: "ana"}, {TeamID: "time"}} {
		if err := Authorize(dev, ViewSandbox, res); !errors.Is(err, ErrNotFound) {
			t.Errorf("recurso alheio parece não existir: %v", err)
		}
	}
	if err := Authorize(dev, ManageAccess, OrgWide); !errors.Is(err, ErrForbidden) {
		t.Errorf("ação da organização: %v", err)
	}
	if Can(people["admin"], "sandbox:nova", Resource{OwnerID: "ops"}) {
		t.Error("ação sem regra precisa ser negada")
	}
}

// O time restringe o que a organização permite, e nunca amplia.
func TestHerancaDaPolitica(t *testing.T) {
	for _, c := range []struct{ org, team, want bool }{{true, true, true}, {true, false, false}, {false, true, false}, {false, false, false}} {
		if got := EffectiveRules(TeamPolicy{MaintainersEdit: c.org}, &TeamPolicy{MaintainersEdit: c.team}); got.MaintainersEdit.Value != c.want {
			t.Errorf("organização %v, time %v: %v", c.org, c.team, got)
		}
		// NoWebhooks proíbe: basta um dos dois.
		if got := EffectiveRules(TeamPolicy{NoWebhooks: !c.org}, &TeamPolicy{NoWebhooks: !c.team}); got.Webhooks.Value != c.want {
			t.Errorf("webhooks, organização %v, time %v: %v", c.org, c.team, got)
		}
	}
}

func TestPorRecursoNoTime(t *testing.T) {
	if err := CheckUse(people["membro"], "time"); err != nil {
		t.Errorf("membro: %v", err)
	}
	if err := CheckUse(people["de fora"], ""); err != nil {
		t.Errorf("recurso pessoal: %v", err)
	}
	for _, name := range []string{"de fora", "admin"} {
		if err := CheckUse(people[name], "time"); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := CheckUse(people["auditor"], ""); !errors.Is(err, ErrForbidden) {
		t.Errorf("auditor: %v", err)
	}
}

func TestAcoesMostradasNaInterface(t *testing.T) {
	got := Allowed(people["admin"], "sandbox:", Resource{OwnerID: "ana"})
	if want := []Action{DeleteSandbox, SuspendSandbox, ViewSandbox}; !slices.Equal(got, want) {
		t.Errorf("admin na sandbox da Ana: %v", got)
	}
	if got := OrgActions(people["auditor"]); !slices.Equal(got, []Action{ExportAudit, ReadAudit, ViewOrgProfile, ViewTeamUsage, ReadUsage}) {
		t.Errorf("auditor: %v", got)
	}
}

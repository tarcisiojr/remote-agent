package controlplane

import (
	"errors"
	"slices"
	"testing"
	"time"
)

// never são as ações que nenhum token faz, nem o de um administrador.
var never = []Action{
	ManageAccess, ManageAgents, ManageLimits, ManageNetwork, ManageRetention, ManageThemes, ManageOrganization, CreateTeam, UseAnyImage, RotateSigningKey, ManageImageExceptions, CleanImages,
	ViewTeam, EditTeam, ManageMembers, PreviewSandbox, ConnectEditor, UseWebEditor, ReadTriggerSecret, FollowTask, RevokeToken,
	ViewConnection, EditConnection, DeleteConnection, ChooseSandboxAccount, ChooseTriggerAccount,
	// Os webhooks mandam dados para fora por conta própria: um token vazado
	// deixaria um canal aberto depois de revogado.
	ManageWebhooks, ManageTeamWebhooks, ViewWebhook, EditWebhook, DeleteWebhook,
	ViewOrgProfile, EditOrgProfile, ViewTeamProfile, EditTeamProfile,
	ViewTeamAccounts, UseTeamAccount, ManageTeamAccounts,
	// As variáveis são credenciais, e os nomes delas dizem o que a pessoa tem.
	ViewTeamVariables, UseTeamVariables, ManageTeamVariables, ViewSandboxVariables, FreeSandboxVariable, ChooseTriggerVariables,
	// Os servidores MCP levam a credencial de quem os cadastra.
	ManageOrgMCP, ManageChat, ManageTeamMCP, ManageOwnMCP, DeleteOwnMCP, ConnectMCP, DisconnectMCP, ManageAgentLogins,
	// A gravação mostra a tela inteira de quem trabalha: só a pessoa, na interface.
	RecordSession, ViewRecording, ReadRecording, DeleteRecording,
	// Um token não muda o próprio limite de gasto.
	ManageBudgets,
	// Abrir a tela a outra pessoa, vê-la, sugerir, conduzir e deixar conduzir é de quem
	// está no navegador.
	ShareSession, WatchSession, SuggestInput, LendSession, DriveSession, ReadSharedChanges, ReadSharedAttachments, OpenSharedPreview,
	// Passar um trabalho e recebê-lo, também.
	HandOffSandbox, AnswerHandoff,
	ViewSplit, EditSplit, EndSplit,
	// Emprestar a própria conta à manutenção de um blueprint, também.
	LendBlueprint,
	// Quem fecha a rede de um blueprint espera que só gente a abra de novo.
	EditBlueprintNetwork, RequestNetworkHost, ViewTeamNetwork, RequestTeamNetwork,
	// Os destinos contam o que a pessoa fez na sandbox.
	ViewSandboxNetwork,
}

func withScopes(user User, scopes ...Scope) User {
	user.Token = &TokenUse{ID: "tok-1", Name: "CI", Scopes: scopes}
	return user
}

// Toda ação está de um lado ou do outro: uma nova não chega aos tokens por
// esquecimento, nem fica sem decisão.
func TestTodaAcaoDizSeAceitaToken(t *testing.T) {
	for action := range rules {
		_, scoped := actionScopes[action]
		if scoped == slices.Contains(never, action) {
			t.Errorf("%s: em actionScopes=%v, e em never, o contrário", action, scoped)
		}
	}
	for action, scopes := range actionScopes {
		if _, ok := rules[action]; !ok || len(scopes) == 0 {
			t.Errorf("%s: sem regra ou sem escopo", action)
		}
		for _, s := range scopes {
			if !slices.Contains(Scopes, s) {
				t.Errorf("%s: o escopo %s não existe", action, s)
			}
		}
	}
}

// Quem pode pelo navegador fica sabendo que o limite é do token; quem não pode
// continua sem saber que o recurso existe.
func TestRecusaDoToken(t *testing.T) {
	res := Resource{OwnerID: "ana"}
	owner := withScopes(User{ID: "ana", Role: RoleDev}, SandboxesWrite)
	if err := Authorize(owner, ChooseSandboxAccount, res); !errors.Is(err, ErrTokenForbidden) {
		t.Errorf("a dona, com token: %v", err)
	}
	if err := Authorize(withScopes(User{ID: "bia", Role: RoleDev}, SandboxesWrite), ChooseSandboxAccount, res); !errors.Is(err, ErrNotFound) {
		t.Errorf("outra pessoa, com token: %v", err)
	}
}

// O token só reduz: com todos os escopos, ninguém pode mais do que pelo
// navegador, e as ações proibidas continuam proibidas.
func TestTokenSoReduz(t *testing.T) {
	resources := []Resource{OrgWide, {OwnerID: "ana"}, {OwnerID: "ana", TeamID: "time"}, {TeamID: "time"}, {OwnerID: "ana", Schedule: true}, {OwnerID: "ana", Open: true}}
	for name, user := range people {
		for action := range rules {
			for _, res := range resources {
				want := Can(user, action, res) && !slices.Contains(never, action)
				if got := Can(withScopes(user, Scopes...), action, res); got != want {
					t.Errorf("%s, %s em %+v: %v, esperado %v", name, action, res, got, want)
				}
				if Can(withScopes(user), action, res) {
					t.Errorf("%s, %s em %+v: um token sem escopo pode", name, action, res)
				}
			}
		}
	}
}

func TestEscopoPorAcao(t *testing.T) {
	ana := people["dona"]
	mine, agenda := Resource{OwnerID: "ana"}, Resource{OwnerID: "ana", Schedule: true}
	for _, c := range []struct {
		scope  Scope
		action Action
		res    Resource
		want   bool
	}{
		{SandboxesRead, ViewSandbox, mine, true},
		{SandboxesRead, ReadWorkspace, mine, true},
		{SandboxesRead, OpenSandbox, mine, false},
		{SandboxesRead, DeleteSandbox, mine, false},
		{SandboxesRead, UseAgents, OrgWide, false},
		{SandboxesRead, ViewBlueprint, mine, false},
		{SandboxesWrite, ViewSandbox, mine, true},
		{SandboxesWrite, UseAgents, OrgWide, true},
		{SandboxesWrite, ViewBlueprint, mine, true},
		{SandboxesWrite, EditBlueprint, mine, false},
		{SandboxesWrite, ViewMemory, mine, false},
		{TasksRead, ViewTask, mine, true},
		{TasksRead, ViewTrigger, mine, false},
		{TriggersWrite, DeleteTrigger, mine, true},
		{TriggersWrite, DeleteTrigger, agenda, false},
		{TriggersRead, ViewTrigger, agenda, false},
		{SchedulesWrite, DeleteTrigger, agenda, true},
		{SchedulesWrite, DeleteTrigger, mine, false},
		{SchedulesRead, ViewTrigger, agenda, true},
		{SchedulesRead, RunTrigger, agenda, false},
		{AuditRead, ReadAudit, OrgWide, false}, // a pessoa não pode
		{AuditExport, ExportAudit, OrgWide, false},
		{UsageRead, ViewOwnUsage, mine, true},
		{UsageRead, ReadUsage, OrgWide, false},
		{AuditRead, ViewOwnUsage, mine, false},
		{SandboxesWrite, ViewOwnUsage, mine, false},
	} {
		if got := Can(withScopes(ana, c.scope), c.action, c.res); got != c.want {
			t.Errorf("%s, %s em %+v: %v", c.scope, c.action, c.res, got)
		}
	}
	if !Can(withScopes(people["auditor"], AuditRead), ReadAudit, OrgWide) {
		t.Error("o auditor lê a auditoria com o escopo dela")
	}
	if Can(withScopes(people["auditor"], AuditRead), ExportAudit, OrgWide) || Can(withScopes(people["auditor"], AuditExport), ReadAudit, OrgWide) {
		t.Error("ler e exportar a auditoria são escopos separados")
	}
	if got := Allowed(withScopes(ana, SandboxesRead), "sandbox:", mine); !slices.Equal(got, []Action{ReadActivity, ReadWorkspace, ViewSandbox}) {
		t.Errorf("o que a interface oferece a um token de leitura: %v", got)
	}
}

// O alcance das consultas acompanha o escopo, e separa gatilho de agendamento.
func TestAlcanceDoToken(t *testing.T) {
	ana := people["dona"]
	if r := ReachOf(withScopes(ana, SandboxesRead), ViewSandbox); r.OwnerID != "ana" || !slices.Equal(r.TeamIDs, []string{"time"}) {
		t.Errorf("com o escopo: %+v", r)
	}
	if r := ReachOf(withScopes(people["admin"], TasksRead), ViewSandbox); r.All || r.OwnerID != "" || len(r.TeamIDs) != 0 {
		t.Errorf("sem o escopo, nem o administrador alcança: %+v", r)
	}
	triggers, schedules := withScopes(ana, TriggersRead), withScopes(ana, SchedulesRead)
	for name, c := range map[string]struct {
		reach Reach
		want  string
	}{
		"gatilhos":                  {ReachOf(triggers, ViewTrigger), "ana"},
		"agendamentos, por engano":  {ReachOfSchedules(triggers, ViewTrigger), ""},
		"agendamentos":              {ReachOfSchedules(schedules, ViewTrigger), "ana"},
		"gatilhos, por engano":      {ReachOf(schedules, ViewTrigger), ""},
		"agendamentos no navegador": {ReachOfSchedules(ana, ViewTrigger), "ana"},
	} {
		if c.reach.OwnerID != c.want {
			t.Errorf("%s: %+v", name, c.reach)
		}
	}
	if !(Trigger{OwnerID: "ana", Provider: ProviderSchedule}).Resource().Schedule || (Trigger{Provider: ProviderGitHub}).Resource().Schedule {
		t.Error("o recurso precisa dizer se é um agendamento")
	}
}

func TestValidadeSobAsRegras(t *testing.T) {
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	token := APIToken{CreatedAt: at, ExpiresAt: at.AddDate(0, 0, 30)}
	for days, want := range map[int]int{90: 30, 30: 30, 7: 7} {
		if got := (APITokenPolicy{MaxDays: days}).Expiry(token); !got.Equal(at.AddDate(0, 0, want)) {
			t.Errorf("com o máximo de %d dias: %v", days, got)
		}
	}
}

package controlplane_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/authorship"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/storetest"
	"remote-agents/internal/protocol"
)

func TestAutoriaEmVigor(t *testing.T) {
	on, off := new(true), new(false)
	install, org, team := cp.FromInstallation, cp.FromOrganization, cp.FromTeam
	for name, c := range map[string]struct {
		org, team *bool
		change    bool // a organização deixa o time mudar
		want      cp.Toggle
	}{
		"ninguém escolheu":                {nil, nil, true, cp.Toggle{Value: true, Origin: install}},
		"organização desliga":             {off, nil, true, cp.Toggle{Value: false, Origin: org}},
		"organização confirma":            {on, nil, true, cp.Toggle{Value: true, Origin: org}},
		"time desliga":                    {on, off, true, cp.Toggle{Value: false, Origin: team}},
		"time religa":                     {off, on, true, cp.Toggle{Value: true, Origin: team}},
		"time repete":                     {off, off, true, cp.Toggle{Value: false, Origin: org}},
		"time desliga sem poder":          {on, off, false, cp.Toggle{Value: true, Origin: org}},
		"time desliga o padrão":           {nil, off, true, cp.Toggle{Value: false, Origin: team}},
		"time desliga o padrão sem poder": {nil, off, false, cp.Toggle{Value: true, Origin: install}},
	} {
		pick := func(v *bool) cp.Authorship {
			return cp.Authorship{Commit: v, MergeRequest: v, Comment: v, SessionLink: v}
		}
		o, tm := pick(c.org), pick(c.team)
		o.TeamsChange = c.change
		p := cp.EffectiveAuthorship(o, &tm)
		if p.Commit != c.want || p.MergeRequest != c.want || p.Comment != c.want || p.SessionLink != c.want || p.TeamsChange != c.change {
			t.Errorf("%s: %+v, esperado %+v", name, p, c.want)
		}
	}
	p := cp.EffectiveAuthorship(cp.Authorship{Label: new("agente"), TeamsChange: true}, &cp.Authorship{Label: new("")})
	if p.Label != (cp.Choice{Origin: team}) {
		t.Errorf("o time tira a label: %+v", p.Label)
	}
	for _, bad := range []string{" x", "a,b", "a\nb", "a\u200bb", strings.Repeat("x", 65)} {
		if err := (cp.Authorship{Label: &bad}).Check(); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("label %q: %v", bad, err)
		}
	}
}

func setAuthorship(t *testing.T, e cptest.Env, a cp.Authorship) {
	t.Helper()
	if err := e.Store.SetOrganization(context.Background(), cp.Organization{Name: "Acme", Policy: cp.TeamPolicy{Authorship: a}}); err != nil {
		t.Fatal(err)
	}
}

func TestAbrirSessaoMarcaEGuardaAAutoria(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	db := storetest.NewFaulty(e.Store)
	e.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}}, db, e.Prov, cptest.LiveAll{Store: e.Store, Sessions: []protocol.SessionInfo{
		{Name: "minha"}, {Name: "tarefa"}, {Name: "antiga", Mode: "autonomous"},
	}}, nil)
	sb := cptest.RunningSandbox(t, e)
	relay := &cptest.Sessions{}
	launches := map[string]cp.AgentLaunch{}
	for _, id := range []string{"claude", "opencode"} {
		launch, err := e.Svc.SessionCommand(ctx, sb, "", id)
		if err != nil {
			t.Fatal(err)
		}
		launches[id] = launch
	}
	open := func(name, agent string, mark authorship.Mark) error {
		_, err := e.Svc.OpenSession(ctx, relay, sb, cp.SessionRequest{Name: name, Launch: launches[agent], Mark: mark})
		return err
	}
	task := authorship.Mark{Mode: authorship.Autonomous, Trigger: authorship.BySchedule, TaskID: "tsk-1", AuthorizedBy: "Ana"}
	if err := errors.Join(open("minha", "opencode", authorship.Mark{Mode: authorship.Assisted}), open("tarefa", "claude", task)); err != nil {
		t.Fatal(err)
	}
	if got := relay.Trailers[0]; !slices.Equal(got, []string{"Agent: OpenCode", "Agent-Mode: assisted"}) {
		t.Errorf("pessoa: %q", got)
	}
	if got := strings.Join(relay.Trailers[1], "; "); got != "Agent: Claude Code; Agent-Mode: autonomous; Agent-Trigger: schedule; Agent-Task: tsk-1; Authorized-By: Ana" {
		t.Errorf("tarefa: %q", got)
	}
	task.Agent = "Claude Code"
	if got := e.Svc.SessionMark(ctx, sb, "tarefa"); got != task {
		t.Errorf("guardada: %+v", got)
	}
	// O modo aparece na sessão, e o que a sandbox diz dele não vale.
	view, err := e.Svc.View(ctx, e.Ana, sb.ID)
	if err != nil {
		t.Fatal(err)
	}
	modes := map[string]string{}
	for _, s := range view.Sessions {
		modes[s.Name] = s.Mode
	}
	if modes["minha"] != "assisted" || modes["tarefa"] != "autonomous" || modes["antiga"] != "" {
		t.Errorf("modos: %v", modes)
	}

	// Desligada, vale para a próxima sessão: as abertas ficam como estavam.
	setAuthorship(t, e, cp.Authorship{Commit: new(false)})
	if err := open("outra", "claude", task); err != nil || relay.Trailers[2] != nil {
		t.Errorf("desligada: %q %v", relay.Trailers[2], err)
	}
	// Sem o banco, a sessão abre marcada; a recusa do Relay não deixa registro.
	db.Fail("PutSessionMark", "Organization", "CustomAgents")
	if err := open("sem-banco", "claude", task); err != nil || len(relay.Trailers[3]) == 0 {
		t.Errorf("sem banco: %q %v", relay.Trailers[3], err)
	}
	if p := e.Svc.AuthorshipFor(ctx, ""); !p.Comment.Value || p.SessionLink.Value {
		t.Errorf("sem a política, marca e não mostra o endereço: %+v", p)
	}
	db.Fail()
	relay.CreateErr = errors.New("fora do ar")
	if err := open("recusada", "claude", task); err == nil {
		t.Error("a recusa do Relay chega a quem pediu")
	}
	if got := e.Svc.SessionMark(ctx, sb, "recusada"); got.Mode != authorship.Assisted {
		t.Errorf("sem registro: %+v", got)
	}
}

// Sem registro da sessão, vale a origem da sandbox.
func TestAutoriaDeSessaoSemRegistro(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	db := storetest.NewFaulty(e.Store)
	e.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}}, db, e.Prov, nil, nil)
	sb := cptest.RunningSandbox(t, e)
	if got := e.Svc.SessionMark(ctx, sb, ""); got != (authorship.Mark{Agent: "Claude Code", Mode: authorship.Assisted}) {
		t.Errorf("da pessoa: %+v", got)
	}
	if err := e.Store.CreateTrigger(ctx, cp.Trigger{ID: "trg-9", OwnerID: e.Ana.ID}); err != nil {
		t.Fatal(err)
	}
	if err := e.Store.CreateTask(ctx, cp.Task{ID: "tsk-9", TriggerID: "trg-9", OwnerID: e.Ana.ID, SandboxID: sb.ID, IssueIID: 3, State: cp.TaskRunning}); err != nil {
		t.Fatal(err)
	}
	// A origem fica na sandbox, mesmo sem o gatilho e a tarefa.
	if err := e.Store.DeleteTrigger(ctx, "trg-9"); err != nil {
		t.Fatal(err)
	}
	sb, _ = e.Store.GetSandbox(ctx, sb.ID)
	want := authorship.Mark{Agent: "Claude Code", Mode: authorship.Autonomous, TaskID: "tsk-9", AuthorizedBy: "Ana"}
	if got := e.Svc.SessionMark(ctx, sb, "antiga"); got != want {
		t.Errorf("de uma tarefa: %+v", got)
	}
	// Com a sessão da tarefa registrada, valem os dados dela.
	want.Trigger, want.AuthorizedBy = authorship.BySchedule, "Bia"
	if err := e.Store.PutSessionMark(ctx, cp.SessionMark{SandboxID: sb.ID, Session: "tarefa", Mark: want}); err != nil {
		t.Fatal(err)
	}
	if got := e.Svc.SessionMark(ctx, sb, ""); got != want {
		t.Errorf("com a sessão da tarefa: %+v", got)
	}
	// Uma sessão da pessoa na sandbox da tarefa não esconde a tarefa.
	if err := e.Store.PutSessionMark(ctx, cp.SessionMark{SandboxID: sb.ID, Session: "minha", Mark: authorship.Mark{Agent: "OpenCode", Mode: authorship.Assisted}}); err != nil {
		t.Fatal(err)
	}
	if got := e.Svc.SessionMark(ctx, sb, "minha"); got.Mode != authorship.Assisted || got.TaskID != "tsk-9" {
		t.Errorf("da pessoa, na sandbox da tarefa: %+v", got)
	}
	for session, want := range map[string]string{
		"": " sessão não informada", "a b": " sessão não informada", "antiga": " sessão=antiga sem registro",
		"minha": " sessão=minha modo=assisted agente=OpenCode",
	} {
		if got := e.Svc.AuthorDetail(ctx, sb.ID, session); got != "origem=tarefa tarefa=tsk-9"+want {
			t.Errorf("auditoria, sessão %q: %q", session, got)
		}
	}
	// Quem conduziu e digitou entra no rodapé e na auditoria, em qualquer sessão da sandbox.
	plain := e.Svc.SessionMark(ctx, sb, "minha")
	if _, err := e.Store.PutSessionDrive(ctx, cp.SessionDrive{ID: "drv-1", SandboxID: sb.ID, Session: "tarefa", ShareID: "shr-1", UserID: e.Bia.ID, CreatedAt: time.Now(), ExpiresAt: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if got := e.Svc.SessionMark(ctx, sb, "minha"); got != plain {
		t.Errorf("sem digitar, já marcou: %+v", got)
	}
	if err := e.Store.MarkDriveTyped(ctx, "drv-1", time.Now()); err != nil {
		t.Fatal(err)
	}
	if got := e.Svc.SessionMark(ctx, sb, "minha").Footer(); !strings.Contains(got, "conduzida também por Bia") {
		t.Errorf("rodapé: %s", got)
	}
	if got := e.Svc.AuthorDetail(ctx, sb.ID, "minha"); !strings.Contains(got, " conduzida_por=bia@x.com") {
		t.Errorf("auditoria: %s", got)
	}
	db.Fail("SandboxDrivers")
	if got := e.Svc.SessionMark(ctx, sb, "minha"); got != plain {
		t.Errorf("sem saber quem conduziu: %+v", got)
	}
	db.Fail("GetSandbox", "SandboxDrivers")
	if got := e.Svc.AuthorDetail(ctx, sb.ID, ""); got != "origem=desconhecida sessão não informada" {
		t.Errorf("sem ler a sandbox: %q", got)
	}
	db.Fail("SessionMarks")
	if got := e.Svc.SessionMark(ctx, sb, "tarefa"); got.Agent != "Claude Code" {
		t.Errorf("sem banco: %+v", got)
	}
	if _, err := e.Svc.View(ctx, e.Ana, sb.ID); err != nil {
		t.Errorf("a sandbox aparece mesmo sem os modos: %v", err)
	}
}

// O agentd recebe a marca das sessões que ele abre sozinho.
func TestMarcaPadraoVaiNaSandbox(t *testing.T) {
	e := cptest.Setup(t, nil, nil)
	cptest.RunningSandbox(t, e)
	env := e.Prov.Specs[0].Env
	var trailers []string
	if err := json.Unmarshal([]byte(env["AGENTD_GIT_TRAILERS"]), &trailers); err != nil || !slices.Equal(trailers, []string{"Agent: Claude Code", "Agent-Mode: assisted"}) {
		t.Errorf("%q %v", env["AGENTD_GIT_TRAILERS"], err)
	}
	if env["AGENTD_STATE_DIR"] != cp.DefaultHomeMount {
		t.Errorf("a marca fica no volume: %q", env["AGENTD_STATE_DIR"])
	}
	setAuthorship(t, e, cp.Authorship{Commit: new(false)})
	cptest.RunningSandbox(t, e)
	if v, ok := e.Prov.Specs[1].Env["AGENTD_GIT_TRAILERS"]; ok {
		t.Errorf("desligada: %q", v)
	}
}

func TestQuemAutorizouATarefa(t *testing.T) {
	e := cptest.Setup(t, nil, nil)
	ctx, task := context.Background(), cp.Task{ID: "tsk-1"}
	for name, c := range map[string]struct {
		trigger cp.Trigger
		owner   cp.User
		want    authorship.Mark
	}{
		"gatilho pessoal": {cp.Trigger{Provider: cp.ProviderGitHub}, e.Ana, authorship.Mark{Agent: "Claude Code", Trigger: authorship.ByIssue, AuthorizedBy: "Ana"}},
		"do time":         {cp.Trigger{Provider: cp.ProviderGitLab, TeamID: "t", Agent: "opencode"}, e.Bia, authorship.Mark{Agent: "OpenCode", Trigger: authorship.ByIssue, AuthorizedBy: "Bia"}},
		"agendamento":     {cp.Trigger{Provider: cp.ProviderSchedule}, e.Ana, authorship.Mark{Agent: "Claude Code", Trigger: authorship.BySchedule, AuthorizedBy: "Ana"}},
		"com dono novo":   {cp.Trigger{Provider: cp.ProviderSchedule}, e.Bia, authorship.Mark{Agent: "Claude Code", Trigger: authorship.BySchedule, AuthorizedBy: "Bia"}},
		"evento":          {cp.Trigger{Provider: "grafana"}, e.Ana, authorship.Mark{Agent: "Claude Code", Trigger: authorship.ByEvent, AuthorizedBy: "Ana"}},
	} {
		c.want.Mode, c.want.TaskID = authorship.Autonomous, "tsk-1"
		if got := e.Svc.TaskMark(ctx, c.trigger, task, c.owner); got != c.want {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

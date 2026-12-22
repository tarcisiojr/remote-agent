package controlplane_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/blueprints"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/provider"
	"remote-agents/internal/controlplane/storetest"
)

const teamRepo = "https://gitlab.com/acme/api"

var teamAccountsOn = cp.TeamPolicy{TeamAccounts: true}

// robotEnv tem a Ana nos times web e dados, sem conta pessoal, e o robô "bot" no
// web, liberado para gitlab.com/acme.
func robotEnv(t *testing.T) (cptest.Env, *storetest.Faulty, *cp.Accounts) {
	t.Helper()
	secrets := cptest.Secrets{GitLab: &cptest.Credential{BaseURL: "https://gitlab.com", Token: "tok"}}
	e := cptest.Setup(t, nil, secrets)
	db := storetest.NewFaulty(e.Store)
	e.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}, MaxPerUser: 20}, db, e.Prov, nil, secrets)
	setOrgPolicy(t, e, teamAccountsOn)
	e.Team(t, "web", map[*cp.User]cp.TeamRole{&e.Ana: cp.TeamMember, &e.Bia: cp.TeamMaintainer})
	e.Team(t, "dados", map[*cp.User]cp.TeamRole{&e.Ana: cp.TeamMember})
	must(t, e.Store.DeleteConnection(context.Background(), "con-gitlab-"+e.Ana.ID))
	addRobot(t, e, "bot", "web", only("gitlab.com/acme"))
	return e, db, cp.NewAccounts(db, secrets, cptest.SCM(nil))
}

func setOrgPolicy(t *testing.T, e cptest.Env, p cp.TeamPolicy) {
	t.Helper()
	must(t, e.Store.SetOrganization(context.Background(), cp.Organization{Name: "Acme", Policy: p}))
}

func addRobot(t *testing.T, e cptest.Env, id, team string, repos cp.RepoRule) {
	t.Helper()
	must(t, e.Store.CreateConnection(context.Background(), cp.Connection{
		ID: id, TeamID: team, Provider: cp.ProviderGitLab, Name: id, BaseURL: "https://gitlab.com", Username: "acme-bot", Repositories: repos,
	}, 0))
}

func addPersonal(t *testing.T, e cptest.Env, id string, repos cp.RepoRule) {
	t.Helper()
	must(t, e.Store.CreateConnection(context.Background(), cp.Connection{
		ID: id, OwnerID: e.Ana.ID, Provider: cp.ProviderGitLab, Name: id, BaseURL: "https://gitlab.com", Username: "ana", Repositories: repos,
	}, 0))
}

// outcome é a conta escolhida ou, sem uma, o motivo.
func outcome(c cp.Connection, err error) string {
	switch {
	case err == nil:
		return c.ID
	case level(err) != "":
		return level(err)
	case missing(err) != "":
		return missing(err)
	case errors.Is(err, cp.ErrInvalidInput):
		return "inválido"
	}
	return "erro: " + err.Error()
}

// Uma linha para cada regra de qual conta vence.
func TestQualContaVence(t *testing.T) {
	personal := func(repos cp.RepoRule, ids ...string) func(*testing.T, cptest.Env) {
		return func(t *testing.T, e cptest.Env) {
			for _, id := range ids {
				addPersonal(t, e, id, repos)
			}
			if len(ids) > 1 { // sem uma padrão, a escolha é da pessoa
				old, err := e.Store.GetConnection(context.Background(), ids[0])
				next := old
				next.Default = false
				must(t, err, e.Store.UpdateConnection(context.Background(), old, next))
			}
		}
	}
	policy := func(p cp.TeamPolicy) func(*testing.T, cptest.Env) {
		return func(t *testing.T, e cptest.Env) { setOrgPolicy(t, e, p) }
	}
	for name, c := range map[string]struct {
		before func(*testing.T, cptest.Env)
		use    cp.RepoUse
		want   string
	}{
		"nova, sem pessoal: o robô":             {nil, cp.RepoUse{TeamID: "web", New: true}, "bot"},
		"nova, com pessoal: a pessoal":          {personal(cp.AllRepos, "minha"), cp.RepoUse{TeamID: "web", New: true}, "minha"},
		"pessoal recusada não cai para o robô":  {personal(only("gitlab.com/outro"), "minha"), cp.RepoUse{TeamID: "web", New: true}, cp.RepoLevelConnection},
		"pessoal ambígua não cai para o robô":   {personal(cp.AllRepos, "a", "b"), cp.RepoUse{TeamID: "web", New: true}, cp.AccountAmbiguous},
		"o robô escolhido vence a pessoal":      {personal(cp.AllRepos, "minha"), cp.RepoUse{TeamID: "web", ConnectionID: "bot", New: true}, "bot"},
		"já existia sem conta: nunca o robô":    {nil, cp.RepoUse{TeamID: "web"}, cp.AccountNone},
		"já existia com o robô":                 {nil, cp.RepoUse{TeamID: "web", ConnectionID: "bot"}, "bot"},
		"pessoal, sem time: nunca o robô":       {nil, cp.RepoUse{New: true}, cp.AccountNone},
		"pessoal, com o robô escolhido":         {nil, cp.RepoUse{ConnectionID: "bot", New: true}, cp.AccountGone},
		"o robô de outro time":                  {nil, cp.RepoUse{TeamID: "dados", ConnectionID: "bot", New: true}, cp.AccountGone},
		"outro time, sem robô":                  {nil, cp.RepoUse{TeamID: "dados", New: true}, cp.AccountNone},
		"gatilho com o robô":                    {nil, cp.RepoUse{TeamID: "web", ConnectionID: "bot", Unattended: true}, "bot"},
		"gatilho que já existia sem conta":      {nil, cp.RepoUse{TeamID: "web", Unattended: true}, cp.AccountNone},
		"gatilho antigo segue com a pessoal":    {personal(cp.AllRepos, "minha"), cp.RepoUse{TeamID: "web", Unattended: true}, "minha"},
		"gatilho novo: o robô vem antes":        {personal(cp.AllRepos, "minha"), cp.RepoUse{TeamID: "web", New: true, Unattended: true}, "bot"},
		"gatilho novo, com a pessoal escolhida": {personal(cp.AllRepos, "minha"), cp.RepoUse{TeamID: "web", ConnectionID: "minha", New: true, Unattended: true}, "minha"},
		"gatilho novo, fora de um time":         {personal(cp.AllRepos, "minha"), cp.RepoUse{New: true, Unattended: true}, "minha"},
		"gatilho novo, robô não liberado":       {personal(cp.AllRepos, "minha"), cp.RepoUse{TeamID: "web", New: true, Unattended: true, RepoURL: "https://gitlab.com/outro/x"}, "minha"},
		"gatilho novo, dois robôs: pergunta": {func(t *testing.T, e cptest.Env) {
			addPersonal(t, e, "minha", cp.AllRepos)
			addRobot(t, e, "bot-2", "web", only("gitlab.com/acme"))
			old, err := e.Store.GetConnection(context.Background(), "bot")
			next := old
			next.Default = false
			must(t, err, e.Store.UpdateConnection(context.Background(), old, next))
		}, cp.RepoUse{TeamID: "web", New: true, Unattended: true}, cp.AccountAmbiguous},
		"gatilho novo, contas de time desligadas": {func(t *testing.T, e cptest.Env) {
			addPersonal(t, e, "minha", cp.AllRepos)
			setOrgPolicy(t, e, cp.TeamPolicy{})
		}, cp.RepoUse{TeamID: "web", New: true, Unattended: true}, "minha"},
		"dois robôs iguais: a pessoa escolhe": {func(t *testing.T, e cptest.Env) { addRobot(t, e, "bot-2", "web", only("gitlab.com/acme")) }, cp.RepoUse{TeamID: "web", New: true}, "bot"},
		"fora da lista: segue sem conta":      {nil, cp.RepoUse{TeamID: "web", New: true, RepoURL: "https://gitlab.com/outro/x"}, cp.AccountNone},
		"fora da lista, com o robô escolhido": {nil, cp.RepoUse{TeamID: "web", ConnectionID: "bot", RepoURL: "https://gitlab.com/outro/x"}, cp.RepoLevelTeamConnection},
		"desligado: segue sem conta":          {policy(cp.TeamPolicy{}), cp.RepoUse{TeamID: "web", New: true}, cp.AccountNone},
		"desligado, com o robô já gravado":    {policy(cp.TeamPolicy{}), cp.RepoUse{TeamID: "web", ConnectionID: "bot"}, cp.RepoLevelTeamAccounts},
		"a lista do time também vale": {func(t *testing.T, e cptest.Env) {
			must(t, cptest.SetTeamRepos(context.Background(), e.Store, "web", only("gitlab.com/outro")))
		}, cp.RepoUse{TeamID: "web", ConnectionID: "bot"}, cp.RepoLevelTeam},
		"\"todos\" sem permissão não libera nada": {func(t *testing.T, e cptest.Env) { addRobot(t, e, "aberto", "web", cp.AllRepos) }, cp.RepoUse{TeamID: "web", ConnectionID: "aberto"}, cp.RepoLevelTeamConnection},
		"\"todos\" com permissão": {func(t *testing.T, e cptest.Env) {
			addRobot(t, e, "aberto", "web", cp.AllRepos)
			setOrgPolicy(t, e, cp.TeamPolicy{TeamAccounts: true, TeamAccountsAnyRepo: true})
		}, cp.RepoUse{TeamID: "web", ConnectionID: "aberto"}, "aberto"},
	} {
		t.Run(name, func(t *testing.T) {
			e, _, accounts := robotEnv(t)
			if c.before != nil {
				c.before(t, e)
			}
			c.use.OwnerID = e.Ana.ID
			if c.use.RepoURL == "" {
				c.use.RepoURL = teamRepo
			}
			if got := outcome(accounts.Connection(context.Background(), c.use)); got != c.want {
				t.Errorf("%s, esperado %s", got, c.want)
			}
		})
	}
}

// A mesma sandbox, ligada o tempo todo, perde o robô no próximo uso.
func TestCorteDoRobo(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		cut  func(e cptest.Env) error
		want string
	}{
		"saiu do time":         {func(e cptest.Env) error { return e.Store.RemoveMember(ctx, "web", e.Ana.ID) }, cp.AccountGone},
		"time apagado":         {func(e cptest.Env) error { return e.Store.DeleteTeam(ctx, "web") }, cp.AccountGone},
		"conta apagada":        {func(e cptest.Env) error { return e.Store.DeleteConnection(ctx, "bot") }, cp.AccountGone},
		"virou auditora":       {func(e cptest.Env) error { return e.Store.SetUserAccess(ctx, e.Ana.ID, cp.RoleAuditor, false) }, cp.AccountGone},
		"bloqueada":            {func(e cptest.Env) error { return e.Store.SetUserAccess(ctx, e.Ana.ID, cp.RoleDev, true) }, cp.AccountGone},
		"organização desligou": {func(e cptest.Env) error { return e.Store.SetOrganization(ctx, cp.Organization{Name: "Acme"}) }, cp.RepoLevelTeamAccounts},
		"time desligou": {func(e cptest.Env) error {
			return e.Store.UpdateTeam(ctx, cp.Team{ID: "web", Name: "web", Policy: cp.TeamPolicy{NoTeamAccounts: true}})
		}, cp.RepoLevelTeamAccounts},
		"saiu da lista do robô": {func(e cptest.Env) error {
			old, err := e.Store.GetConnection(ctx, "bot")
			next := old
			next.Repositories = only("gitlab.com/outro")
			return errors.Join(err, e.Store.UpdateConnection(ctx, old, next))
		}, cp.RepoLevelTeamConnection},
	} {
		t.Run(name, func(t *testing.T) {
			e, _, accounts := robotEnv(t)
			sb, err := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude", RepoURL: teamRepo, TeamID: "web"})
			if err != nil || sb.ConnectionID != "bot" {
				t.Fatalf("a sandbox deveria nascer com o robô: %+v %v", sb, err)
			}
			e.Svc.Wait()
			use := func() string {
				now, err := e.Store.GetSandbox(ctx, sb.ID)
				must(t, err)
				got, err := accounts.SandboxAccount(ctx, now)
				if err != nil && got.Token != "" {
					t.Error("a recusa trouxe o token")
				}
				return outcome(got.Connection, err)
			}
			if got := use(); got != "bot" {
				t.Fatalf("antes: %s", got)
			}
			must(t, c.cut(e))
			if got := use(); got != c.want {
				t.Errorf("depois: %s, esperado %s", got, c.want)
			}
		})
	}
}

// Voltar ao time não religa sozinho: a sandbox ficou pessoal ao sair.
func TestVoltarAoTimeNaoReligaORobo(t *testing.T) {
	ctx := context.Background()
	e, _, accounts := robotEnv(t)
	sb, err := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude", RepoURL: teamRepo, TeamID: "web"})
	must(t, err)
	e.Svc.Wait()
	must(t, e.Store.RemoveMember(ctx, "web", e.Ana.ID), e.Store.AddMember(ctx, "web", e.Ana.ID, cp.TeamMember))
	now, err := e.Store.GetSandbox(ctx, sb.ID)
	must(t, err)
	if got := outcome(accounts.SandboxConnection(ctx, now)); got != cp.AccountGone {
		t.Errorf("%s", got)
	}
}

// Cadastrar um robô não muda a conta de nada que já existia.
func TestCadastrarORoboNaoMudaOQueExiste(t *testing.T) {
	ctx := context.Background()
	e, _, accounts := robotEnv(t)
	must(t, e.Store.DeleteConnection(ctx, "bot"),
		e.Store.CreateSandbox(ctx, cp.Sandbox{ID: "sbx-1", OwnerID: e.Ana.ID, TeamID: "web", Blueprint: "linux-claude", RepoURL: teamRepo, State: cp.StateRunning}, cp.Quota{}),
		e.Store.CreateTrigger(ctx, cp.Trigger{ID: "trg-1", Provider: cp.ProviderGitLab, OwnerID: e.Ana.ID, TeamID: "web", RepoURL: teamRepo}))
	addRobot(t, e, "bot", "web", only("gitlab.com/acme"))
	sb, err1 := e.Store.GetSandbox(ctx, "sbx-1")
	tr, err2 := e.Store.GetTrigger(ctx, "trg-1")
	must(t, err1, err2)
	if got := outcome(accounts.SandboxConnection(ctx, sb)); got != cp.AccountNone {
		t.Errorf("sandbox: %s", got)
	}
	if got := outcome(accounts.TriggerConnection(ctx, tr)); got != cp.AccountNone {
		t.Errorf("gatilho: %s", got)
	}
}

// Na dúvida, recusa: uma leitura que falha não vira "sem conta" nem "liberado".
func TestFalhaAoLerOTimeNaoLiberaORobo(t *testing.T) {
	ctx := context.Background()
	e, db, accounts := robotEnv(t)
	for _, op := range []string{"GetUser", "TeamConnections"} {
		db.Fail(op)
		for _, use := range []cp.RepoUse{{ConnectionID: "bot"}, {New: true}} {
			use.OwnerID, use.TeamID, use.RepoURL = e.Ana.ID, "web", teamRepo
			if _, err := accounts.Connection(ctx, use); !errors.Is(err, storetest.ErrInjected) {
				t.Errorf("%s: %v", op, err)
			}
			if _, _, _, err := accounts.Candidates(ctx, use); !errors.Is(err, storetest.ErrInjected) {
				t.Errorf("%s, candidatas: %v", op, err)
			}
		}
		db.Fail()
	}
	db.Fail("ListConnections")
	if _, _, _, err := accounts.Candidates(ctx, cp.RepoUse{OwnerID: e.Ana.ID, RepoURL: teamRepo}); !errors.Is(err, storetest.ErrInjected) {
		t.Errorf("candidatas: %v", err)
	}
	db.Fail("OrganizationRepos")
	if _, err := accounts.TeamRefusals(ctx, cp.Connection{TeamID: "web"}, []cp.RepoUse{{RepoURL: teamRepo}}); !errors.Is(err, storetest.ErrInjected) {
		t.Errorf("recusas: %v", err)
	}
	db.Fail()
	if got := outcome(accounts.Connection(ctx, cp.RepoUse{OwnerID: "ninguém", TeamID: "web", RepoURL: teamRepo, New: true})); got != cp.AccountNone {
		t.Errorf("pessoa que não existe: %s", got)
	}
}

// O time só restringe, e sem escolha da organização tudo fica fechado.
func TestRegrasDasContasDeTime(t *testing.T) {
	for _, c := range []struct {
		org, team cp.TeamPolicy
		want      cp.TeamAccountRules
	}{
		{want: cp.TeamAccountRules{}},
		{org: cp.TeamPolicy{TeamAccountsAnyRepo: true}, want: cp.TeamAccountRules{}},
		{team: cp.TeamPolicy{TeamAccounts: true, TeamAccountsAnyRepo: true}, want: cp.TeamAccountRules{}},
		{org: teamAccountsOn, team: cp.TeamPolicy{TeamAccountsAnyRepo: true}, want: cp.TeamAccountRules{Enabled: true}},
		{org: cp.TeamPolicy{TeamAccounts: true, TeamAccountsAnyRepo: true}, want: cp.TeamAccountRules{Enabled: true, AnyRepo: true}},
		{org: cp.TeamPolicy{TeamAccounts: true, TeamAccountsAnyRepo: true}, team: cp.TeamPolicy{NoTeamAccounts: true}, want: cp.TeamAccountRules{}},
	} {
		if got := cp.EffectiveRules(c.org, &c.team).TeamAccounts.Rules(); got != c.want {
			t.Errorf("%+v com %+v: %+v", c.org, c.team, got)
		}
	}
	err := &cp.RepoDeniedError{Level: cp.RepoLevelTeamConnection, Repo: "gitlab.com/acme/api"}
	if !strings.Contains(err.Error(), "quem cuida do time") {
		t.Error(err)
	}
	if err := cp.TokenMissing(cp.Connection{TeamID: "web", BaseURL: "https://gitlab.com"}); !strings.Contains(err.Error(), "quem cuida do time") {
		t.Error(err)
	}
}

// A cópia do clone lida pelo robô só serve a quem ainda o usa.
func TestCopiaDoCloneNaoSobreviveASaidaDoTime(t *testing.T) {
	ctx := context.Background()
	e, db, _ := robotEnv(t)
	e.Prov.Instant = true
	e.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}, MaxPerUser: 20, LivePoll: time.Millisecond}, db, e.Prov, cptest.LiveAll{Store: e.Store}, cptest.Secrets{GitLab: &cptest.Credential{BaseURL: "https://gitlab.com", Token: "tok"}})
	create := func(team string) string {
		t.Helper()
		sb, err := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude", RepoURL: teamRepo, TeamID: team})
		must(t, err)
		cptest.WaitState(t, e, sb.ID, cp.StateRunning)
		return e.Prov.Specs[len(e.Prov.Specs)-1].TemplateVolume
	}
	if create("web") != "" {
		t.Fatal("a primeira não tem de onde copiar")
	}
	all := bases(t, e)
	if len(all) != 1 || all[0].TeamConnectionID != "bot" {
		t.Fatalf("cópia: %+v", all)
	}
	if create("web") != all[0].Volume {
		t.Error("a do mesmo robô deveria partir da cópia")
	}
	if got := create(""); got == all[0].Volume {
		t.Error("uma sandbox pessoal partiu do que só o robô leu")
	}
	must(t, e.Store.RemoveMember(ctx, "web", e.Ana.ID))
	if got := create(""); got == all[0].Volume {
		t.Error("fora do time, partiu do que só o robô leu")
	}

	// Na limpeza, sai a cópia de quem não usa mais o robô; na dúvida, fica.
	robotBase := all[0]
	robotBase.UsedAt = time.Now().Add(-2 * time.Hour)
	has := func() bool {
		for _, b := range bases(t, e) {
			if b.Volume == robotBase.Volume {
				return true
			}
		}
		return false
	}
	must(t, e.Store.DeleteRepoBase(ctx, robotBase.Volume), e.Store.SaveRepoBase(ctx, robotBase))
	db.Fail("GetConnection")
	must(t, e.Svc.PruneRepoBases(ctx))
	if !has() {
		t.Error("com o banco fora, a cópia deveria ficar")
	}
	db.Fail()
	must(t, e.Svc.PruneRepoBases(ctx))
	if has() {
		t.Error("a cópia de quem saiu do time deveria sair")
	}
	must(t, e.Store.SaveRepoBase(ctx, robotBase), e.Store.DeleteConnection(ctx, "bot"), e.Svc.PruneRepoBases(ctx))
	if has() {
		t.Error("a cópia da conta apagada deveria sair")
	}
}

// Com o robô, os commits levam as linhas do agente mesmo com a opção desligada.
func TestCommitsComAContaDoTimeSaemMarcados(t *testing.T) {
	ctx := context.Background()
	e, db, _ := robotEnv(t)
	setOrgPolicy(t, e, cp.TeamPolicy{TeamAccounts: true, Authorship: cp.Authorship{Commit: new(false)}})
	addPersonal(t, e, "minha", cp.AllRepos)
	relay := &cptest.Sessions{}
	marked := func(account string) bool {
		t.Helper()
		sb := cp.Sandbox{ID: "sbx-x", OwnerID: e.Ana.ID, Blueprint: "linux-claude", TeamID: "web", ConnectionID: account}
		launch, err := e.Svc.AgentCommand(ctx, sb)
		must(t, err)
		_, err = e.Svc.OpenSession(ctx, relay, sb, cp.SessionRequest{Name: "s", Launch: launch})
		must(t, err)
		return len(relay.Trailers[len(relay.Trailers)-1]) > 0
	}
	for account, want := range map[string]bool{"bot": true, "minha": false, "": false, "apagada": false} {
		if got := marked(account); got != want {
			t.Errorf("%q: %t", account, got)
		}
	}
	db.Fail("GetConnection")
	if !marked("minha") {
		t.Error("sem saber de quem é a conta, marca")
	}
}

// A sandbox que uma tarefa abriu usa o robô, e o conteúdo passa a ser do time.
func TestSandboxDeTarefaUsaAContaDoTime(t *testing.T) {
	ctx := context.Background()
	e, _, accounts := robotEnv(t)
	addPersonal(t, e, "minha", cp.AllRepos)
	sb := cp.Sandbox{ID: "sbx-tarefa", OwnerID: e.Ana.ID, TeamID: "web", RepoURL: teamRepo, ConnectionID: "minha", State: cp.StateRunning, OriginTask: "tsk-1"}
	must(t, e.Store.CreateSandbox(ctx, sb, cp.Quota{}))
	must(t, e.Svc.SetSandboxConnection(ctx, e.Ana, sb.ID, "bot"))
	sb, _ = e.Store.GetSandbox(ctx, sb.ID)
	if c, err := accounts.SandboxConnection(ctx, sb); err != nil || c.ID != "bot" || sb.AccountTeam != "web" {
		t.Errorf("usar: %+v %v (%+v)", c, err, sb)
	}
}

// O que o robô leu é do time: vira blueprint só dele e só serve a quem é dele
// agora, por qualquer caminho e mesmo depois que a sandbox troca de conta.
func TestOQueORoboLeuNaoSaiDoTimePorBlueprint(t *testing.T) {
	ctx := context.Background()
	for how, prepare := range map[string]func(t *testing.T, e cptest.Env) string{
		"nasceu com o robô": func(t *testing.T, e cptest.Env) string { return newInTeam(t, e, "") },
		"trocou para a pessoal": func(t *testing.T, e cptest.Env) string {
			id := newInTeam(t, e, "")
			addPersonal(t, e, "minha", cp.AllRepos)
			must(t, e.Svc.SetSandboxConnection(ctx, e.Ana, id, "minha"))
			return id
		},
		"passou pelo robô": func(t *testing.T, e cptest.Env) string {
			addPersonal(t, e, "minha", cp.AllRepos)
			id := newInTeam(t, e, "minha")
			must(t, e.Svc.SetSandboxConnection(ctx, e.Ana, id, "bot"), e.Svc.SetSandboxConnection(ctx, e.Ana, id, "minha"))
			return id
		},
		"trocou de blueprint": func(t *testing.T, e cptest.Env) string {
			withBigger(t, e)
			moved, err := e.Svc.MoveSandbox(ctx, e.Ana, newInTeam(t, e, ""), "maior", true, nil)
			must(t, err)
			e.Svc.Wait()
			return moved.ID
		},
	} {
		t.Run(how, func(t *testing.T) {
			e, _, _ := robotEnv(t)
			id := prepare(t, e)
			if _, err := e.Blueprints.Save(ctx, e.Ana, id, blueprints.SaveRequest{Name: "Outro", TeamID: "dados"}); !errors.Is(err, cp.ErrInvalidInput) {
				t.Errorf("em outro time: %v", err)
			}
			saved, err := e.Blueprints.Save(ctx, e.Ana, id, blueprints.SaveRequest{Name: "Salvo"})
			must(t, err)
			if saved.TeamID != "web" || saved.AccountTeam != "web" || !saved.Private {
				t.Errorf("sem escolher o time, fica nele: %+v", saved)
			}
			twin, err := e.Blueprints.Duplicate(ctx, e.Ana, saved.ID)
			must(t, err)
			if twin.TeamID != "web" || twin.AccountTeam != "web" {
				t.Errorf("a cópia da cópia: %+v", twin)
			}
			byAgent, err := e.Blueprints.AgentCreate(ctx, id, blueprints.SaveRequest{Name: "Do agente"})
			must(t, err)
			next, err := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: saved.ID})
			must(t, err)
			if next.AccountTeam != "web" {
				t.Errorf("a sandbox nova leva a marca: %+v", next)
			}
			e.Svc.Wait()

			must(t, e.Store.RemoveMember(ctx, "web", e.Ana.ID))
			e.Ana, _ = e.Store.GetUser(ctx, e.Ana.ID)
			for _, b := range []cp.Blueprint{saved, twin, byAgent} {
				if _, err := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: b.ID}); !errors.Is(err, cp.ErrInvalidInput) {
					t.Errorf("%s, fora do time: %v", b.Name, err)
				}
				if _, err := e.Blueprints.Duplicate(ctx, e.Ana, b.ID); !errors.Is(err, cp.ErrNotFound) {
					t.Errorf("duplicar %s, fora do time: %v", b.Name, err)
				}
			}
			// O que o agente escolheu para o repositório deixa de valer no automático.
			auto, err := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: cp.AutoBlueprint, RepoURL: teamRepo})
			must(t, err)
			if auto.Blueprint == byAgent.ID || auto.AccountTeam != "" {
				t.Errorf("automático: %+v", auto)
			}
			e.Svc.Wait()
			for _, sandbox := range []string{id, next.ID} {
				if _, err := e.Blueprints.Save(ctx, e.Ana, sandbox, blueprints.SaveRequest{Name: "Levado"}); !errors.Is(err, cp.ErrInvalidInput) || !strings.Contains(err.Error(), "conta de código de um time") {
					t.Errorf("salvar fora do time: %v", err)
				}
				if _, err := e.Blueprints.AgentCreate(ctx, sandbox, blueprints.SaveRequest{Name: "Levado"}); err == nil {
					t.Error("o agente levou o conteúdo para fora do time")
				}
			}
			// O time continua com os dele, e quem volta também.
			if _, err := e.Blueprints.UserBlueprint(ctx, e.Bia, saved.ID); err != nil {
				t.Errorf("o time perdeu o blueprint: %v", err)
			}
			must(t, e.Store.AddMember(ctx, "web", e.Ana.ID, cp.TeamMember))
			e.Ana, _ = e.Store.GetUser(ctx, e.Ana.ID)
			reader := e.Ana
			reader.Token = &cp.TokenUse{ID: "tok", Scopes: []cp.Scope{cp.BlueprintsRead}}
			if _, err := e.Blueprints.UserBlueprint(ctx, reader, byAgent.ID); err != nil {
				t.Errorf("de volta ao time, com token de leitura: %v", err)
			}
		})
	}
}

func newInTeam(t *testing.T, e cptest.Env, account string) string {
	t.Helper()
	sb, err := e.Svc.CreateSandbox(context.Background(), e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude", RepoURL: teamRepo, TeamID: "web", ConnectionID: account})
	must(t, err)
	cptest.WaitState(t, e, sb.ID, cp.StateRunning)
	return sb.ID
}

// Se a conta muda enquanto o workspace é copiado, a cópia não vale: ela sairia
// sem a marca do time.
func TestTrocaDeContaDuranteACopia(t *testing.T) {
	ctx := context.Background()
	env := func(t *testing.T) (cptest.Env, *hookProvider) {
		t.Helper()
		e, db, _ := robotEnv(t)
		e.Prov.Instant = true
		prov := &hookProvider{Provider: e.Prov}
		secrets := cptest.Secrets{GitLab: &cptest.Credential{BaseURL: "https://gitlab.com", Token: "tok"}}
		e.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}, MaxPerUser: 20, LivePoll: time.Millisecond}, db, prov, cptest.LiveAll{Store: e.Store}, secrets)
		addPersonal(t, e, "minha", cp.AllRepos)
		return e, prov
	}
	create := func(t *testing.T, e cptest.Env) cp.Sandbox {
		t.Helper()
		sb, err := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude", RepoURL: teamRepo, TeamID: "web", ConnectionID: "minha"})
		must(t, err)
		return sb
	}
	swap := func(e cptest.Env) func() {
		return func() {
			all, _ := e.Store.ListSandboxes(ctx, cp.Everything)
			for _, sb := range all {
				_ = e.Store.SetSandboxConnection(ctx, sb.ID, "minha", "bot")
			}
		}
	}

	t.Run("durante a criação", func(t *testing.T) {
		e, prov := env(t)
		var refused error
		prov.create = func() {
			all, _ := e.Store.ListSandboxes(ctx, cp.Everything)
			refused = e.Svc.SetSandboxConnection(ctx, e.Ana, all[0].ID, "bot")
			swap(e)() // mesmo que passasse
		}
		copied := false
		prov.snapshot = func() { copied = true }
		create(t, e)
		e.Svc.Wait()
		if copied {
			t.Error("não deveria nem começar a copiar")
		}
		if !errors.Is(refused, cp.ErrConflict) {
			t.Errorf("a troca deveria esperar: %v", refused)
		}
		if got := bases(t, e); len(got) != 0 {
			t.Errorf("guardou como pessoal o que o robô leu: %+v", got)
		}
	})
	t.Run("durante a cópia do clone", func(t *testing.T) {
		e, prov := env(t)
		prov.snapshot = swap(e)
		create(t, e)
		e.Svc.Wait()
		if got := bases(t, e); len(got) != 0 {
			t.Errorf("guardou como pessoal o que o robô leu: %+v", got)
		}
	})
	t.Run("ao salvar o blueprint", func(t *testing.T) {
		e, prov := env(t)
		sb := create(t, e)
		e.Svc.Wait()
		prov.snapshot = swap(e)
		if _, err := e.Blueprints.Save(ctx, e.Ana, sb.ID, blueprints.SaveRequest{Name: "x"}); !errors.Is(err, cp.ErrConflict) {
			t.Errorf("%v", err)
		}
		if got, _ := e.Store.ListBlueprints(ctx); len(got) != 0 {
			t.Errorf("salvou sem a marca: %+v", got)
		}
	})
	t.Run("ao trocar de blueprint", func(t *testing.T) {
		e, prov := env(t)
		withBigger(t, e)
		sb := create(t, e)
		e.Svc.Wait()
		prov.stop = swap(e)
		var moved error
		_, err := e.Svc.MoveSandbox(ctx, e.Ana, sb.ID, "maior", true, func(_ context.Context, _ cp.Sandbox, err error) { moved = err })
		must(t, err)
		e.Svc.Wait()
		if !errors.Is(moved, cp.ErrConflict) {
			t.Errorf("%v", moved)
		}
	})
}

// hookProvider faz algo acontecer no meio de uma operação.
type hookProvider struct {
	provider.Provider
	create, snapshot, stop func()
}

func run(f func()) {
	if f != nil {
		f()
	}
}

func (p *hookProvider) Create(ctx context.Context, spec provider.Spec) (string, error) {
	run(p.create)
	return p.Provider.Create(ctx, spec)
}

func (p *hookProvider) SnapshotVolume(ctx context.Context, image, from, to string) error {
	run(p.snapshot)
	return p.Provider.SnapshotVolume(ctx, image, from, to)
}

func (p *hookProvider) Stop(ctx context.Context, ref string) error {
	run(p.stop)
	return p.Provider.Stop(ctx, ref)
}

// A que falhou antes de existir nasceria agora com a cópia do time.
func TestRetomarNaoCriaDoBlueprintDoTimeForaDele(t *testing.T) {
	ctx := context.Background()
	e, _, _ := robotEnv(t)
	bp, err := e.Blueprints.Save(ctx, e.Ana, newInTeam(t, e, ""), blueprints.SaveRequest{Name: "Salvo"})
	must(t, err)
	sb := cp.Sandbox{ID: "sbx-falhou", OwnerID: e.Ana.ID, Blueprint: bp.ID, State: cp.StateFailed}
	must(t, e.Store.CreateSandbox(ctx, sb, cp.Quota{}), e.Store.RemoveMember(ctx, "web", e.Ana.ID))
	created := len(e.Prov.Specs)
	_, _ = e.Svc.Resume(ctx, e.Ana, sb.ID)
	e.Svc.Wait()
	if got, _ := e.Store.GetSandbox(ctx, sb.ID); len(e.Prov.Specs) != created || got.State != cp.StateFailed || !strings.Contains(got.LastError, "não está mais disponível") {
		t.Errorf("%+v", got)
	}
}

// Um token de API não alcança a conta do time ao criar uma sandbox: sem conta
// pessoal, vale o mesmo que sem conta nenhuma.
func TestSandboxPorTokenNaoUsaAContaDoTime(t *testing.T) {
	ctx := context.Background()
	e, _, accounts := robotEnv(t)
	script := e.Ana
	script.Token = &cp.TokenUse{ID: "tok", Scopes: cp.Scopes}
	req := cp.CreateSandboxRequest{Blueprint: "linux-claude", RepoURL: teamRepo, TeamID: "web"}
	sb, err := e.Svc.CreateSandbox(ctx, script, req)
	must(t, err)
	if sb.ConnectionID != "" || sb.AccountTeam != "" {
		t.Errorf("sem conta pessoal: %+v", sb)
	}
	// Um repositório que exige conta diz o que fazer, e o robô não entra depois.
	if _, err := accounts.SandboxAccount(ctx, sb); missing(err) != cp.AccountNone || !strings.Contains(err.Error(), "conecte sua conta do GitLab") {
		t.Errorf("git: %v", err)
	}
	req.ConnectionID = "bot"
	if _, err := e.Svc.CreateSandbox(ctx, script, req); missing(err) != cp.AccountGone || !strings.Contains(err.Error(), "um token de API não usa as contas do time") {
		t.Errorf("robô escolhido: %v", err)
	}
	addPersonal(t, e, "minha", cp.AllRepos)
	for _, id := range []string{"", "minha"} {
		req.ConnectionID = id
		if sb, err := e.Svc.CreateSandbox(ctx, script, req); err != nil || sb.ConnectionID != "minha" {
			t.Errorf("com a pessoal (%q): %q %v", id, sb.ConnectionID, err)
		}
	}
	// Pelo navegador, nada muda.
	req.ConnectionID = "bot"
	if sb, err := e.Svc.CreateSandbox(ctx, e.Ana, req); err != nil || sb.ConnectionID != "bot" {
		t.Errorf("pelo navegador: %q %v", sb.ConnectionID, err)
	}
	e.Svc.Wait()
}

// Package storetest é a bateria de testes de contrato de controlplane.Store.
// Toda implementação (memória, Postgres) deve passar por ela.
package storetest

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/imagesign"
)

// Run executa o contrato; newStore deve devolver um Store vazio a cada chamada.
func Run(t *testing.T, newStore func(t *testing.T) cp.Store) {
	t.Run("usuarios", func(t *testing.T) { testUsers(t, newStore(t)) })
	t.Run("times", func(t *testing.T) { testTeams(t, newStore(t)) })
	t.Run("formas de login", func(t *testing.T) { testLogins(t, newStore(t)) })
	t.Run("grupos do login", func(t *testing.T) { testLoginGroups(t, newStore(t)) })
	t.Run("último administrador que entra", func(t *testing.T) { testLastAdminWhoEnters(t, newStore(t)) })
	t.Run("segundo fator", func(t *testing.T) { testSecondFactor(t, newStore(t)) })
	t.Run("scim", func(t *testing.T) { testDirectory(t, newStore(t)) })
	t.Run("pessoas do scim", func(t *testing.T) { testDirectoryUsers(t, newStore(t)) })
	t.Run("login de quem veio pelo scim", func(t *testing.T) { testMeetDirectory(t, newStore(t)) })
	t.Run("freio do scim", func(t *testing.T) { testDirectoryBrake(t, newStore(t)) })
	t.Run("freio do scim no login", func(t *testing.T) { testDirectoryBrakeLogin(t, newStore(t)) })
	t.Run("grupos do scim", func(t *testing.T) { testDirectoryGroups(t, newStore(t)) })
	t.Run("grupos do scim parados", func(t *testing.T) { testGroupsStop(t, newStore(t)) })
	t.Run("freio dos grupos do scim", func(t *testing.T) { testLeavesBrake(t, newStore(t)) })
	t.Run("administrador pelo grupo do scim", func(t *testing.T) { testGroupAdmin(t, newStore(t)) })
	t.Run("grupos recebidos", func(t *testing.T) { testReceivedGroups(t, newStore(t)) })
	t.Run("quem pede atenção no scim", func(t *testing.T) { testReviewDirectory(t, newStore(t)) })
	t.Run("grupos do scim ao mesmo tempo", func(t *testing.T) { testGroupsAtOnce(t, newStore(t)) })
	t.Run("scim e administração ao mesmo tempo", func(t *testing.T) { testDirectoryAtOnce(t, newStore(t)) })
	t.Run("limpeza do scim", func(t *testing.T) { testSweepDirectory(t, newStore(t)) })
	t.Run("sessoes web", func(t *testing.T) { testWebLogins(t, newStore(t)) })
	t.Run("tokens de api", func(t *testing.T) { testAPITokens(t, newStore(t)) })
	t.Run("sandboxes", func(t *testing.T) { testSandboxes(t, newStore(t)) })
	t.Run("convites das sessões", func(t *testing.T) { testShares(t, newStore(t)) })
	t.Run("condução das sessões", func(t *testing.T) { testDrives(t, newStore(t)) })
	t.Run("sugestões nas sessões", func(t *testing.T) { testSuggestions(t, newStore(t)) })
	t.Run("trabalhos passados adiante", func(t *testing.T) { testHandoffs(t, newStore(t)) })
	t.Run("prints", func(t *testing.T) { testPrints(t, newStore(t)) })
	t.Run("gravações", func(t *testing.T) { testRecordings(t, newStore(t)) })
	t.Run("prints publicados", func(t *testing.T) { testPrintPosts(t, newStore(t)) })
	t.Run("blueprints", func(t *testing.T) { testBlueprints(t, newStore(t)) })
	t.Run("versoes", func(t *testing.T) { testVersions(t, newStore(t)) })
	t.Run("situacao das versoes", func(t *testing.T) { testVersionStatus(t, newStore(t)) })
	t.Run("manutencao dos blueprints", func(t *testing.T) { testUpkeep(t, newStore(t)) })
	t.Run("rodadas da manutencao", func(t *testing.T) { testRuns(t, newStore(t)) })
	t.Run("workspace salvo de um blueprint", func(t *testing.T) { testSavedWorkspace(t, newStore(t)) })
	t.Run("verificacoes das imagens", func(t *testing.T) { testImageScans(t, newStore(t)) })
	t.Run("excecoes das imagens", func(t *testing.T) { testImageExceptions(t, newStore(t)) })
	t.Run("limpeza das imagens", func(t *testing.T) { testImageCleanup(t, newStore(t)) })
	t.Run("rede por blueprint", func(t *testing.T) { testNetworkLists(t, newStore(t)) })
	t.Run("propostas", func(t *testing.T) { testProposals(t, newStore(t)) })
	t.Run("temas", func(t *testing.T) { testThemes(t, newStore(t)) })
	t.Run("auditoria", func(t *testing.T) { testAudit(t, newStore(t)) })
	t.Run("auditoria para fora", func(t *testing.T) { testAuditEvents(t, newStore(t)) })
	t.Run("prazos dos registros", func(t *testing.T) { testRetention(t, newStore(t)) })
	t.Run("memoria", func(t *testing.T) { testMemories(t, newStore(t)) })
	t.Run("perfis", func(t *testing.T) { testProfiles(t, newStore(t)) })
	t.Run("automacao", func(t *testing.T) { testAutomation(t, newStore(t)) })
	t.Run("revisões de código", func(t *testing.T) { testReviews(t, newStore(t)) })
	t.Run("correção do CI", func(t *testing.T) { testFixes(t, newStore(t)) })
	t.Run("tarefas divididas", func(t *testing.T) { testSplits(t, newStore(t)) })
	t.Run("fluxo pelo quadro", func(t *testing.T) { testFlow(t, newStore(t)) })
	t.Run("contas de código", func(t *testing.T) { testConnections(t, newStore(t)) })
	t.Run("aplicações dos servidores de código", func(t *testing.T) { testCodeApps(t, newStore(t)) })
	t.Run("contas de código dos times", func(t *testing.T) { testTeamConnections(t, newStore(t)) })
	t.Run("conversa pelo chat", func(t *testing.T) { testChat(t, newStore(t)) })
	t.Run("servidores MCP", func(t *testing.T) { testMCPServers(t, newStore(t)) })
	t.Run("conexões aos servidores MCP", func(t *testing.T) { testMCPLogins(t, newStore(t)) })
	t.Run("logins dos agentes", func(t *testing.T) { testAgentLogins(t, newStore(t)) })
	t.Run("variáveis das tarefas", func(t *testing.T) { testTaskVariables(t, newStore(t)) })
	t.Run("variáveis por escopo", func(t *testing.T) { testVariables(t, newStore(t)) })
	t.Run("conta dos recursos", func(t *testing.T) { testBoundConnections(t, newStore(t)) })
	t.Run("conta do time nos recursos", func(t *testing.T) { testFollowTeamAccount(t, newStore(t)) })
	t.Run("reservas", func(t *testing.T) { testWarmSandboxes(t, newStore(t)) })
	t.Run("credencial do agentd", func(t *testing.T) { testAgentCredential(t, newStore(t)) })
	t.Run("ciclo de vida", func(t *testing.T) { testLifecycle(t, newStore(t)) })
	t.Run("vagas simultâneas", func(t *testing.T) { testRunningTogether(t, newStore(t)) })
	t.Run("tudo o que liga, junto", func(t *testing.T) { testRunningMixed(t, newStore(t)) })
	t.Run("tarefas em espera", func(t *testing.T) { testWaitingTasks(t, newStore(t)) })
	t.Run("sair da fila", func(t *testing.T) { testLeavingQueue(t, newStore(t)) })
	t.Run("webhooks", func(t *testing.T) { testWebhooks(t, newStore(t)) })
	t.Run("eventos das sandboxes", func(t *testing.T) { testEvents(t, newStore(t)) })
	t.Run("eventos das tarefas", func(t *testing.T) { testTaskEvents(t, newStore(t)) })
	t.Run("fila de entregas", func(t *testing.T) { testDeliveries(t, newStore(t)) })
	t.Run("rodízio das entregas", func(t *testing.T) { testTurns(t, newStore(t)) })
	t.Run("time do que foi apagado", func(t *testing.T) { testLastTeams(t, newStore(t)) })
	t.Run("entregas ao mesmo tempo", func(t *testing.T) { testClaimRace(t, newStore(t)) })
}

func testLogins(t *testing.T, s cp.Store) {
	check := func(what string, ok bool) {
		t.Helper()
		if !ok {
			t.Errorf("%s", what)
		}
	}
	sso, _ := s.UpsertUser(ctx, cp.User{Subject: "kc|l1", Email: "l1@x.com", Name: "Zé", Role: cp.RoleAdmin})
	check("papel do provedor", sso.ExternalRole && sso.Role == cp.RoleAdmin)
	// Sem papel do provedor, vale o dado na plataforma.
	g, _ := s.UpsertUser(ctx, cp.User{Subject: "idp-1|g", Email: "g@x.com", Name: "Gil"})
	check("novo sem papel é dev", g.Role == cp.RoleDev && !g.ExternalRole)
	if err := s.SetUserAccess(ctx, g.ID, cp.RoleAdmin, false); err != nil {
		t.Fatal(err)
	}
	g, _ = s.UpsertUser(ctx, cp.User{Subject: "idp-1|g", Email: "g@x.com", Name: "Gil"})
	check("papel mantido no login seguinte", g.Role == cp.RoleAdmin)

	local := cp.User{Subject: "local|ana@x.com", Email: "ana@x.com", Name: "Ana", Role: cp.RoleDev}
	u, err := s.CreateLocalUser(ctx, local, "h1")
	check("conta própria", err == nil && u.MustChangePassword && !u.ExternalRole && u.IsLocal())
	_, err = s.CreateLocalUser(ctx, local, "h2")
	check("conta repetida", errors.Is(err, cp.ErrConflict))
	got, hash, err := s.LocalUser(ctx, u.Subject)
	check("senha da conta", err == nil && got.ID == u.ID && hash == "h1")
	_, _, err = s.LocalUser(ctx, "kc|l1")
	check("conta do SSO não tem senha", errors.Is(err, cp.ErrNotFound))

	session := func(token string) bool {
		_, err := s.FindWebLogin(ctx, token)
		return err == nil
	}
	_ = s.CreateWebLogin(ctx, "t-ana", cp.WebLogin{ID: "lgn-ana", UserID: u.ID})
	_ = s.CreateWebLogin(ctx, "t-ze", cp.WebLogin{ID: "lgn-ze", UserID: sso.ID})
	_, err = s.SetPassword(ctx, u.ID, "h3", false, false)
	check("troca de senha", err == nil)
	got, hash, _ = s.LocalUser(ctx, u.Subject)
	check("nova senha", hash == "h3" && !got.MustChangePassword)
	check("a troca encerra só as sessões da pessoa", !session("t-ana") && session("t-ze"))
	_, err = s.SetPassword(ctx, sso.ID, "h", false, true)
	check("SSO não ganha senha", errors.Is(err, cp.ErrNotFound))
	check("bloquear", s.SetUserAccess(ctx, sso.ID, cp.RoleAdmin, true) == nil && !session("t-ze"))
	check("acesso de quem não existe", errors.Is(s.SetUserAccess(ctx, "nao", cp.RoleDev, false), cp.ErrNotFound))
	people, err := s.ListUsers(ctx)
	check("pessoas por nome", err == nil && len(people) == 3 && people[0].Name == "Ana" && people[2].Disabled)

	on, err := s.LocalLogin(ctx)
	check("login próprio começa desligado", err == nil && !on)
	check("ligar", s.SetLocalLogin(ctx, true) == nil)
	on, _ = s.LocalLogin(ctx)
	check("ligado", on)

	p := cp.LoginProvider{ID: "idp-1", Name: "Google", Kind: cp.LoginGoogle, IssuerURL: "https://accounts.google.com", ClientID: "c", Allowed: []string{"x.com"}, Enabled: true}
	q := cp.LoginProvider{ID: "idp-2", Name: "Okta", Kind: cp.LoginOIDC, IssuerURL: "https://o", ClientID: "d", Allowed: []string{}, AdminRole: "adm", RequireACR: []string{"gold"}, RequireAMR: []string{"mfa", "hwk"}}
	check("provedores", s.PutLoginProvider(ctx, p) == nil && s.PutLoginProvider(ctx, q) == nil)
	p.Name = "Google da empresa"
	_ = s.PutLoginProvider(ctx, p)
	list, err := s.ListLoginProviders(ctx)
	check("lista de provedores", err == nil && fmt.Sprint(list) == fmt.Sprint([]cp.LoginProvider{p, q}) && list[0].RequireACR != nil && list[0].RequireAMR != nil)
	q.RequireACR, q.RequireAMR = nil, []string{"otp"}
	_ = s.PutLoginProvider(ctx, q)
	list, err = s.ListLoginProviders(ctx)
	check("trocar o que se exige do provedor", err == nil && len(list[1].RequireACR) == 0 && fmt.Sprint(list[1].RequireAMR) == "[otp]")
	check("apagar provedor", s.DeleteLoginProvider(ctx, "idp-1") == nil && errors.Is(s.DeleteLoginProvider(ctx, "idp-1"), cp.ErrNotFound))
}

func testMemories(t *testing.T, s cp.Store) {
	ana, _ := s.UpsertUser(ctx, cp.User{Subject: "kc|m1", Email: "m1@x.com", Name: "Ana", Role: cp.RoleDev})
	bia, _ := s.UpsertUser(ctx, cp.User{Subject: "kc|m2", Email: "m2@x.com", Name: "Bia", Role: cp.RoleDev})
	const nobody = "00000000-0000-0000-0000-999999999999"
	if on, err := s.MemoryEnabled(ctx, ana.ID); on || err != nil {
		t.Fatalf("a memória nasce desligada: %v %v", on, err)
	}
	if err := s.SetMemoryEnabled(ctx, ana.ID, true); err != nil {
		t.Fatal(err)
	}
	if on, _ := s.MemoryEnabled(ctx, ana.ID); !on {
		t.Fatal("deveria estar ligada")
	}
	if on, _ := s.MemoryEnabled(ctx, bia.ID); on {
		t.Fatal("ligar vale só para a pessoa")
	}
	if _, err := s.MemoryEnabled(ctx, nobody); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("usuário inexistente: %v", err)
	}
	if err := s.SetMemoryEnabled(ctx, nobody, true); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("ligar para ninguém: %v", err)
	}

	note := cp.Memory{ID: "mem-1", OwnerID: ana.ID, Repo: "h/a/b", Title: "Testes", Summary: "s", Content: "c", ByAgent: true, SandboxID: "sbx-1"}
	same := note
	same.ID, same.Title = "mem-2", "TESTES"
	if err := s.CreateMemory(ctx, note); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateMemory(ctx, same); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("título repetido: %v", err)
	}
	same.Repo = "" // outro escopo aceita o mesmo título
	if err := s.CreateMemory(ctx, same); err != nil {
		t.Fatal(err)
	}
	note.Content, note.ByAgent, note.Repo = "novo", false, "outro"
	if err := s.UpdateMemory(ctx, note); err != nil {
		t.Fatal(err)
	}
	list, err := s.ListMemories(ctx, cp.OwnedBy(ana.ID))
	if err != nil || len(list) != 2 || list[0].ID != "mem-2" || list[1].Content != "novo" || list[1].ByAgent ||
		list[1].Repo != "h/a/b" || list[1].SandboxID != "sbx-1" || list[1].UpdatedAt.Before(list[1].CreatedAt) {
		t.Fatalf("ListMemories: %+v %v", list, err)
	}
	if list, _ := s.ListMemories(ctx, cp.OwnedBy(bia.ID)); len(list) != 0 {
		t.Fatalf("notas de outra pessoa: %+v", list)
	}
	note.OwnerID = bia.ID
	if err := s.UpdateMemory(ctx, note); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("editar nota alheia: %v", err)
	}
	if err := s.DeleteMemory(ctx, bia.ID, "mem-1"); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("apagar nota alheia: %v", err)
	}
	if err := s.DeleteMemory(ctx, ana.ID, "mem-1"); err != nil {
		t.Fatal(err)
	}
}

// A sandbox guarda a tarefa que a abriu, também depois de o gatilho sair com ela.
func testTaskOrigin(t *testing.T, s cp.Store, owner string) {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	origin := func(id, want string) {
		t.Helper()
		if sb, err := s.GetSandbox(ctx, id); err != nil || sb.OriginTask != want {
			t.Fatalf("origem de %s: %q %v", id, sb.OriginTask, err)
		}
	}
	for _, sb := range []cp.Sandbox{{ID: "sbx-origem"}, {ID: "sbx-direta"}, {ID: "sbx-trocada", OriginTask: "tsk-origem"}} {
		sb.OwnerID, sb.Blueprint, sb.State = owner, "linux", cp.StateRunning
		must(s.CreateSandbox(ctx, sb, cp.Quota{}))
	}
	must(s.CreateTrigger(ctx, cp.Trigger{ID: "trg-origem", Provider: cp.ProviderGitLab, OwnerID: owner, RepoURL: "https://gitlab.com/a/b", Label: "origem", Blueprint: "linux"}))
	must(s.CreateTask(ctx, cp.Task{ID: "tsk-origem", TriggerID: "trg-origem", OwnerID: owner, Project: "a/b", IssueIID: 70, Branch: "agent/issue-70", State: cp.TaskStarting}))
	origin("sbx-origem", "")
	must(s.UpdateTask(ctx, "tsk-origem", "sbx-origem", "", cp.TaskStarting, ""))
	must(s.UpdateTask(ctx, "tsk-origem", "", "s", cp.TaskRunning, ""))
	must(s.CreateTask(ctx, cp.Task{ID: "tsk-direta", TriggerID: "trg-origem", OwnerID: owner, SandboxID: "sbx-direta", Project: "a/b", IssueIID: 71, Branch: "agent/issue-71", State: cp.TaskRunning}))
	must(s.DeleteTrigger(ctx, "trg-origem"))
	if _, err := s.FindTaskByIssue(ctx, "trg-origem", 70); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("a tarefa sai com o gatilho: %v", err)
	}
	for id, want := range map[string]string{"sbx-origem": "tsk-origem", "sbx-direta": "tsk-direta", "sbx-trocada": "tsk-origem"} {
		origin(id, want)
		must(s.DeleteSandbox(ctx, id))
	}
}

func testAutomation(t *testing.T, s cp.Store) {
	ana, _ := s.UpsertUser(ctx, cp.User{Subject: "kc|9", Email: "e@x.com", Name: "Eva", Role: cp.RoleDev})
	tr := cp.Trigger{ID: "trg-1", Provider: cp.ProviderGitHub, OwnerID: ana.ID, RepoURL: "https://gitlab.com/a/b", Label: "agent", Blueprint: "linux", PermissionMode: "bypassPermissions", SecretHash: "h"}
	if err := s.CreateTrigger(ctx, tr); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateTrigger(ctx, tr); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("gatilho repetido: %v", err)
	}
	got, err := s.GetTrigger(ctx, "trg-1")
	if err != nil || got.SecretHash != "h" || got.Provider != cp.ProviderGitHub || got.Label != "agent" {
		t.Fatalf("GetTrigger: %+v %v", got, err)
	}
	if list, _ := s.ListTriggers(ctx, cp.OwnedBy(ana.ID)); len(list) != 1 {
		t.Fatalf("ListTriggers: %+v", list)
	}

	task := cp.Task{ID: "tsk-1", TriggerID: "trg-1", OwnerID: ana.ID, Project: "a/b", IssueIID: 7, Title: "Bug", Branch: "agent/issue-7", State: cp.TaskStarting}
	if err := s.CreateTask(ctx, task); err != nil {
		t.Fatal(err)
	}
	task.ID = "tsk-2"
	if err := s.CreateTask(ctx, task); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("mesma issue duas vezes: %v", err)
	}
	if err := s.UpdateTask(ctx, "tsk-1", "sbx-9", "issue-7", cp.TaskRunning, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateTask(ctx, "tsk-1", "", "", cp.TaskFailed, "erro"); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateTask(ctx, "nao-existe", "", "", cp.TaskFailed, ""); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("update inexistente: %v", err)
	}
	byBranch, err := s.FindTaskByBranch(ctx, "trg-1", "agent/issue-7")
	if err != nil || byBranch.SandboxID != "sbx-9" || byBranch.Session != "issue-7" || byBranch.State != cp.TaskFailed {
		t.Fatalf("FindTaskByBranch: %+v %v", byBranch, err)
	}
	if _, err := s.FindTaskByIssue(ctx, "trg-1", 7); err != nil {
		t.Fatal(err)
	}
	if _, err := s.FindTaskByIssue(ctx, "trg-1", 8); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("issue sem tarefa: %v", err)
	}
	if list, _ := s.ListTasks(ctx, ana.ID); len(list) != 1 {
		t.Fatalf("ListTasks: %+v", list)
	}
	testDoneTasks(t, s, ana.ID)
	testTaskOrigin(t, s, ana.ID)
	testLimits(t, s)
	testAgentSettings(t, s)
	testCustomAgents(t, s)
	testNetwork(t, s)
	testSchedules(t, s, ana.ID)
	testPageTasks(t, s, ana.ID)
	testLinks(t, s, ana.ID)
	testSessionMarks(t, s, ana.ID)
	if err := s.SetTriggerUsers(ctx, "trg-1", []string{"bia", "caio"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetTrigger(ctx, "trg-1"); len(got.AllowedUsers) != 2 || got.AllowedUsers[1] != "caio" {
		t.Fatalf("SetTriggerUsers: %+v", got)
	}
	if err := s.SetTriggerUsers(ctx, "trg-404", nil); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("gatilho inexistente: %v", err)
	}
	if err := s.SetTriggerInstructions(ctx, cp.Trigger{ID: "trg-1"}, "Só analise.", nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetTrigger(ctx, "trg-1"); got.Instructions != "Só analise." {
		t.Fatalf("SetTriggerInstructions: %+v", got)
	}
	if err := s.SetTriggerInstructions(ctx, cp.Trigger{ID: "trg-404"}, "", nil); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("instruções de gatilho inexistente: %v", err)
	}
	if err := s.SetTriggerListen(ctx, "trg-1", cp.ListenMention, "@agente"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetTrigger(ctx, "trg-1"); got.Listen != cp.ListenMention || got.Mention != "@agente" {
		t.Fatalf("SetTriggerListen: %+v", got)
	}
	if err := s.SetTriggerListen(ctx, "trg-404", cp.ListenAll, ""); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("gatilho inexistente: %v", err)
	}
	if err := s.SetTriggerAgent(ctx, "trg-1", "opencode"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetTrigger(ctx, "trg-1"); got.Agent != "opencode" {
		t.Fatalf("SetTriggerAgent: %+v", got)
	}
	if err := s.SetTriggerWarm(ctx, "trg-1", 2); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetTrigger(ctx, "trg-1"); got.Warm != 2 {
		t.Fatalf("SetTriggerWarm: %+v", got)
	}
	if err := s.SetTriggerWarm(ctx, "trg-404", 1); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("reserva de gatilho inexistente: %v", err)
	}
	if err := s.SetTriggerAgent(ctx, "trg-404", ""); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("agente de gatilho inexistente: %v", err)
	}
	if err := s.SetTriggerEvent(ctx, "trg-1", "ignorado"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetTrigger(ctx, "trg-1"); got.LastEvent != "ignorado" || got.LastEventAt == nil {
		t.Fatalf("SetTriggerEvent: %+v", got)
	}
	if err := s.SetTriggerEvent(ctx, "trg-404", ""); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("evento de gatilho inexistente: %v", err)
	}
	tool := cp.Trigger{ID: "trg-2", Provider: "grafana", Name: "Alertas", OwnerID: ana.ID, Blueprint: "linux", PermissionMode: "auto"}
	if err := s.CreateTrigger(ctx, tool); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetTrigger(ctx, "trg-2"); got.Name != "Alertas" || got.RepoURL != "" || got.LastEventAt != nil {
		t.Fatalf("gatilho de ferramenta: %+v", got)
	}
	for _, id := range []string{"tsk-3", "tsk-4"} { // sem issue, as tarefas se repetem
		if err := s.CreateTask(ctx, cp.Task{ID: id, TriggerID: "trg-2", OwnerID: ana.ID, Project: "Alertas", EventKey: id, State: cp.TaskStarting}); err != nil {
			t.Fatal(err)
		}
	}
	if list, err := s.StartingTasks(ctx); err != nil || !slices.ContainsFunc(list, func(t cp.Task) bool { return t.ID == "tsk-3" }) {
		t.Fatalf("StartingTasks: %+v %v", list, err)
	}
	testTaskLimits(t, s, "tsk-3")
	since := time.Now().Add(-time.Hour)
	if list, _ := s.TriggerTasksSince(ctx, "trg-2", since); len(list) != 2 || list[0].EventKey == "" {
		t.Fatalf("TriggerTasksSince: %+v", list)
	}
	if list, _ := s.TriggerTasksSince(ctx, "trg-2", since.Add(2*time.Hour)); len(list) != 0 {
		t.Fatalf("tarefas do futuro: %+v", list)
	}
	if err := s.DeleteTrigger(ctx, "trg-1"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteTrigger(ctx, "trg-1"); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("apagar de novo: %v", err)
	}
}

var ctx = context.Background()

func testUsers(t *testing.T, s cp.Store) {
	u, err := s.UpsertUser(ctx, cp.User{Subject: "kc|1", Email: "a@x.com", Name: "Ana", Role: cp.RoleDev})
	if err != nil || u.ID == "" {
		t.Fatalf("UpsertUser: %+v %v", u, err)
	}
	again, err := s.UpsertUser(ctx, cp.User{Subject: "kc|1", Email: "ana@x.com", Name: "Ana B", Role: cp.RoleAdmin})
	if err != nil || again.ID != u.ID || again.Email != "ana@x.com" || again.Role != cp.RoleAdmin {
		t.Fatalf("upsert deveria atualizar o mesmo usuário: %+v %v", again, err)
	}
	got, err := s.GetUser(ctx, u.ID)
	if err != nil || got.Name != "Ana B" {
		t.Fatalf("GetUser: %+v %v", got, err)
	}
	if _, err := s.GetUser(ctx, "00000000-0000-0000-0000-999999999999"); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("usuário inexistente: %v", err)
	}
}

func testWebLogins(t *testing.T, s cp.Store) {
	bia, _ := s.UpsertUser(ctx, cp.User{Subject: "kc|2", Email: "b@x.com", Name: "Bia", Role: cp.RoleDev})
	leo, _ := s.UpsertUser(ctx, cp.User{Subject: "kc|2b", Email: "l@x.com", Name: "Leo", Role: cp.RoleDev})
	now := time.Now().UTC().Truncate(time.Second)
	login := func(id, userID string, seen time.Time) cp.WebLogin {
		return cp.WebLogin{ID: id, UserID: userID, Device: "Firefox no Linux", CreatedAt: now.Add(-time.Hour), LastSeenAt: seen, ExpiresAt: now.Add(time.Hour)}
	}
	first, second, other := login("lgn-1", bia.ID, now.Add(-time.Minute)), login("lgn-2", bia.ID, now), login("lgn-3", leo.ID, now)
	for token, l := range map[string]cp.WebLogin{"tok-1": first, "tok-2": second, "tok-3": other} {
		if err := s.CreateWebLogin(ctx, token, l); err != nil {
			t.Fatal(err)
		}
	}
	same := func(a, b cp.WebLogin) bool {
		return a.ID == b.ID && a.UserID == b.UserID && a.Device == b.Device && a.CreatedAt.Equal(b.CreatedAt) && a.LastSeenAt.Equal(b.LastSeenAt) && a.ExpiresAt.Equal(b.ExpiresAt)
	}
	list := func(want ...cp.WebLogin) {
		t.Helper()
		got, err := s.ListWebLogins(ctx, bia.ID)
		if err != nil || !slices.EqualFunc(got, want, same) {
			t.Fatalf("logins: %+v %v, esperado %+v", got, err, want)
		}
	}
	if got, err := s.FindWebLogin(ctx, "tok-1"); err != nil || !same(got.WebLogin, first) || got.User.ID != bia.ID || got.User.Name != "Bia" || got.Rules.MaxSeconds != nil {
		t.Fatalf("FindWebLogin: %+v %v", got, err)
	}
	// O login vem com o que decide se ele vale: a pessoa e as regras de agora.
	org, _ := s.Organization(ctx)
	limited := org
	limited.Revision, limited.Policy.Login = "", cp.LoginRules{MaxSeconds: new(int64(7200)), IdleSeconds: new(int64(600))}
	if err := s.SetOrganization(ctx, limited); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetWebLogin(ctx, "lgn-1")
	if err != nil || !same(got.WebLogin, first) || got.User.Email != "b@x.com" || got.Rules.MaxSeconds == nil || *got.Rules.MaxSeconds != 7200 || *got.Rules.IdleSeconds != 600 {
		t.Fatalf("GetWebLogin: %+v %v", got, err)
	}
	org.Revision = ""
	if err := s.SetOrganization(ctx, org); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetWebLogin(ctx, "nao"); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("id desconhecido: %v", err)
	}
	if _, err := s.FindWebLogin(ctx, "nao"); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("login desconhecido: %v", err)
	}
	list(second, first)
	// O uso só anda para a frente: um aviso atrasado não encurta o login.
	first.LastSeenAt = now.Add(time.Minute)
	if err := errors.Join(s.TouchWebLogin(ctx, "lgn-1", first.LastSeenAt), s.TouchWebLogin(ctx, "lgn-1", now)); err != nil {
		t.Fatal(err)
	}
	list(first, second)
	if err := s.TouchWebLogin(ctx, "nao", now); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("uso de um login que não existe: %v", err)
	}
	// Renovar troca o cookie e os prazos do mesmo login, e só o da própria pessoa.
	stolen := first
	stolen.UserID = leo.ID
	if err := s.RenewWebLogin(ctx, "tok-novo", stolen); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("renovar o de outra pessoa: %v", err)
	}
	first.CreatedAt, first.LastSeenAt, first.ExpiresAt, first.Device = now, now.Add(2*time.Minute), now.Add(3*time.Hour), "Edge no Windows"
	if err := s.RenewWebLogin(ctx, "tok-novo", first); err != nil {
		t.Fatal(err)
	}
	if got, err := s.FindWebLogin(ctx, "tok-novo"); err != nil || !same(got.WebLogin, first) {
		t.Fatalf("renovado: %+v %v", got, err)
	}
	if _, err := s.FindWebLogin(ctx, "tok-1"); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("o cookie antigo ainda vale: %v", err)
	}
	list(first, second)
	// Ninguém encerra o de outra pessoa pelo id.
	if n, err := s.DeleteWebLogins(ctx, bia.ID, []string{"lgn-1", "lgn-3", "nao"}); err != nil || n != 1 {
		t.Fatalf("encerrados: %d %v", n, err)
	}
	list(second)
	if _, err := s.FindWebLogin(ctx, "tok-3"); err != nil {
		t.Fatalf("o login de outra pessoa: %v", err)
	}
	// A limpeza apaga exatamente o que não vale: pelo prazo de quando entrou, pela
	// validade de agora e pela falta de uso.
	hour := func(n int64) int64 { return n * 3600 }
	for name, c := range map[string]struct {
		login     cp.WebLogin
		max, idle int64
	}{
		"vale":                {cp.WebLogin{CreatedAt: now.Add(-time.Hour), LastSeenAt: now.Add(-time.Hour), ExpiresAt: now.Add(time.Hour)}, hour(2), 0},
		"venceu":              {cp.WebLogin{CreatedAt: now.Add(-time.Hour), LastSeenAt: now, ExpiresAt: now}, hour(2), 0},
		"a validade diminuiu": {cp.WebLogin{CreatedAt: now.Add(-3 * time.Hour), LastSeenAt: now, ExpiresAt: now.Add(time.Hour)}, hour(2), 0},
		"ninguém usou":        {cp.WebLogin{CreatedAt: now.Add(-time.Hour), LastSeenAt: now.Add(-30 * time.Minute), ExpiresAt: now.Add(time.Hour)}, hour(2), 1800},
		"alguém usou":         {cp.WebLogin{CreatedAt: now.Add(-time.Hour), LastSeenAt: now.Add(-29 * time.Minute), ExpiresAt: now.Add(time.Hour)}, hour(2), 1800},
	} {
		c.login.ID, c.login.UserID = "lgn-varrer", leo.ID
		if err := s.CreateWebLogin(ctx, "tok-varrer", c.login); err != nil {
			t.Fatal(name, err)
		}
		p := cp.LoginPolicy{MaxSeconds: cp.Setting{Value: c.max}, IdleSeconds: cp.Setting{Value: c.idle}}
		if err := s.SweepWebLogins(ctx, p, now); err != nil {
			t.Fatal(name, err)
		}
		_, err := s.FindWebLogin(ctx, "tok-varrer")
		if kept := err == nil; kept != c.login.Valid(p, now) {
			t.Errorf("%s: ficou=%v", name, kept)
		}
		_, _ = s.DeleteWebLogins(ctx, leo.ID, []string{"lgn-varrer"})
	}
}

func testSandboxes(t *testing.T, s cp.Store) {
	ana, _ := s.UpsertUser(ctx, cp.User{Subject: "kc|3", Email: "c@x.com", Name: "Caio", Role: cp.RoleDev})
	bia, _ := s.UpsertUser(ctx, cp.User{Subject: "kc|4", Email: "d@x.com", Name: "Duda", Role: cp.RoleDev})
	for i, owner := range []string{ana.ID, ana.ID, bia.ID} {
		sb := cp.Sandbox{ID: fmt.Sprintf("sbx-%d", i), OwnerID: owner, Blueprint: "linux", State: cp.StateProvisioning}
		if err := s.CreateSandbox(ctx, sb, cp.Quota{}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.CreateSandbox(ctx, cp.Sandbox{ID: "sbx-0", OwnerID: ana.ID, Blueprint: "linux", State: cp.StateProvisioning}, cp.Quota{}); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("id repetido: %v", err)
	}
	wip := cp.Sandbox{ID: "sbx-wip", OwnerID: ana.ID, Blueprint: "linux", RepoURL: "https://x/a/b", SaveWIP: true, State: cp.StateProvisioning}
	if err := s.CreateSandbox(ctx, wip, cp.Quota{}); err != nil {
		t.Fatal(err)
	}
	if got, err := s.GetSandbox(ctx, wip.ID); err != nil || !got.SaveWIP {
		t.Fatalf("SaveWIP não foi guardado: %+v %v", got, err)
	}
	if err := s.DeleteSandbox(ctx, wip.ID); err != nil {
		t.Fatal(err)
	}
	mine, _ := s.ListSandboxes(ctx, cp.OwnedBy(ana.ID))
	all, _ := s.ListSandboxes(ctx, cp.Everything)
	if len(mine) != 2 || len(all) != 3 {
		t.Fatalf("listas: minhas=%d todas=%d", len(mine), len(all))
	}
	if err := s.UpdateSandbox(ctx, "sbx-0", cp.StateProvisioning, cp.StateRunning, "ref-123", ""); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateSandbox(ctx, "sbx-0", cp.StateRunning, cp.StateFailed, "", "deu ruim"); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetSandbox(ctx, "sbx-0")
	if err != nil || got.State != cp.StateFailed || got.ProviderRef != "ref-123" || got.LastError != "deu ruim" {
		t.Fatalf("GetSandbox: %+v %v", got, err)
	}
	if err := s.UpdateSandbox(ctx, "sbx-0", cp.StateRunning, cp.StateSuspending, "", ""); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("o estado já tinha mudado: %v", err)
	}
	testConcurrentSandboxes(t, s, bia.ID)
	if err := s.UpdateSandbox(ctx, "nao-existe", cp.StateRunning, cp.StateRunning, "", ""); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("update inexistente: %v", err)
	}
	if err := s.DeleteSandbox(ctx, "sbx-0"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetSandbox(ctx, "sbx-0"); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("removida: %v", err)
	}
	if err := s.DeleteSandbox(ctx, "sbx-0"); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("remover de novo: %v", err)
	}
	owner, err := s.UpsertUser(ctx, cp.User{Subject: "repo-bp", Email: "repo@x.com", Name: "Rui", Role: cp.RoleDev})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.RepoBlueprint(ctx, owner.ID, "g/api"); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("sem escolha: %v", err)
	}
	for _, id := range []string{"a", "b"} {
		if err := s.SetRepoBlueprint(ctx, owner.ID, "g/api", id); err != nil {
			t.Fatal(err)
		}
	}
	day := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for i, volume := range []string{"base-1", "base-2", "base-1"} {
		b := cp.RepoBase{Volume: volume, OwnerID: owner.ID, Repo: "g/api", BlueprintID: "a", CreatedAt: day.AddDate(0, 0, i%2), UsedAt: day.AddDate(0, 0, i)}
		if err := s.SaveRepoBase(ctx, b); err != nil {
			t.Fatal(err)
		}
	}
	saved, err := s.ListRepoBases(ctx)
	if err != nil || len(saved) != 2 || saved[0].Volume != "base-2" || !saved[1].UsedAt.Equal(day.AddDate(0, 0, 2)) || !saved[1].CreatedAt.Equal(day) || saved[1].OwnerID != owner.ID {
		t.Fatalf("ListRepoBases: %+v %v", saved, err)
	}
	if err := s.DeleteRepoBase(ctx, "base-1"); err != nil {
		t.Fatal(err)
	}
	if got, err := s.RepoBlueprint(ctx, owner.ID, "g/api"); err != nil || got != "b" {
		t.Fatalf("vale a última escolha: %q %v", got, err)
	}
}

func testBlueprints(t *testing.T, s cp.Store) {
	b := cp.Blueprint{ID: "api-pagamentos", Name: "API de pagamentos", Image: "img", Source: cp.BlueprintSnapshot, TemplateVolume: "ra-tpl-api", MemoryMB: 2048, CPUs: 3, DiskGB: 40, Docker: true, Browser: true, Setup: "npm ci", Checks: []string{"npm test", "npm run lint"}, CreatedBy: "Ana", Private: true, Repo: "gitlab.com/g/api", Proof: sealed("a")}
	if err := s.CreateBlueprint(ctx, b); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateBlueprint(ctx, b); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("repetido: %v", err)
	}
	list, err := s.ListBlueprints(ctx)
	if err != nil || len(list) != 1 || list[0].TemplateVolume != "ra-tpl-api" || list[0].Setup != "npm ci" || !list[0].Docker || !list[0].Browser || !list[0].Private || list[0].Repo != "gitlab.com/g/api" || list[0].CPUs != 3 || list[0].DiskGB != 40 || list[0].CreatedAt.IsZero() {
		t.Fatalf("ListBlueprints: %+v %v", list, err)
	}
	if !slices.Equal(list[0].Checks, b.Checks) {
		t.Fatalf("os comandos do teste precisam voltar iguais: %q", list[0].Checks)
	}
	if !reflect.DeepEqual(list[0].Proof, b.Proof) {
		t.Fatalf("a prova precisa voltar igual, ou a assinatura não confere: %+v", list[0].Proof)
	}
	if err := s.SetBlueprintProof(ctx, b.ID, 0, cp.ImageProof{Adoptable: true}); err != nil {
		t.Fatal(err)
	}
	if list, _ := s.ListBlueprints(ctx); !reflect.DeepEqual(list[0].Proof, cp.ImageProof{Adoptable: true}) {
		t.Fatalf("prova trocada: %+v", list[0].Proof)
	}
	if err := s.DeleteBlueprint(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.SetBlueprintProof(ctx, b.ID, 0, cp.ImageProof{}); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("prova de um apagado: %v", err)
	}
	if err := s.DeleteBlueprint(ctx, b.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("remover de novo: %v", err)
	}
}

// sealed é uma prova com a data em UTC, como o domínio a grava.
func sealed(digest string) cp.ImageProof {
	return cp.ImageProof{Digest: digest, Signature: &imagesign.Signed{
		Statement: imagesign.Statement{V: 1, Kind: imagesign.KindBlueprint, ID: "a", Version: 2, Repo: "r", Digest: digest, Source: "s", SignedAt: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)},
		Key:       "SHA256:k", Signature: []byte{1, 2, 3},
	}}
}

func testVersions(t *testing.T, s cp.Store) {
	for _, v := range []cp.BlueprintVersion{
		{BlueprintID: "a", Version: 1, Devcontainer: "{}", Status: cp.VersionReady, Author: "Ana"},
		{BlueprintID: "a", Version: 2, Dockerfile: "FROM x", Image: "img:2", Status: cp.VersionReady, Log: "ok", Proof: sealed("b")},
		{BlueprintID: "a", Version: 3, Image: "img:3", Status: cp.VersionBuilding},
		{BlueprintID: "b", Version: 1, Status: cp.VersionBuilding},
	} {
		if err := s.CreateBlueprintVersion(ctx, v); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.CreateBlueprintVersion(ctx, cp.BlueprintVersion{BlueprintID: "a", Version: 3}); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("número repetido: %v", err)
	}
	ready, err := s.ReadyBlueprintVersions(ctx)
	if err != nil || len(ready) != 1 || ready[0].Version != 2 || ready[0].Image != "img:2" || ready[0].Log != "" {
		t.Fatalf("em vigor: %+v %v", ready, err)
	}
	if !reflect.DeepEqual(ready[0].Proof, sealed("b")) {
		t.Fatalf("prova: %+v", ready[0].Proof)
	}
	if err := s.SetBlueprintProof(ctx, "a", 2, sealed("c")); err != nil {
		t.Fatal(err)
	}
	if err := s.SetBlueprintProof(ctx, "a", 9, sealed("c")); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("prova de versão inexistente: %v", err)
	}
	if list, err := s.ImageVersions(ctx); err != nil || len(list) != 2 || list[1].Version != 2 || list[1].Log != "" || !reflect.DeepEqual(list[1].Proof, sealed("c")) {
		t.Fatalf("versões com imagem: %+v %v", list, err)
	}
	for _, c := range []struct {
		name  string
		v     cp.BlueprintVersion
		saved bool
	}{
		{"em andamento", cp.BlueprintVersion{BlueprintID: "a", Version: 3, Image: "img:3", Status: cp.VersionBuilding, Log: "passo 1\n", Proof: sealed("d")}, true},
		{"o número agora é de outra imagem", cp.BlueprintVersion{BlueprintID: "a", Version: 3, Image: "img:antiga", Status: cp.VersionReady}, false},
		{"já terminou", cp.BlueprintVersion{BlueprintID: "a", Version: 2, Image: "img:2", Status: cp.VersionFailed}, false},
		{"não existe", cp.BlueprintVersion{BlueprintID: "a", Version: 9, Status: cp.VersionReady}, false},
	} {
		if saved, err := s.SaveBuild(ctx, c.v); err != nil || saved != c.saved {
			t.Fatalf("gravar a construção, %s: %v %v", c.name, saved, err)
		}
	}
	if err := s.FailBuildingVersions(ctx, "interrompido"); err != nil {
		t.Fatal(err)
	}
	list, err := s.ListBlueprintVersions(ctx, "a")
	if err != nil || len(list) != 3 || list[0].Version != 3 || list[0].Status != cp.VersionFailed || list[0].Log != "" ||
		!reflect.DeepEqual(list[0].Proof, sealed("d")) ||
		list[1].Status != cp.VersionReady || list[2].Author != "Ana" || list[2].CreatedAt.IsZero() {
		t.Fatalf("versões: %+v %v", list, err)
	}
	if log, err := s.BlueprintVersionLog(ctx, "a", 3); err != nil || log != "passo 1\ninterrompido" {
		t.Fatalf("o log da última: %q %v", log, err)
	}
	if err := s.CreateBlueprintVersion(ctx, cp.BlueprintVersion{BlueprintID: "a", Version: 4, Status: cp.VersionReady, Automatic: true}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"b", "a"} { // a de uma pessoa fica, mesmo pedida
		if err := s.DeleteAutomaticVersions(ctx, id, []int{1, 4}); err != nil {
			t.Fatal(err)
		}
	}
	if list, _ := s.ListBlueprintVersions(ctx, "a"); len(list) != 3 || list[0].Version != 3 {
		t.Fatalf("só a automática sai: %+v", list)
	}
	if err := s.DeleteBlueprintVersions(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	if list, _ := s.ListBlueprintVersions(ctx, "a"); len(list) != 0 {
		t.Fatalf("restaram versões: %+v", list)
	}
	if list, _ := s.ListBlueprintVersions(ctx, "b"); len(list) != 1 {
		t.Fatalf("as de outro blueprint ficam: %+v", list)
	}
}

func testProposals(t *testing.T, s cp.Store) {
	eva, _ := s.UpsertUser(ctx, cp.User{Subject: "kc|11", Email: "eva@x.com", Name: "Eva", Role: cp.RoleDev})
	leo, _ := s.UpsertUser(ctx, cp.User{Subject: "kc|12", Email: "leo@x.com", Name: "Léo", Role: cp.RoleDev})
	if err := s.CreateSandbox(ctx, cp.Sandbox{ID: "sbx-prop", OwnerID: eva.ID, Blueprint: "linux", State: cp.StateRunning}, cp.Quota{}); err != nil {
		t.Fatal(err)
	}
	for _, p := range []cp.BlueprintProposal{
		{ID: "prp-1", SandboxID: "sbx-prop", Name: "Primeira"},
		{ID: "prp-2", SandboxID: "sbx-prop", Name: "Segunda", Description: "d", Context: "c", Setup: "s",
			BlueprintID: "linux", BaseVersion: 3, Devcontainer: "{}", Dockerfile: "FROM a"},
	} {
		if err := s.PutProposal(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	list, err := s.ListProposals(ctx, eva.ID)
	if err != nil || len(list) != 1 || list[0].ID != "prp-2" || list[0].Context != "c" || list[0].Setup != "s" || list[0].CreatedAt.IsZero() {
		t.Fatalf("a nova proposta substitui a anterior: %+v %v", list, err)
	}
	if p := list[0]; p.BlueprintID != "linux" || p.BaseVersion != 3 || p.Devcontainer != "{}" || p.Dockerfile != "FROM a" {
		t.Fatalf("mudança proposta: %+v", p)
	}
	if list, err := s.ListProposals(ctx, leo.ID); err != nil || len(list) != 0 {
		t.Fatalf("propostas de outra pessoa: %+v %v", list, err)
	}
	if err := s.DeleteProposal(ctx, "prp-1"); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("proposta substituída: %v", err)
	}
	if err := s.DeleteProposal(ctx, "prp-2"); err != nil {
		t.Fatal(err)
	}
	if err := s.PutProposal(ctx, cp.BlueprintProposal{ID: "prp-3", SandboxID: "sbx-prop", Name: "Terceira"}); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteSandbox(ctx, "sbx-prop"); err != nil {
		t.Fatal(err)
	}
	if list, _ := s.ListProposals(ctx, eva.ID); len(list) != 0 {
		t.Fatalf("a proposta some com a sandbox: %+v", list)
	}
}

func testThemes(t *testing.T, s cp.Store) {
	if _, err := s.ActiveTheme(ctx); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("sem tema instalado vale o padrão: %v", err)
	}
	for _, id := range []string{"thm-1", "thm-2"} {
		if err := s.CreateTheme(ctx, cp.Theme{ID: id, Name: "acme", Title: "ACME", Manifest: []byte(`{"a": 1}`), CreatedBy: "u1"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.CreateTheme(ctx, cp.Theme{ID: "thm-1", Manifest: []byte(`{}`)}); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("id repetido: %v", err)
	}
	for _, id := range []string{"thm-1", "thm-2"} { // a troca desativa o anterior
		if err := s.ActivateTheme(ctx, id); err != nil {
			t.Fatal(err)
		}
		if got, err := s.ActiveTheme(ctx); err != nil || got.ID != id || len(got.Manifest) == 0 {
			t.Fatalf("ativo = %+v, %v", got, err)
		}
	}
	if list, err := s.ListThemes(ctx); err != nil || len(list) != 2 || list[0].ID != "thm-2" || list[1].Active {
		t.Fatalf("lista = %+v, %v", list, err)
	}
	if err := s.ActivateTheme(ctx, "nada"); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("ativar inexistente: %v", err)
	}
	if got, err := s.ActiveTheme(ctx); err != nil || got.ID != "thm-2" {
		t.Fatalf("a falha não pode desativar o atual: %+v %v", got, err)
	}
	if err := s.DeleteTheme(ctx, "thm-2"); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("apagar o ativo: %v", err)
	}
	if err := s.ActivateTheme(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteTheme(ctx, "thm-2"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteTheme(ctx, "thm-2"); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("apagar duas vezes: %v", err)
	}
}

func testAudit(t *testing.T, s cp.Store) {
	for i := 0; i < 3; i++ {
		e := cp.AuditEntry{ActorID: "u1", Actor: "Ana", Action: fmt.Sprintf("acao-%d", i), Target: "sbx-1"}
		if err := s.AppendAudit(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.PageAudit(ctx, cp.PageQuery{Limit: 2})
	if err != nil || len(got) != 2 || got[0].Action != "acao-2" || got[0].At.IsZero() {
		t.Fatalf("PageAudit deveria trazer as mais recentes primeiro: %+v %v", got, err)
	}
	last := got[1]
	got, err = s.PageAudit(ctx, cp.PageQuery{Limit: 2, After: &cp.Position{At: last.At, ID: fmt.Sprint(last.ID)}})
	if err != nil || len(got) != 1 || got[0].Action != "acao-0" {
		t.Fatalf("segunda página: %+v %v", got, err)
	}
	got, err = s.PageAudit(ctx, cp.PageQuery{Limit: 9, Filters: []cp.Filter{{Field: "actor", Op: cp.OpLike, Values: []any{"an"}}, {Field: "action", Op: cp.OpEq, Values: []any{"acao-1"}}}})
	if err != nil || len(got) != 1 {
		t.Fatalf("filtros somam: %+v %v", got, err)
	}
	_ = s.AppendAudit(ctx, cp.AuditEntry{Action: "outra", Target: "tsk-1", TokenID: "tok-1", TokenName: "CI"})
	got, err = s.PageAudit(ctx, cp.PageQuery{Limit: 9, Filters: []cp.Filter{{Field: "tokenId", Op: cp.OpEq, Values: []any{"tok-1"}}}})
	if err != nil || len(got) != 1 || got[0].TokenID != "tok-1" || got[0].TokenName != "CI" {
		t.Fatalf("o que um token fez: %+v %v", got, err)
	}
	got, err = s.TargetAudit(ctx, []string{"sbx-1", "tsk-0"}, 2)
	if err != nil || len(got) != 2 || got[0].Action != "acao-2" || got[1].Action != "acao-1" {
		t.Fatalf("TargetAudit: %+v %v", got, err)
	}
}

// testTaskLimits confere os limites por tarefa, que sobrevivem a um reinício.
func testTaskLimits(t *testing.T, s cp.Store, taskID string) {
	t.Helper()
	now := time.Now()
	note := func(at time.Time, want bool) {
		t.Helper()
		if ok, err := s.CountNote(ctx, taskID, at, 2); err != nil || ok != want {
			t.Errorf("CountNote = %v %v, esperado %v", ok, err, want)
		}
	}
	act := func(want bool) {
		t.Helper()
		if ok, err := s.CountIssueAction(ctx, taskID, 1); err != nil || ok != want {
			t.Errorf("CountIssueAction = %v %v, esperado %v", ok, err, want)
		}
	}
	note(now.Add(-2*time.Hour), true) // sai da conta
	note(now.Add(-time.Minute), true)
	act(true)
	act(false)
	note(now, true) // uma instrução nova libera as ações
	act(true)
	note(now, false)
	act(false) // a recusada não
	if _, err := s.CountNote(ctx, "tsk-nenhuma", now, 2); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("CountNote de tarefa inexistente: %v", err)
	}
	if _, err := s.CountIssueAction(ctx, "tsk-nenhuma", 2); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("CountIssueAction de tarefa inexistente: %v", err)
	}
}

// testPageTasks confere filtros, ordem e continuação contra as tarefas
// criadas aqui; as demais da suíte ficam de fora pelo projeto.
func testPageTasks(t *testing.T, s cp.Store, owner string) {
	t.Helper()
	for i := range 5 {
		task := cp.Task{
			ID: fmt.Sprintf("tsk-pg-%d", i), TriggerID: "trg-1", OwnerID: owner, Project: "g/paginas", IssueIID: 100 + i,
			Title: fmt.Sprintf("Cem %% pronto_%d", i), Branch: fmt.Sprintf("agent/pg-%d", i), State: cp.TaskRunning, SandboxID: "sbx-sumiu",
		}
		if i == 0 {
			task.State = cp.TaskDone
		}
		if err := s.CreateTask(ctx, task); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Millisecond) // datas diferentes mesmo num relógio grosso
	}
	mine := cp.Filter{Field: "project", Op: cp.OpEq, Values: []any{"g/paginas"}}
	ids := func(q cp.PageQuery) string {
		t.Helper()
		if q.Limit == 0 {
			q.Limit = 10
		}
		q.Filters = append([]cp.Filter{mine}, q.Filters...)
		list, err := s.PageTasks(ctx, cp.OwnedBy(owner), q)
		if err != nil {
			t.Fatal(err)
		}
		out := ""
		for _, task := range list {
			out += task.ID[len("tsk-pg-"):]
		}
		return out
	}
	all, err := s.PageTasks(ctx, cp.OwnedBy(owner), cp.PageQuery{Limit: 10, Filters: []cp.Filter{mine}})
	if err != nil || len(all) != 5 {
		t.Fatalf("PageTasks: %+v %v", all, err)
	}
	third := &cp.Position{At: all[2].CreatedAt, ID: all[2].ID}
	for name, c := range map[string]struct {
		q    cp.PageQuery
		want string
	}{
		"recentes":     {cp.PageQuery{}, "43210"},
		"antigas":      {cp.PageQuery{Asc: true, Limit: 2}, "01"},
		"continuação":  {cp.PageQuery{After: third}, "10"},
		"continua asc": {cp.PageQuery{After: third, Asc: true}, "34"},
		"parou":        {cp.PageQuery{Filters: []cp.Filter{{Field: "state", Op: cp.OpEq, Values: []any{cp.TaskStopped}}}}, "4321"},
		"lista":        {cp.PageQuery{Filters: []cp.Filter{{Field: "state", Op: cp.OpIn, Values: []any{cp.TaskDone, "x"}}}}, "0"},
		"contém":       {cp.PageQuery{Filters: []cp.Filter{{Field: "title", Op: cp.OpLike, Values: []any{"% PRONTO_3"}}}}, "3"},
		"literal":      {cp.PageQuery{Filters: []cp.Filter{{Field: "title", Op: cp.OpLike, Values: []any{"C_m"}}}}, ""},
		"desde":        {cp.PageQuery{Filters: []cp.Filter{{Field: "createdAt", Op: cp.OpGte, Values: []any{all[0].CreatedAt}}}}, "4"},
		"antes":        {cp.PageQuery{Filters: []cp.Filter{{Field: "createdAt", Op: cp.OpLt, Values: []any{all[3].CreatedAt}}}}, "0"},
	} {
		if got := ids(c.q); got != c.want {
			t.Errorf("%s: %q, esperado %q", name, got, c.want)
		}
	}
	if list, _ := s.PageTasks(ctx, cp.OwnedBy("outra-pessoa"), cp.PageQuery{Limit: 10}); len(list) != 0 {
		t.Fatalf("tarefas de outra pessoa: %+v", list)
	}
}

func testLinks(t *testing.T, s cp.Store, owner string) {
	t.Helper()
	ctx := context.Background()
	if err := s.CreateSandbox(ctx, cp.Sandbox{ID: "sbx-vinculos", OwnerID: owner, Blueprint: "x", State: cp.StateRunning}, cp.Quota{}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSandboxTitle(ctx, "sbx-vinculos", "Login", true); err != nil {
		t.Fatal(err)
	}
	if sb, _ := s.GetSandbox(ctx, "sbx-vinculos"); sb.Title != "Login" || !sb.TitleByUser {
		t.Fatalf("título: %+v", sb)
	}
	if err := s.SetSandboxTitle(ctx, "sbx-nenhuma", "x", false); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("título em sandbox inexistente: %v", err)
	}
	mr := cp.Link{Kind: cp.LinkChange, Source: "gitlab", Ref: "!3", Title: "Corrige", URL: "https://gl/3", State: cp.LinkOpen}
	again := mr
	again.Title, again.State = "Corrige o login", "" // sem estado novo, fica o atual
	for _, l := range []cp.Link{mr, {Kind: cp.LinkDocument, URL: "https://docs/1"}, again} {
		if err := s.PutLink(ctx, "sbx-vinculos", l); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.ListLinks(ctx, "sbx-vinculos")
	if err != nil || len(got) != 2 || got[0].Title != "Corrige o login" || got[0].State != cp.LinkOpen || got[0].Ref != "!3" || got[0].CreatedAt.IsZero() {
		t.Fatalf("ListLinks: %+v %v", got, err)
	}
	_ = s.SetLinkState(ctx, "00000000-0000-0000-0000-000000000000", mr.URL, cp.LinkClosed) // de outra pessoa
	if got, _ := s.ListLinks(ctx, "sbx-vinculos"); got[0].State != cp.LinkOpen {
		t.Fatalf("outra pessoa mudou o estado: %+v", got)
	}
	if err := s.SetLinkState(ctx, owner, mr.URL, cp.LinkMerged); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.ListLinks(ctx, "sbx-vinculos"); got[0].State != cp.LinkMerged || got[1].State != "" {
		t.Fatalf("SetLinkState: %+v", got)
	}
	if err := s.DeleteSandbox(ctx, "sbx-vinculos"); err != nil {
		t.Fatal(err)
	}
	if got, err := s.ListLinks(ctx, "sbx-vinculos"); err != nil || len(got) != 0 {
		t.Fatalf("somem com a sandbox: %+v %v", got, err)
	}
}

func testSchedules(t *testing.T, s cp.Store, owner string) {
	t.Helper()
	ctx := context.Background()
	at := time.Now().UTC().Truncate(time.Second)
	tr := cp.Trigger{ID: "trg-agenda", Provider: cp.ProviderSchedule, OwnerID: owner, Name: "Ronda", Blueprint: "linux-claude",
		PermissionMode: "auto", Cron: "0 9 * * *", TimeZone: "UTC", NextRunAt: &at, Agent: "claude"}
	if err := s.CreateTrigger(ctx, tr); err != nil {
		t.Fatal(err)
	}
	if due, err := s.DueSchedules(ctx, at.Add(-time.Second)); err != nil || len(due) != 0 {
		t.Fatalf("antes da hora: %+v %v", due, err)
	}
	due, err := s.DueSchedules(ctx, at)
	if err != nil || len(due) != 1 || due[0].Agent != "claude" || due[0].Cron != tr.Cron || due[0].TimeZone != "UTC" || !due[0].NextRunAt.Equal(at) {
		t.Fatalf("vencido: %+v %v", due, err)
	}
	next := at.Add(time.Hour)
	for _, want := range []bool{true, false} { // só o primeiro processo executa
		if won, err := s.AdvanceSchedule(ctx, tr.ID, at, next); err != nil || won != want {
			t.Fatalf("AdvanceSchedule: %v %v", won, err)
		}
	}
	old := tr
	tr.Name, tr.RepoURL, tr.Instructions, tr.Cron, tr.NextRunAt, tr.Agent = "Outra", "https://gitlab.com/g/p", "faça", "0 8 * * *", nil, "opencode"
	if err := s.UpdateSchedule(ctx, old, tr); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetTrigger(ctx, tr.ID)
	if err != nil || got.Name != "Outra" || got.RepoURL != tr.RepoURL || got.Instructions != "faça" || got.Cron != "0 8 * * *" || got.NextRunAt != nil || got.Agent != "opencode" {
		t.Fatalf("UpdateSchedule: %+v %v", got, err)
	}
	if err := s.UpdateSchedule(ctx, cp.Trigger{}, cp.Trigger{ID: "trg-nenhum"}); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("inexistente: %v", err)
	}
	if err := s.DeleteTrigger(ctx, tr.ID); err != nil {
		t.Fatal(err)
	}
}

func testLimits(t *testing.T, s cp.Store) {
	t.Helper()
	ctx := context.Background()
	want := cp.Limits{
		IdleSuspend: 3600, DoneSuspend: 60, DoneKeep: 86400, KeepSuspended: 172800, KeepOnMax: 60, SandboxesPerUser: 3, RunningPerUser: 2, PinnedPerUser: 1,
		NotesPerHour: 4, EventsPerHour: 5, Sizes: []cp.Size{{Name: "Pequeno", CPUs: 1, MemoryMB: 1024}},
	}
	for _, l := range []*cp.Limits{nil, {SandboxesPerUser: 1}, &want} { // a segunda gravação substitui a primeira
		if err := s.SetLimits(ctx, l); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := s.Limits(ctx); err != nil || got == nil || !reflect.DeepEqual(*got, want) {
		t.Fatalf("Limits: %+v %v", got, err)
	}
	if err := s.SetLimits(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Limits(ctx); err != nil || got != nil {
		t.Fatalf("sem ajustes: %+v %v", got, err)
	}
}

func testAgentSettings(t *testing.T, s cp.Store) {
	t.Helper()
	ctx := context.Background()
	if got, err := s.AgentSettings(ctx); err != nil || got != nil {
		t.Fatalf("sem ajustes: %+v %v", got, err)
	}
	for _, a := range []*cp.AgentSettings{{Enabled: []string{"claude"}, Default: "claude"}, {Enabled: []string{"opencode", "claude"}, Default: "opencode"}} {
		if err := s.SetAgentSettings(ctx, a); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.AgentSettings(ctx)
	if err != nil || got == nil || got.Default != "opencode" || !slices.Equal(got.Enabled, []string{"opencode", "claude"}) {
		t.Fatalf("AgentSettings: %+v %v", got, err)
	}
	if err := s.SetAgentSettings(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if got, err := s.AgentSettings(ctx); err != nil || got != nil {
		t.Fatalf("de volta à instalação: %+v %v", got, err)
	}
}

func testCustomAgents(t *testing.T, s cp.Store) {
	t.Helper()
	ctx := context.Background()
	if got, err := s.CustomAgents(ctx); err != nil || len(got) != 0 {
		t.Fatalf("nenhum: %+v %v", got, err)
	}
	acme := cp.Agent{ID: "acme", Name: "Acme", Args: []string{"acme", "launch"}, Command: "acme launch", Hosts: []string{"llm.acme.com"},
		Env: []string{"ACME_TOKEN"}, Prompt: cp.PromptNone, Custom: true, Enabled: true, Default: true, Image: "agent-acme:1", Proof: cp.ImageProof{Adoptable: true}}
	for _, a := range []cp.Agent{{ID: "acme", Name: "Velho"}, acme, {ID: "beta", Name: "Beta"}} {
		if err := s.SaveCustomAgent(ctx, a); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.CustomAgents(ctx)
	if err != nil || len(got) != 2 || got[0].Name != "Acme" || got[0].Command != "acme launch" || got[0].Env[0] != "ACME_TOKEN" ||
		got[0].Enabled || got[0].Default {
		t.Fatalf("CustomAgents: %+v %v", got, err)
	}
	if err := s.SetAgentProof(ctx, "acme", "agent-acme:1", sealed("d")); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.CustomAgents(ctx); !reflect.DeepEqual(got[0].Proof, sealed("d")) || got[0].Name != "Acme" {
		t.Fatalf("prova do agente: %+v", got[0])
	}
	for id, image := range map[string]string{"acme": "agent-acme:0", "nao": "agent-acme:1"} {
		if err := s.SetAgentProof(ctx, id, image, sealed("e")); !errors.Is(err, cp.ErrNotFound) {
			t.Fatalf("prova de outra imagem (%s, %s): %v", id, image, err)
		}
	}
	if err := s.DeleteCustomAgent(ctx, "beta"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteCustomAgent(ctx, "beta"); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("de novo: %v", err)
	}
	_ = s.DeleteCustomAgent(ctx, "acme")

	for _, image := range []string{"agent-b:2", "agent-a:1", "agent-b:2"} {
		if err := s.AddAgentLeftover(ctx, image); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := s.AgentLeftovers(ctx); err != nil || len(got) != 2 || got[0] != "agent-a:1" {
		t.Fatalf("AgentLeftovers: %v %v", got, err)
	}
	for range 2 {
		if err := s.DeleteAgentLeftover(ctx, "agent-a:1"); err != nil {
			t.Fatal(err)
		}
	}
	_ = s.DeleteAgentLeftover(ctx, "agent-b:2")
	if got, _ := s.AgentLeftovers(ctx); len(got) != 0 {
		t.Fatalf("sem sobras: %v", got)
	}
}

func testNetwork(t *testing.T, s cp.Store) {
	t.Helper()
	ctx := context.Background()
	at := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	for _, r := range []cp.NetworkRule{
		{Host: ".exemplo.com", Allowed: true, CreatedBy: "ana", CreatedAt: at},
		{Host: "pypi.org", Allowed: true, CreatedAt: at},
		{Host: "pypi.org", Allowed: false, CreatedBy: "bia", CreatedAt: at}, // substitui
	} {
		if err := s.PutNetworkRule(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	rules, err := s.ListNetworkRules(ctx)
	if err != nil || len(rules) != 2 || rules[0].Host != ".exemplo.com" || rules[1].Allowed || rules[1].CreatedBy != "bia" ||
		!rules[0].CreatedAt.Equal(at) {
		t.Fatalf("ListNetworkRules: %+v %v", rules, err)
	}
	if err := s.DeleteNetworkRule(ctx, "pypi.org"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteNetworkRule(ctx, "pypi.org"); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("apagar de novo: %v", err)
	}

	record := func(blocks []cp.NetworkBlock, since time.Time, max int) {
		t.Helper()
		if err := s.RecordNetworkBlocks(ctx, blocks, since, max); err != nil {
			t.Fatal(err)
		}
	}
	record([]cp.NetworkBlock{{Host: "a.com", Count: 2, LastAt: at}, {Host: "velho.com", Count: 1, LastAt: at.Add(-48 * time.Hour)}}, at.Add(-72*time.Hour), 10)
	record([]cp.NetworkBlock{{Host: "a.com", Count: 3, LastAt: at.Add(time.Minute)}, {Host: "b.com", Count: 1, LastAt: at.Add(-time.Minute)}}, at.Add(-24*time.Hour), 10)
	blocks, err := s.ListNetworkBlocks(ctx)
	if err != nil || len(blocks) != 2 || blocks[0].Host != "a.com" || blocks[0].Count != 5 || !blocks[0].LastAt.Equal(at.Add(time.Minute)) ||
		blocks[1].Host != "b.com" {
		t.Fatalf("bloqueios somados e o antigo apagado: %+v %v", blocks, err)
	}
	record(nil, at.Add(-24*time.Hour), 1)
	if blocks, err := s.ListNetworkBlocks(ctx); err != nil || len(blocks) != 1 || blocks[0].Host != "a.com" {
		t.Fatalf("só o mais recente fica: %+v %v", blocks, err)
	}
	if err := s.DeleteNetworkRule(ctx, ".exemplo.com"); err != nil {
		t.Fatal(err)
	}
	record(nil, at.Add(time.Hour), 10)
}

func testDoneTasks(t *testing.T, s cp.Store, owner string) {
	t.Helper()
	ctx := context.Background()
	if err := s.CreateSandbox(ctx, cp.Sandbox{ID: "sbx-feita", OwnerID: owner, Blueprint: "linux", State: cp.StateRunning}, cp.Quota{}); err != nil {
		t.Fatal(err)
	}
	for id, sandbox := range map[string]string{"tsk-feita": "sbx-feita", "tsk-sem-sandbox": "sbx-apagada"} {
		if err := s.CreateTask(ctx, cp.Task{ID: id, TriggerID: "trg-1", OwnerID: owner, SandboxID: sandbox, State: cp.TaskDone}); err != nil {
			t.Fatal(err)
		}
	}
	if list, err := s.DoneTasks(ctx); err != nil || len(list) != 1 || list[0].ID != "tsk-feita" {
		t.Fatalf("DoneTasks: %+v %v", list, err)
	}
	// Nenhuma fica de fora, por mais que haja.
	const many = 210
	for i := range many {
		if err := s.CreateTask(ctx, cp.Task{ID: fmt.Sprintf("tsk-feita-%d", i), TriggerID: "trg-1", OwnerID: owner, SandboxID: "sbx-feita", State: cp.TaskDone}); err != nil {
			t.Fatal(err)
		}
	}
	if list, err := s.DoneTasks(ctx); err != nil || len(list) != many+1 {
		t.Fatalf("DoneTasks: %d %v", len(list), err)
	}
	if err := s.UpdateSandbox(ctx, "sbx-feita", cp.StateRunning, cp.StateSuspending, "", ""); err != nil {
		t.Fatal(err)
	}
	if list, err := s.DoneTasks(ctx); err != nil || len(list) != many+1 {
		t.Fatalf("a que está suspendendo conta: %d %v", len(list), err)
	}
	if err := s.UpdateSandbox(ctx, "sbx-feita", cp.StateSuspending, cp.StateDeleting, "", ""); err != nil {
		t.Fatal(err)
	}
	if list, err := s.DoneTasks(ctx); err != nil || len(list) != 0 {
		t.Fatalf("a que está sendo apagada não interessa: %d %v", len(list), err)
	}
	if err := s.DeleteSandbox(ctx, "sbx-feita"); err != nil {
		t.Fatal(err)
	}
}

// testConcurrentSandboxes confere que, entre operações simultâneas, só passam
// as que cabem: o limite da pessoa e uma mudança de estado por vez. A pessoa já
// tem uma sandbox.
func testConcurrentSandboxes(t *testing.T, s cp.Store, owner string) {
	t.Helper()
	const attempts, limit = 8, 3
	together := func(op func(i int) error) (accepted int) {
		errs := make(chan error, attempts)
		for i := range attempts {
			go func() { errs <- op(i) }()
		}
		for range attempts {
			switch err := <-errs; {
			case err == nil:
				accepted++
			case !errors.Is(err, cp.ErrConflict):
				t.Errorf("a recusa deveria ser um conflito: %v", err)
			}
		}
		return accepted
	}
	created := together(func(i int) error {
		sb := cp.Sandbox{ID: fmt.Sprintf("sbx-junto-%d", i), OwnerID: owner, Blueprint: "linux", State: cp.StateRunning}
		return s.CreateSandbox(ctx, sb, cp.Quota{Owned: limit})
	})
	if created != limit-1 {
		t.Errorf("criações aceitas: %d, esperado %d", created, limit-1)
	}
	var id string
	mine, err := s.ListSandboxes(ctx, cp.OwnedBy(owner))
	for _, sb := range mine {
		if sb.State == cp.StateRunning {
			id = sb.ID
		}
	}
	if err != nil || id == "" {
		t.Fatalf("nenhuma sandbox criada: %v", err)
	}
	if n := together(func(int) error { return s.UpdateSandbox(ctx, id, cp.StateRunning, cp.StateSuspending, "", "") }); n != 1 {
		t.Errorf("suspensões aceitas: %d, esperado 1", n)
	}
	for _, sb := range mine {
		if sb.State == cp.StateRunning {
			if err := s.DeleteSandbox(ctx, sb.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func testWarmSandboxes(t *testing.T, s cp.Store) {
	ana, _ := s.UpsertUser(ctx, cp.User{Subject: "kc|w", Email: "w@x.com", Name: "Wal", Role: cp.RoleDev})
	for _, sb := range []cp.Sandbox{
		{ID: "sbx-w0", Pool: "trg-1", Blueprint: "linux", State: cp.StateRunning},
		{ID: "sbx-w1", Pool: "trg-1", Blueprint: "linux", ConnectionID: "con-1", State: cp.StateSuspended},
		{ID: "sbx-w2", Pool: "trg-1", Blueprint: "linux", ConnectionID: "con-1", State: cp.StateRunning},
		{ID: "sbx-w3", Pool: "trg-1", Blueprint: "linux", ConnectionID: "con-1", State: cp.StateProvisioning},
		{ID: "sbx-w4", Pool: "trg-1", Blueprint: "go", ConnectionID: "con-1", State: cp.StateRunning},
		{ID: "sbx-w5", Blueprint: "linux", State: cp.StateRunning},
	} {
		sb.OwnerID = ana.ID
		if err := s.CreateSandbox(ctx, sb, cp.Quota{}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Millisecond) // a mais antiga sai primeiro
	}
	if got, _ := s.GetSandbox(ctx, "sbx-w1"); got.Pool != "trg-1" {
		t.Fatalf("a reserva foi guardada: %+v", got)
	}
	var claimed []string
	for range 3 {
		sb, err := s.ClaimWarmSandbox(ctx, "trg-1", "linux", "con-1", 0)
		if errors.Is(err, cp.ErrNotFound) {
			break
		}
		if err != nil || sb.Pool != "" {
			t.Fatalf("ClaimWarmSandbox: %+v %v", sb, err)
		}
		claimed = append(claimed, sb.ID)
	}
	// Em preparação ainda não serve; a de outro blueprint, a de outra conta e a sem reserva, nunca.
	if strings.Join(claimed, " ") != "sbx-w1 sbx-w2" {
		t.Fatalf("reservas tiradas: %v", claimed)
	}
	if got, _ := s.GetSandbox(ctx, "sbx-w1"); got.Pool != "" {
		t.Fatalf("a tirada deixa a reserva: %+v", got)
	}
	if _, err := s.ClaimWarmSandbox(ctx, "", "linux", "", 0); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("sem gatilho não há reserva: %v", err)
	}
	// O gatilho foi para um time: a reserva pessoal não serve mais, nem o contrário.
	if err := s.CreateTeam(ctx, cp.Team{ID: "team-reserva", Name: "Reserva"}); err != nil {
		t.Fatal(err)
	}
	if err := s.AddMember(ctx, "team-reserva", ana.ID, cp.TeamMember); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateTrigger(ctx, cp.Trigger{ID: "trg-time", OwnerID: ana.ID, TeamID: "team-reserva", Provider: "github", RepoURL: "https://github.com/acme/reserva", Blueprint: "linux"}); err != nil {
		t.Fatal(err)
	}
	for _, sb := range []cp.Sandbox{{ID: "sbx-w6"}, {ID: "sbx-w7", TeamID: "team-reserva"}} {
		sb.OwnerID, sb.Pool, sb.Blueprint, sb.State = ana.ID, "trg-time", "linux", cp.StateRunning
		if err := s.CreateSandbox(ctx, sb, cp.Quota{}); err != nil {
			t.Fatal(err)
		}
	}
	if sb, err := s.ClaimWarmSandbox(ctx, "trg-time", "linux", "", 0); err != nil || sb.ID != "sbx-w7" {
		t.Fatalf("a reserva do time do gatilho: %+v %v", sb, err)
	}
	if _, err := s.ClaimWarmSandbox(ctx, "trg-time", "linux", "", 0); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("a reserva do time antigo: %v", err)
	}
}

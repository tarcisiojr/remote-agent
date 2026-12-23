package pgstore

import (
	"context"
	"errors"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/storetest"
)

// Os testes rodam contra um Postgres real quando RA_TEST_DATABASE_URL está
// definida (o ambiente local expõe um em 127.0.0.1:5432). Cada teste usa um
// banco novo, criado e apagado ao final.
func newStore(t *testing.T) cp.Store {
	t.Helper()
	s, err := Open(context.Background(), storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

func TestContrato(t *testing.T) {
	storetest.Run(t, func(t *testing.T) cp.Store {
		s := newStore(t).(*Store)
		s.SSOIssuer = storetest.SSOIssuer
		return s
	})
}

func TestGruposQuandoOSSOMuda(t *testing.T) {
	s := newStore(t).(*Store)
	storetest.RunSSOGroups(t, s, func(issuer string) { s.SSOIssuer = issuer })
}

func TestMigracoesSaoIdempotentes(t *testing.T) {
	s := newStore(t).(*Store)
	ctx := context.Background()
	if err := migrate(ctx, s.pool); err != nil {
		t.Fatalf("reaplicar migrações deveria ser seguro: %v", err)
	}
	if err := s.Ping(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestOpenComURLInvalida(t *testing.T) {
	if _, err := Open(context.Background(), "postgres://x:y@127.0.0.1:1/nada?connect_timeout=1"); err == nil {
		t.Fatal("esperava erro ao conectar")
	}
}

// Com o banco fora do ar, toda operação devolve o erro em vez de um resultado
// vazio, que pareceria "não há nada aqui".
func TestBancoForaDoAr(t *testing.T) {
	s := newStore(t).(*Store)
	s.Close()
	ctx := context.Background()
	query := func(_ any, err error) error { return err }
	for name, err := range map[string]error{
		"migrate":                migrate(ctx, s.pool),
		"Ping":                   s.Ping(ctx),
		"UpsertUser":             query(s.UpsertUser(ctx, cp.User{})),
		"GetSandbox":             query(s.GetSandbox(ctx, "x")),
		"ListSandboxes":          query(s.ListSandboxes(ctx, cp.Everything)),
		"UpdateSandbox":          s.UpdateSandbox(ctx, "x", cp.StateRunning, cp.StateRunning, "", ""),
		"DeleteSandbox":          s.DeleteSandbox(ctx, "x"),
		"CreateBlueprint":        s.CreateBlueprint(ctx, cp.Blueprint{}),
		"ListBlueprints":         query(s.ListBlueprints(ctx)),
		"DeleteBlueprint":        s.DeleteBlueprint(ctx, "x"),
		"AppendAudit":            s.AppendAudit(ctx, cp.AuditEntry{}),
		"PageAudit":              query(s.PageAudit(ctx, cp.PageQuery{Limit: 1})),
		"ListThemes":             query(s.ListThemes(ctx)),
		"ActivateTheme":          s.ActivateTheme(ctx, "x"),
		"DeleteTheme":            s.DeleteTheme(ctx, "x"),
		"GetTrigger":             query(s.GetTrigger(ctx, "x")),
		"CountPlaybookUse":       s.CountPlaybookUse(ctx, "x"),
		"PlaybookTriggers":       query(s.PlaybookTriggers(ctx, "x")),
		"FirstPrompt":            query(s.FirstPrompt(ctx, "x")),
		"SetFirstPrompt":         s.SetFirstPrompt(ctx, "x", cp.FirstPrompt{}),
		"TakeFirstPrompt":        query(s.TakeFirstPrompt(ctx, "x")),
		"ListTriggers":           query(s.ListTriggers(ctx, cp.Everything)),
		"SetTriggerUsers":        s.SetTriggerUsers(ctx, "x", []string{}),
		"SetTriggerInstructions": s.SetTriggerInstructions(ctx, cp.Trigger{}, "", nil),
		"ListConnections":        query(s.ListConnections(ctx, "x")),
		"GetConnection":          query(s.GetConnection(ctx, "x")),
		"CreateConnection":       s.CreateConnection(ctx, cp.Connection{}, 0),
		"UpdateConnection":       s.UpdateConnection(ctx, cp.Connection{}, cp.Connection{}),
		"DeleteConnection":       s.DeleteConnection(ctx, "x"),
		"OwnVariables":           query(s.OwnVariables(ctx, "x")),
		"TeamVariables":          query(s.TeamVariables(ctx, "x")),
		"GetVariable":            query(s.GetVariable(ctx, "x")),
		"DeleteVariable":         s.DeleteVariable(ctx, "x"),
		"MCPServers":             query(s.MCPServers(ctx, []cp.ProfileRef{{Level: cp.ProfileOrg}})),
		"GetMCPServer":           query(s.GetMCPServer(ctx, "x")),
		"CreateMCPServer":        s.CreateMCPServer(ctx, cp.MCPServer{}, 1),
		"DeleteMCPServer":        s.DeleteMCPServer(ctx, "x"),
		"PendingImports":         query(s.PendingImports(ctx)),
		"FinishImport":           s.FinishImport(ctx, "x"),
		"SetSandboxConnection":   s.SetSandboxConnection(ctx, "x", "", "y"),
		"SetTriggerConnection":   s.SetTriggerConnection(ctx, "x", "", "y"),
		"MemoryEnabled":          query(s.MemoryEnabled(ctx, "x")),
		"SetMemoryEnabled":       s.SetMemoryEnabled(ctx, "x", true),
		"CreateMemory":           s.CreateMemory(ctx, cp.Memory{}),
		"UpdateMemory":           s.UpdateMemory(ctx, cp.Memory{}),
		"ListMemories":           query(s.ListMemories(ctx, cp.OwnedBy("x"))),
		"DeleteMemory":           s.DeleteMemory(ctx, "x", "y"),
		"DeleteTrigger":          s.DeleteTrigger(ctx, "x"),
		"WebhookPolicy":          query(s.WebhookPolicy(ctx)),
		"SetWebhookPolicy":       storetest.SetPolicy(s, cp.WebhookPolicy{}),
		"CreateWebhook":          s.CreateWebhook(ctx, cp.Webhook{}, 1),
		"GetWebhook":             query(s.GetWebhook(ctx, "x")),
		"ListWebhooks":           query(s.ListWebhooks(ctx, cp.Everything)),
		"UpdateWebhook":          storetest.UpdateHook(s, cp.Webhook{}),
		"DeleteWebhook":          query(s.DeleteWebhook(ctx, "x", cp.AuditEntry{})),
		"EmitEvents":             s.EmitEvents(ctx, cp.Fact{}),
		"AddDelivery":            s.AddDelivery(ctx, cp.Delivery{}, 1),
		"GetDelivery":            query(s.GetDelivery(ctx, "x", "y")),
		"PageDeliveries":         query(s.PageDeliveries(ctx, "x", cp.PageQuery{Limit: 1})),
		"ClaimDeliveries":        query(s.ClaimDeliveries(ctx, time.Now(), time.Minute, cp.DeliveryLimits{})),
		"FinishDelivery":         query(s.FinishDelivery(ctx, cp.Delivery{}, cp.DeliveryResult{})),
		"LastTeam":               query(s.LastTeam(ctx, "x")),
		"PurgeDeliveries":        query(s.PurgeDeliveries(ctx, time.Now())),
		"UpdateTask":             s.UpdateTask(ctx, "x", "", "", "", ""),
		"FindTaskByBranch":       query(s.FindTaskByBranch(ctx, "g/p", "b")),
		"ListTasks":              query(s.ListTasks(ctx, "")),
		"Organization":           query(s.Organization(ctx)),
		"SetOrganization":        s.SetOrganization(ctx, cp.Organization{}),
		"CreateTeam":             s.CreateTeam(ctx, cp.Team{}),
		"ListTeams":              query(s.ListTeams(ctx)),
		"DeleteTeam":             s.DeleteTeam(ctx, "x"),
		"ListMembers":            query(s.ListMembers(ctx, "x")),
		"RemoveMember":           s.RemoveMember(ctx, "x", "y"),
		"SetUserAccess":          s.SetUserAccess(ctx, "x", cp.RoleDev, false),
		"GetMemory":              query(s.GetMemory(ctx, "x")),
	} {
		if err == nil || errors.Is(err, cp.ErrNotFound) {
			t.Errorf("%s: esperava a falha do banco, veio %v", name, err)
		}
	}
}

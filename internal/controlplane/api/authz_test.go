package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"remote-agents/internal/adapter"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/auth"
)

// team são as pessoas do cenário: a dona dos recursos, os colegas de time e
// quem está fora dele. A convidada também está fora: a organização deixa convidar
// quem não é do time, e ela só acompanha uma sessão da sandbox. Nenhuma rota da
// sandbox a deixa passar.
type team struct {
	h       faultyHarness
	clients map[string]*http.Client
	users   map[string]cp.User
	n       int
}

var everyone = []string{"dona", "membro", "maintainer", "de fora", "convidada", "admin", "auditor"}

// newTeam monta o cenário; edit liga maintainersEdit na organização.
func newTeam(t *testing.T, edit bool) *team {
	t.Helper()
	s := &team{h: newFaultyHarness(t), clients: map[string]*http.Client{}, users: map[string]cp.User{}}
	org := cp.Organization{Name: "Acme", Policy: cp.TeamPolicy{MaintainersEdit: edit, TeamAccounts: true, Recording: cp.RecordingRules{Enabled: new(true)}, Sharing: cp.Sharing{OutsideTeam: new(true), Drive: new(true)}}}
	if err := s.h.store.SetOrganization(context.Background(), org); err != nil {
		t.Fatal(err)
	}
	for _, name := range everyone {
		id := auth.Identity{Subject: name, Email: name + "@x.com", Name: name, Role: cp.RoleDev}
		switch name {
		case "admin":
			id.Role = cp.RoleAdmin
		case "auditor":
			id.Role = cp.RoleAuditor
		}
		s.clients[name] = s.h.login(t, id)
		s.users[name], _ = s.h.store.UpsertUser(context.Background(), cp.User{Subject: id.Subject, Email: id.Email, Name: id.Name, Role: id.Role})
	}
	return s
}

// fresh cria um time e um recurso de cada tipo da dona nele, e devolve o que
// trocar no caminho das rotas.
func (s *team) fresh(t *testing.T) map[string]string {
	t.Helper()
	ctx, store := context.Background(), s.h.store
	s.n++
	const plenty = 1_000_000 // este teste cria um de cada por rota e pessoa: nenhum limite pode pesar
	owner := s.users["dona"].ID
	id := func(kind string) string { return fmt.Sprintf("%s-%d", kind, s.n) }
	steps := []error{store.CreateTeam(ctx, cp.Team{ID: id("team"), Name: id("team"), Policy: cp.Unrestricted})}
	for name, role := range map[string]cp.TeamRole{"dona": cp.TeamMember, "membro": cp.TeamMember, "maintainer": cp.TeamMaintainer} {
		steps = append(steps, store.AddMember(ctx, id("team"), s.users[name].ID, role))
	}
	steps = append(steps,
		// A sandbox da dona veio de um trabalho da convidada, e está oferecida de volta.
		store.CreateSandbox(ctx, cp.Sandbox{ID: id("src"), OwnerID: s.users["convidada"].ID, Blueprint: "linux-claude", RepoURL: "https://gitlab.com/g/p", State: cp.StateRunning}, cp.Quota{}),
		store.PutHandoff(ctx, handoff(id("old"), id("src"), s.users["convidada"].ID, owner)),
		store.AcceptHandoff(ctx, id("old"), time.Now(), cp.Sandbox{ID: id("sbx"), OwnerID: owner, TeamID: id("team"), Blueprint: "linux-claude", RepoURL: "https://gitlab.com/g/p", State: cp.StateRunning, ProviderRef: "ref"}, cp.SandboxBrief{FromName: "Eva", Text: "r"}, cp.Quota{}),
		store.DeleteSandbox(ctx, id("src")),
		store.PutHandoff(ctx, handoff(id("hof"), id("sbx"), owner, s.users["convidada"].ID)),
		putSplit(ctx, store, cp.Split{ID: id("spl"), OwnerID: owner, TeamID: id("team"), State: cp.SplitRunning, Held: true, SplitData: cp.SplitData{Title: "t", Parts: []cp.SplitPart{{Key: "p1", State: cp.PartWaiting, Attempt: 1}}}}),
		invite(ctx, store, cp.SessionShare{ID: id("shr"), SandboxID: id("sbx"), Session: "s1", OwnerID: owner, UserID: s.users["convidada"].ID}),
		store.PutSuggestion(ctx, cp.Suggestion{ID: id("sug"), ShareID: id("shr"), Text: "x", Digest: "d", State: cp.SuggestionPending, CreatedAt: time.Now(), ExpiresAt: time.Now().Add(time.Hour)}, cp.SuggestionLimits{PendingPerShare: 1, PendingPerSession: 1, PerHour: plenty}),
		store.AddPrint(ctx, cp.Print{ID: id("prt"), SandboxID: id("sbx"), MediaType: "image/png", CreatedAt: time.Now()}, []byte("x"), nil, 1),
		store.CreateTrigger(ctx, cp.Trigger{ID: id("trg"), Provider: "gitlab", OwnerID: owner, TeamID: id("team"), Blueprint: "linux-claude"}),
		store.CreateTrigger(ctx, cp.Trigger{ID: id("sch"), Provider: cp.ProviderSchedule, OwnerID: owner, TeamID: id("team"), Blueprint: "linux-claude", RepoURL: "https://gitlab.com/g/p", PermissionMode: adapter.ModeAutonomous}),
		store.CreateTask(ctx, cp.Task{ID: id("tsk"), TriggerID: id("trg"), OwnerID: owner, Project: "g/p", State: cp.TaskStarting}),
		store.WaitTask(ctx, id("tsk"), cp.Wait{Detail: "sem vaga", Reason: cp.ReasonLimit}),
		store.CreateMemory(ctx, cp.Memory{ID: id("mem"), OwnerID: owner, TeamID: id("team"), Title: id("mem"), Summary: "s", Content: "c"}),
		store.CreateBlueprint(ctx, cp.Blueprint{ID: id("snap"), Name: "b", CreatedBy: owner, TeamID: id("team"), Private: true, Source: cp.BlueprintSnapshot, Image: "img", TemplateVolume: id("ra-tpl")}),
		store.StartRun(ctx, cp.BlueprintRun{ID: id("run"), BlueprintID: id("snap"), Kind: cp.RunTest, Reason: cp.RunByHand, State: cp.RunWaiting, ResponsibleID: owner, CreatedAt: time.Now()}, nil),
		store.CreateConnection(ctx, cp.Connection{ID: id("con"), OwnerID: owner, Provider: "gitlab", Name: id("con"), BaseURL: "https://gitlab.com", Username: "dona", Repositories: cp.AllRepos}, 0),
		store.CreateConnection(ctx, cp.Connection{ID: id("bot"), TeamID: id("team"), CreatedBy: owner, Provider: "gitlab", Name: id("bot"), BaseURL: "https://gitlab.com", Username: "acme-bot", Repositories: cp.RepoRule{Only: []string{"gitlab.com/g/p"}}}, 0),
		store.CreateAPIToken(ctx, cp.APIToken{ID: id("tok"), OwnerID: owner, Name: id("tok"), Scopes: []cp.Scope{cp.TasksRead}}, id("rat"), plenty),
		store.CreateWebhook(ctx, cp.Webhook{ID: id("whk"), Name: id("whk"), Scope: cp.WebhookTeam, OwnerID: owner, TeamID: id("team"), URL: "https://hooks.example.com/x", Host: "hooks.example.com", Events: []cp.EventType{cp.EventTaskFailed}, State: cp.WebhookActive}, plenty),
		store.AddDelivery(ctx, cp.Delivery{ID: "whd-1", WebhookID: id("whk"), EventID: id("evt"), Type: cp.EventPing, Status: cp.DeliveryFailed, Manual: true, Body: "{}", OwnerID: owner}, plenty),
		store.PutProposal(ctx, cp.BlueprintProposal{ID: id("prp"), SandboxID: id("sbx"), Name: "p"}),
		store.SaveProfileItem(ctx, cp.ProfileItem{
			ID: id("prf"), ProfileRef: cp.ProfileRef{Level: cp.ProfileTeam, TeamID: id("team")}, Kind: cp.ProfileSkill, Name: "deploy", Enabled: true,
			Version: 1, Files: map[string]string{"SKILL.md": skillText},
		}, cp.DefaultProfilePolicy),
		store.SaveProfileItem(ctx, cp.ProfileItem{
			ID: id("plb"), ProfileRef: cp.ProfileRef{Level: cp.ProfileTeam, TeamID: id("team")}, Kind: cp.ProfilePlaybook, Name: "p", Enabled: true,
			Version: 1, Files: cp.Playbook{Name: "p", Text: "faça"}.Files(),
		}, cp.DefaultProfilePolicy),
		store.SetFirstPrompt(ctx, id("sbx"), cp.FirstPrompt{Text: "faça"}),
	)
	steps = append(steps, store.CreateRecording(ctx, cp.Recording{ID: id("rec"), OwnerID: owner, SandboxID: id("sbx"), Session: "s1", StartedAt: time.Now(), KeepUntil: time.Now().Add(time.Hour)}))
	steps = append(steps, store.CreateMCPServer(ctx, cp.MCPServer{
		ID: id("mcp"), ProfileRef: cp.ProfileRef{Level: cp.ProfileTeam, TeamID: id("team")}, Name: "docs", Description: "d", URL: "https://mcp.example.com/v1", SavedBy: owner,
	}, 10))
	for _, v := range []cp.Variable{{ID: id("own"), OwnerID: owner, Repo: "gitlab.com/g/p", Name: strings.ToUpper(strings.ReplaceAll(id("own"), "-", "_"))}, {ID: id("var"), TeamID: id("team"), Name: "TOKEN"}} {
		_, _, err := store.PutVariable(ctx, v, plenty)
		steps = append(steps, err)
	}
	for _, err := range steps {
		if err != nil {
			t.Fatal(err)
		}
	}
	return map[string]string{
		"/sandboxes/": id("sbx"), "/triggers/": id("trg"), "/tasks/": id("tsk"), "/schedules/": id("sch"), "/memories/": id("mem"),
		"/blueprints/": id("snap"), "/blueprint-proposals/": id("prp"), "/teams/": id("team"), "/connections/": id("con"),
		"/variables/": id("own"), "/tokens/": id("tok"), "/webhooks/": id("whk"), "/profiles/": id("team"), "/profile-items/": id("prf"), "/mcp-servers/": id("mcp"),
		"/shared-sessions/": id("shr"), "/handoffs/": id("hof"), "/recordings/": id("rec"), "/splits/": id("spl"), "{part}": "p1", "{shareId}": id("shr"), "{suggestionId}": id("sug"), "{bot}": id("bot"), "{run}": id("run"), "{print}": id("prt"),
	}
}

func putSplit(ctx context.Context, store cp.SplitStore, s cp.Split) error {
	_, err := store.PutSplit(ctx, s)
	return err
}

func handoff(id, sandboxID, ownerID, userID string) cp.Handoff {
	return cp.Handoff{ID: id, SandboxID: sandboxID, OwnerID: ownerID, UserID: userID, Title: "t", Branch: "main", Commit: strings.Repeat("a", 40), Summary: "r", CreatedAt: time.Now(), ExpiresAt: time.Now().Add(time.Hour)}
}

// invite grava um convite de uma hora, para ver e sugerir.
func invite(ctx context.Context, store cp.ShareStore, o cp.SessionShare) error {
	o.Level, o.CreatedAt = cp.ShareSuggest, time.Now()
	o.ExpiresAt = o.CreatedAt.Add(time.Hour)
	_, err := store.PutSessionShares(ctx, []cp.SessionShare{o}, 10)
	return err
}

const (
	allRepos  = `{"all":true,"only":[]}`
	sameRepos = `{"all":true,"only":[],"previous":` + allRepos + `}`
)

const mcpBody = `{"name":"novo","description":"d","url":"https://mcp.example.com/v1","headers":[],"tools":[],"enabled":true,"unattended":false}`

const schedule = `{"name":"n","repoUrl":"https://gitlab.com/g/p","blueprint":"linux-claude","instructions":"i","cron":"0 9 * * *","timeZone":"UTC","teamId":"{team}"}`

// routeAccess é quem passa em cada rota que recebe um id. Para os demais, o
// recurso não existe.
var routeAccess = map[string]struct {
	body string
	who  []string
}{
	"GET /sandboxes/{id}":                                     {"", []string{"dona", "membro", "maintainer", "admin"}},
	"GET /sandboxes/{id}/changes":                             {"", []string{"dona"}},
	"GET /sandboxes/{id}/prints":                              {"", []string{"dona"}},
	"GET /sandboxes/{id}/prints/{print}":                      {"", []string{"dona"}},
	"GET /sandboxes/{id}/prints/{print}/thumbnail":            {"", []string{"dona"}},
	"GET /sandboxes/{id}/print-targets":                       {"", []string{"dona"}},
	"POST /sandboxes/{id}/prints/{print}/publish":             {`{"number":1,"audience":"project"}`, []string{"dona"}},
	"DELETE /sandboxes/{id}/prints/{print}":                   {"", []string{"dona"}},
	"PATCH /sandboxes/{id}":                                   {`{"title":"x"}`, []string{"dona"}},
	"POST /sandboxes/{id}/suspend":                            {"", []string{"dona", "maintainer", "admin"}},
	"POST /sandboxes/{id}/resume":                             {"", []string{"dona"}},
	"DELETE /sandboxes/{id}":                                  {"", []string{"dona", "maintainer", "admin"}},
	"POST /sandboxes/{id}/blueprints":                         {`{"name":"x"}`, []string{"dona"}},
	"POST /sandboxes/{id}/merge-requests":                     {`{"title":"x"}`, []string{"dona"}},
	"GET /sandboxes/{id}/editor":                              {"", []string{"dona"}},
	"GET /sandboxes/{id}/web-editor":                          {"", []string{"dona"}},
	"POST /sandboxes/{id}/previews":                           {`{"port":3000}`, []string{"dona"}},
	"POST /sandboxes/{id}/sessions":                           {`{"name":"s"}`, []string{"dona"}},
	"DELETE /sandboxes/{id}/sessions/{name}":                  {"", []string{"dona"}},
	"GET /sandboxes/{id}/sessions/{name}/terminal":            {"", []string{"dona"}},
	"POST /sandboxes/{id}/uploads":                            {"", []string{"dona"}},
	"GET /sandboxes/{id}/handoff":                             {"", []string{"dona"}},
	"POST /sandboxes/{id}/handoff":                            {`{"email":"membro@x.com","branch":"main","commit":"a","summary":"r"}`, []string{"dona"}},
	"DELETE /sandboxes/{id}/handoff":                          {"", []string{"dona"}},
	"GET /sandboxes/{id}/brief":                               {"", []string{"dona"}},
	"GET /sandboxes/{id}/prompt":                              {"", []string{"dona"}},
	"GET /splits/{id}":                                        {"", []string{"dona"}},
	"POST /splits/{id}/confirm":                               {"{}", []string{"dona"}},
	"POST /splits/{id}/continue":                              {"", []string{"dona"}},
	"POST /splits/{id}/cancel":                                {"", []string{"dona"}},
	"POST /splits/{id}/separate":                              {"", []string{"dona"}},
	"DELETE /splits/{id}":                                     {"", []string{"dona"}},
	"POST /splits/{id}/parts/{part}/retry":                    {"", []string{"dona"}},
	"POST /splits/{id}/parts/{part}/skip":                     {"", []string{"dona"}},
	"POST /splits/{id}/parts/{part}/finish":                   {"", []string{"dona"}},
	"POST /handoffs/{id}/accept":                              {`{}`, []string{"convidada"}},
	"POST /handoffs/{id}/refuse":                              {"", []string{"convidada"}},
	"GET /sandboxes/{id}/sessions/{name}/shares":              {"", []string{"dona"}},
	"POST /sandboxes/{id}/sessions/{name}/shares":             {`{"email":"membro@x.com","seconds":3600}`, []string{"dona"}},
	"DELETE /sandboxes/{id}/sessions/{name}/shares":           {"", []string{"dona"}},
	"DELETE /sandboxes/{id}/shares/{shareId}":                 {"", []string{"dona"}},
	"PUT /sandboxes/{id}/sessions/{name}/shares/access":       {`{"shareId":"{share}","changes":true,"attachments":false}`, []string{"dona"}},
	"GET /shared-sessions/{id}/changes":                       {"", []string{"convidada"}},
	"GET /shared-sessions/{id}/attachments":                   {"", []string{"convidada"}},
	"GET /shared-sessions/{id}/attachments/{file}":            {"", []string{"convidada"}},
	"POST /sandboxes/{id}/shares/{shareId}/control":           {`{"seconds":600}`, []string{"dona"}},
	"DELETE /sandboxes/{id}/shares/{shareId}/control":         {"", []string{"dona"}},
	"POST /shared-sessions/{id}/preview":                      {"", []string{"convidada"}},
	"GET /shared-sessions/{id}/control":                       {"", []string{"convidada"}},
	"DELETE /shared-sessions/{id}/control":                    {"", []string{"convidada"}},
	"GET /shared-sessions/{id}/terminal":                      {"", []string{"convidada"}},
	"POST /shared-sessions/{id}/suggestions":                  {`{"text":"x"}`, []string{"convidada"}},
	"GET /shared-sessions/{id}/suggestions":                   {"", []string{"convidada"}},
	"DELETE /shared-sessions/{id}/suggestions/{suggestionId}": {"", []string{"convidada"}},
	"POST /sandboxes/{id}/suggestions/{suggestionId}/accept":  {`{"digest":"d"}`, []string{"dona"}},
	"POST /sandboxes/{id}/suggestions/{suggestionId}/refuse":  {"", []string{"dona"}},
	// A gravação é só da dona: nem quem acompanhou nem quem administra.
	"GET /sandboxes/{id}/sessions/{name}/recording":      {"", []string{"dona"}},
	"POST /sandboxes/{id}/sessions/{name}/recording":     {"", []string{"dona"}},
	"DELETE /sandboxes/{id}/sessions/{name}/recording":   {"", []string{"dona"}},
	"GET /recordings/{id}/content":                       {"", []string{"dona"}},
	"GET /recordings/{id}/download":                      {"", []string{"dona"}},
	"DELETE /recordings/{id}":                            {"", []string{"dona"}},
	"GET /triggers/{id}/webhook":                         {"", []string{"dona"}},
	"PATCH /triggers/{id}":                               {`{"instructions":"x"}`, []string{"dona"}},
	"DELETE /triggers/{id}":                              {"", []string{"dona", "maintainer", "admin"}},
	"GET /triggers/{id}/boards":                          {"", []string{"dona"}},
	"GET /triggers/{id}/print-audience":                  {"", []string{"dona"}},
	"GET /triggers/{id}/reviews":                         {"", []string{"dona", "membro", "maintainer"}},
	"POST /triggers/{id}/flow/check":                     {`{"boardId":"1"}`, []string{"dona"}},
	"PUT /triggers/{id}/flow":                            {`{"boardId":"1","stages":{"queue":"x"}}`, []string{"dona"}},
	"DELETE /triggers/{id}/flow":                         {"", []string{"dona"}},
	"POST /triggers/{id}/queue/cancel":                   {"", []string{"dona", "maintainer", "admin"}},
	"POST /triggers/{id}/queue/confirm":                  {"", []string{"dona"}},
	"POST /tasks/{id}/cancel":                            {"", []string{"dona", "maintainer", "admin"}},
	"POST /tasks/{id}/confirm":                           {"", []string{"dona"}},
	"PUT /schedules/{id}":                                {schedule, []string{"dona"}},
	"POST /schedules/{id}/run":                           {"", []string{"dona"}},
	"DELETE /schedules/{id}":                             {"", []string{"dona", "maintainer", "admin"}},
	"GET /memories/{id}":                                 {"", []string{"dona", "membro", "maintainer"}},
	"PUT /memories/{id}":                                 {`{"title":"t","summary":"s","content":"c"}`, []string{"dona"}},
	"DELETE /memories/{id}":                              {"", []string{"dona", "maintainer"}},
	"GET /blueprints/{id}":                               {"", []string{"dona", "membro", "maintainer"}},
	"PUT /blueprints/{id}":                               {`{"devcontainer":"{}"}`, []string{"dona"}},
	"DELETE /blueprints/{id}":                            {"", []string{"dona", "maintainer", "admin"}},
	"GET /blueprints/{id}/network":                       {"", []string{"dona", "membro", "maintainer"}},
	"GET /sandboxes/{id}/network":                        {"", []string{"dona"}},
	"PUT /blueprints/{id}/network":                       {`{"hosts":[]}`, []string{"dona"}},
	"DELETE /blueprints/{id}/network":                    {"", []string{"dona"}},
	"POST /blueprints/{id}/duplicate":                    {"", []string{"dona", "membro", "maintainer"}},
	"DELETE /blueprints/{id}/versions":                   {"", []string{"dona"}},
	"GET /blueprints/{id}/versions/{n}/findings":         {"", []string{"dona", "membro", "maintainer"}},
	"POST /blueprints/{id}/versions/{n}/scan":            {"", []string{"dona"}},
	"GET /blueprints/{id}/upkeep":                        {"", []string{"dona", "membro", "maintainer"}},
	"PUT /blueprints/{id}/upkeep":                        {`{"test":true}`, []string{"dona"}},
	"GET /blueprints/{id}/workspace":                     {"", []string{"dona"}},
	"GET /blueprints/{id}/runs":                          {"", []string{"dona", "membro", "maintainer"}},
	"GET /blueprints/{id}/runs/{run}":                    {"", []string{"dona", "membro", "maintainer"}},
	"POST /blueprints/{id}/runs":                         {`{"kind":"test"}`, []string{"dona"}},
	"DELETE /blueprints/{id}/runs/{run}":                 {"", []string{"dona"}},
	"POST /blueprint-proposals/{id}/approve":             {`{"name":"x"}`, []string{"dona"}},
	"DELETE /blueprint-proposals/{id}":                   {"", []string{"dona"}},
	"PATCH /connections/{id}":                            {`{"name":"x"}`, []string{"dona"}},
	"DELETE /connections/{id}":                           {"", []string{"dona"}},
	"GET /connections/{id}/permissions":                  {"", []string{"dona"}},
	"GET /connections/{id}/usage":                        {"", []string{"dona"}},
	"DELETE /tokens/{id}":                                {"", []string{"dona", "admin"}},
	"PATCH /webhooks/{id}":                               {`{"name":"x"}`, []string{"dona"}},
	"DELETE /webhooks/{id}":                              {"", []string{"dona", "maintainer", "admin"}},
	"POST /webhooks/{id}/secret":                         {"", []string{"dona"}},
	"POST /webhooks/{id}/ping":                           {"", []string{"dona"}},
	"GET /webhooks/{id}/deliveries":                      {"", []string{"dona"}},
	"POST /webhooks/{id}/deliveries/{deliveryId}/resend": {"", []string{"dona"}},
	"GET /teams/{id}":                                    {"", []string{"dona", "membro", "maintainer", "admin"}},
	"PUT /teams/{id}":                                    {`{"name":"{team}"}`, []string{"admin"}},
	"DELETE /teams/{id}":                                 {"", []string{"admin"}},
	"GET /teams/{id}/members":                            {"", []string{"dona", "membro", "maintainer", "admin"}},
	"POST /teams/{id}/members":                           {`{"email":"de fora@x.com","role":"member"}`, []string{"maintainer", "admin"}},
	"PUT /teams/{id}/members/{userId}":                   {`{"role":"member"}`, []string{"maintainer", "admin"}},
	"DELETE /teams/{id}/members/{userId}":                {"", []string{"maintainer", "admin"}},
	"GET /teams/{id}/budget":                             {"", []string{"maintainer", "admin", "auditor"}},
	"PUT /teams/{id}/budget":                             {`{"amount":1}`, []string{"admin"}},
	"DELETE /teams/{id}/budget":                          {"", []string{"admin"}},
	"GET /sandboxes/{id}/cost":                           {"", []string{"dona"}},
	// O perfil do time; o pessoal e o da organização estão em TestPerfisPelaAPI.
	"GET /profiles/{level}":                      {"", []string{"dona", "membro", "maintainer", "admin"}},
	"PUT /profiles/{level}/instructions":         {`{"text":"x","version":0}`, []string{"admin"}},
	"POST /profiles/{level}/skills":              {`{"files":{"SKILL.md":"---\nname: x\ndescription: d\n---\n"}}`, []string{"admin"}},
	"POST /profiles/{level}/imports":             {"x", []string{"admin"}},
	"POST /profiles/{level}/playbooks":           {`{"name":"p","text":"faça"}`, []string{"admin"}},
	"PUT /profile-items/{id}/playbook":           {`{"version":1,"playbook":{"name":"p","text":"faça"}}`, []string{"admin"}},
	"POST /profile-items/{id}/render":            {`{}`, []string{"dona", "membro", "maintainer", "admin"}},
	"GET /profile-items/{id}/uses":               {"", []string{"dona", "membro", "maintainer", "admin"}},
	"GET /profile-items/{id}":                    {"", []string{"dona", "membro", "maintainer", "admin"}},
	"GET /profile-items/{id}/versions":           {"", []string{"dona", "membro", "maintainer", "admin"}},
	"PUT /profile-items/{id}":                    {`{"version":1,"files":{"SKILL.md":"---\nname: x\ndescription: d\n---\n"}}`, []string{"admin"}},
	"PUT /profile-items/{id}/state":              {`{"enabled":true,"required":true}`, []string{"admin"}},
	"POST /profile-items/{id}/restore":           {`{"version":1}`, []string{"admin"}},
	"DELETE /profile-items/{id}":                 {"", []string{"admin"}},
	"PUT /profile-items/{id}/dismissed":          {`{"dismissed":true}`, []string{"dona", "membro", "maintainer", "admin"}},
	"GET /profiles/{level}/mcp-servers":          {"", []string{"dona", "membro", "maintainer", "admin"}},
	"POST /profiles/{level}/mcp-servers":         {mcpBody, []string{"maintainer", "admin"}},
	"PUT /mcp-servers/{id}":                      {mcpBody, []string{"maintainer", "admin"}},
	"DELETE /mcp-servers/{id}":                   {"", []string{"maintainer", "admin"}},
	"POST /mcp-servers/{id}/test":                {"", []string{"maintainer", "admin"}},
	"PUT /mcp-servers/{id}/issuer":               {`{"issuer":"https://login.example.com"}`, []string{"maintainer", "admin"}},
	"POST /mcp-servers/{id}/login":               {"", []string{"dona", "membro", "maintainer", "admin"}},
	"GET /teams/{id}/profile-policy":             {"", []string{"dona", "membro", "maintainer", "admin"}},
	"PUT /teams/{id}/profile-policy":             {`{"personalSkills":true,"commands":false,"personalPlaybooks":true,"personalMcp":true,"mcpLogins":true}`, []string{"admin"}},
	"GET /sandboxes/{id}/profile":                {"", []string{"dona"}},
	"POST /sandboxes/{id}/profile":               {"", []string{"dona"}},
	"GET /connections/{id}/repositories":         {"", []string{"dona"}},
	"POST /connections/{id}/repositories/impact": {allRepos, []string{"dona"}},
	"GET /teams/{id}/repositories":               {"", []string{"dona", "membro", "maintainer", "admin"}},
	"PUT /teams/{id}/repositories":               {sameRepos, []string{"admin"}},
	"POST /teams/{id}/repositories/impact":       {allRepos, []string{"admin"}},
	// Os destinos do time: quem é dele vê; quem administra a rede encerra.
	"GET /teams/{id}/network": {"", []string{"dona", "membro", "maintainer", "admin"}},
	// As contas de código do time: os membros veem e procuram, sem mudar nada.
	"DELETE /variables/{id}":                                          {"", []string{"dona"}},
	"PUT /sandboxes/{id}/variables/{name}":                            {"", []string{"dona"}},
	"DELETE /sandboxes/{id}/variables/{name}":                         {"", []string{"dona"}},
	"GET /sandboxes/{id}/variables":                                   {"", []string{"dona"}},
	"GET /teams/{id}/variables":                                       {"", []string{"dona", "membro", "maintainer", "admin"}},
	"PUT /teams/{id}/variables":                                       {`{"name":"NOVA","value":"v"}`, []string{"maintainer", "admin"}},
	"DELETE /teams/{id}/variables/{variableId}":                       {"", []string{"maintainer", "admin"}},
	"GET /teams/{id}/connections":                                     {"", []string{"dona", "membro", "maintainer", "admin"}},
	"POST /teams/{id}/connections":                                    {`{"provider":"gitlab","token":"t","repositories":{"all":false,"only":["g/p"]}}`, []string{"maintainer", "admin"}},
	"PATCH /teams/{id}/connections/{connectionId}":                    {`{"name":"x"}`, []string{"maintainer", "admin"}},
	"DELETE /teams/{id}/connections/{connectionId}":                   {"", []string{"maintainer", "admin"}},
	"GET /teams/{id}/connections/{connectionId}/permissions":          {"", []string{"maintainer", "admin"}},
	"GET /teams/{id}/connections/{connectionId}/usage":                {"", []string{"maintainer", "admin"}},
	"GET /teams/{id}/connections/{connectionId}/repositories":         {"", []string{"dona", "membro", "maintainer", "admin"}},
	"GET /teams/{id}/installations":                                   {"", []string{"maintainer", "admin"}},
	"GET /teams/{id}/installations/{installationId}/repositories":     {"", []string{"maintainer", "admin"}},
	"POST /teams/{id}/installations":                                  {`{"appId":"x","installationId":1,"repositories":{"all":false,"only":["acme/api"]}}`, []string{"maintainer", "admin"}},
	"PUT /teams/{id}/connections/{connectionId}/installation":         {`{"appId":"x","installationId":1,"repositories":{"all":false,"only":["acme/api"],"previous":{"all":false,"only":[]}}}`, []string{"maintainer", "admin"}},
	"POST /teams/{id}/connections/{connectionId}/repositories/impact": {`{"all":false,"only":[]}`, []string{"maintainer", "admin"}},
}

// playbookOnly são as rotas de um item que só existem para um playbook.
var playbookOnly = []string{"PUT /profile-items/{id}/playbook", "POST /profile-items/{id}/render", "GET /profile-items/{id}/uses"}

// editorRoutes são as que o maintainer também passa quando maintainersEdit está ligada.
var editorRoutes = []string{
	"PATCH /sandboxes/{id}",
	"POST /sandboxes/{id}/resume",
	"POST /triggers/{id}/queue/confirm",
	"POST /tasks/{id}/confirm",
	"GET /triggers/{id}/print-audience",
	"PATCH /triggers/{id}",
	"PUT /schedules/{id}",
	"POST /schedules/{id}/run",
	"PUT /memories/{id}",
	"PUT /blueprints/{id}",
	"PUT /blueprints/{id}/network",
	"DELETE /blueprints/{id}/network",
	"DELETE /blueprints/{id}/versions",
	"POST /blueprints/{id}/versions/{n}/scan",
	"PUT /blueprints/{id}/upkeep",
	"GET /blueprints/{id}/workspace",
	"POST /blueprints/{id}/runs",
	"DELETE /blueprints/{id}/runs/{run}",
	"PUT /profiles/{level}/instructions",
	"POST /profiles/{level}/skills",
	"POST /profiles/{level}/imports",
	"POST /profiles/{level}/playbooks",
	"PUT /profile-items/{id}/playbook",
	"PUT /profile-items/{id}",
	"PUT /profile-items/{id}/state",
	"POST /profile-items/{id}/restore",
	"DELETE /profile-items/{id}",
}

// adminRoutes recebem o id de algo da organização: 403 para quem não administra.
var adminRoutes = []string{
	"PUT /agents/custom/{id}", "DELETE /agents/custom/{id}", "PUT /access/providers/{id}", "DELETE /access/providers/{id}",
	"PUT /access/people/{id}", "POST /access/people/{id}/password", "DELETE /access/people/{id}/logins", "DELETE /access/people/{id}/second-factor", "DELETE /network/hosts/{host}", "POST /network/requests/{id}/approve", "POST /network/requests/{id}/reject", "DELETE /network/grants/{blueprint}/{host}", "DELETE /teams/{id}/network/{host}", "DELETE /themes/{id}", "DELETE /image-exceptions/{id}",
	"PATCH /code-apps/{id}", "DELETE /code-apps/{id}",
	"PUT /chat/channels/{service}", "DELETE /chat/channels/{service}", "POST /chat/channels/{service}/test",
}

// otherRoutes não têm quem as recuse por pessoa, ou são testadas à parte.
var otherRoutes = map[string]string{
	"POST /agent-logins/{agent}/confirm":           "o login da própria pessoa; ver TestSoAPessoaRespondePeloLogin",
	"POST /agent-logins/{agent}/erase":             "o login da própria pessoa; ver TestSoAPessoaRespondePeloLogin",
	"POST /chat/accounts/{service}/code":           "liga a conta à própria pessoa; ver TestChatPelaAPI",
	"DELETE /chat/accounts/{service}":              "a conta da própria pessoa; ver TestChatPelaAPI",
	"DELETE /me/logins/{id}":                       "o login é procurado só entre os da pessoa; ver TestOndeEstouConectado",
	"DELETE /network/requests/{id}":                "o pedido é procurado só entre os de quem pede; ver TestPedidoDeDestinoPelaAPI",
	"PUT /secrets/{name}":                          "o nome é procurado só entre as variáveis de quem pede",
	"DELETE /secrets/{name}":                       "o nome é procurado só entre as variáveis de quem pede",
	"GET /themes/{id}/theme.css":                   "os temas são de toda a organização",
	"GET /shared-sessions/{id}/preview":            "responde páginas; ver TestPreviewDoConvitePelaAPI",
	"POST /sandboxes/{id}/editor":                  "a regra vem desligada; ver TestEditorPelaAPI",
	"DELETE /sandboxes/{id}/editor/{accessId}":     "o acesso é procurado só entre os da sandbox; ver TestEditorPelaAPI",
	"POST /sandboxes/{id}/web-editor":              "a regra vem desligada; ver TestEditorNoNavegadorPelaAPI",
	"DELETE /sandboxes/{id}/web-editor":            "só o dono; ver TestEditorNoNavegadorPelaAPI",
	"GET /web-editors/{id}/open":                   "responde páginas; ver TestEditorNoNavegadorPelaAPI",
	"GET /sandboxes/{id}/previews/{port}":          "responde páginas; ver TestEnderecoFixoPassaPelaPlataforma",
	"GET /connection-authorizations/{id}":          "a autorização é procurada só entre as da sessão de quem pede; ver TestConectarPelaAplicacaoNaAPI",
	"POST /connection-authorizations/{id}/confirm": "a autorização é procurada só entre as da sessão de quem pede",
	"DELETE /connection-authorizations/{id}":       "a autorização é procurada só entre as da sessão de quem pede",
	"PATCH /mcp-servers/{id}/login":                "a conexão é procurada só entre as de quem pede; ver TestLoginNosServidoresMCPPelaAPI",
	"DELETE /mcp-servers/{id}/login":               "a conexão é procurada só entre as de quem pede; ver TestLoginNosServidoresMCPPelaAPI",
	"GET /mcp-authorizations/{id}":                 "a autorização é procurada só entre as da sessão de quem pede; ver TestLoginNosServidoresMCPPelaAPI",
}

// organizationRoutes não recebem id e são só de quem cuida da organização: 403
// para os demais.
var organizationRoutes = map[string]struct {
	body string
	who  []string
}{
	"GET /audit":                                 {"", []string{"admin", "auditor"}},
	"GET /audit/export":                          {"?format=csv", []string{"admin", "auditor"}},
	"GET /retention":                             {"", []string{"admin"}},
	"GET /organization/recordings":               {"", []string{"admin"}},
	"PUT /retention":                             {"{}", []string{"admin"}},
	"POST /retention/preview":                    {"{}", []string{"admin"}},
	"GET /budgets":                               {"", []string{"admin", "auditor"}},
	"PUT /budgets/price":                         {"{}", []string{"admin"}},
	"DELETE /budgets/price":                      {"", []string{"admin"}},
	"PUT /organization":                          {`{"name":"x"}`, []string{"admin"}},
	"GET /organization/repositories":             {"", []string{"admin"}},
	"GET /organization/policy-file":              {"", []string{"admin"}},
	"POST /organization/policy-file/compare":     {`{"profile":"standard"}`, []string{"admin"}},
	"POST /organization/policy-file/apply":       {`{"profile":"standard"}`, []string{"admin"}},
	"PUT /organization/repositories":             {sameRepos, []string{"admin"}},
	"POST /organization/repositories/impact":     {allRepos, []string{"admin"}},
	"POST /teams":                                {`{"name":"x"}`, []string{"admin"}},
	"PUT /profile-policy":                        {"{}", []string{"admin"}},
	"GET /limits":                                {"", []string{"admin"}},
	"GET /policy/docker":                         {"", []string{"admin"}},
	"GET /policy/web-editor":                     {"", []string{"admin"}},
	"PUT /limits":                                {"{}", []string{"admin"}},
	"DELETE /limits":                             {"", []string{"admin"}},
	"POST /limits/preview":                       {"{}", []string{"admin"}},
	"PUT /agents":                                {"{}", []string{"admin"}},
	"DELETE /agents":                             {"", []string{"admin"}},
	"POST /agents/custom":                        {"{}", []string{"admin"}},
	"PUT /token-policy":                          {"{}", []string{"admin"}},
	"GET /access/tokens":                         {"", []string{"admin"}},
	"PUT /webhook-policy":                        {"{}", []string{"admin"}},
	"GET /themes":                                {"", []string{"admin"}},
	"POST /themes":                               {"{}", []string{"admin"}},
	"PUT /themes/active":                         {"{}", []string{"admin"}},
	"GET /access":                                {"", []string{"admin"}},
	"PATCH /access":                              {"{}", []string{"admin"}},
	"GET /access/providers":                      {"", []string{"admin"}},
	"POST /access/providers":                     {"{}", []string{"admin"}},
	"GET /access/scim/{provider}":                {"", []string{"admin"}},
	"PUT /access/scim/{provider}":                {"{}", []string{"admin"}},
	"POST /access/scim/{provider}/tokens":        {"{}", []string{"admin"}},
	"DELETE /access/scim/{provider}/tokens/{id}": {"", []string{"admin"}},
	"GET /access/groups/{provider}":              {"", []string{"admin"}},
	"PUT /access/groups/{provider}":              {"{}", []string{"admin"}},
	"GET /access/people":                         {"", []string{"admin"}},
	"GET /code-apps":                             {"", []string{"admin"}},
	"POST /code-apps":                            {"{}", []string{"admin"}},
	"POST /access/people":                        {"{}", []string{"admin"}},
	"GET /network/hosts":                         {"", []string{"admin"}},
	"POST /network/hosts":                        {"{}", []string{"admin"}},
	"GET /network/blocks":                        {"", []string{"admin"}},
	"GET /network/identity":                      {"", []string{"admin"}},
	"GET /network/grants":                        {"", []string{"admin"}},
	"POST /image-exceptions":                     {"{}", []string{"admin"}},
	"GET /image-security":                        {"", []string{"admin"}},
	"POST /image-security/signing-key/rotate":    {"{}", []string{"admin"}},
	"GET /image-cleanup":                         {"", []string{"admin"}},
	"PUT /image-cleanup":                         {"{}", []string{"admin"}},
	"DELETE /image-cleanup/leftovers":            {"", []string{"admin"}},
	"POST /image-cleanup/compact":                {"{}", []string{"admin"}},
	"GET /chat/channels":                         {"", []string{"admin"}},
}

// openRoutes atendem qualquer pessoa logada, e por que isso não mostra nem muda o
// que é de outra.
var openRoutes = map[string]string{
	"POST /editor/access":                   "vale o código, e não o login; ver TestEditorPelaAPI",
	"DELETE /editor/access":                 "vale a credencial, e não o login; ver TestEditorPelaAPI",
	"GET /editor/connect":                   "vale a credencial, e não o login; ver TestEditorPelaAPI",
	"GET /me":                               "a própria pessoa",
	"PUT /me/password":                      "a própria pessoa",
	"GET /me/logins":                        "só os da própria pessoa; ver TestOndeEstouConectado",
	"DELETE /me/logins":                     "só os da própria pessoa",
	"GET /me/login":                         "o login do pedido",
	"POST /me/login/activity":               "o login do pedido",
	"GET /me/second-factor":                 "só o da própria pessoa; ver TestSegundoFatorNoLogin",
	"POST /me/second-factor":                "só o da própria pessoa, com a senha e o código",
	"POST /me/second-factor/confirm":        "só o da própria pessoa",
	"POST /me/second-factor/recovery-codes": "só os da própria pessoa, com a senha e o código",
	"POST /me/second-factor/disable":        "só o da própria pessoa, com a senha e o código",
	"GET /sandboxes":                        "só as que a pessoa alcança; ver TestListasPorPessoa",
	"GET /triggers":                         "só os que a pessoa alcança; ver TestListasPorPessoa",
	"GET /print-audience":                   "um repositório que a conta da própria pessoa alcança; ver TestProjetoQueFicaMaisAberto",
	"GET /schedules":                        "só os que a pessoa alcança; ver TestListasPorPessoa",
	"GET /memories":                         "só as que a pessoa alcança; ver TestListasPorPessoa",
	"GET /teams":                            "só os que a pessoa alcança; ver TestListasPorPessoa",
	"GET /tasks":                            "só as que a pessoa alcança; ver TestTarefaDizQuemAAcompanha",
	"GET /queue":                            "só o que espera nos gatilhos que a pessoa pode parar; ver TestFilaPorPessoa",
	"GET /shared-sessions":                  "só os convites da pessoa; ver TestConviteSoApareceParaQuemORecebeu",
	"GET /recordings":                       "só as da pessoa; ver TestGravarPelaAPI",
	"GET /splits":                           "só as da própria pessoa; ver TestQuemVeEQuemMexe, em splits",
	"GET /splits/room":                      "a conta das sandboxes da própria pessoa; ver TestContaDasSandboxes, em splits",
	"POST /splits":                          "cria para a própria pessoa; ver TestQuemVeEQuemMexe, em splits",
	"GET /handoffs":                         "só as ofertas à pessoa; ver TestConviteSoApareceParaQuemORecebeu",
	"GET /blueprints":                       "os da instalação e os que a pessoa alcança",
	"GET /image-exceptions":                 "as da organização, as dos agentes e as dos blueprints que a pessoa alcança",
	"GET /blueprint-proposals":              "só as das sandboxes da pessoa",
	"POST /sandboxes":                       "cria para a própria pessoa; ver TestQuemCria",
	"POST /triggers":                        "cria para a própria pessoa; ver TestQuemCria",
	"POST /schedules":                       "cria para a própria pessoa; ver TestQuemCria",
	"POST /memories":                        "cria para a própria pessoa; ver TestQuemCria",
	"GET /memory-settings":                  "a escolha da própria pessoa",
	"PUT /memory-settings":                  "a escolha da própria pessoa",
	"GET /profile-preview":                  "o perfil da própria pessoa",
	"GET /playbooks":                        "os da pessoa, dos times dela e da organização; ver TestPlaybooksPelaAPI",
	"GET /playbook-examples":                "os exemplos que vêm com a plataforma",
	"GET /variables":                        "só os nomes das variáveis da pessoa",
	"PUT /variables":                        "guarda uma variável da própria pessoa",
	"GET /secrets":                          "só os nomes das variáveis da pessoa",
	"GET /mcp-logins":                       "só as conexões da pessoa; ver TestLoginNosServidoresMCPPelaAPI",
	"GET /connections":                      "só as contas da pessoa",
	"POST /connections":                     "conecta uma conta à própria pessoa",
	"GET /connections/match":                "procura só entre as contas da pessoa",
	"POST /connection-authorizations":       "começa a conectar uma conta à própria pessoa",
	"GET /connections/servers":              "os servidores de código da instalação",
	"GET /tokens":                           "só os da pessoa",
	"POST /tokens":                          "cria para a própria pessoa",
	"GET /webhooks":                         "só os que a pessoa alcança",
	"POST /webhooks":                        "cria para a própria pessoa",
	"GET /notifications":                    "o canal da própria pessoa",
	"PUT /notifications/google-chat":        "o canal da própria pessoa",
	"DELETE /notifications/google-chat":     "o canal da própria pessoa",
	"GET /policy":                           "as regras que valem para todos",
	"GET /profile-policy":                   "as regras que valem para todos",
	"GET /token-policy":                     "as regras que valem para todos",
	"GET /webhook-policy":                   "as regras que valem para todos",
	"GET /organization":                     "o nome e as regras que valem para todos",
	"GET /agents":                           "os agentes homologados",
	"GET /openapi.json":                     "a especificação da API",
	"GET /network/requests":                 "só os da pessoa, para quem não administra; ver TestPedidoDeDestinoPelaAPI",
	"POST /network/requests":                "pede por um blueprint que a pessoa usa ou por um time dela; ver TestQuemPodePedir e TestQuemPedePeloTime",
	"GET /usage":                            "o próprio uso; o de um time e o da organização, em TestQuemVeCadaUso",
	"GET /usage/export":                     "o próprio uso; o de um time e o da organização, em TestQuemVeCadaUso",
	"GET /agent-logins":                     "os logins da própria pessoa, em TestSoAPessoaRespondePeloLogin",
	"GET /chat/accounts":                    "as contas de chat da própria pessoa",
}

// Toda rota do servidor está em uma das tabelas acima, e só em uma. Uma rota nova
// sem linha aqui falha: quem a escreve diz quem passa. O que um token de API
// alcança tem a tabela dele, em TestRotasEEscopos.
func TestTodaRotaTemAcessoDefinido(t *testing.T) {
	known := map[string]int{}
	for name := range routeAccess {
		known[name]++
	}
	for name := range otherRoutes {
		known[name]++
	}
	for _, name := range adminRoutes {
		known[name]++
	}
	for name := range organizationRoutes {
		known[name]++
	}
	for name := range openRoutes {
		known[name]++
	}
	for _, rt := range everyRoute(t) {
		name := strings.Replace(rt.pattern, "/api/v1", "", 1)
		if n := known[name]; n != 1 {
			t.Errorf("%s está em %d tabelas de quem passa; precisa estar em uma", name, n)
		}
		if _, open := openRoutes[name]; open && (rt.action != "" || strings.Contains(name, "{")) {
			t.Errorf("%s exige uma ação ou recebe um id: não é aberta a todos", name)
		}
		delete(known, name)
	}
	for name := range known {
		t.Errorf("%s está nas tabelas e não no servidor", name)
	}
}

func TestQuemPassaEmCadaRota(t *testing.T) {
	for name, edit := range map[string]bool{"de fábrica": false, "com maintainersEdit": true} {
		t.Run(name, func(t *testing.T) { checkRoutes(t, edit) })
	}
}

// routesPerTeam é de quantas em quantas rotas o cenário recomeça. Cada chamada cria o que vai
// usar, e o banco de memória percorre tudo o que já há: num cenário só, o custo é quadrático.
const routesPerTeam = 10

func checkRoutes(t *testing.T, edit bool) {
	s, checked := newTeam(t, edit), 0
	finish := func() { s.h.auto.Wait(); s.h.svc.Wait() }
	call := func(name, path, body string, who string) (int, string) {
		method, _, _ := strings.Cut(name, " ")
		return do(t, s.clients[who], method, s.h.ts.URL+"/api/v1"+path, body, csrf)
	}
	for name, rule := range routeAccess {
		if checked++; checked%routesPerTeam == 0 {
			finish()
			s = newTeam(t, edit)
		}
		for _, who := range everyone {
			ids := s.fresh(t)
			_, path, _ := strings.Cut(name, " ")
			if slices.Contains(playbookOnly, name) {
				ids["/profile-items/"] = fmt.Sprintf("plb-%d", s.n)
			}
			for prefix, id := range ids {
				if strings.HasPrefix(path, prefix) {
					path = strings.NewReplacer("{id}", id, "{level}", id).Replace(path)
				}
			}
			path = strings.NewReplacer("{name}", "s1", "{file}", "a.txt", "{run}", ids["{run}"], "{print}", ids["{print}"], "{n}", "0", "{deliveryId}", "whd-1", "{installationId}", "1", "{connectionId}", fmt.Sprintf("bot-%d", s.n), "{variableId}", fmt.Sprintf("var-%d", s.n), "{shareId}", ids["{shareId}"], "{suggestionId}", ids["{suggestionId}"], "{part}", ids["{part}"], "{userId}", s.users["membro"].ID).Replace(path)
			status, body := call(name, path, strings.NewReplacer("{team}", ids["/teams/"], "{share}", ids["{shareId}"]).Replace(rule.body), who)
			// A convidada é de fora do time: a política recusa o controle, e a rota, não.
			// E as permissões do convite, que nascem desligadas, respondem que ele não as tem.
			byPolicy := strings.Contains(body, `"code":"drive_not_allowed"`) || strings.Contains(body, `"code":"access_not_given"`)
			refused := status == http.StatusForbidden && !byPolicy || strings.Contains(body, `"code":"not_found"`)
			allowed := slices.Contains(rule.who, who) || edit && who == "maintainer" && slices.Contains(editorRoutes, name)
			switch {
			case allowed && refused:
				t.Errorf("%s, %s deveria passar: %d %s", name, who, status, body)
			case !allowed && (status != http.StatusNotFound || !refused):
				t.Errorf("%s, %s deveria ver 404: %d %s", name, who, status, body)
			}
		}
	}
	for _, name := range adminRoutes {
		_, path, _ := strings.Cut(name, " ")
		path = strings.NewReplacer("{id}", "x", "{host}", "x", "{service}", "slack").Replace(path)
		for _, who := range everyone {
			if status, body := call(name, path, `{}`, who); (status == http.StatusForbidden) == (who == "admin") {
				t.Errorf("%s, %s: %d %s", name, who, status, body)
			}
		}
	}
	for name, rule := range organizationRoutes {
		_, path, _ := strings.Cut(name, " ")
		path = strings.ReplaceAll(path, "{provider}", cp.SSOProvider)
		if strings.HasPrefix(rule.body, "?") {
			path, rule.body = path+rule.body, "" // o que a leitura exige vai no endereço
		}
		for _, who := range everyone {
			if slices.Contains(rule.who, who) && !strings.HasPrefix(name, "GET ") {
				continue // mudaria a organização no meio do teste
			}
			want := http.StatusForbidden
			if slices.Contains(rule.who, who) {
				want = http.StatusOK
			}
			if status, body := call(name, path, rule.body, who); status != want {
				t.Errorf("%s, %s: %d %s", name, who, status, body)
			}
		}
	}
	finish()
}

// O convite aparece para quem o recebeu, e só para ele: nem para o time, nem para
// quem administra. A sandbox continua fora da lista de quem foi convidado.
func TestConviteSoApareceParaQuemORecebeu(t *testing.T) {
	s := newTeam(t, false)
	s.fresh(t)
	for _, who := range everyone {
		_, body := do(t, s.clients[who], http.MethodGet, s.h.ts.URL+"/api/v1/shared-sessions", "", nil)
		if strings.Contains(body, "shr-1") != (who == "convidada") {
			t.Errorf("%s: %s", who, body)
		}
		_, body = do(t, s.clients[who], http.MethodGet, s.h.ts.URL+"/api/v1/handoffs", "", nil)
		if strings.Contains(body, "hof-1") != (who == "convidada") || strings.Contains(body, "sbx-1") {
			t.Errorf("ofertas de %s: %s", who, body)
		}
	}
}

// As listas trazem o que cada pessoa alcança, com o que ela pode fazer.
func TestListasPorPessoa(t *testing.T) {
	s := newTeam(t, false)
	s.fresh(t)
	for path, who := range map[string][]string{
		"/sandboxes": {"dona", "membro", "maintainer", "admin"},
		"/triggers":  {"dona", "membro", "maintainer"},
		"/schedules": {"dona", "membro", "maintainer"},
		"/memories":  {"dona", "membro", "maintainer"},
		"/teams":     {"dona", "membro", "maintainer", "admin"},
	} {
		for _, name := range everyone {
			status, body := do(t, s.clients[name], http.MethodGet, s.h.ts.URL+"/api/v1"+path, "", nil)
			sees := !strings.Contains(body, `"results":[]`)
			if status != http.StatusOK || sees != slices.Contains(who, name) || sees && !strings.Contains(body, `"can":["`) {
				t.Errorf("%s, %s: %d %s", path, name, status, body)
			}
		}
	}
	// O detalhe e a lista dizem o mesmo sobre o blueprint.
	for name, want := range map[string]string{"dona": `"can":["blueprint:delete","blueprint:edit","blueprint:lend","blueprint:network","blueprint:view"]`, "membro": `"can":["blueprint:view"]`} {
		if _, body := do(t, s.clients[name], http.MethodGet, s.h.ts.URL+"/api/v1/blueprints/snap-1", "", nil); !strings.Contains(body, want) {
			t.Errorf("blueprint, %s: %s", name, body)
		}
	}
	if status, _ := do(t, s.clients["auditor"], http.MethodGet, s.h.ts.URL+"/api/v1/audit", "", nil); status != http.StatusOK {
		t.Errorf("auditor lê a auditoria: %d", status)
	}
	_, me := do(t, s.clients["maintainer"], http.MethodGet, s.h.ts.URL+"/api/v1/me", "", nil)
	if !strings.Contains(me, `"teams":[{"id":"team-1","name":"team-1","role":"maintainer","can":["team:accounts","team:accounts_manage","team:accounts_use","team:mcp_manage","team:members","team:network","team:network_request","team:profile","team:share","team:usage","team:variables","team:variables_manage","team:variables_use","team:view","team:webhooks"]}]`) ||
		!strings.Contains(me, `"can":["agents:use","organization:profile"]`) {
		t.Errorf("/me: %s", me)
	}
}

// Criar é de quem opera agentes, e só num time próprio.
func TestQuemCria(t *testing.T) {
	s := newTeam(t, false)
	s.fresh(t)
	for path, body := range map[string]string{
		"/sandboxes": `{"blueprint":"linux-claude","teamId":"team-1"}`,
		"/triggers":  `{"repoUrl":"https://gitlab.com/g/p","blueprint":"linux-claude","teamId":"team-1","allowedUsers":["bruno"]}`,
		"/schedules": strings.ReplaceAll(schedule, "{team}", "team-1"),
		"/memories":  `{"title":"nova","summary":"s","content":"c","teamId":"team-1"}`,
	} {
		for who, want := range map[string]int{"de fora": http.StatusUnprocessableEntity, "admin": http.StatusUnprocessableEntity, "auditor": http.StatusForbidden} {
			if status, got := do(t, s.clients[who], http.MethodPost, s.h.ts.URL+"/api/v1"+path, body, csrf); status != want {
				t.Errorf("%s, %s: %d %s", path, who, status, got)
			}
		}
		if status, got := do(t, s.clients["membro"], http.MethodPost, s.h.ts.URL+"/api/v1"+path, body, csrf); status >= 300 || !strings.Contains(got, `"teamId":"team-1"`) {
			t.Errorf("%s, membro: %d %s", path, status, got)
		}
	}
	for _, body := range []string{`{`, `{"nome":"x"}`} {
		for _, r := range [][2]string{{"PUT", "/organization"}, {"POST", "/teams"}, {"PUT", "/teams/team-1"}, {"POST", "/teams/team-1/members"}, {"PUT", "/teams/team-1/members/x"}} {
			if status, _ := do(t, s.clients["admin"], r[0], s.h.ts.URL+"/api/v1"+r[1], body, csrf); status != http.StatusBadRequest {
				t.Errorf("%v com corpo torto: %d", r, status)
			}
		}
	}
	s.h.svc.Wait()
}

// As ferramentas do agente alcançam o que o dono da sandbox alcança; as que
// recebem um id recusam o do time de que ele não faz parte.
func TestFerramentasDoAgenteEOsTimes(t *testing.T) {
	s := newTeam(t, false)
	s.fresh(t)
	ctx := context.Background()
	for who, inside := range map[string]bool{"membro": true, "de fora": false, "admin": false} {
		owner := s.users[who]
		sb := cp.Sandbox{ID: "sbx-" + strings.ReplaceAll(who, " ", "-"), OwnerID: owner.ID, Blueprint: "linux-claude", RepoURL: "https://gitlab.com/g/p", State: cp.StateRunning}
		if inside {
			sb.TeamID = "team-1"
		}
		if err := s.h.store.CreateSandbox(ctx, sb, cp.Quota{}); err != nil {
			t.Fatal(err)
		}
		if err := s.h.store.SetMemoryEnabled(ctx, owner.ID, true); err != nil {
			t.Fatal(err)
		}
		tools := connectTools(t, s.h.ts.URL, sb.ID)
		for tool, args := range map[string]map[string]any{
			"read_memory":    {"id": "mem-1"},
			"read_blueprint": {"id": "snap-1"},
			"use_blueprint":  {"id": "snap-1"},
		} {
			out, failed := callTool(t, tools, tool, args)
			if failed == inside {
				t.Errorf("%s, %s: %s", who, tool, out)
			}
			if tool == "read_memory" && inside && !strings.Contains(out, `\"sharedBy\":\"dona\"`) {
				t.Errorf("a nota do time não diz de quem é: %s", out)
			}
		}
		// Alterar o que é da dona, nem um membro.
		for tool, args := range map[string]map[string]any{
			"save_memory":              {"id": "mem-1", "title": "t", "summary": "s", "content": "c"},
			"propose_blueprint_change": {"id": "snap-1", "baseVersion": 0, "devcontainer": "{}"},
		} {
			if out, failed := callTool(t, tools, tool, args); !failed {
				t.Errorf("%s, %s: %s", who, tool, out)
			}
		}
		if out, failed := callTool(t, tools, "move_to_blueprint", map[string]any{"blueprint": "snap-1", "reason": "x"}); !inside && !failed {
			t.Errorf("%s, move_to_blueprint: %s", who, out)
		}
	}
	s.h.auto.Wait()
	s.h.svc.Wait()
}

// O administrador acompanha as tarefas de todos, mas a sessão é só da dona.
func TestTarefaDizQuemAAcompanha(t *testing.T) {
	s := newTeam(t, false)
	s.fresh(t)
	task := cp.Task{ID: "tsk-1", TriggerID: "trg-1", OwnerID: s.users["dona"].ID, SandboxID: "sbx-1", Session: "s1", State: cp.TaskRunning}
	if err := s.h.store.CreateTask(context.Background(), task); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"dona": `"can":["task:follow","task:view"]`, "admin": `"can":["task:view"]`, "maintainer": `"results":[]`} {
		if _, body := do(t, s.clients[name], http.MethodGet, s.h.ts.URL+"/api/v1/tasks", "", nil); !strings.Contains(body, want) {
			t.Errorf("%s: %s", name, body)
		}
	}
}

// Quem lê a auditoria sabe o que aconteceu, não o que se escreveu nas sessões.
func TestAuditoriaSemOTextoDasSessoes(t *testing.T) {
	s := newTeam(t, false)
	ctx := context.Background()
	s.h.svc.Audit(ctx, s.users["dona"], cp.AuditAsk, "sbx-1", "segredo da dona")
	s.h.svc.Audit(ctx, s.users["admin"], cp.AuditAsk, "sbx-2", "segredo do admin")
	s.h.svc.Audit(ctx, s.users["dona"], "sandbox.create", "sbx-1", "blueprint=linux")
	for who, own := range map[string]bool{"admin": true, "auditor": false} {
		_, body := do(t, s.clients[who], http.MethodGet, s.h.ts.URL+"/api/v1/audit", "", nil)
		if strings.Contains(body, "segredo da dona") || strings.Contains(body, "segredo do admin") != own ||
			!strings.Contains(body, "blueprint=linux") || !strings.Contains(body, `"detailHidden":true`) || !strings.Contains(body, cp.AuditAsk) {
			t.Errorf("%s: %s", who, body)
		}
	}
	// Quem autoriza é o serviço, não só a rota.
	if _, err := s.h.svc.PageAudit(ctx, s.users["dona"], cp.PageQuery{Limit: 1}); !errors.Is(err, cp.ErrForbidden) {
		t.Errorf("a dona lê a auditoria: %v", err)
	}
}

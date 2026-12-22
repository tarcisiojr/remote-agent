package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/authorship"
)

// O MR e o comentário do agente dizem quem os fez, nos dois servidores e nos
// dois modos; o que a pessoa faz pela tela, não.
func TestAutoriaNoGitLabENoGitHub(t *testing.T) {
	h := newFullHarness(t)
	c := h.login(t, ana)
	ctx := context.Background()
	connect(t, h.harness, c, `{"provider":"gitlab","token":"bom"}`)
	connect(t, h.harness, c, `{"provider":"github","token":"gh-bom"}`)
	me, _ := h.store.ListUsers(ctx)
	owner := me[0]
	task := authorship.Mark{Agent: "OpenCode", Mode: authorship.Autonomous, Trigger: authorship.ByIssue, AuthorizedBy: "Ana"}
	texts := func() string {
		h.lab.mu.Lock()
		defer h.lab.mu.Unlock()
		out := strings.Join(h.lab.bodies, "\n====\n")
		h.lab.bodies = nil
		return out
	}
	for _, x := range []struct{ id, provider, mrRepo, issueRepo, project string }{
		{"gl", cp.ProviderGitLab, h.gl.URL + "/grupo/api", h.gl.URL + "/grupo/api", "grupo/api"},
		{"gh", cp.ProviderGitHub, h.gh.URL + "/empresa/api", h.gh.URL + "/dono/api", "dono/api"},
	} {
		for id, repo := range map[string]string{"sbx-mr-" + x.id: x.mrRepo, "sbx-issue-" + x.id: x.issueRepo} {
			if err := h.store.CreateSandbox(ctx, cp.Sandbox{ID: id, OwnerID: owner.ID, Blueprint: "linux-claude", RepoURL: repo, State: cp.StateRunning}, cp.Quota{}); err != nil {
				t.Fatal(err)
			}
			for session, m := range map[string]authorship.Mark{"minha": {Agent: "Claude Code", Mode: authorship.Assisted}, "tarefa": task} {
				_ = h.store.PutSessionMark(ctx, cp.SessionMark{SandboxID: id, Session: session, Mark: m})
			}
		}
		_ = h.store.CreateTrigger(ctx, cp.Trigger{ID: "trg-" + x.id, Provider: x.provider, OwnerID: owner.ID, RepoURL: x.issueRepo, Blueprint: "linux-claude"})
		_ = h.store.CreateTask(ctx, cp.Task{ID: "tsk-" + x.id, TriggerID: "trg-" + x.id, OwnerID: owner.ID, SandboxID: "sbx-issue-" + x.id, Project: x.project, IssueIID: 5, State: cp.TaskRunning})
		for session, footer := range map[string]string{
			"minha":  "Agente: Claude Code (assistido), em sessão aberta pela pessoa.",
			"tarefa": "Agente: OpenCode (autônomo), acionado por uma issue, autorizado por Ana.",
		} {
			want := "Texto\n\n---\n" + footer + "\n\n" + authorship.Hidden
			args := map[string]any{"source_branch": "agent/x", "target_branch": "main", "title": "Corrige", "description": "Texto"}
			if out, failed := callTool(t, connectSession(t, h.ts.URL, "sbx-mr-"+x.id, session), "open_merge_request", args); failed {
				t.Fatalf("%s: %s", x.id, out)
			}
			if got := texts(); got != want {
				t.Errorf("MR, %s, %s:\n%s", x.id, session, got)
			}
			if out, failed := callTool(t, connectSession(t, h.ts.URL, "sbx-issue-"+x.id, session), "comment_issue", map[string]any{"text": "Texto"}); failed {
				t.Fatalf("%s: %s", x.id, out)
			}
			// O servidor sabe que a sandbox é de uma tarefa, diga ela a sessão que disser.
			want = strings.Replace(want, "pela pessoa.", "pela pessoa, na sandbox de uma tarefa autônoma.", 1)
			if got := texts(); got != want {
				t.Errorf("comentário, %s, %s:\n%s", x.id, session, got)
			}
		}
		body := `{"sourceBranch":"agent/x","targetBranch":"main","title":"Corrige","description":"Texto da pessoa"}`
		if status, out := do(t, c, http.MethodPost, h.ts.URL+"/api/v1/sandboxes/sbx-mr-"+x.id+"/merge-requests", body, csrf); status != http.StatusCreated {
			t.Fatal(status, out)
		}
		if got := texts(); got != "Texto da pessoa" {
			t.Errorf("pela tela, %s: %s", x.id, got)
		}
	}
	entries, _ := h.store.PageAudit(ctx, cp.PageQuery{Limit: 100})
	if got := fmt.Sprintf("%+v", entries); !strings.Contains(got, "https://gitlab/mr/3 origem=pessoa sessão=minha modo=assisted agente=Claude Code") || !strings.Contains(got, "https://github/pull/7 origem=pessoa sessão=tarefa modo=autonomous agente=OpenCode") {
		t.Errorf("auditoria: %s", got)
	}
}

func TestLabelDoMRDoAgente(t *testing.T) {
	h := newFullHarness(t)
	c := h.login(t, ana)
	ctx := context.Background()
	connect(t, h.harness, c, `{"provider":"gitlab","token":"bom"}`)
	connect(t, h.harness, c, `{"provider":"github","token":"gh-bom"}`)
	owner, _ := h.store.ListUsers(ctx)
	label := "feito por agente"
	_ = h.store.SetOrganization(ctx, cp.Organization{Name: "Acme", Policy: cp.TeamPolicy{Authorship: cp.Authorship{Label: &label}}})
	for id, x := range map[string]struct {
		repo   string
		warned bool
	}{
		"sbx-aceita": {h.gl.URL + "/grupo/api", false}, "sbx-recusa": {h.gh.URL + "/empresa/api", true}, // o GitHub simulado não tem a rota
	} {
		_ = h.store.CreateSandbox(ctx, cp.Sandbox{ID: id, OwnerID: owner[0].ID, Blueprint: "linux-claude", RepoURL: x.repo, State: cp.StateRunning}, cp.Quota{})
		out, failed := callTool(t, connectTools(t, h.ts.URL, id), "open_merge_request", map[string]any{"source_branch": "a", "target_branch": "main", "title": "T", "description": "d"})
		if failed || strings.Contains(out, "recusou a label") != x.warned {
			t.Errorf("%s: %s", id, out)
		}
	}
	if calls := strings.Join(h.lab.calls, "\n"); !strings.Contains(calls, "PUT /api/v4/projects/grupo%2Fapi/merge_requests/3") {
		t.Errorf("label: %s", calls)
	}
}

// Quem abre a sessão decide o modo, e a que o agente abre herda o dele.
func TestModoDasSessoesAbertasPelaAPI(t *testing.T) {
	h := newFullHarness(t)
	c := h.login(t, ana)
	sb := newSandbox(t, h.harness, c)
	ctx := context.Background()
	if status, out := do(t, c, http.MethodPost, h.ts.URL+"/api/v1/sandboxes/"+sb.ID+"/sessions", `{"name":"minha"}`, csrf); status != http.StatusCreated {
		t.Fatal(status, out)
	}
	task := authorship.Mark{Agent: "Claude Code", Mode: authorship.Autonomous, TaskID: "tsk-1", AuthorizedBy: "Ana"}
	_ = h.store.PutSessionMark(ctx, cp.SessionMark{SandboxID: sb.ID, Session: "tarefa", Mark: task})
	for from, name := range map[string]string{"minha": "filha-assistida", "tarefa": "filha-autonoma"} {
		if out, failed := callTool(t, connectSession(t, h.ts.URL, sb.ID, from), "open_session", map[string]any{"name": name}); failed {
			t.Fatal(out)
		}
	}
	// O que corre em segundo plano começou antes de a pessoa abrir a tela.
	_ = h.store.CreateTask(ctx, cp.Task{ID: "tsk-1", SandboxID: sb.ID, State: cp.TaskRunning})
	if status, out := do(t, c, http.MethodPost, h.ts.URL+"/api/v1/sandboxes/"+sb.ID+"/sessions", `{"name":"bg-1a2b3c4d"}`, csrf); status != http.StatusCreated {
		t.Fatal(status, out)
	}
	marks, _ := h.store.SessionMarks(ctx, []string{sb.ID})
	got := map[string]authorship.Mark{}
	for _, m := range marks {
		got[m.Session] = m.Mark
	}
	assisted := authorship.Mark{Agent: "Claude Code", Mode: authorship.Assisted}
	if got["minha"] != assisted || got["filha-assistida"] != assisted || got["filha-autonoma"] != task || got["bg-1a2b3c4d"] != task {
		t.Errorf("%+v", got)
	}
}

// A tabela da política pela API: organização × time × ausente.
func TestPoliticaDeAutoriaPelaAPI(t *testing.T) {
	h := newFullHarness(t)
	base := h.ts.URL + "/api/v1"
	admin := h.login(t, ops)
	_, body := do(t, admin, http.MethodPost, base+"/teams", `{"name":"T"}`, csrf)
	var team struct{ ID string }
	if err := json.Unmarshal([]byte(body), &team); err != nil {
		t.Fatal(body)
	}
	put := func(url, name, policy string) int {
		status, _ := do(t, admin, http.MethodPut, base+url, `{"name":"`+name+`","policy":{"maintainersEdit":true`+policy+`}}`, csrf)
		return status
	}
	for _, c := range []struct{ org, team, want string }{
		{``, ``, `{"value":true,"origin":"installation"}`},
		{`,"authorship":{"comment":false}`, ``, `{"value":false,"origin":"organization"}`},
		{``, `,"authorship":{"comment":true}`, `{"value":false,"origin":"organization"}`}, // o time ainda não pode
		{`,"authorship":{"comment":false,"teamsChange":true}`, ``, `{"value":true,"origin":"team"}`},
		{`,"authorship":null`, `,"authorship":null`, `{"value":true,"origin":"team"}`}, // ausente fica como está
		{``, `,"authorship":{}`, `{"value":false,"origin":"organization"}`},
		{`,"authorship":{}`, ``, `{"value":true,"origin":"installation"}`},
	} {
		if s1, s2 := put("/organization", "Acme", c.org), put("/teams/"+team.ID, "T", c.team); s1 != http.StatusOK || s2 != http.StatusOK {
			t.Fatal(s1, s2)
		}
		_, got := do(t, admin, http.MethodGet, base+"/policy?teamId="+team.ID, "", nil)
		if !strings.Contains(got, `"comment":`+c.want) {
			t.Errorf("organização %q, time %q: %s", c.org, c.team, got)
		}
	}
	for _, url := range []string{"/organization", "/teams/" + team.ID} {
		if status := put(url, "X", `,"authorship":{"label":"a,b"}`); status != http.StatusUnprocessableEntity {
			t.Errorf("label inválida em %s: %d", url, status)
		}
	}
	entries, _ := h.store.PageAudit(context.Background(), cp.PageQuery{Limit: 50})
	if got := fmt.Sprintf("%+v", entries); !strings.Contains(got, `authorship={"comment":false,"teamsChange":true}`) {
		t.Errorf("auditoria: %s", got)
	}
}

// Com a conta do time, o servidor só mostra o robô: o MR diz a pedido de quem foi,
// também o da tela, mesmo com a marca desligada.
func TestMRComAContaDoTimeDizQuemPediu(t *testing.T) {
	h := newFullHarness(t)
	c := h.login(t, ana)
	ctx := context.Background()
	me, _ := h.store.ListUsers(ctx)
	owner := me[0]
	for _, err := range []error{
		h.store.SetOrganization(ctx, cp.Organization{Name: "Acme", Policy: cp.TeamPolicy{TeamAccounts: true, Authorship: cp.Authorship{MergeRequest: new(false), Commit: new(false)}}}),
		h.store.CreateTeam(ctx, cp.Team{ID: "web", Name: "Web", Policy: cp.Unrestricted}), h.store.AddMember(ctx, "web", owner.ID, cp.TeamMember),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	repo := h.gl.URL + "/grupo/api"
	connect(t, h.harness, c, `{"provider":"gitlab","token":"bom"}`)
	mine, _ := h.store.ListConnections(ctx, owner.ID)
	h.putAccount(t, cp.Connection{ID: "con-bot", TeamID: "web", Provider: cp.ProviderGitLab, Name: "Robô", BaseURL: h.gl.URL, Username: "acme-bot", Repositories: cp.RepoRule{Only: []string{strings.TrimPrefix(h.gl.URL, "http://") + "/grupo"}}}, "bom")
	for id, account := range map[string]string{"sbx-robo": "con-bot", "sbx-minha": mine[0].ID} {
		if err := h.store.CreateSandbox(ctx, cp.Sandbox{ID: id, OwnerID: owner.ID, TeamID: "web", Blueprint: "linux-claude", RepoURL: repo, ConnectionID: account, State: cp.StateRunning}, cp.Quota{}); err != nil {
			t.Fatal(err)
		}
		_ = h.store.PutSessionMark(ctx, cp.SessionMark{SandboxID: id, Session: "minha", Mark: authorship.Mark{Agent: "OpenCode", Mode: authorship.Assisted}})
	}
	sent := func() string {
		h.lab.mu.Lock()
		defer h.lab.mu.Unlock()
		out := strings.Join(h.lab.bodies, "")
		h.lab.bodies = nil
		return out
	}
	name := owner.Name
	for id, want := range map[string][2]string{
		"sbx-robo": {
			"Texto\n\n---\nAgente: OpenCode (assistido), a pedido de " + name + ".\n\n" + authorship.Hidden,
			"Texto\n\n---\nAberto a pedido de " + name + ".\n\n" + authorship.Hidden,
		},
		"sbx-minha": {"Texto\n\n" + authorship.Hidden, "Texto"},
	} {
		args := map[string]any{"source_branch": "agent/x", "target_branch": "main", "title": "Corrige", "description": "Texto"}
		if out, failed := callTool(t, connectSession(t, h.ts.URL, id, "minha"), "open_merge_request", args); failed {
			t.Fatalf("%s: %s", id, out)
		}
		if got := sent(); got != want[0] {
			t.Errorf("%s, agente:\n%s", id, got)
		}
		body := `{"sourceBranch":"agent/x","targetBranch":"main","title":"Corrige","description":"Texto"}`
		if status, out := do(t, c, http.MethodPost, h.ts.URL+"/api/v1/sandboxes/"+id+"/merge-requests", body, csrf); status != http.StatusCreated {
			t.Fatal(id, status, out)
		}
		if got := sent(); got != want[1] {
			t.Errorf("%s, tela:\n%s", id, got)
		}
	}
	entries, _ := h.store.PageAudit(ctx, cp.PageQuery{Limit: 100})
	if n := strings.Count(fmt.Sprintf("%+v", entries), "conta=Robô (con-bot) do time web"); n != 2 {
		t.Errorf("a auditoria diz a conta nos dois MRs do robô, e só neles: %d", n)
	}
}

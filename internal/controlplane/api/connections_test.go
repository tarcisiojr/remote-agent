package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
)

// Um id sorteado pode ter essas letras no meio.
var tokenBom = regexp.MustCompile(`\bbom\b`)

func TestContasPelaAPI(t *testing.T) {
	h := newFullHarness(t)
	c := h.login(t, ana)
	base := h.ts.URL + "/api/v1/connections"
	call := func(method, path, body string) (int, string) {
		t.Helper()
		status, got := do(t, c, method, base+path, body, csrf)
		if strings.Contains(got, `"token"`) || tokenBom.MatchString(got) {
			t.Fatalf("%s %s devolveu o token: %s", method, path, got)
		}
		return status, got
	}
	if status, body := call("GET", "", ""); status != http.StatusOK || !strings.Contains(body, `"results":[]`) {
		t.Fatalf("sem contas: %d %s", status, body)
	}
	id := connect(t, h.harness, c, `{"provider":"gitlab","token":"bom","scopes":["acme"]}`)
	connect(t, h.harness, c, `{"provider":"gitlab","token":"bom","name":"Fixa"}`)
	for name, r := range map[string]struct {
		method, path, body string
		status             int
		want               string
	}{
		"token recusado":        {"POST", "", `{"provider":"gitlab","token":"ruim","repositories":` + allRepos + `}`, 422, "gitlab_rejected"},
		"sem token":             {"POST", "", `{"provider":"github","token":" ","repositories":` + allRepos + `}`, 422, "informe um token do GitHub"},
		"sem HTTPS":             {"POST", "", `{"provider":"github","baseUrl":"http://github.com","token":"gh","repositories":` + allRepos + `}`, 422, "HTTPS"},
		"parecido com local":    {"POST", "", `{"provider":"github","baseUrl":"http://127.0.0.1.evil.com","token":"gh","repositories":` + allRepos + `}`, 422, "HTTPS"},
		"campo desconhecido":    {"POST", "", `{"provider":"gitlab","token":"x","ownerId":"outro","repositories":` + allRepos + `}`, 400, "invalid_request"},
		"nome repetido":         {"POST", "", `{"provider":"gitlab","token":"bom","name":"FIXA","repositories":` + allRepos + `}`, 409, "já tem uma conta"},
		"de outra pessoa":       {"PATCH", "/" + id, `{"token":"bom-pessoal"}`, 409, "identity_change"},
		"endereço sem token":    {"PATCH", "/" + id, `{"baseUrl":"https://gitlab.com","confirm":true}`, 422, "token do servidor novo"},
		"renomear":              {"PATCH", "/" + id, `{"name":"Trabalho"}`, 200, `"name":"Trabalho"`},
		"lista":                 {"GET", "", "", 200, `"scopes":["acme"]`},
		"filtro":                {"GET", "?provider=github", "", 200, `"results":[]`},
		"servidores":            {"GET", "/servers", "", 200, `{"provider":"gitlab","name":"GitLab","baseUrl":"` + h.gl.URL},
		"uso":                   {"GET", "/" + id + "/usage", "", 200, `{"sandboxes":[],"triggers":[]}`},
		"conta de um repo":      {"GET", "/match?repoUrl=" + strings.Replace(h.gl.URL, "http:", "https:", 1) + "/acme/api", "", 200, `"connectionId":"` + id + `","reason":""`},
		"repo sem conta":        {"GET", "/match?repoUrl=https://codeberg.org/a/b", "", 200, `"connectionId":"","reason":"not_connected","blocked":"","candidates":[]`},
		"endereço de repo ruim": {"GET", "/match?repoUrl=x", "", 422, "URL HTTPS"},
	} {
		if status, body := call(r.method, r.path, r.body); status != r.status || !strings.Contains(body, r.want) {
			t.Errorf("%s: %d %s", name, status, body)
		}
	}
	// Para outra pessoa, a conta não existe.
	other := h.login(t, ops)
	if status, body := do(t, other, "GET", base, "", nil); status != http.StatusOK || strings.Contains(body, id) {
		t.Errorf("lista de outra pessoa: %d %s", status, body)
	}
	if status, _ := call("DELETE", "/"+id, ""); status != http.StatusNoContent {
		t.Errorf("apagar: %d", status)
	}
	if status, _ := call("DELETE", "/"+id, ""); status != http.StatusNotFound {
		t.Errorf("apagar de novo: %d", status)
	}
}

// Duas contas no mesmo servidor, um gatilho com cada uma: a tarefa clona,
// publica, abre o MR e comenta com a do gatilho dela, do começo ao fim.
func TestCadaGatilhoAgeComAContaDele(t *testing.T) {
	h := newFullHarness(t)
	ctx := context.Background()
	c := h.login(t, ana)
	server := strings.Replace(h.gl.URL, "http:", "https:", 1)
	work := connect(t, h.harness, c, `{"provider":"gitlab","token":"bom","name":"Trabalho"}`)
	personal := connect(t, h.harness, c, `{"provider":"gitlab","token":"bom-pessoal","name":"Pessoal"}`)
	type trigger struct{ ID, Secret, ConnectionID string }
	create := func(repo, conn string) trigger {
		t.Helper()
		status, body := do(t, c, http.MethodPost, h.ts.URL+"/api/v1/triggers",
			fmt.Sprintf(`{"repoUrl":"%s/%s","blueprint":"linux-claude","connectionId":"%s"}`, server, repo, conn), csrf)
		var tr trigger
		if err := json.Unmarshal([]byte(body), &tr); err != nil || status != http.StatusCreated {
			t.Fatalf("gatilho: %d %s", status, body)
		}
		return tr
	}
	byDefault, chosen := create("acme/api", ""), create("ana/site", personal)
	if byDefault.ConnectionID != work || chosen.ConnectionID != personal {
		t.Fatalf("contas dos gatilhos: %+v %+v", byDefault, chosen)
	}
	issue := func(tr trigger, project, author string, iid int) string {
		t.Helper()
		_, body := hook(t, h.ts.URL+"/api/hooks/gitlab/"+tr.ID, tr.Secret, fmt.Sprintf(`{"object_kind":"issue","user":{"username":%q},"project":{"path_with_namespace":%q},
			"object_attributes":{"iid":%d,"title":"Bug","action":"open"},"labels":[{"title":"agent"}]}`, author, project, iid))
		h.auto.Wait()
		h.svc.Wait()
		return body
	}
	// Quem comanda é o usuário da conta do gatilho, não o de outra conta do dono.
	if got := issue(byDefault, "acme/api", "ana-pessoal", 1); !strings.Contains(got, "não autorizado") {
		t.Errorf("a outra conta acionou o gatilho: %s", got)
	}
	if got := issue(chosen, "ana/site", "ana", 1); !strings.Contains(got, "não autorizado") {
		t.Errorf("a outra conta acionou o gatilho: %s", got)
	}
	// Trocar a padrão depois não muda a identidade de quem já existe.
	if status, body := do(t, c, http.MethodPatch, h.ts.URL+"/api/v1/connections/"+personal, `{"default":true}`, csrf); status != http.StatusOK {
		t.Fatalf("trocar a padrão: %d %s", status, body)
	}
	for _, x := range []struct {
		tr                       trigger
		project, username, token string
	}{{byDefault, "acme/api", "ana", "bom"}, {chosen, "ana/site", "ana-pessoal", "bom-pessoal"}} {
		if got := issue(x.tr, x.project, x.username, 2); !strings.Contains(got, "tarefa iniciada") {
			t.Fatalf("%s: %s", x.project, got)
		}
		task, err := h.store.FindTaskByIssue(ctx, x.tr.ID, 2)
		if err != nil {
			t.Fatal(err)
		}
		access, err := h.svc.AgentGit(ctx, task.SandboxID)
		if err != nil || access.Token != x.token {
			t.Errorf("%s: o git usaria %q (%v)", x.project, access.Token, err)
		}
		tools := connectTools(t, h.ts.URL, task.SandboxID)
		if out, failed := callTool(t, tools, "comment_issue", map[string]any{"text": "Feito"}); failed {
			t.Errorf("comentar: %s", out)
		}
		if out, failed := callTool(t, tools, "open_merge_request", map[string]any{"source_branch": "agent/x", "target_branch": "main", "title": "Corrige", "description": "d"}); failed {
			t.Errorf("abrir o MR: %s", out)
		}
		h.lab.mu.Lock()
		calls := slices.Clone(h.lab.calls)
		h.lab.mu.Unlock()
		project, wrong := strings.Replace(x.project, "/", "%2F", 1), 0
		seen := map[string]bool{}
		for _, call := range calls {
			who, rest, _ := strings.Cut(call, " ")
			if strings.Contains(rest, project) {
				seen[rest[strings.LastIndex(rest, "/")+1:]] = true
				if who != x.username {
					wrong++
				}
			}
		}
		if wrong > 0 || !seen["notes"] || !seen["merge_requests"] {
			t.Errorf("%s, com a conta %s: %v", x.project, x.username, calls)
		}
	}

	// A sandbox não recebe o token, e ele não aparece em lugar nenhum.
	audit, _ := h.store.PageAudit(ctx, cp.PageQuery{Limit: 200})
	sandboxes, _ := h.store.ListSandboxes(ctx, cp.Everything)
	_, listed := do(t, c, http.MethodGet, h.ts.URL+"/api/v1/triggers", "", nil)
	for name, text := range map[string]string{"auditoria": fmt.Sprintf("%+v", audit), "log": h.logs.String(), "gatilhos": listed, "sandboxes": fmt.Sprintf("%+v", sandboxes)} {
		if tokenBom.MatchString(text) {
			t.Errorf("o token apareceu em %s: %s", name, text)
		}
	}

	// Apagada a conta, o gatilho para e diz o motivo, sem cair na outra.
	if _, body := do(t, c, http.MethodGet, h.ts.URL+"/api/v1/connections/"+work+"/usage", "", nil); !strings.Contains(body, byDefault.ID) || strings.Contains(body, chosen.ID) {
		t.Errorf("uso: %s", body)
	}
	if status, _ := do(t, c, http.MethodDelete, h.ts.URL+"/api/v1/connections/"+work, "", csrf); status != http.StatusNoContent {
		t.Fatalf("apagar: %d", status)
	}
	if got := issue(byDefault, "acme/api", "ana", 3); !strings.Contains(got, "conecte ou escolha outra conta") {
		t.Errorf("com a conta apagada: %s", got)
	}
	task, _ := h.store.FindTaskByIssue(ctx, byDefault.ID, 2)
	if _, err := h.svc.AgentGit(ctx, task.SandboxID); err == nil {
		t.Error("a sandbox seguiu com outra conta")
	}
	path := h.ts.URL + "/api/v1/sandboxes/" + task.SandboxID
	const mr = `{"sourceBranch":"agent/x","targetBranch":"main","title":"t"}`
	if status, body := do(t, c, http.MethodPost, path+"/merge-requests", mr, csrf); status != http.StatusPreconditionFailed || !strings.Contains(body, "connection_gone") {
		t.Errorf("MR com a conta apagada: %d %s", status, body)
	}
	// O dono escolhe outra para o gatilho, e a sandbox da tarefa vai junto.
	if status, body := do(t, c, http.MethodPatch, h.ts.URL+"/api/v1/triggers/"+byDefault.ID, `{"connectionId":"`+personal+`"}`, csrf); status != http.StatusOK || !strings.Contains(body, `"connectionId":"`+personal) {
		t.Fatalf("trocar a conta do gatilho: %d %s", status, body)
	}
	if access, err := h.svc.AgentGit(ctx, task.SandboxID); err != nil || access.Token != "bom-pessoal" {
		t.Errorf("a sandbox da tarefa deveria acompanhar: %v", err)
	}
	if status, body := do(t, c, http.MethodPatch, path, `{"connectionId":"con-x"}`, csrf); status != http.StatusPreconditionFailed || !strings.Contains(body, "connection_gone") {
		t.Errorf("conta que não existe: %d %s", status, body)
	}
	if _, body := do(t, c, http.MethodGet, path, "", nil); !strings.Contains(body, `"connectionId":"`+personal) {
		t.Errorf("a dona vê a conta da sandbox: %s", body)
	}
}

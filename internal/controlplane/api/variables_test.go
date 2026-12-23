package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/protocol"
)

// Do cadastro à sandbox: o valor entra uma vez e só sai pela rota que o Relay autentica.
func TestVariaveisPelaAPI(t *testing.T) {
	const secret = "valor-que-nao-pode-vazar"
	h := newFullHarness(t)
	ctx := context.Background()
	member, admin := h.login(t, ana), h.login(t, ops)
	_, me := do(t, member, "GET", h.ts.URL+"/api/v1/me", "", nil)
	var who struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(me), &who); err != nil {
		t.Fatal(err)
	}
	for _, err := range []error{
		h.store.CreateTeam(ctx, cp.Team{ID: "web", Name: "Web", Policy: cp.Unrestricted}), h.store.AddMember(ctx, "web", who.ID, cp.TeamMember),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	call := func(c *http.Client, method, path, body string, want int, has string) string {
		t.Helper()
		status, got := do(t, c, method, h.ts.URL+"/api/v1"+path, body, csrf)
		if status != want || !strings.Contains(got, has) || strings.Contains(got, secret) {
			t.Fatalf("%s %s: %d %s", method, path, status, got)
		}
		var saved struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal([]byte(got), &saved)
		return saved.ID
	}
	body := func(name, repo string) string {
		return `{"name":"` + name + `","value":"` + secret + `","repo":"` + repo + `"}`
	}
	team := call(admin, "PUT", "/teams/web/variables", body("TOKEN", ""), 200, `"name":"TOKEN"`)
	call(member, "PUT", "/teams/web/variables", body("OUTRA", ""), 404, "")
	call(admin, "PUT", "/teams/web/variables", body("LD_PRELOAD", ""), 422, "com que login o agente entra")
	call(admin, "PUT", "/teams/web/variables", `{"nome":1}`, 400, "")
	call(member, "GET", "/teams/web/variables", "", 200, `"enabled":{"value":true`)
	own := call(member, "PUT", "/variables", body("TOKEN", "gitlab.example.com/acme/api"), 200, `"repo":"gitlab.example.com/acme/api"`)
	call(member, "PUT", "/variables", body("TOKEN", ""), 422, "repositório")
	call(member, "PUT", "/variables", `[]`, 400, "")
	call(member, "GET", "/variables", "", 200, `"limit":50`)

	sb, err := h.svc.CreateSandbox(ctx, mustUser(t, h.store, who.ID), cp.CreateSandboxRequest{Blueprint: "linux-claude", TeamID: "web"})
	if err != nil {
		t.Fatal(err)
	}
	h.svc.Wait()
	call(member, "GET", "/sandboxes/"+sb.ID+"/variables", "", 200, `{"name":"TOKEN","from":{"scope":"team"},"over":[]}`)
	call(admin, "GET", "/sandboxes/"+sb.ID+"/variables", "", 404, "")

	internal := func(token, sandbox string) (*http.Response, string) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, h.ts.URL+protocol.PlatformVariablesPath, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set(protocol.SandboxHeader, sandbox)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var got protocol.Variables
		_ = json.NewDecoder(resp.Body).Decode(&got)
		return resp, got.Values["TOKEN"]
	}
	if resp, got := internal(relayToken, sb.ID); resp.StatusCode != 200 || got != secret || resp.Header.Get("Cache-Control") != "no-store" {
		t.Errorf("a sandbox: %d %q", resp.StatusCode, got)
	}
	if resp, got := internal("outro", sb.ID); resp.StatusCode != http.StatusUnauthorized || got != "" {
		t.Errorf("sem o token do Relay: %d %q", resp.StatusCode, got)
	}
	if resp, _ := internal(relayToken, "sbx-nenhuma"); resp.StatusCode < 400 {
		t.Errorf("sandbox que não existe: %d", resp.StatusCode)
	}

	call(member, "DELETE", "/teams/web/variables/"+team, "", 404, "")
	call(admin, "DELETE", "/variables/"+own, "", 404, "")
	call(member, "DELETE", "/variables/"+own, "", 204, "")
	call(admin, "DELETE", "/teams/web/variables/"+team, "", 204, "")
	if strings.Contains(h.logs.String(), secret) {
		t.Error("o valor foi parar nos registros")
	}
	list, _ := h.store.PageAudit(ctx, cp.PageQuery{Limit: 100})
	if out, _ := json.Marshal(list); strings.Contains(string(out), secret) || !strings.Contains(string(out), "team.variable_delete") {
		t.Errorf("auditoria: %s", out)
	}
}

func mustUser(t *testing.T, db cp.Store, id string) cp.User {
	t.Helper()
	u, err := db.GetUser(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

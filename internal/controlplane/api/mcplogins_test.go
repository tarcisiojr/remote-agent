package api

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/mcpservers"
)

// As rotas do login nos servidores MCP, com uma conexão que já existe: a autorização inteira,
// com um servidor de login, está no pacote mcpservers e nos cenários de ponta a ponta.
func TestLoginNosServidoresMCPPelaAPI(t *testing.T) {
	h := newFullHarness(t)
	ctx := context.Background()
	member, admin := h.login(t, ana), h.login(t, ops)
	call := func(c *http.Client, method, path, body string, want int, has string) {
		t.Helper()
		if status, got := do(t, c, method, h.ts.URL+"/api/v1"+path, body, csrf); status != want || !strings.Contains(got, has) {
			t.Errorf("%s %s: %d %s", method, path, status, got)
		}
	}
	const body = `{"name":"docs","description":"Documentação.","url":"https://mcp.example.com/v1","auth":"oauth","headers":[],"tools":[],"enabled":true,"unattended":false}`
	call(admin, "POST", "/profiles/organization/mcp-servers", body, 409, "as regras não aceitam")
	policy := cp.DefaultProfilePolicy
	policy.MCPLogins = true
	if err := h.store.SetProfilePolicy(ctx, policy); err != nil {
		t.Fatal(err)
	}
	call(admin, "POST", "/profiles/organization/mcp-servers", body, 201, `"auth":"oauth"`)
	call(member, "GET", "/profiles/organization/mcp-servers", "", 200, `"blocked":"network"`)
	list, err := h.store.MCPServers(ctx, []cp.ProfileRef{{Level: cp.ProfileOrg}})
	if err != nil || len(list) != 1 {
		t.Fatalf("%+v %v", list, err)
	}
	srv, path := list[0], "/mcp-servers/"+list[0].ID
	call(admin, "PUT", path+"/issuer", `{"issuer":"https://login.example.com"}`, 409, `"mcp_network"`)
	call(member, "PUT", path+"/issuer", `{"issuer":"https://login.example.com"}`, 403, "")
	call(admin, "PUT", path+"/issuer", `[]`, 400, "")
	call(member, "POST", path+"/login", "", 409, "não está pronto")
	call(member, "PATCH", path+"/login", `{"unattended":true}`, 404, "")
	call(member, "PATCH", path+"/login", `[]`, 400, "")
	call(member, "DELETE", path+"/login", "", 404, "")

	users, err := h.store.ListUsers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	srv.Issuer = "https://login.example.com"
	if err := h.store.UpdateMCPServer(ctx, srv); err != nil {
		t.Fatal(err)
	}
	for _, u := range users {
		if u.Email != ana.Email {
			continue
		}
		l := cp.MCPLogin{ID: "mcl-1", ServerID: srv.ID, UserID: u.ID, URL: srv.URL, Issuer: srv.Issuer, Scopes: []string{"ler"}}
		if err := h.store.PutMCPLogin(ctx, l); err != nil {
			t.Fatal(err)
		}
		if err := h.secrets.SetMCPGrant(ctx, l, cp.MCPGrant{Access: "acesso-que-nao-sai", Refresh: "renovacao-que-nao-sai"}); err != nil {
			t.Fatal(err)
		}
	}
	call(member, "PATCH", path+"/login", `{"unattended":true}`, 200, `"state":"connected"`)
	call(member, "GET", "/mcp-logins", "", 200, `"server":"docs"`)
	call(admin, "GET", "/mcp-logins", "", 200, `"items":[]`)
	call(admin, "DELETE", path+"/login", "", 404, "")
	if _, got := do(t, member, "GET", h.ts.URL+"/api/v1/mcp-logins", "", nil); strings.Contains(got, "que-nao-sai") {
		t.Errorf("os tokens não saem: %s", got)
	}
	call(member, "DELETE", path+"/login", "", 200, `"revocation":"manual"`)
	call(member, "GET", "/mcp-authorizations/mca-x", "", http.StatusGone, "authorization_expired")

	stay := &http.Client{Jar: member.Jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for want, c := range map[string]*http.Client{"session": {CheckRedirect: stay.CheckRedirect}, "expired": stay} {
		resp, err := c.Get(h.ts.URL + MCPReturnPath + "?" + url.Values{"state": {"segredo-do-estado"}, "code": {"segredo-do-codigo"}}.Encode())
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if to := resp.Header.Get("Location"); resp.StatusCode != http.StatusFound || to != "/?mcp_login_error="+want {
			t.Errorf("%s: %d %s", want, resp.StatusCode, to)
		}
	}
	if strings.Contains(h.logs.String(), "segredo-do-") {
		t.Error("o código ou o estado foram para o registro")
	}
	if status, _ := do(t, http.DefaultClient, "GET", h.ts.URL+MCPClientPath, "", nil); status != http.StatusNotFound {
		t.Errorf("sem a opção da instalação, não há documento: %d", status)
	}
	h.mcp.UseLogins(mcpservers.LoginDeps{Callback: cptest.MCPLoginCallback, Document: "https://agentes.example.com" + MCPClientPath, Now: time.Now})
	if status, got := do(t, http.DefaultClient, "GET", h.ts.URL+MCPClientPath, "", nil); status != 200 || !strings.Contains(got, `"client_id":"https://agentes.example.com/api/auth/mcp/client.json"`) {
		t.Errorf("%d %s", status, got)
	}
}

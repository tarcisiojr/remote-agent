package api

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/mcpservers"
	"remote-agents/internal/controlplane/outbound"
	"remote-agents/internal/controlplane/secrets"
	"remote-agents/internal/protocol"
)

// mcpNet é o que os servidores MCP alcançam: nada, até o teste liberar um destino.
type mcpNet struct {
	*http.Transport
	hosts []string
}

// reach leva todo destino a ts: nos testes, os nomes não existem no DNS.
func (n *mcpNet) reach(ts *httptest.Server) {
	n.hosts = []string{".example.com"}
	n.TLSClientConfig = ts.Client().Transport.(*http.Transport).TLSClientConfig
	n.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, ts.Listener.Addr().String())
	}
}

func (n *mcpNet) SandboxHosts(context.Context, cp.Sandbox) ([]string, error) { return n.hosts, nil }
func (n *mcpNet) TargetHosts(context.Context, cp.NetworkTarget) ([]string, error) {
	return n.hosts, nil
}

func testMCP(t *testing.T, store cp.Store, sec *secrets.Store, svc *cp.Service) (*mcpservers.Service, *mcpNet) {
	t.Helper()
	guard, transport, err := outbound.Transport("", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	reach := &mcpNet{Transport: transport}
	return mcpservers.New(store, sec, svc, reach, mcpservers.NewClientOver(guard, transport), slog.New(slog.DiscardHandler)), reach
}

// Do cadastro à rota que só o Relay chama, sem o valor aparecer em nenhuma resposta.
func TestServidoresMCPPelaAPI(t *testing.T) {
	const secret = "valor-que-nao-pode-vazar"
	h := newFullHarness(t)
	ctx := context.Background()
	member, admin := h.login(t, ana), h.login(t, ops)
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
	body := func(name, value string) string {
		return `{"name":"` + name + `","description":"Documentação.","url":"https://mcp.example.com/v1","headers":[{"name":"Authorization","value":"` + value + `"}],"tools":[],"enabled":true,"unattended":false}`
	}
	version := func(body string, n int) string {
		return fmt.Sprintf(`%s,"version":%d}`, strings.TrimSuffix(body, "}"), n)
	}
	org := call(admin, "POST", "/profiles/organization/mcp-servers", body("docs", secret), 201, `"headers":["Authorization"]`)
	call(member, "POST", "/profiles/organization/mcp-servers", body("x", secret), 403, "")
	call(member, "GET", "/profiles/organization/mcp-servers", "", 200, `"canEdit":false`)
	mine := call(member, "POST", "/profiles/me/mcp-servers", body("meu", secret), 201, `"level":"person"`)
	call(member, "POST", "/profiles/me/mcp-servers", body("outro", ""), 422, "informe o valor")
	call(member, "POST", "/profiles/me/mcp-servers", `{"nome":1}`, 400, "")
	call(member, "PUT", "/mcp-servers/"+mine, `[]`, 400, "")
	call(member, "PUT", "/mcp-servers/"+mine, version(body("meu", ""), 2), 200, `"version":3`)
	call(member, "PUT", "/mcp-servers/"+mine, version(body("meu", ""), 2), 409, "alguém mudou")
	call(member, "PUT", "/mcp-servers/"+mine, body("meu", ""), 422, "version")
	call(admin, "PUT", "/mcp-servers/"+mine, version(body("meu", ""), 3), 404, "")
	// Nenhum destino foi liberado na rede.
	call(member, "GET", "/profiles/me/mcp-servers", "", 200, `"blocked":"network"`)
	call(member, "POST", "/mcp-servers/"+mine+"/test", "", 200, `"reason":"network"`)

	_, me := do(t, member, "GET", h.ts.URL+"/api/v1/me", "", nil)
	var who struct{ ID string }
	if err := json.Unmarshal([]byte(me), &who); err != nil {
		t.Fatal(err)
	}
	sb, err := h.svc.CreateSandbox(ctx, mustUser(t, h.store, who.ID), cp.CreateSandboxRequest{Blueprint: "linux-claude"})
	if err != nil {
		t.Fatal(err)
	}
	h.svc.Wait()
	const initialize = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"a","version":"1"}}}`
	message := initialize
	relay := func(token, id string) (int, string) {
		t.Helper()
		return do(t, http.DefaultClient, "POST", h.ts.URL+protocol.PlatformMCPServersPath+id, message, map[string]string{
			"Authorization": "Bearer " + token, protocol.SandboxHeader: sb.ID, "Content-Type": "application/json", "Accept": "application/json, text/event-stream",
		})
	}
	if status, got := relay(relayToken, org); status != 200 || !strings.Contains(got, "terceiros") {
		t.Errorf("a sandbox abre: %d %s", status, got)
	}
	// Um lote levaria centenas de usos, cada um com o seu registro, num pedido só.
	message = " \n[" + initialize + "," + initialize + "]"
	if status, got := relay(relayToken, org); status != http.StatusBadRequest || !strings.Contains(got, "um pedido de cada vez") {
		t.Errorf("lote: %d %s", status, got)
	}
	message = ""
	if status, _ := relay(relayToken, org); status != http.StatusBadRequest {
		t.Errorf("sem corpo: %d", status)
	}
	message = initialize
	if status, _ := relay("outro", org); status != http.StatusUnauthorized && status != http.StatusForbidden {
		t.Errorf("sem o token do Relay: %d", status)
	}
	call(admin, "DELETE", "/mcp-servers/"+org, "", 204, "")
	if status, got := relay(relayToken, org); status != http.StatusNotFound {
		t.Errorf("apagado, deixa de abrir na hora: %d %s", status, got)
	}
}

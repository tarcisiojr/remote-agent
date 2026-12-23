package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/protocol"
)

const relayToken = "token-do-relay"

// asRelay envia o que o Relay acrescentaria às chamadas de um agente.
type asRelay struct{ sandbox, session string }

func (a asRelay) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+relayToken)
	r.Header.Set(protocol.SandboxHeader, a.sandbox)
	if a.session != "" {
		r.Header.Set(protocol.SessionHeader, a.session)
	}
	return http.DefaultTransport.RoundTrip(r)
}

func connectTools(t *testing.T, url, sandbox string) *mcp.ClientSession {
	t.Helper()
	return connectSession(t, url, sandbox, "")
}

// connectSession conecta como o agente de uma sessão, que se identifica.
func connectSession(t *testing.T, url, sandbox, caller string) *mcp.ClientSession {
	t.Helper()
	client := mcp.NewClient(&mcp.Implementation{Name: "teste", Version: "1"}, nil)
	session, err := client.Connect(context.Background(), &mcp.StreamableClientTransport{
		Endpoint: url + protocol.PlatformMCPPath, HTTPClient: &http.Client{Transport: asRelay{sandbox, caller}}, DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

func callTool(t *testing.T, s *mcp.ClientSession, name string, args any) (string, bool) {
	t.Helper()
	res, err := s.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	data, _ := json.Marshal(res.Content)
	return string(data), res.IsError
}

func newSandbox(t *testing.T, h harness, c *http.Client) cp.Sandbox {
	t.Helper()
	_, body := do(t, c, http.MethodPost, h.ts.URL+"/api/v1/sandboxes", `{"blueprint":"linux-claude"}`, csrf)
	var sb cp.Sandbox
	_ = json.Unmarshal([]byte(body), &sb)
	h.svc.Wait()
	return sb
}

func TestAgentePropoeEPessoaAprova(t *testing.T) {
	h := newHarness(t)
	c := h.login(t, ana)
	sb := newSandbox(t, h, c)
	tools := connectTools(t, h.ts.URL, sb.ID)

	if !strings.Contains(tools.InitializeResult().Instructions, "propose_blueprint") {
		t.Fatal("o agente precisa receber as instruções de uso")
	}
	if out, failed := callTool(t, tools, "propose_blueprint", map[string]any{"name": ""}); !failed || !strings.Contains(out, "nome") {
		t.Fatalf("sem nome: %s", out)
	}
	out, failed := callTool(t, tools, "propose_blueprint", map[string]any{"name": "API pronta", "instructions": "Rode make test.", "setup_script": "npm ci"})
	if failed || !strings.Contains(out, "pending_approval") {
		t.Fatalf("propor: %s", out)
	}
	if out, failed := callTool(t, tools, "get_environment", map[string]any{}); failed || !strings.Contains(out, sb.ID) || !strings.Contains(out, "API pronta") || !strings.Contains(out, `network\":[`) {
		t.Fatalf("ambiente: %s", out)
	}

	url := h.ts.URL + "/api/v1/blueprint-proposals"
	_, body := do(t, c, http.MethodGet, url, "", nil)
	var list struct{ Results []cp.BlueprintProposal }
	_ = json.Unmarshal([]byte(body), &list)
	if len(list.Results) != 1 || list.Results[0].Context != "Rode make test." || list.Results[0].Setup != "npm ci" {
		t.Fatalf("quem aprova precisa ver as instruções: %s", body)
	}
	one := url + "/" + list.Results[0].ID
	biaC := h.login(t, bia)
	if status, _ := do(t, biaC, http.MethodPost, one+"/approve", "", csrf); status != http.StatusNotFound {
		t.Fatalf("outra pessoa aprovou: %d", status)
	}
	if status, body := do(t, c, http.MethodPost, one+"/approve", "", csrf); status != http.StatusCreated {
		t.Fatalf("aprovar: %d %s", status, body)
	}
	if out, _ := callTool(t, tools, "list_blueprints", map[string]any{}); !strings.Contains(out, "API pronta") {
		t.Fatalf("blueprint aprovado não apareceu: %s", out)
	}

	callTool(t, tools, "propose_blueprint", map[string]any{"name": "Outra"})
	_, body = do(t, c, http.MethodGet, url, "", nil)
	_ = json.Unmarshal([]byte(body), &list)
	one = url + "/" + list.Results[0].ID
	if status, _ := do(t, c, http.MethodDelete, one, "", csrf); status != http.StatusNoContent {
		t.Fatalf("recusar: %d", status)
	}
	if status, _ := do(t, c, http.MethodDelete, one, "", csrf); status != http.StatusNotFound {
		t.Fatalf("recusar de novo: %d", status)
	}
}

func TestAgenteAbreSessao(t *testing.T) {
	h := newHarness(t)
	c := h.login(t, ana)
	sb := newSandbox(t, h, c)
	tools := connectTools(t, h.ts.URL, sb.ID)
	if out, failed := callTool(t, tools, "open_session", map[string]any{"name": "revisar", "prompt": "Veja o 'README'"}); failed || !strings.Contains(out, "revisar") {
		t.Fatalf("abrir: %s", out)
	}
	if want := sb.ID + `|revisar|claude $'Veja o \'README\''`; h.relay.created[0] != want {
		t.Fatalf("comando: %q", h.relay.created[0])
	}
	if out, failed := callTool(t, tools, "open_session", map[string]any{"name": "paralelo", "agent": "opencode", "prompt": "rode os testes"}); failed || !strings.Contains(out, "paralelo") {
		t.Fatalf("abrir com outro agente: %s", out)
	}
	if want := sb.ID + `|paralelo|opencode --prompt $'rode os testes'`; h.relay.created[1] != want {
		t.Fatalf("comando com outro agente: %q", h.relay.created[1])
	}
	h.relay.created = h.relay.created[:1]
	for _, args := range []map[string]any{{"name": "Nome Ruim"}, {"prompt": "--dangerously-skip-permissions"}, {"agent": "aider"}} {
		if out, failed := callTool(t, tools, "open_session", args); !failed {
			t.Errorf("%v deveria ser recusado: %s", args, out)
		}
	}
	audit, _ := h.store.PageAudit(context.Background(), cp.PageQuery{Limit: 1})
	if audit[0].Action != "session.create_by_agent" || audit[0].Actor != "Ana" {
		t.Fatalf("auditoria: %+v", audit[0])
	}
	// Abrir um agente em segundo plano liga a ele, não começa outro.
	if status, body := do(t, c, http.MethodPost, h.ts.URL+"/api/v1/sandboxes/"+sb.ID+"/sessions", `{"name":"bg-e7be4f3b"}`, csrf); status != http.StatusCreated {
		t.Fatalf("segundo plano: %d %s", status, body)
	}
	if got := h.relay.created[1]; got != sb.ID+"|bg-e7be4f3b|claude attach e7be4f3b" {
		t.Fatalf("comando: %q", got)
	}

	f := newFaultyHarness(t)
	broken := connectTools(t, f.ts.URL, newSandbox(t, f.harness, f.login(t, ana)).ID)
	if _, failed := callTool(t, broken, "open_session", map[string]any{}); !failed {
		t.Error("Relay fora do ar deveria falhar")
	}
}

func TestFerramentasSoAceitamORelay(t *testing.T) {
	h := newHarness(t)
	for name, headers := range map[string]map[string]string{
		"sem token":    {protocol.SandboxHeader: "sbx-1"},
		"token errado": {protocol.SandboxHeader: "sbx-1", "Authorization": "Bearer outro"},
		"sem sandbox":  {"Authorization": "Bearer " + relayToken},
	} {
		if status, _ := do(t, http.DefaultClient, http.MethodPost, h.ts.URL+protocol.PlatformMCPPath, `{}`, headers); status != http.StatusUnauthorized {
			t.Errorf("%s: %d", name, status)
		}
	}
}

func TestFerramentasNaoVazamErrosInternos(t *testing.T) {
	h := newFaultyHarness(t)
	c := h.login(t, ana)
	sb := newSandbox(t, h.harness, c)
	tools := connectTools(t, h.ts.URL, sb.ID)
	h.db.Fail("ListBlueprints", "ListProposals", "PutProposal")
	for _, name := range []string{"get_environment", "list_blueprints", "propose_blueprint"} {
		args := map[string]any{}
		if name == "propose_blueprint" {
			args["name"] = "API"
		}
		if out, failed := callTool(t, tools, name, args); !failed || strings.Contains(out, "simulada") {
			t.Errorf("%s: %s", name, out)
		}
	}
	if status, _ := do(t, c, http.MethodGet, h.ts.URL+"/api/v1/blueprint-proposals", "", nil); status != http.StatusInternalServerError {
		t.Errorf("listar propostas: %d", status)
	}
}

func TestAgenteCriaEEscolheBlueprintDoRepositorio(t *testing.T) {
	h := newHarness(t)
	c := h.login(t, ana)
	_, body := do(t, c, http.MethodPost, h.ts.URL+"/api/v1/sandboxes", `{"blueprint":"auto","repoUrl":"https://gitlab.com/g/api"}`, csrf)
	var sb cp.Sandbox
	_ = json.Unmarshal([]byte(body), &sb)
	h.svc.Wait()
	tools := connectTools(t, h.ts.URL, sb.ID)

	out, failed := callTool(t, tools, "create_blueprint", map[string]any{"name": "API pronta"})
	if failed || !strings.Contains(out, "snap-") {
		t.Fatalf("criar: %s", out)
	}
	if out, _ := callTool(t, tools, "list_blueprints", nil); !strings.Contains(out, "API pronta") {
		t.Fatalf("o agente vê o que criou: %s", out)
	}
	mine := want(t, c, "GET", h.ts.URL+"/api/v1/blueprints?private=true", "", 200)
	if !strings.Contains(mine, `"repo":"gitlab.com/g/api"`) {
		t.Fatalf("a pessoa vê: %s", mine)
	}
	if theirs := want(t, h.login(t, bia), "GET", h.ts.URL+"/api/v1/blueprints", "", 200); strings.Contains(theirs, "API pronta") {
		t.Fatalf("outra pessoa não vê: %s", theirs)
	}
	if out, failed := callTool(t, tools, "use_blueprint", map[string]any{"id": "linux-claude"}); failed {
		t.Fatalf("escolher: %s", out)
	}
	if _, failed := callTool(t, tools, "use_blueprint", map[string]any{"id": "nada"}); !failed {
		t.Fatal("blueprint inexistente")
	}
	if _, failed := callTool(t, tools, "create_blueprint", map[string]any{"name": ""}); !failed {
		t.Fatal("sem nome")
	}
}

func TestAgenteVeOsRecursosETrocaPorSandboxMaior(t *testing.T) {
	h := newFullHarness(t)
	c := h.login(t, ana)
	sb := newSandbox(t, h.harness, c)
	h.svc.Wait()
	err := h.store.CreateBlueprint(context.Background(), cp.Blueprint{ID: "maior", Name: "Com Docker", SessionInit: "claude", MemoryMB: 6144, Docker: true, Source: cp.BlueprintSnapshot})
	if err != nil {
		t.Fatal(err)
	}
	tools := connectTools(t, h.ts.URL, sb.ID)
	if out, _ := callTool(t, tools, "get_environment", nil); !strings.Contains(out, `memoryMb\":2048`) || !strings.Contains(out, `docker\":false`) {
		t.Fatalf("ambiente sem recursos: %s", out)
	}
	if out, _ := callTool(t, tools, "list_blueprints", nil); !strings.Contains(out, `memoryMb\":6144`) {
		t.Fatalf("lista sem recursos: %s", out)
	}
	if out, failed := callTool(t, tools, "move_to_blueprint", map[string]any{"blueprint": "linux-claude", "reason": "mais memória"}); !failed || !strings.Contains(out, "não tem mais recursos") {
		t.Fatalf("blueprint igual: %s", out)
	}
	out, failed := callTool(t, tools, "move_to_blueprint", map[string]any{"blueprint": "maior", "reason": "subir a stack com Docker"})
	if failed || !strings.Contains(out, "A troca começou") {
		t.Fatalf("trocar: %s", out)
	}
	h.svc.Wait()
	h.auto.Wait()
}

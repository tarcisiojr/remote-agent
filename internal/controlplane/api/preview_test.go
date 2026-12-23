package api

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strings"
	"testing"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/preview"
)

type noPorts struct{}

func (noPorts) DialPort(context.Context, string, int) (net.Conn, error) {
	return nil, errors.New("sem rede no teste")
}

func TestPreviewSoParaODonoComASandboxLigada(t *testing.T) {
	proxy := preview.New(preview.Config{Domain: "preview.localhost", Keys: agenttoken.Keys{Current: testKey}}, noPorts{},
		func(context.Context, preview.Visitor, string) error { return nil })
	h := newHarnessWith(t, Config{PublicURL: "/", Preview: proxy})
	anaC := h.login(t, ana)
	_, body := do(t, anaC, http.MethodPost, h.ts.URL+"/api/v1/sandboxes", `{"blueprint":"linux-claude"}`, csrf)
	var sb cp.Sandbox
	_ = json.Unmarshal([]byte(body), &sb)
	h.svc.Wait()
	path := h.ts.URL + "/api/v1/sandboxes/" + sb.ID + "/previews"

	status, body := do(t, anaC, http.MethodPost, path, `{"port":8090}`, csrf)
	var out struct {
		URL string `json:"url"`
	}
	_ = json.Unmarshal([]byte(body), &out)
	if status != http.StatusOK || !strings.HasPrefix(out.URL, "http://"+sb.ID+"-8090.preview.localhost"+preview.LoginPath) {
		t.Fatalf("link: %d %s", status, body)
	}
	if status, _ := do(t, anaC, http.MethodPost, path, `{"port":0}`, csrf); status != http.StatusBadRequest {
		t.Fatalf("porta inválida: %d", status)
	}
	if status, _ := do(t, h.login(t, bia), http.MethodPost, path, `{"port":8090}`, csrf); status != http.StatusNotFound {
		t.Fatalf("outra pessoa: %d", status)
	}
	// O administrador vê a sandbox, mas não entra na aplicação dela, e a resposta
	// é a mesma de quem nem a vê.
	if status, _ := do(t, h.login(t, ops), http.MethodPost, path, `{"port":8090}`, csrf); status != http.StatusNotFound {
		t.Fatalf("administrador: %d", status)
	}

	// Os endereços de preview não chegam à API, mesmo num caminho dela.
	req, _ := http.NewRequest(http.MethodGet, h.ts.URL+"/api/v1/me", nil)
	req.Host = sb.ID + "-8090.preview.localhost"
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized || resp.Header.Get("Content-Security-Policy") != "default-src 'none'" {
		t.Fatalf("preview: %d %v", resp.StatusCode, resp.Header)
	}

	if _, err := h.svc.Suspend(context.Background(), cp.User{ID: sb.OwnerID, Role: cp.RoleDev}, sb.ID); err != nil {
		t.Fatal(err)
	}
	h.svc.Wait()
	if status, _ := do(t, anaC, http.MethodPost, path, `{"port":8090}`, csrf); status != http.StatusConflict {
		t.Fatalf("sandbox desligada: %d", status)
	}
}

func TestPreviewDesligado(t *testing.T) {
	h := newHarness(t)
	anaC := h.login(t, ana)
	_, body := do(t, anaC, http.MethodPost, h.ts.URL+"/api/v1/sandboxes", `{"blueprint":"linux-claude"}`, csrf)
	var sb cp.Sandbox
	_ = json.Unmarshal([]byte(body), &sb)
	h.svc.Wait()
	status, body := do(t, anaC, http.MethodPost, h.ts.URL+"/api/v1/sandboxes/"+sb.ID+"/previews", `{"port":8090}`, csrf)
	if status != http.StatusNotFound || !strings.Contains(body, "preview_disabled") {
		t.Fatalf("%d %s", status, body)
	}
}

// openPorts diz ao serviço que a sandbox está ligada com estas portas.
type openPorts struct {
	id    *string
	ports []int
}

func (o openPorts) List(context.Context) ([]cp.LiveSandbox, error) {
	return []cp.LiveSandbox{{ID: *o.id, Ports: o.ports}}, nil
}

// noRedirect devolve o redirecionamento em vez de segui-lo.
func noRedirect(c *http.Client) *http.Client {
	out := *c
	out.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &out
}

func TestEnderecoFixoPassaPelaPlataforma(t *testing.T) {
	var id string
	proxy := preview.New(preview.Config{Domain: "preview.localhost", Keys: agenttoken.Keys{Current: testKey}, Platform: "http://plataforma"}, noPorts{},
		func(context.Context, preview.Visitor, string) error { return nil })
	h := newHarnessLive(t, Config{PublicURL: "/entrar", Preview: proxy}, openPorts{&id, []int{5173, 70000}})
	anaC := h.login(t, ana)
	sb := newSandbox(t, h, anaC)
	id = sb.ID

	tools := connectTools(t, h.ts.URL, sb.ID)
	out, failed := callTool(t, tools, "list_preview_urls", map[string]any{})
	if failed || !strings.Contains(out, "http://"+sb.ID+"-5173.preview.localhost/") || strings.Contains(out, "70000") {
		t.Fatalf("endereços: %s", out)
	}

	open := func(c *http.Client, path string) *http.Response {
		t.Helper()
		resp, err := noRedirect(c).Get(h.ts.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp
	}
	path := "/api/v1/sandboxes/" + sb.ID + "/previews/"
	if resp := open(anaC, path+"5173"); resp.StatusCode != http.StatusSeeOther ||
		!strings.HasPrefix(resp.Header.Get("Location"), "http://"+sb.ID+"-5173.preview.localhost"+preview.LoginPath) {
		t.Fatalf("dono: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	if resp := open(http.DefaultClient, path+"5173"); resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/entrar" {
		t.Fatalf("sem login: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	for name, c := range map[string]struct {
		client *http.Client
		path   string
		status int
	}{
		"outra pessoa":   {h.login(t, bia), path + "5173", http.StatusNotFound},
		"administrador":  {h.login(t, ops), path + "5173", http.StatusNotFound},
		"porta torta":    {anaC, path + "x", http.StatusNotFound},
		"porta inválida": {anaC, path + "0", http.StatusNotFound},
	} {
		if resp := open(c.client, c.path); resp.StatusCode != c.status {
			t.Errorf("%s: %d", name, resp.StatusCode)
		}
	}
	if _, err := h.svc.Suspend(context.Background(), cp.User{ID: sb.OwnerID, Role: cp.RoleDev}, sb.ID); err != nil {
		t.Fatal(err)
	}
	h.svc.Wait()
	if resp := open(anaC, path+"5173"); resp.StatusCode != http.StatusConflict {
		t.Fatalf("sandbox desligada: %d", resp.StatusCode)
	}
	if out, failed := callTool(t, tools, "list_preview_urls", map[string]any{}); !failed || !strings.Contains(out, "não está rodando") {
		t.Fatalf("desligada: %s", out)
	}
}

// Desligado pela regra do time, ninguém abre, nem por um endereço já guardado, e o
// agente fica sabendo por quê.
func TestPreviewDesligadoPelaRegra(t *testing.T) {
	proxy := preview.New(preview.Config{Domain: "preview.localhost", Keys: agenttoken.Keys{Current: testKey}, Platform: "http://plataforma"}, noPorts{},
		func(context.Context, preview.Visitor, string) error { return nil })
	var id string
	h := newHarnessLive(t, Config{PublicURL: "/entrar", Preview: proxy}, openPorts{&id, []int{5173}})
	anaC := h.login(t, ana)
	sb := newSandbox(t, h, anaC)
	id = sb.ID
	ctx := context.Background()
	org, _ := h.store.Organization(ctx)
	org.Policy.Sandbox.Preview = new(false)
	if err := h.store.SetOrganization(ctx, org); err != nil {
		t.Fatal(err)
	}
	const why = "a organização não deixa abrir no navegador"
	path := h.ts.URL + "/api/v1/sandboxes/" + sb.ID + "/previews"
	if status, body := do(t, anaC, http.MethodPost, path, `{"port":5173}`, csrf); status != http.StatusForbidden || !strings.Contains(body, "preview_not_allowed") || !strings.Contains(body, why) {
		t.Errorf("link: %d %s", status, body)
	}
	if status, body := do(t, anaC, http.MethodGet, path+"/5173", "", nil); status != http.StatusForbidden || !strings.Contains(body, why) {
		t.Errorf("endereço fixo: %d %s", status, body)
	}
	if out, failed := callTool(t, connectTools(t, h.ts.URL, sb.ID), "list_preview_urls", map[string]any{}); !failed || !strings.Contains(out, why) {
		t.Errorf("ferramenta: %v %s", failed, out)
	}
	if err := h.svc.CheckPreview(ctx, sb.OwnerID, sb.ID); err == nil || !strings.Contains(err.Error(), why) {
		t.Errorf("a cada pedido: %v", err)
	}
	org, _ = h.store.Organization(ctx)
	org.Policy.Sandbox = cp.SandboxRules{}
	if err := h.store.SetOrganization(ctx, org); err != nil {
		t.Fatal(err)
	}
	if err := h.svc.CheckPreview(ctx, sb.OwnerID, sb.ID); err != nil {
		t.Errorf("religado: %v", err)
	}
	if err := h.svc.CheckPreview(ctx, "outra", sb.ID); err == nil {
		t.Error("só o dono abre")
	}
}

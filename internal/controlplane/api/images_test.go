package api

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/auth"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/images"
	"remote-agents/internal/controlplane/memstore"
	"remote-agents/internal/controlplane/provider"
)

// Da versão impedida à exceção, pela API.
func TestSegurancaDasImagens(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	store := memstore.New()
	prov := &cptest.Builder{
		Provider: cptest.NewProvider(),
		Build:    func(provider.BuildRequest, io.Writer) error { return nil },
		Scan: func(string) ([]provider.Vulnerability, error) {
			return []provider.Vulnerability{{ID: "CVE-2099-0002", Package: "lodash", Version: "4.17.4", Fixed: "4.17.12", Severity: "CRITICAL"}}, nil
		},
	}
	services := testServicesOn(prov, cp.Config{AgentKeys: agenttoken.Keys{Current: testKey}, SandboxImage: "img:dev"}, store, nil, nil)
	svc, authn := services.Sandboxes, auth.NewDev("/api/auth/callback")
	ts := httptest.NewServer(handler(t, New(Config{PublicURL: "/"}, services, authn, &fakeRelay{}, log, &ImageRoutes{Images: svc.Images().(*images.Service)})))
	t.Cleanup(ts.Close)
	h := harness{ts: ts, svc: svc, store: store, authn: authn}
	admin, dev := h.login(t, ops), h.login(t, ana)
	expect := func(c *http.Client, method, path, body string, status int, contains ...string) string {
		t.Helper()
		got, out := do(t, c, method, ts.URL+"/api/v1"+path, body, csrf)
		for _, text := range contains {
			if !strings.Contains(out, text) {
				t.Errorf("%s %s sem %s: %s", method, path, text, out)
			}
		}
		if got != status {
			t.Fatalf("%s %s: %d %s", method, path, got, out)
		}
		return out
	}
	expect(admin, "PUT", "/blueprints/linux-claude", `{"devcontainer":"{\"name\":\"Linux\",\"build\":{\"dockerfile\":\"Dockerfile\"}}","dockerfile":"FROM img:dev\nRUN true"}`, 202)
	svc.Wait()

	expect(dev, "GET", "/blueprints/linux-claude", "", 200, `"status":"blocked"`, `"blocking":1`, `"blockedReason":"A imagem deste blueprint foi impedida: 1 falha crítica`)
	findings := "/blueprints/linux-claude/versions/1/findings"
	expect(dev, "GET", findings+"?blocking=true", "", 200, `"id":"CVE-2099-0002"`, `"key":"CVE-2099-0002|lodash|4.17.4"`, `"group":"own"`)
	expect(dev, "GET", findings+"?severity=HIGH", "", 200, `"results":[]`)
	expect(dev, "GET", "/blueprints/linux-claude/versions/9/findings", "", 404)
	expect(dev, "GET", "/blueprints/linux-claude/versions/x/findings", "", 404)
	expect(admin, "POST", "/blueprints/linux-claude/versions/x/scan", "", 404)
	expect(admin, "POST", "/blueprints/linux-claude/versions/1/scan", "", 409, "acabou de ser verificada")

	exception := `{"scope":"blueprint","targetId":"linux-claude","kind":"vulnerability","vulnId":"CVE-2099-0002","package":"lodash","reason":"o caminho não é usado","days":30}`
	expect(dev, "POST", "/image-exceptions", exception, 403)
	expect(admin, "POST", "/image-exceptions", `{`, 400)
	expect(admin, "POST", "/image-exceptions", strings.Replace(exception, `"days":30`, `"days":300`, 1), 422, "90 dias")
	created := expect(admin, "POST", "/image-exceptions", exception, 201, `"author":"Ops"`)
	expect(dev, "GET", "/image-exceptions?kind=vulnerability", "", 200, `"vulnId":"CVE-2099-0002"`)
	expect(dev, "GET", "/blueprints", "", 200, `"version":1`)
	if out := expect(dev, "GET", "/blueprints", "", 200); strings.Contains(out, `"blocked"`) {
		t.Fatalf("com a exceção, ele abre sandboxes: %s", out)
	}
	_, id, _ := strings.Cut(created, `"id":"`)
	id, _, _ = strings.Cut(id, `"`)
	expect(admin, "DELETE", "/image-exceptions/"+id, "", 204)
	expect(admin, "DELETE", "/image-exceptions/"+id, "", 404)
	expect(dev, "GET", "/blueprints", "", 200, `"blocked":"A imagem deste blueprint foi impedida`)
	expect(admin, "POST", "/sandboxes", `{"blueprint":"linux-claude"}`, 409, `"code":"image_blocked"`)

	versions, err := store.ListBlueprintVersions(t.Context(), "linux-claude")
	if err != nil {
		t.Fatal(err)
	}
	agent := cp.Agent{ID: "acme", Name: "Acme", Args: []string{"acme"}, Login: []string{"acme", "entrar"}, Hosts: []string{}, Env: []string{}, Prompt: cp.PromptArgument, Custom: true, Image: versions[0].Image, Proof: versions[0].Proof}
	if err := store.SaveCustomAgent(t.Context(), agent); err != nil {
		t.Fatal(err)
	}
	if out := expect(dev, "GET", "/agents", "", 200, `CVE-2099-0002 em lodash`); strings.Count(out, `"blocked":"A imagem do agente acme foi impedida`) != 2 {
		t.Fatalf("o agente e a entrada de login dele: %s", out)
	}
	if err := store.DeleteCustomAgent(t.Context(), "acme"); err != nil {
		t.Fatal(err)
	}

	expect(admin, "GET", "/image-security", "", 200, `"signingKey":"SHA256:`, `"scanner":true`, `"base":{`)
	expect(admin, "POST", "/image-security/signing-key/rotate", `{`, 400)
	expect(admin, "POST", "/image-security/signing-key/rotate", `{"leaked":true}`, 200, `"refused":1`)
	expect(admin, "POST", "/sandboxes", `{"blueprint":"linux-claude"}`, 409, `"code":"image_signature"`)
}

// A verificação pedida de novo só entra na fila.
func TestVerificarDeNovoPelaAPI(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	store := memstore.New()
	prov := &cptest.Builder{Provider: cptest.NewProvider(), Build: func(provider.BuildRequest, io.Writer) error { return nil }}
	services := testServicesOn(prov, cp.Config{AgentKeys: agenttoken.Keys{Current: testKey}, SandboxImage: "img:dev"}, store, nil, nil)
	svc, authn := services.Sandboxes, auth.NewDev("/api/auth/callback")
	ts := httptest.NewServer(handler(t, New(Config{PublicURL: "/"}, services, authn, &fakeRelay{}, log)))
	t.Cleanup(ts.Close)
	if err := store.SetOrganization(t.Context(), cp.Organization{Name: "Acme", Policy: cp.TeamPolicy{Blueprints: cp.BlueprintRules{BlockFrom: new(cp.SeverityNever)}}}); err != nil {
		t.Fatal(err)
	}
	c := harness{ts: ts, svc: svc, store: store, authn: authn}.login(t, ops)
	if status, body := do(t, c, "PUT", ts.URL+"/api/v1/blueprints/linux-claude", `{"devcontainer":"{\"name\":\"Linux\",\"build\":{\"dockerfile\":\"Dockerfile\"}}","dockerfile":"FROM img:dev\nRUN true"}`, csrf); status != 202 {
		t.Fatalf("salvar: %d %s", status, body)
	}
	svc.Wait()
	for _, want := range []int{http.StatusAccepted, http.StatusConflict} {
		if status, body := do(t, c, "POST", ts.URL+"/api/v1/blueprints/linux-claude/versions/1/scan", "", csrf); status != want {
			t.Fatalf("esperava %d: %d %s", want, status, body)
		}
	}
}

// Relatar, ler a lista e só então apagar, pela API.
func TestLimpezaDasImagensPelaAPI(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	store := memstore.New()
	prov := &cptest.Builder{Provider: cptest.NewProvider(), Build: func(provider.BuildRequest, io.Writer) error { return nil }, Size: 7, Compactable: true}
	services := testServicesOn(prov, cp.Config{AgentKeys: agenttoken.Keys{Current: testKey}, SandboxImage: "img:dev"}, store, nil, nil)
	svc, authn := services.Sandboxes, auth.NewDev("/api/auth/callback")
	guard := svc.Images().(*images.Service)
	ts := httptest.NewServer(handler(t, New(Config{PublicURL: "/"}, services, authn, &fakeRelay{}, log, &ImageRoutes{Images: guard})))
	t.Cleanup(ts.Close)
	h := harness{ts: ts, svc: svc, store: store, authn: authn}
	admin, dev := h.login(t, ops), h.login(t, ana)
	expect := func(c *http.Client, method, path, body string, status int, contains ...string) {
		t.Helper()
		got, out := do(t, c, method, ts.URL+"/api/v1/image-cleanup"+path, body, csrf)
		for _, text := range contains {
			if !strings.Contains(out, text) {
				t.Errorf("%s %s sem %s: %s", method, path, text, out)
			}
		}
		if got != status {
			t.Fatalf("%s %s: %d %s", method, path, got, out)
		}
	}
	const old = "remote-agents/blueprint-antigo:1-aaaa"
	prov.Push(old, cptest.DigestOf(old))
	leftover := "/leftovers?ref=" + url.QueryEscape(old)
	for _, c := range [][3]string{{"GET", "", ""}, {"PUT", "", `{"mode":"report"}`}, {"DELETE", leftover, ""}, {"POST", "/compact", ""}} {
		expect(dev, c[0], c[1], c[2], 403)
	}
	expect(admin, "GET", "", "", 200, `"supported":true`, `"mode":"off"`, `"waitDays":7`, `"leftovers":[]`, `"disk":{"available":true`)
	expect(admin, "PUT", "", `{`, 400)
	expect(admin, "PUT", "", `{"mode":"tudo"}`, 422)
	expect(admin, "PUT", "", `{"mode":"delete"}`, 409, "leia a lista")
	expect(admin, "PUT", "", `{"mode":"report","compactHour":3,"timeZone":"America/Sao_Paulo"}`, 200, `"mode":"report"`, `"hour":3`)
	if err := guard.Clean(t.Context()); err != nil {
		t.Fatal(err)
	}
	expect(admin, "GET", "", "", 200, `"ref":"`+old+`"`, `"totalBytes":`)
	expect(admin, "PUT", "", `{"mode":"delete"}`, 200, `"deletesAt":`)
	expect(admin, "DELETE", "/leftovers?ref=outra", "", 404)
	expect(admin, "DELETE", leftover, "", 204)
	expect(admin, "GET", "", "", 200, `"leftovers":[]`, `"pending":true`)
	expect(admin, "POST", "/compact", "", 202)
	expect(admin, "POST", "/compact", "", 409, "já foi pedida")
}

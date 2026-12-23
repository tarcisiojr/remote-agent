package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"remote-agents/internal/protocol"
)

// egressSync faz a chamada do proxy de saída e devolve a allowlist.
func egressSync(t *testing.T, h harness, token, body string) (int, []string) {
	t.Helper()
	status, out := do(t, http.DefaultClient, "POST", h.ts.URL+protocol.EgressPolicyPath, body, map[string]string{"Authorization": "Bearer " + token})
	var policy protocol.EgressPolicy
	_ = json.Unmarshal([]byte(out), &policy)
	return status, policy.Allow
}

func TestRede(t *testing.T) {
	h := newHarness(t)
	admin := h.login(t, ops)
	base := h.ts.URL + "/api/v1/network"
	expect := func(method, path, body string, status int, contains string) {
		t.Helper()
		got, out := do(t, admin, method, base+path, body, csrf)
		if got != status || !strings.Contains(out, contains) {
			t.Fatalf("%s %s: %d %s", method, path, got, out)
		}
	}

	if status, _ := egressSync(t, h, "errado", `{}`); status != http.StatusUnauthorized {
		t.Fatalf("token errado: %d", status)
	}
	status, allow := egressSync(t, h, relayToken, `{"base":["pypi.org",".github.com"],
		"blocked":[{"host":"evil.example","count":2,"lastAt":"2026-12-20T10:00:00Z"}]}`)
	if status != http.StatusOK || strings.Join(allow, ",") != "pypi.org,.github.com" {
		t.Fatalf("sincronia: %d %v", status, allow)
	}

	expect("GET", "/hosts?_sort=host:asc", "", 200, `"acceptsUploads":true,"allowed":true,"host":".github.com","source":"installation"`)
	expect("POST", "/hosts", `{"host":"com.br"}`, 422, "sufixo público")
	expect("POST", "/hosts", `{"host":"https://*.exemplo.com/x"}`, 201, `"host":".exemplo.com"`)
	expect("DELETE", "/hosts/pypi.org", "", 204, "")
	expect("GET", "/hosts?allowed=false", "", 200, `"host":"pypi.org"`)
	expect("GET", "/blocks", "", 200, `"count":2,"host":"evil.example"`)
	expect("DELETE", "/hosts/.exemplo.com", "", 204, "")
	expect("DELETE", "/hosts/.exemplo.com", "", 404, "")

	if _, allow := egressSync(t, h, relayToken, `{"base":["pypi.org",".github.com"]}`); strings.Join(allow, ",") != ".github.com" {
		t.Fatalf("allowlist sem o desligado: %v", allow)
	}
}

func TestRedeSoParaAdmin(t *testing.T) {
	h := newHarness(t)
	dev := h.login(t, ana)
	for _, r := range [][2]string{{"GET", "/hosts"}, {"POST", "/hosts"}, {"DELETE", "/hosts/pypi.org"}, {"GET", "/blocks"}} {
		if status, _ := do(t, dev, r[0], h.ts.URL+"/api/v1/network"+r[1], `{"host":"x.com"}`, csrf); status != http.StatusForbidden {
			t.Errorf("%v: %d", r, status)
		}
	}
}

func TestRedeDeUmBlueprint(t *testing.T) {
	h := newHarness(t)
	owner := h.login(t, ana)
	var own struct {
		ID string `json:"id"`
	}
	if status, body := do(t, owner, "POST", h.ts.URL+"/api/v1/blueprints/linux-claude/duplicate", "", csrf); json.Unmarshal([]byte(body), &own) != nil || own.ID == "" {
		t.Fatalf("duplicar: %d %s", status, body)
	}
	expect := func(method, path, body string, status int, contains string) {
		t.Helper()
		got, out := do(t, owner, method, h.ts.URL+"/api/v1/blueprints/"+own.ID+"/network"+path, body, csrf)
		if got != status || !strings.Contains(out, contains) {
			t.Fatalf("%s %s: %d %s", method, path, got, out)
		}
	}
	caller := func(token string) (int, string) {
		return do(t, http.DefaultClient, "POST", h.ts.URL+protocol.EgressCallerPath, `{"ip":"10.0.0.5"}`, map[string]string{"Authorization": "Bearer " + token})
	}
	egressSync(t, h, relayToken, `{"base":["pypi.org"],"identifies":true,"sources":["10.0.0.5"]}`)

	expect("GET", "", "", 200, `"restricted":false`)
	expect("PUT", "", `{}`, 422, "informe os destinos")
	expect("PUT", "", `{"hosts":["pypi.org","fora.example"]}`, 200, `"status":"outside"`)
	expect("PUT", "", `{"hosts":[]}`, 409, `"code":"network_list_changed"`)
	expect("PUT", "", `{"hosts":[],"revision":1}`, 200, `"restricted":true,"hosts":[]`)
	expect("DELETE", "?revision=1", "", 409, `"code":"network_list_changed"`)

	// Um proxy que não pergunta de quem é cada conexão não recebe a lista.
	if status, _ := egressSync(t, h, relayToken, `{"base":["pypi.org"]}`); status != http.StatusConflict {
		t.Fatalf("proxy anterior: %d", status)
	}
	expect("DELETE", "?revision=2", "", 204, "")

	if status, _ := caller("errado"); status != http.StatusUnauthorized {
		t.Fatalf("token errado: %d", status)
	}
	if status, body := caller(relayToken); status != 200 || !strings.Contains(body, `"kind":"build"`) || !strings.Contains(body, "pypi.org") {
		t.Fatalf("de quem é: %d %s", status, body)
	}
}

func TestPedidoDeDestinoPelaAPI(t *testing.T) {
	h := newHarness(t)
	admin, dev := h.login(t, ops), h.login(t, ana)
	expect := func(who *http.Client, method, path, body string, status int, contains ...string) string {
		t.Helper()
		got, out := do(t, who, method, h.ts.URL+"/api/v1"+path, body, csrf)
		if got != status {
			t.Fatalf("%s %s: %d %s", method, path, got, out)
		}
		for _, c := range contains {
			if !strings.Contains(out, c) {
				t.Fatalf("%s %s sem %s: %s", method, path, c, out)
			}
		}
		return out
	}
	ask := func(host string) string {
		t.Helper()
		var r struct{ ID string }
		out := expect(dev, "POST", "/network/requests", `{"blueprintId":"linux-claude","host":"`+host+`","reason":"pacotes do projeto"}`, 201, `"status":"pending"`, `"mine":true`)
		if err := json.Unmarshal([]byte(out), &r); err != nil {
			t.Fatal(err)
		}
		return r.ID
	}
	egressSync(t, h, relayToken, `{"base":["pypi.org"],"identifies":true,"sources":["10.0.0.5"]}`)
	expect(admin, "GET", "/network/identity", "", 200, `"state":"ok"`)
	expect(dev, "POST", "/network/requests", `{"blueprintId":"linux-claude","host":"pypi.org","reason":"pacotes do projeto"}`, 409, `"network_host_available"`)

	first, second, third := ask("a.example.com"), ask("b.example.com"), ask("c.example.com")
	expect(admin, "GET", "/network/requests?status=pending", "", 200, first, second, third, `"requestedBy":`)
	if out := expect(h.login(t, bia), "GET", "/network/requests", "", 200); strings.Contains(out, first) {
		t.Fatalf("Bia vê o pedido de Ana: %s", out)
	}
	expect(admin, "DELETE", "/network/requests/"+first, "", 404)
	expect(dev, "DELETE", "/network/requests/"+first, "", 204)
	expect(admin, "POST", "/network/requests/"+second+"/reject", `{"note":"não"}`, 200, `"status":"rejected"`)
	expect(admin, "POST", "/network/requests/"+third+"/approve", `{"days":365}`, 422)
	expect(admin, "POST", "/network/requests/"+third+"/approve", `{"days":30}`, 200, `"status":"approved"`)
	expect(admin, "POST", "/network/requests/"+third+"/approve", `{}`, 409, `"network_request_answered"`)
	expect(admin, "GET", "/network/grants", "", 200, `"host":"c.example.com"`, `"expiresAt":`)
	expect(dev, "GET", "/blueprints/linux-claude/network", "", 200, `"granted":[{"host":"c.example.com"`)
	expect(admin, "DELETE", "/network/grants/linux-claude/c.example.com", "", 204)
	expect(admin, "DELETE", "/network/grants/linux-claude/c.example.com", "", 404)

	for _, path := range []string{"/network/requests", "/network/requests/x/approve", "/network/requests/x/reject"} {
		expect(admin, "POST", path, `{`, 400)
	}
}

func TestDestinosDoTimePelaAPI(t *testing.T) {
	h := newHarness(t)
	admin, dev := h.login(t, ops), h.login(t, ana)
	expect := func(who *http.Client, method, path, body string, status int, contains ...string) string {
		t.Helper()
		got, out := do(t, who, method, h.ts.URL+"/api/v1"+path, body, csrf)
		if got != status {
			t.Fatalf("%s %s: %d %s", method, path, got, out)
		}
		for _, c := range contains {
			if !strings.Contains(out, c) {
				t.Fatalf("%s %s sem %s: %s", method, path, c, out)
			}
		}
		return out
	}
	created := func(out string) string {
		t.Helper()
		var r struct{ ID string }
		if err := json.Unmarshal([]byte(out), &r); err != nil {
			t.Fatal(err)
		}
		return r.ID
	}
	egressSync(t, h, relayToken, `{"base":["pypi.org"],"identifies":true,"sources":["10.0.0.5"]}`)
	team := created(expect(admin, "POST", "/teams", `{"name":"Plataforma"}`, 201))
	path := "/teams/" + team + "/network"
	ask := `{"teamId":"` + team + `","host":"registry.example.com","reason":"pacotes do time"}`
	expect(dev, "GET", path, "", 404)
	expect(dev, "POST", "/network/requests", ask, 404)
	expect(admin, "POST", "/teams/"+team+"/members", `{"email":"`+ana.Email+`","role":"member"}`, 201)

	expect(dev, "GET", path, "", 200, `"hosts":[]`, `"waiting":[]`)
	expect(dev, "POST", "/network/requests", `{"host":"registry.example.com","reason":"pacotes do time"}`, 422)
	id := created(expect(dev, "POST", "/network/requests", ask, 201, `"team":"Plataforma"`))
	expect(dev, "POST", "/network/requests/"+id+"/approve", `{}`, 403)
	expect(admin, "GET", "/network/requests?teamId="+team, "", 200, id)
	expect(admin, "POST", "/network/requests/"+id+"/approve", `{"days":30}`, 200, `"status":"approved"`)
	expect(dev, "GET", path, "", 200, `"host":"registry.example.com"`)
	expect(dev, "DELETE", path+"/registry.example.com", "", 403)
	expect(admin, "GET", "/network/grants?teamId="+team, "", 200, `"team":"Plataforma"`)
	expect(admin, "DELETE", path+"/registry.example.com", "", 204)
	expect(admin, "DELETE", path+"/registry.example.com", "", 404)
}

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

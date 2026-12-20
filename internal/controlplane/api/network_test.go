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

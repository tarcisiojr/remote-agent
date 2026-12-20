package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
)

const acmeTheme = `{"name":"acme","type":"registry:theme","version":"1.0","cssVars":{"theme":{"font-sans":"X"},
	"light":{"primary":"#1d4ed8"}},"x-platform":{"brand":{"productName":"ACME Agents"}}}`

func TestCicloDeVidaDoTema(t *testing.T) {
	h := newHarness(t)
	admin := h.login(t, ops)
	base := h.ts.URL + "/api"
	expect := func(c *http.Client, method, path, body string, status int, contains string) string {
		t.Helper()
		got, out := do(t, c, method, base+path, body, csrf)
		if got != status || !strings.Contains(out, contains) {
			t.Fatalf("%s %s: %d %s", method, path, got, out)
		}
		return out
	}

	expect(http.DefaultClient, "GET", "/branding", "", 200, `"productName":""`)
	expect(admin, "POST", "/v1/themes", `{"name":"x"}`, 422, "invalid_theme")
	expect(admin, "POST", "/v1/themes", strings.Repeat(" ", 70<<10), 413, "too_large")
	var installed struct {
		Theme   cp.Theme
		Ignored []string
	}
	_ = json.Unmarshal([]byte(expect(admin, "POST", "/v1/themes", acmeTheme, 201, "font-sans")), &installed)
	id := installed.Theme.ID

	// Instalar não muda nada para os outros; a prévia é só do administrador.
	if out := expect(http.DefaultClient, "GET", "/theme.css", "", 200, ""); out != "" {
		t.Fatalf("tema ainda não ativado: %q", out)
	}
	expect(admin, "GET", "/v1/themes/"+id+"/theme.css", "", 200, "#1d4ed8")
	expect(admin, "GET", "/v1/themes/nada/theme.css", "", 404, "")

	expect(admin, "PUT", "/v1/themes/active", `{`, 400, "")
	expect(admin, "PUT", "/v1/themes/active", `{"id":"nada"}`, 404, "")
	expect(admin, "PUT", "/v1/themes/active", `{"id":"`+id+`"}`, 204, "")
	expect(http.DefaultClient, "GET", "/theme.css", "", 200, "--primary: #1d4ed8")
	expect(http.DefaultClient, "GET", "/branding", "", 200, "ACME Agents")
	expect(admin, "GET", "/v1/themes", "", 200, `"active":true`)
	expect(admin, "DELETE", "/v1/themes/"+id, "", 409, "")

	expect(admin, "PUT", "/v1/themes/active", `{"id":""}`, 204, "")
	expect(admin, "DELETE", "/v1/themes/"+id, "", 204, "")
}

func TestTemaSoParaAdmin(t *testing.T) {
	h := newHarness(t)
	dev := h.login(t, ana)
	for _, r := range [][2]string{{"GET", "/themes"}, {"POST", "/themes"}, {"PUT", "/themes/active"}, {"GET", "/themes/x/theme.css"}, {"DELETE", "/themes/x"}} {
		if status, _ := do(t, dev, r[0], h.ts.URL+"/api/v1"+r[1], "{}", csrf); status != http.StatusForbidden {
			t.Errorf("%v: %d", r, status)
		}
	}
}

func TestTemaCacheEManifestoCorrompido(t *testing.T) {
	h := newHarness(t)
	resp, err := http.Get(h.ts.URL + "/api/theme.css")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	status, _ := do(t, http.DefaultClient, "GET", h.ts.URL+"/api/theme.css", "", map[string]string{"If-None-Match": resp.Header.Get("ETag")})
	if status != http.StatusNotModified {
		t.Fatalf("ETag: %d", status)
	}
	// Um manifesto adulterado no banco nunca vira CSS.
	ctx := context.Background()
	_ = h.store.CreateTheme(ctx, cp.Theme{ID: "thm-x", Manifest: []byte(`{"cssVars":{"light":{"primary":"url(x)"}}}`)})
	_ = h.store.ActivateTheme(ctx, "thm-x")
	if status, body := do(t, http.DefaultClient, "GET", h.ts.URL+"/api/theme.css", "", nil); status != 200 || body != "" {
		t.Fatalf("%d %q", status, body)
	}
}

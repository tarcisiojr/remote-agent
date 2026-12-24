package api

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/auth"
	"remote-agents/internal/protocol"
)

type nopApplier struct{}

func (nopApplier) ApplyProfile(context.Context, string) error { return nil }

const skillText = "---\nname: deploy\ndescription: Use ao publicar.\n---\n# Deploy\n"

func skillBody(extra string) string {
	files, _ := json.Marshal(map[string]string{"SKILL.md": skillText + extra})
	return `{"files":` + string(files) + `}`
}

func TestPerfisPelaAPI(t *testing.T) {
	h := newHarness(t)
	c, admin := h.login(t, ana), h.login(t, ops)
	api := h.ts.URL + "/api/v1"
	expect := func(c *http.Client, method, path, body string, status int, says string) string {
		t.Helper()
		got, out := do(t, c, method, api+path, body, csrf)
		if got != status || !strings.Contains(out, says) {
			t.Fatalf("%s %s: %d %s", method, path, got, out)
		}
		return out
	}
	id := func(body string) string {
		var v struct{ ID string }
		_ = json.Unmarshal([]byte(body), &v)
		return v.ID
	}
	expect(c, http.MethodGet, "/profiles/me", "", 200, `"instructions":null`)
	expect(c, http.MethodPut, "/profiles/me/instructions", `{"text":"Prefira tabelas.","version":0}`, 204, "")
	expect(c, http.MethodGet, "/profiles/me", "", 200, `Prefira tabelas.`)
	mine := id(expect(c, http.MethodPost, "/profiles/me/skills", skillBody(""), 201, `"authorName":"Ana"`))
	expect(c, http.MethodPost, "/profiles/me/skills", skillBody(""), 409, "deploy")
	expect(c, http.MethodPost, "/profiles/me/skills", `{"files":{"SKILL.md":"x"}}`, 422, "cabeçalho")
	expect(c, http.MethodPost, "/profiles/me/skills", `{`, 400, "")
	expect(c, http.MethodPost, "/profiles/organization/skills", skillBody(""), 403, "")
	expect(c, http.MethodGet, "/profiles/team-x", "", 404, "")
	expect(c, http.MethodGet, "/profile-items/"+mine, "", 200, "# Deploy")
	expect(c, http.MethodGet, "/profile-items/"+mine+"?version=1", "", 200, `"version":1`)
	expect(c, http.MethodGet, "/profile-items/"+mine+"?version=x", "", 400, "versão")
	expect(admin, http.MethodGet, "/profile-items/"+mine, "", 404, "")
	expect(c, http.MethodPut, "/profile-items/"+mine, strings.Replace(skillBody("mais"), "{", `{"version":1,`, 1), 200, `"version":2`)
	expect(c, http.MethodPut, "/profile-items/"+mine+"/state", `{"enabled":false,"required":false}`, 200, `"enabled":false`)
	expect(c, http.MethodPost, "/profile-items/"+mine+"/restore", `{"version":1}`, 200, `"version":3`)
	expect(c, http.MethodGet, "/profile-items/"+mine+"/versions", "", 200, `"authorName":"Ana"`)
	expect(admin, http.MethodGet, "/profile-items/"+mine+"/versions", "", 404, "")

	var pack bytes.Buffer
	w := zip.NewWriter(&pack)
	f, _ := w.Create("deploy/SKILL.md")
	_, _ = f.Write([]byte(skillText))
	_ = w.Close()
	expect(c, http.MethodPost, "/profiles/me/imports", pack.String(), 200, "# Deploy")
	expect(c, http.MethodPost, "/profiles/me/imports", "x", 422, ".zip")
	expect(c, http.MethodPost, "/profiles/me/imports", strings.Repeat("x", 8<<20+1), 413, "")

	org := id(expect(admin, http.MethodPost, "/profiles/organization/skills", skillBody(""), 201, ""))
	expect(c, http.MethodPut, "/profile-items/"+org+"/dismissed", `{"dismissed":true}`, 204, "")
	expect(c, http.MethodGet, "/profile-preview", "", 200, `"state":"dismissed"`)
	expect(c, http.MethodGet, "/profile-preview?teamId=nao", "", 422, "não faz parte")
	expect(c, http.MethodGet, "/profile-policy", "", 200, `"commands":false`)
	policy := `{"personalSkills":true,"commands":true,"maxFileKb":256,"maxFiles":50,"maxSkills":30,"maxLevelKb":1024,"personalPlaybooks":true,"maxPlaybooks":50,"personalMcp":true,"mcpLogins":true,"maxMcpServers":10,"maxMcpKb":1024,"mcpSeconds":60}`
	expect(c, http.MethodPut, "/profile-policy", policy, 403, "")
	expect(admin, http.MethodPut, "/profile-policy", policy, 204, "")
	team := id(expect(admin, http.MethodPost, "/teams", `{"name":"Pagamentos"}`, 201, ""))
	expect(admin, http.MethodPut, "/teams/"+team+"/profile-policy", `{"personalSkills":true,"commands":false,"personalPlaybooks":true,"personalMcp":true,"mcpLogins":true}`, 204, "")
	expect(admin, http.MethodGet, "/teams/"+team+"/profile-policy", "", 200, `"commands":false`)
	expect(c, http.MethodGet, "/teams/"+team+"/profile-policy", "", 404, "")

	sb := id(expect(c, http.MethodPost, "/sandboxes", `{"blueprint":"linux-claude"}`, 202, ""))
	h.svc.Wait()
	expect(c, http.MethodGet, "/sandboxes/"+sb+"/profile", "", 200, `"applied":false`)
	expect(c, http.MethodPost, "/sandboxes/"+sb+"/profile", "", 200, `"outdated":true`)
	expect(admin, http.MethodGet, "/sandboxes/"+sb+"/profile", "", 404, "")
	expect(c, http.MethodDelete, "/profile-items/"+mine, "", 204, "")
	expect(c, http.MethodDelete, "/profile-items/"+mine, "", 404, "")

	// Bloqueada, a pessoa nem entra.
	u := person(t, h.store, ana)
	if err := h.store.SetUserAccess(t.Context(), u.ID, cp.RoleDev, true); err != nil {
		t.Fatal(err)
	}
	expect(c, http.MethodGet, "/profiles/organization", "", 401, "")
}

// A rota interna só atende o Relay, e a sandbox é a que ele autenticou.
func TestPerfilDaSandbox(t *testing.T) {
	h := newHarness(t)
	create := func(who auth.Identity, text string) string {
		c := h.login(t, who)
		do(t, c, http.MethodPut, h.ts.URL+"/api/v1/profiles/me/instructions", `{"text":"`+text+`","version":0}`, csrf)
		_, body := do(t, c, http.MethodPost, h.ts.URL+"/api/v1/sandboxes", `{"blueprint":"linux-claude"}`, csrf)
		var sb cp.Sandbox
		_ = json.Unmarshal([]byte(body), &sb)
		h.svc.Wait()
		return sb.ID
	}
	ofAna, ofBia := create(ana, "Texto da Ana"), create(bia, "Texto da Bia")
	call := func(method, token, sandbox, body string) (int, string) {
		return do(t, http.DefaultClient, method, h.ts.URL+protocol.PlatformProfilePath, body, map[string]string{"Authorization": "Bearer " + token, protocol.SandboxHeader: sandbox})
	}
	status, body := call(http.MethodGet, relayToken, ofAna, "")
	var p protocol.Profile
	if err := json.Unmarshal([]byte(body), &p); err != nil || status != 200 || p.Check() != nil || !strings.Contains(p.Instructions, "Texto da Ana") || strings.Contains(body, "Bia") {
		t.Fatalf("%d %s %v", status, body, err)
	}
	if status, _ := call(http.MethodPost, relayToken, ofBia, `{"hash":"`+p.Hash+`"}`); status != http.StatusConflict {
		t.Errorf("a sandbox da Bia confirmou o perfil da Ana: %d", status)
	}
	if status, _ := call(http.MethodPost, relayToken, ofAna, `{"hash":"`+p.Hash+`"}`); status != http.StatusNoContent {
		t.Errorf("confirmar: %d", status)
	}
	if status, _ := call(http.MethodPost, relayToken, ofAna, `x`); status != http.StatusBadRequest {
		t.Errorf("corpo inválido: %d", status)
	}
	for name, got := range map[string][2]string{"sem o token do Relay": {"outro", ofAna}, "sem a sandbox": {relayToken, ""}} {
		if status, _ := call(http.MethodGet, got[0], got[1], ""); status != http.StatusUnauthorized {
			t.Errorf("%s: %d", name, status)
		}
	}
	if status, _ := call(http.MethodGet, relayToken, "nao-existe", ""); status != http.StatusNotFound {
		t.Errorf("sandbox que não existe: %d", status)
	}
}

// No maior teto que a organização aceita, com o texto que o JSON mais aumenta,
// o pacote ainda cabe no que o agentd lê.
func TestPerfilNoTeto(t *testing.T) {
	h := newHarness(t)
	c, admin := h.login(t, ana), h.login(t, ops)
	must := func(c *http.Client, method, path, body string) string {
		t.Helper()
		status, out := do(t, c, method, h.ts.URL+"/api/v1"+path, body, csrf)
		if status >= 300 {
			t.Fatalf("%s %s: %d %.300s", method, path, status, out)
		}
		var v struct{ ID string }
		_ = json.Unmarshal([]byte(out), &v)
		return v.ID
	}
	must(admin, http.MethodPut, "/profile-policy", `{"personalSkills":true,"commands":false,"maxFileKb":1024,"maxFiles":50,"maxSkills":30,"maxLevelKb":4096,"personalPlaybooks":true,"maxPlaybooks":50,"personalMcp":true,"mcpLogins":true,"maxMcpServers":10,"maxMcpKb":1024,"mcpSeconds":60}`)
	team := must(admin, http.MethodPost, "/teams", `{"name":"Pagamentos"}`)
	must(admin, http.MethodPost, "/teams/"+team+"/members", `{"email":"`+ana.Email+`","role":"member"}`)
	full := func(name string) string {
		main, _ := json.Marshal("---\nname: " + name + "\ndescription: d\n---\n")
		body := `{"files":{"SKILL.md":` + string(main)
		for i, size := range []int{1 << 20, 1 << 20, 1 << 20, 1<<20 - 1024} {
			body += fmt.Sprintf(`,"%d.md":"%s"`, i, strings.Repeat("<&>", size/3))
		}
		return body + "}}"
	}
	must(admin, http.MethodPost, "/profiles/organization/skills", full("da-org"))
	must(admin, http.MethodPost, "/profiles/"+team+"/skills", full("do-time"))
	must(c, http.MethodPost, "/profiles/me/skills", full("da-ana"))
	sb := must(c, http.MethodPost, "/sandboxes", `{"blueprint":"linux-claude","teamId":"`+team+`"}`)
	h.svc.Wait()
	status, body := do(t, http.DefaultClient, http.MethodGet, h.ts.URL+protocol.PlatformProfilePath, "", map[string]string{"Authorization": "Bearer " + relayToken, protocol.SandboxHeader: sb})
	var p protocol.Profile
	if err := json.Unmarshal([]byte(body), &p); err != nil || status != 200 || len(p.Skills) != 3 || p.Check() != nil || len(body) > protocol.MaxProfileSize {
		t.Errorf("%d, %d bytes, %d skills, %v", status, len(body), len(p.Skills), err)
	}
}

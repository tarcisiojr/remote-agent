package api

import (
	"net/http"
	"strings"
	"testing"

	"remote-agents/internal/controlplane/auth/authtest"
	"remote-agents/internal/controlplane/scim"
	"remote-agents/internal/controlplane/storetest"
)

// scimHarness é a plataforma com um provedor ligado por OpenID Connect e por SCIM.
type scimHarness struct {
	harness
	idp           *authtest.IdP
	admin         *http.Client
	id            string // do provedor de login
	secret, admCP string // o token do SCIM e o endereço da administração
}

func newSCIM(t *testing.T) scimHarness {
	h := scimHarness{harness: newHarness(t), idp: authtest.New(t, "https://idp.example.com")}
	h.logins.Discovery = h.idp.URL
	h.admin = h.login(t, ops)
	v1 := h.ts.URL + "/api/v1/access"
	h.id = decode[struct{ ID string }](t, want(t, h.admin, "POST", v1+"/providers",
		`{"name":"Acme","kind":"oidc","issuerUrl":"https://idp.example.com","clientId":"remote-agents","enabled":true,"clientSecret":"s"}`, 201)).ID
	h.admCP = v1 + "/scim/" + h.id
	want(t, h.admin, "PUT", h.admCP, `{"enabled":true}`, 200)
	h.secret = decode[directoryTokenCreated](t, want(t, h.admin, "POST", h.admCP+"/tokens", `{}`, 201)).Secret
	return h
}

func (h scimHarness) call(t *testing.T, method, path, body string, status int) string {
	t.Helper()
	got, out := do(t, http.DefaultClient, method, h.ts.URL+scimPath+path, body, bearer(h.secret))
	if got != status {
		t.Fatalf("%s %s: %d %s", method, path, got, out)
	}
	return out
}

func TestSCIMDesligaNaHora(t *testing.T) {
	h := newSCIM(t)
	h.idp.Claims["email_verified"] = true
	browser, to := enterWith(t, h.harness, h.idp, h.id)
	if to != "/" {
		t.Fatal(to)
	}
	me := h.ts.URL + "/api/v1/me"
	want(t, browser, "GET", me, "", 200)
	sub := h.idp.Claims["sub"].(string)
	u := decode[scim.User](t, h.call(t, "POST", "/Users", `{"externalId":"`+sub+`","userName":"ana@example.com"}`, 201))
	person := func() personView {
		t.Helper()
		return decode[struct{ Results []personView }](t, want(t, h.admin, "GET", h.ts.URL+"/api/v1/access/people?origin="+h.id, "", 200)).Results[0]
	}
	if p := person(); !p.Managed || p.Disabled {
		t.Errorf("%+v", p)
	}
	off := `{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[{"op":"replace","path":"active","value":false}]}`
	h.call(t, "PATCH", "/Users/"+u.ID, off, 200)
	want(t, browser, "GET", me, "", 401)
	if _, to := enterWith(t, h.harness, h.idp, h.id); to != "/?login_error=not_allowed" {
		t.Errorf("entrou desligada: %s", to)
	}
	p := person()
	if !p.Disabled || !p.ByProvider {
		t.Errorf("%+v", p)
	}
	if out := want(t, h.admin, "PUT", h.ts.URL+"/api/v1/access/people/"+p.ID, `{"role":"dev","disabled":false}`, 409); !strings.Contains(out, "SCIM") {
		t.Error(out)
	}
	h.call(t, "PUT", "/Users/"+u.ID, `{"externalId":"`+sub+`","userName":"ana@example.com","active":true}`, 200)
	if _, to := enterWith(t, h.harness, h.idp, h.id); to != "/" {
		t.Errorf("religada: %s", to)
	}
	h.call(t, "DELETE", "/Users/"+u.ID, "", 204)
	h.call(t, "GET", "/Users/"+u.ID, "", 404)
	if _, to := enterWith(t, h.harness, h.idp, h.id); to != "/?login_error=not_allowed" {
		t.Errorf("entrou apagada: %s", to)
	}
}

// O token do SCIM só serve para ele, e nada mais serve para o SCIM.
func TestTokenDoSCIMNaoSeMistura(t *testing.T) {
	h := newSCIM(t)
	for _, path := range []string{"/api/v1/me", "/api/v1/sandboxes", "/api/v1/access/scim/" + h.id, "/api/v1/access/people"} {
		if status, out := do(t, http.DefaultClient, "GET", h.ts.URL+path, "", bearer(h.secret)); status != 401 {
			t.Errorf("%s: %d %s", path, status, out)
		}
	}
	if status, out := do(t, h.admin, "PUT", h.ts.URL+"/api/v1/token-policy", `{"enabled":true,"maxDays":90,"loginDays":30}`, map[string]string{csrfHeader: "1"}); status/100 != 2 {
		t.Fatal(out)
	}
	apiToken := decode[struct{ Secret string }](t, want(t, h.admin, "POST", h.ts.URL+"/api/v1/tokens", `{"name":"CI","scopes":["sandboxes:read"],"expiresInDays":1}`, 201)).Secret
	for name, headers := range map[string]map[string]string{"só o cookie": nil, "token de API": bearer(apiToken), "outro esquema": {"Authorization": "Basic " + h.secret}, "sem espaço": {"Authorization": h.secret}} {
		status, out := do(t, h.admin, "GET", h.ts.URL+scimPath+"/Users", "", headers)
		if status != 401 || !strings.Contains(out, "messages:2.0:Error") {
			t.Errorf("%s: %d %s", name, status, out)
		}
	}
	if out := want(t, h.admin, "GET", h.admCP, "", 200); strings.Contains(out, h.secret) || !strings.Contains(out, `"url":"/api/scim/v2"`) {
		t.Error(out)
	}
	id := decode[directoryView](t, want(t, h.admin, "GET", h.admCP, "", 200)).Tokens[0].ID
	want(t, h.admin, "POST", h.admCP+"/tokens", `{`, 400)
	want(t, h.admin, "PUT", h.admCP, `{`, 400)
	want(t, h.admin, "DELETE", h.admCP+"/tokens/"+id, "", 204)
	h.call(t, "GET", "/Users", "", 401)
}

func TestSCIMFalaOFormatoDoPadrao(t *testing.T) {
	h := newSCIM(t)
	for _, path := range []string{"/ServiceProviderConfig", "/ResourceTypes", "/Schemas", "/Users?filter=userName%20eq%20%22x%22&count=5&startIndex=1"} {
		req, _ := http.NewRequest("GET", h.ts.URL+scimPath+path, nil)
		req.Header.Set("Authorization", "bearer "+h.secret)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != scim.MediaType || resp.Header.Get("Cache-Control") != "no-store" {
			t.Errorf("%s: %d %v", path, resp.StatusCode, resp.Header)
		}
	}
	for _, c := range []struct{ method, path string }{{"POST", "/Groups/.search"}, {"POST", "/Bulk"}, {"GET", "/Me"}, {"POST", "/Users/x"}, {"GET", "/"}} {
		if out := h.call(t, c.method, c.path, "", 404); !strings.Contains(out, "messages:2.0:Error") {
			t.Error(out)
		}
	}
	h.call(t, "GET", "/Users?filter=x", "", 400)
	h.call(t, "POST", "/Users", strings.Repeat("x", maxSCIMBody+1), 413)
}

func TestSCIMNaoContaUmErroInterno(t *testing.T) {
	h := newFaultyHarness(t)
	h.db.Fail("FindDirectoryToken")
	status, out := do(t, http.DefaultClient, "GET", h.ts.URL+scimPath+"/Users", "", bearer("rsc_x"))
	if status != 500 || !strings.Contains(out, `"status":"500"`) || strings.Contains(out, storetest.ErrInjected.Error()) {
		t.Errorf("%d %s", status, out)
	}
}

// Duas contas com o mesmo identificador: o login de cada uma continua valendo, e deixa de
// valer quando o provedor desliga quem o tem.
func TestSCIMEmConflitoNoLogin(t *testing.T) {
	h := newSCIM(t)
	h.idp.Claims["email_verified"] = true
	h.idp.Claims["oid"] = "o-1"
	want(t, h.admin, "PUT", h.admCP, `{"enabled":true,"claim":"oid"}`, 200)
	enter := func(sub string, ok bool) {
		t.Helper()
		h.idp.Claims["sub"] = sub
		browser, to := enterWith(t, h.harness, h.idp, h.id)
		if ok != (to == "/") {
			t.Fatalf("%s: %s", sub, to)
		}
		status := 401
		if ok {
			status = 200
		}
		want(t, browser, "GET", h.ts.URL+"/api/v1/me", "", status)
	}
	enter("um", true)
	enter("dois", true)
	u := decode[scim.User](t, h.call(t, "POST", "/Users", `{"externalId":"o-1","userName":"x@example.com"}`, 201))
	for range 2 {
		enter("um", true)
		enter("dois", true)
	}
	h.call(t, "PUT", "/Users/"+u.ID, `{"userName":"x@example.com","active":false}`, 200)
	for range 2 {
		enter("um", false)
		enter("dois", false)
	}
	for _, id := range []string{"%00", "%ff"} {
		h.call(t, "GET", "/Users/"+id, "", 404)
		h.call(t, "DELETE", "/Users/"+id, "", 404)
	}
}

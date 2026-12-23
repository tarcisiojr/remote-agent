package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"testing"

	"remote-agents/internal/controlplane/auth/authtest"
)

func newBrowser() *http.Client {
	jar, _ := cookiejar.New(nil)
	return &http.Client{Jar: jar}
}

// want faz a chamada, confere o status e devolve o corpo.
func want(t *testing.T, c *http.Client, method, url, body string, status int) string {
	t.Helper()
	got, out := do(t, c, method, url, body, csrf)
	if got != status {
		t.Fatalf("%s %s = %d %s; esperado %d", method, url, got, out, status)
	}
	return out
}

func decode[T any](t *testing.T, body string) T {
	t.Helper()
	var v T
	if err := json.Unmarshal([]byte(body), &v); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	return v
}

type createdPerson struct {
	Person   personView `json:"person"`
	Password string     `json:"password"`
}

func TestLoginComSenha(t *testing.T) {
	h := newHarness(t)
	admin := h.login(t, ops)
	api := h.ts.URL + "/api"
	want(t, admin, "PATCH", api+"/v1/access", `{"local":true}`, 204)
	if out := want(t, http.DefaultClient, "GET", api+"/auth/options", "", 200); !strings.Contains(out, `"local":true`) {
		t.Fatal(out)
	}
	bia := decode[createdPerson](t, want(t, admin, "POST", api+"/v1/access/people", `{"email":"bia@x.com","name":"Bia","role":"dev"}`, 201))
	if bia.Password == "" || bia.Person.Origin != "local" || bia.Person.RoleFixed {
		t.Fatalf("%+v", bia)
	}
	want(t, admin, "POST", api+"/v1/access/people", `{"email":"bia@x.com","name":"Bia","role":"dev"}`, 409)
	want(t, admin, "POST", api+"/v1/access/people", `{"email":"bia","name":"Bia","role":"dev"}`, 422)

	b := newBrowser()
	login := func(password, next string) string {
		body, _ := json.Marshal(map[string]string{"email": "Bia@x.com", "password": password, "newPassword": next})
		return string(body)
	}
	if status, out := do(t, b, "POST", api+"/auth/password", login(bia.Password, ""), nil); status != 403 || !strings.Contains(out, "csrf") {
		t.Fatalf("sem o cabeçalho: %d %s", status, out)
	}
	if out := want(t, b, "POST", api+"/auth/password", login("errada", ""), 401); !strings.Contains(out, "wrong_password") {
		t.Fatal(out)
	}
	if out := want(t, b, "POST", api+"/auth/password", login(bia.Password, ""), 403); !strings.Contains(out, "password_change_required") {
		t.Fatal(out)
	}
	want(t, b, "POST", api+"/auth/password", login(bia.Password, "curta"), 422)
	want(t, b, "POST", api+"/auth/password", login(bia.Password, "uma senha bem longa"), 204)
	if out := want(t, b, "GET", api+"/v1/me", "", 200); !strings.Contains(out, `"local":true`) {
		t.Fatal(out)
	}

	want(t, b, "PUT", api+"/v1/me/password", `{"current":"errada","new":"outra senha bem longa"}`, 422)
	want(t, b, "PUT", api+"/v1/me/password", `{"current":"uma senha bem longa","new":"outra senha bem longa"}`, 204)
	want(t, b, "GET", api+"/v1/me", "", 200) // a sessão de quem trocou continua

	reset := decode[createdPerson](t, want(t, admin, "POST", api+"/v1/access/people/"+bia.Person.ID+"/password", "", 200))
	want(t, b, "GET", api+"/v1/me", "", 401)
	want(t, b, "POST", api+"/auth/password", login(reset.Password, "mais uma senha longa"), 204)
	if out := want(t, b, "POST", api+"/auth/logout", "", 200); !strings.Contains(out, `"logoutUrl":""`) {
		t.Fatalf("conta própria não passa pelo SSO: %s", out)
	}

	for range 10 {
		want(t, b, "POST", api+"/auth/password", login("errada", ""), 401)
	}
	want(t, b, "POST", api+"/auth/password", login("mais uma senha longa", ""), 429)

	want(t, admin, "PUT", api+"/v1/access/people/"+bia.Person.ID, `{"role":"admin","disabled":true}`, 204)
	want(t, admin, "PUT", api+"/v1/access/people/nada", `{"role":"admin"}`, 404)
	want(t, admin, "POST", api+"/v1/access/people/nada/password", "", 404)
}

func TestAcessoSoParaAdministrador(t *testing.T) {
	h := newHarness(t)
	dev := h.login(t, ana)
	for _, c := range [][2]string{
		{"GET", ""}, {"PATCH", ""}, {"GET", "/people"}, {"GET", "/providers"}, {"POST", "/providers"}, {"PUT", "/providers/x"}, {"DELETE", "/providers/x"},
		{"POST", "/people"}, {"PUT", "/people/x"}, {"POST", "/people/x/password"}, {"DELETE", "/people/x/second-factor"},
	} {
		want(t, dev, c[0], h.ts.URL+"/api/v1/access"+c[1], "{}", 403)
		want(t, http.DefaultClient, c[0], h.ts.URL+"/api/v1/access"+c[1], "{}", 401)
	}
	h.logins.Logins.LocalRequired = true
	want(t, h.login(t, ops), "PATCH", h.ts.URL+"/api/v1/access", `{"local":false}`, 409)
}

// enterWith percorre o login pelo provedor e devolve onde o navegador parou.
func enterWith(t *testing.T, h harness, idp *authtest.IdP, provider string) (*http.Client, string) {
	t.Helper()
	b := newBrowser()
	b.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := b.Get(h.ts.URL + "/api/auth/login?provider=" + provider)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	to, _ := url.Parse(resp.Header.Get("Location"))
	if !strings.HasPrefix(to.String(), idp.Issuer) {
		t.Fatalf("foi para %s", to)
	}
	idp.Claims["nonce"] = to.Query().Get("nonce")
	resp, err = b.Get(h.ts.URL + "/api/auth/callback?code=bom&state=" + to.Query().Get("state"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return b, resp.Header.Get("Location")
}

func TestProvedorCadastradoPelaInterface(t *testing.T) {
	h := newHarness(t)
	idp := authtest.New(t, "https://idp.exemplo")
	h.logins.Discovery = idp.URL
	admin := h.login(t, ops)
	access := h.ts.URL + "/api/v1/access"
	body := func(extra string) string {
		return `{"name":"Empresa","kind":"oidc","issuerUrl":"https://idp.exemplo","clientId":"remote-agents","allowed":["x.com"],"enabled":true` + extra + `}`
	}
	want(t, admin, "POST", access+"/providers", body(``), 422)
	want(t, admin, "POST", access+"/providers", `{"kind":"google","clientId":"c","clientSecret":"s"}`, 422) // Google sem lista
	p := decode[struct{ ID string }](t, want(t, admin, "POST", access+"/providers", body(`,"clientSecret":"s"`), 201))
	if secret, _ := h.logins.Secret(context.Background(), p.ID); secret != "s" {
		t.Fatalf("segredo no cofre: %q", secret)
	}
	if out := want(t, http.DefaultClient, "GET", h.ts.URL+"/api/auth/options", "", 200); !strings.Contains(out, p.ID) || strings.Contains(out, "clientId") {
		t.Fatal(out)
	}

	if _, to := enterWith(t, h, idp, p.ID); to != "/?login_error=not_allowed" {
		t.Fatalf("e-mail não verificado: %s", to)
	}
	idp.Claims["email_verified"] = true
	b, to := enterWith(t, h, idp, p.ID)
	if to != "/" {
		t.Fatalf("login: %s", to)
	}
	want(t, b, "GET", h.ts.URL+"/api/v1/me", "", 200)
	out := want(t, admin, "GET", access, "", 200)
	view := decode[struct{ CallbackURL string }](t, out)
	people := decode[struct{ Results []personView }](t, want(t, admin, "GET", access+"/people?origin="+p.ID, "", 200))
	out += want(t, admin, "GET", access+"/providers", "", 200)
	var person personView
	for _, u := range people.Results {
		if u.Origin == p.ID {
			person = u
		}
	}
	if person.ID == "" || !strings.HasSuffix(view.CallbackURL, "/api/auth/callback") || strings.Contains(out, "clientSecret") {
		t.Fatal(out)
	}
	if out := want(t, b, "POST", h.ts.URL+"/api/auth/logout", "", 200); !strings.Contains(out, `"logoutUrl":""`) {
		t.Fatal(out)
	}
	want(t, admin, "PUT", access+"/people/"+person.ID, `{"role":"dev","disabled":true}`, 204)
	if _, to := enterWith(t, h, idp, p.ID); to != "/?login_error=not_allowed" {
		t.Fatalf("pessoa bloqueada: %s", to)
	}

	want(t, admin, "PUT", access+"/providers/"+p.ID, strings.Replace(body(""), "idp.exemplo", "outro.exemplo", 1), 422)
	want(t, admin, "PUT", access+"/providers/nada", body(""), 404)
	h.logins.Discovery = "http://127.0.0.1:1" // fora do ar, ainda dá para desligar
	want(t, admin, "PUT", access+"/providers/"+p.ID, strings.Replace(body(""), "true", "false", 1), 200)
	if got := finalURL(t, newBrowser(), h.ts.URL+"/api/auth/login?provider="+p.ID); got != "/?login_error=unavailable" {
		t.Fatalf("provedor desligado: %s", got)
	}
	want(t, admin, "DELETE", access+"/providers/"+p.ID, "", 204)
	want(t, admin, "DELETE", access+"/providers/"+p.ID, "", 404)
	if out := want(t, admin, "POST", access+"/providers", body(`,"clientSecret":"s"`), 422); !strings.Contains(out, "provider_unreachable") {
		t.Fatal(out)
	}
}

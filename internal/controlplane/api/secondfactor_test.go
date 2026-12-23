package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"remote-agents/internal/controlplane/access"
	"remote-agents/internal/controlplane/auth/authtest"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/storetest"
)

const longPassword = "uma senha bem longa"

func passwordBody(password string) string {
	body, _ := json.Marshal(map[string]string{"email": "bia@x.com", "password": password})
	return string(body)
}

// withPassword cria a Bia, que entra com senha, e devolve o navegador dela.
func withPassword(t *testing.T, h harness, admin *http.Client) (string, *http.Client) {
	t.Helper()
	api := h.ts.URL + "/api"
	want(t, admin, "PATCH", api+"/v1/access", `{"local":true}`, 204)
	bia := decode[createdPerson](t, want(t, admin, "POST", api+"/v1/access/people", `{"email":"bia@x.com","name":"Bia","role":"dev"}`, 201))
	b := newBrowser()
	want(t, b, "POST", api+"/auth/password", `{"email":"bia@x.com","password":"`+bia.Password+`","newPassword":"`+longPassword+`"}`, 204)
	return bia.Person.ID, b
}

// codeAt é o código daqui a tantos passos: o seguinte ainda vale, e não é o já usado.
func codeAt(t *testing.T, secret string, steps int) string {
	return `"code":"` + cptest.TOTP(t, secret, time.Now().Add(time.Duration(steps)*30*time.Second)) + `"`
}

type codesView struct{ RecoveryCodes []string }

func TestSegundoFatorNoLogin(t *testing.T) {
	h := newHarness(t)
	admin := h.login(t, ops)
	id, b := withPassword(t, h, admin)
	api := h.ts.URL + "/api"
	mine := api + "/v1/me/second-factor"
	other := newBrowser()
	want(t, other, "POST", api+"/auth/password", passwordBody(longPassword), 204)

	want(t, b, "POST", mine, `{"password":"errada"}`, 422)
	f := decode[access.NewFactor](t, want(t, b, "POST", mine, `{"password":"`+longPassword+`"}`, 200))
	if out := want(t, b, "POST", mine+"/confirm", `{"code":"abc"}`, 422); !strings.Contains(out, "wrong_code") {
		t.Fatal(out)
	}
	codes := decode[codesView](t, want(t, b, "POST", mine+"/confirm", `{`+codeAt(t, f.Secret, 0)+`}`, 200)).RecoveryCodes
	if len(codes) != 10 {
		t.Fatal(codes)
	}
	want(t, b, "GET", api+"/v1/me", "", 200)
	want(t, other, "GET", api+"/v1/me", "", 401)
	status := want(t, b, "GET", mine, "", 200)
	people := want(t, admin, "GET", api+"/v1/access/people", "", 200)
	if !strings.Contains(status, `"enabled":true`) || strings.Contains(status+people, f.Secret) || !strings.Contains(people, `"secondFactor":true`) {
		t.Fatal(status, people)
	}

	// Antes de a senha estar certa, a resposta não diz que há um segundo fator.
	c := newBrowser()
	refused := func(body string) string {
		return decode[struct {
			Error struct{ Code, Message string }
		}](t, want(t, c, "POST", api+"/auth/password", body, 401)).Error.Message
	}
	if a, z := refused(passwordBody("errada")), refused(strings.Replace(passwordBody("errada"), "bia", "ninguem", 1)); a != z || a == "" {
		t.Errorf("%q %q", a, z)
	}
	want(t, c, "POST", api+"/auth/second-factor", `{"code":"123456"}`, 401)
	if out := want(t, c, "POST", api+"/auth/password", passwordBody(longPassword), 403); !strings.Contains(out, "second_factor_required") {
		t.Fatal(out)
	}
	// O login à espera não abre rota nenhuma, nem a de ligar outro fator.
	for _, route := range []string{"GET /v1/me", "GET /v1/me/second-factor", "GET /v1/sandboxes", "POST /auth/second-factor/setup"} {
		method, path, _ := strings.Cut(route, " ")
		want(t, c, method, api+path, "", 401)
	}
	if status, out := do(t, c, "POST", api+"/auth/second-factor", `{`+codeAt(t, f.Secret, 1)+`}`, nil); status != 403 || !strings.Contains(out, "csrf") {
		t.Fatalf("sem o cabeçalho: %d %s", status, out)
	}
	want(t, c, "POST", api+"/auth/second-factor", `{"codigo":"1"}`, 400)
	if out := want(t, c, "POST", api+"/auth/second-factor", `{"code":"000"}`, 401); !strings.Contains(out, "wrong_code") {
		t.Fatal(out)
	}
	want(t, c, "POST", api+"/auth/second-factor", `{`+codeAt(t, f.Secret, 1)+`}`, 200)
	want(t, c, "GET", api+"/v1/me", "", 200)
	if out := want(t, c, "POST", api+"/auth/second-factor", `{"code":"000"}`, 401); !strings.Contains(out, "login_step_ended") {
		t.Fatal(out)
	}

	// Trocar a senha encerra os logins, e o de quem trocou continua com o segundo fator.
	want(t, c, "PUT", api+"/v1/me/password", `{"current":"`+longPassword+`","new":"outra senha bem longa"}`, 204)
	want(t, c, "GET", api+"/v1/me", "", 200)
	proof := func(code string) string { return `{"password":"outra senha bem longa","code":"` + code + `"}` }
	want(t, c, "POST", mine+"/recovery-codes", proof("000000x"), 422)
	codes = decode[codesView](t, want(t, c, "POST", mine+"/recovery-codes", proof(codes[0]), 200)).RecoveryCodes
	want(t, c, "POST", mine+"/disable", proof("errado"), 422)
	want(t, c, "POST", mine+"/disable", proof(codes[0]), 204)
	want(t, c, "POST", api+"/auth/password", passwordBody("outra senha bem longa"), 204)

	want(t, admin, "DELETE", api+"/v1/access/people/"+id+"/second-factor", "", 409)
	f = decode[access.NewFactor](t, want(t, c, "POST", mine, proof(""), 200))
	want(t, c, "POST", mine+"/confirm", `{`+codeAt(t, f.Secret, 0)+`,"revokeTokens":true}`, 200)
	want(t, admin, "DELETE", api+"/v1/access/people/"+id+"/second-factor", "", 204)
	want(t, c, "GET", api+"/v1/me", "", 401)
}

func TestOrganizacaoExigeOSegundoFator(t *testing.T) {
	h := newHarness(t)
	admin := h.login(t, ops)
	_, b := withPassword(t, h, admin)
	api := h.ts.URL + "/api"
	want(t, admin, "PUT", api+"/v1/organization", `{"name":"Acme","policy":{"login":{"secondFactor":"everyone"}}}`, 200)
	want(t, admin, "GET", api+"/v1/me", "", 200)
	want(t, b, "GET", api+"/v1/me", "", 401)

	if out := want(t, b, "POST", api+"/auth/password", passwordBody(longPassword), 403); !strings.Contains(out, "second_factor_setup_required") {
		t.Fatal(out)
	}
	want(t, b, "GET", api+"/v1/me", "", 401)
	if status, _ := do(t, b, "POST", api+"/auth/second-factor/setup", "", nil); status != 403 {
		t.Fatalf("sem o cabeçalho: %d", status)
	}
	f := decode[access.NewFactor](t, want(t, b, "POST", api+"/auth/second-factor/setup", "", 200))
	if !strings.Contains(f.URI, "Acme") {
		t.Error(f.URI)
	}
	codes := decode[codesView](t, want(t, b, "POST", api+"/auth/second-factor", `{`+codeAt(t, f.Secret, 0)+`}`, 200)).RecoveryCodes
	if len(codes) != 10 {
		t.Fatal(codes)
	}
	want(t, b, "GET", api+"/v1/me", "", 200)
	want(t, b, "POST", api+"/v1/me/second-factor/disable", `{"password":"`+longPassword+`","code":"`+codes[0]+`"}`, 409)
}

// O fator já vale quando a gravação do login falha: sem os códigos na resposta, eles se perdem.
func TestCodigosNaoSePerdemSeOLoginFalha(t *testing.T) {
	h := newHarness(t)
	admin := h.login(t, ops)
	withPassword(t, h, admin)
	api := h.ts.URL + "/api"
	want(t, admin, "PUT", api+"/v1/organization", `{"name":"Acme","policy":{"login":{"secondFactor":"everyone"}}}`, 200)
	b := newBrowser()
	want(t, b, "POST", api+"/auth/password", passwordBody(longPassword), 403)
	f := decode[access.NewFactor](t, want(t, b, "POST", api+"/auth/second-factor/setup", "", 200))
	db := storetest.NewFaulty(h.store)
	db.Fail("CreateWebLogin")
	h.logins.server.sessions = access.NewSessions(db, h.svc, cptest.QuietLog())
	out := decode[struct {
		RecoveryCodes []string
		LoginAgain    bool
	}](t, want(t, b, "POST", api+"/auth/second-factor", `{`+codeAt(t, f.Secret, 0)+`}`, 200))
	if len(out.RecoveryCodes) != 10 || !out.LoginAgain {
		t.Fatalf("%+v", out)
	}
	want(t, b, "GET", api+"/v1/me", "", 401)
	if out := want(t, b, "POST", api+"/auth/password", passwordBody(longPassword), 403); !strings.Contains(out, `"second_factor_required"`) {
		t.Fatal(out)
	}
	want(t, b, "POST", api+"/auth/second-factor", `{"code":"`+out.RecoveryCodes[0]+`"}`, 500)
	db.Fail()
	want(t, b, "POST", api+"/auth/password", passwordBody(longPassword), 403)
	want(t, b, "POST", api+"/auth/second-factor", `{"code":"`+out.RecoveryCodes[1]+`"}`, 200)
	want(t, b, "GET", api+"/v1/me", "", 200)
}

func TestProvedorPrecisaProvarOSegundoFator(t *testing.T) {
	h := newHarness(t)
	idp := authtest.New(t, "https://idp.example.com")
	h.logins.Discovery = idp.URL
	admin := h.login(t, ops)
	providers := h.ts.URL + "/api/v1/access/providers"
	body := func(extra string) string {
		return `{"name":"Acme","kind":"oidc","issuerUrl":"https://idp.example.com","clientId":"remote-agents","enabled":true` + extra + `}`
	}
	want(t, admin, "POST", providers, `{"kind":"google","clientId":"c","clientSecret":"s","allowed":["example.com"],"requireAmr":["mfa"]}`, 422)
	want(t, admin, "POST", providers, body(`,"clientSecret":"s","requireAcr":["dois valores"]`), 422)
	want(t, admin, "POST", providers, body(`,"clientSecret":"s","requireAmr":["dois valores"]`), 422)
	p := decode[struct{ ID string }](t, want(t, admin, "POST", providers, body(`,"clientSecret":"s","requireAcr":["gold"],"requireAmr":["mfa"]`), 201))

	enter := func(want string) {
		t.Helper()
		if _, to := enterWith(t, h, idp, p.ID); to != want {
			t.Errorf("foi para %s, esperado %s", to, want)
		}
	}
	enter("/?login_error=second_factor")
	idp.Claims["acr"], idp.Claims["amr"] = "gold", []string{"pwd", "mfa"}
	enter("/")
	// Quem não conhece os campos não desliga a exigência.
	if out := want(t, admin, "PUT", providers+"/"+p.ID, body(""), 200); !strings.Contains(out, `"requireAcr":["gold"]`) || !strings.Contains(out, `"requireAmr":["mfa"]`) {
		t.Fatal(out)
	}
	delete(idp.Claims, "amr")
	enter("/?login_error=second_factor")
	want(t, admin, "PUT", providers+"/"+p.ID, body(`,"requireAcr":["gold"],"requireAmr":[]`), 200)
	enter("/")
	if out := want(t, admin, "GET", h.ts.URL+"/api/v1/audit?action=login.provider_update", "", 200); !strings.Contains(out, "de acr gold e amr mfa para acr gold") {
		t.Error(out)
	}
}

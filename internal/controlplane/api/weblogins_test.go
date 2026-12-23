package api

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/access"
	"remote-agents/internal/controlplane/auth"
)

type placesBody struct {
	Results []access.Place `json:"results"`
}

// loginRules troca as regras do login pela API.
func loginRules(t *testing.T, h harness, admin *http.Client, rules string, status int) string {
	t.Helper()
	return want(t, admin, "PUT", h.ts.URL+"/api/v1/organization", `{"name":"Acme","policy":{"maintainersEdit":false,"login":`+rules+`}}`, status)
}

func TestLoginsPelaAPI(t *testing.T) {
	h := newHarness(t)
	here, there, b := h.login(t, ana), h.login(t, ana), h.login(t, bia)
	api := h.ts.URL + "/api/v1"
	body := want(t, here, "GET", api+"/me/logins", "", 200)
	list := decode[placesBody](t, body).Results
	if len(list) != 2 || list[0].Current == list[1].Current || strings.Contains(body, "expiresAt") || strings.Contains(body, "userId") {
		t.Fatalf("lugares: %s", body)
	}
	other := list[0].ID
	if list[0].Current {
		other = list[1].ID
	}
	want(t, b, "DELETE", api+"/me/logins/"+other, "", 404)
	want(t, here, "DELETE", api+"/me/logins/"+other, "", 204)
	want(t, there, "GET", api+"/me", "", 401)
	want(t, here, "DELETE", api+"/me/logins?others=talvez", "", 422)
	want(t, here, "DELETE", api+"/me/logins?others=true", "", 200)
	want(t, here, "GET", api+"/me", "", 200)
	want(t, here, "DELETE", api+"/me/logins", "", 200)
	want(t, here, "GET", api+"/me", "", 401)
	want(t, b, "GET", api+"/me", "", 200)

	admin := h.login(t, ops)
	biaID := person(t, h.store, bia).ID
	if body := want(t, admin, "DELETE", api+"/access/people/"+biaID+"/logins", "", 200); !strings.Contains(body, `"ended":1`) {
		t.Errorf("encerrados: %s", body)
	}
	want(t, b, "GET", api+"/me", "", 401)
	want(t, h.login(t, bia), "GET", api+"/me", "", 200) // pode entrar de novo
}

// ssoOut é um SSO com página de saída.
type ssoOut struct{ auth.Authenticator }

func (ssoOut) LogoutURL(string) string { return "https://sso.example.com/sair" }

// Num computador compartilhado, sair só da plataforma deixaria a próxima pessoa entrar
// sem senha.
func TestSairDeTodosSaiTambemDoSSO(t *testing.T) {
	h := newHarness(t)
	h.logins.server.auth = ssoOut{h.authn}
	const out = `{"logoutUrl":"https://sso.example.com/sair"}`
	api := h.ts.URL + "/api/v1"
	c, admin := h.login(t, ana), h.login(t, ops)
	if got := want(t, c, "DELETE", api+"/me/logins?others=true", "", 200); strings.TrimSpace(got) != `{"logoutUrl":""}` {
		t.Errorf("quem continua conectado não sai do provedor: %s", got)
	}
	if got := want(t, c, "DELETE", api+"/me/logins", "", 200); strings.TrimSpace(got) != out {
		t.Errorf("sair de todos: %s", got)
	}
	want(t, admin, "PATCH", api+"/access", `{"local":true}`, 204)
	made := decode[createdPerson](t, want(t, admin, "POST", api+"/access/people", `{"email":"eva@x.com","name":"Eva","role":"dev"}`, 201))
	eva := newBrowser()
	want(t, eva, "POST", h.ts.URL+"/api/auth/password", `{"email":"eva@x.com","password":"`+made.Password+`","newPassword":"uma senha bem longa"}`, 204)
	if got := want(t, eva, "DELETE", api+"/me/logins", "", 200); strings.TrimSpace(got) != `{"logoutUrl":""}` {
		t.Errorf("conta própria não passa pelo SSO: %s", got)
	}
}

// Entrar de novo no mesmo navegador renova o login: ele não vira dois lugares.
func TestEntrarDeNovoNaoAcumulaLogins(t *testing.T) {
	h := newHarness(t)
	c := h.login(t, ana)
	resp, err := c.Get(h.ts.URL + "/api/auth/login")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if got := decode[placesBody](t, want(t, c, "GET", h.ts.URL+"/api/v1/me/logins", "", 200)).Results; len(got) != 1 || !got[0].Current {
		t.Errorf("lugares: %+v", got)
	}
}

func TestTempoDoLogin(t *testing.T) {
	h := newHarness(t)
	c, admin := h.login(t, ana), h.login(t, ops)
	api := h.ts.URL + "/api/v1"
	if left := decode[access.LoginTime](t, want(t, c, "GET", api+"/me/login", "", 200)); left.EndsIn < 12*3600-60 || left.IdleIn != nil || left.IdleSeconds != 0 {
		t.Errorf("de fábrica: %+v", left)
	}
	loginRules(t, h, admin, `{"maxSeconds":3600,"idleSeconds":600}`, 200)
	if left := decode[access.LoginTime](t, want(t, c, "POST", api+"/me/login/activity", "", 200)); left.EndsIn > 3600 || left.IdleIn == nil || *left.IdleIn > 600 || *left.IdleIn < 590 {
		t.Errorf("a regra nova vale para quem já entrou: %+v", left)
	}
	if status, _ := do(t, c, "POST", api+"/me/login/activity", "", nil); status != http.StatusForbidden {
		t.Errorf("sem o cabeçalho anti-CSRF: %d", status)
	}
	// Só a organização escolhe, e dentro dos limites.
	loginRules(t, h, admin, `{"maxSeconds":60}`, 422)
	team := decode[cp.Team](t, want(t, admin, "POST", api+"/teams", `{"name":"web"}`, 201))
	want(t, admin, "PUT", api+"/teams/"+team.ID, `{"name":"web","policy":{"maintainersEdit":false,"login":{"maxSeconds":7200}}}`, 422)
}

// O terminal aberto acaba com o login, e o de outra pessoa continua.
func TestTerminalAcabaComOLogin(t *testing.T) {
	for name, c := range map[string]struct {
		do   func(t *testing.T, h harness, c *http.Client, anaID string)
		ends bool
	}{
		"a pessoa sai": {func(t *testing.T, h harness, c *http.Client, _ string) {
			want(t, c, "POST", h.ts.URL+"/api/auth/logout", "", 200)
		}, true},
		"a administração encerra": {func(t *testing.T, h harness, _ *http.Client, anaID string) {
			want(t, h.login(t, ops), "DELETE", h.ts.URL+"/api/v1/access/people/"+anaID+"/logins", "", 200)
		}, true},
		"a administração bloqueia": {func(t *testing.T, h harness, _ *http.Client, anaID string) {
			want(t, h.login(t, ops), "PUT", h.ts.URL+"/api/v1/access/people/"+anaID, `{"role":"dev","disabled":true}`, 204)
		}, true},
		"outra pessoa sai": {func(t *testing.T, h harness, _ *http.Client, _ string) {
			want(t, h.login(t, bia), "POST", h.ts.URL+"/api/auth/logout", "", 200)
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarnessWith(t, Config{PublicURL: "/", AllowedOrigins: []string{localUI}})
			client := h.login(t, ana)
			sb := newSandbox(t, h, client)
			ended := make(chan struct{})
			h.relay.serve = func(w http.ResponseWriter, r *http.Request) {
				conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
				if err != nil {
					t.Error(err)
					return
				}
				defer conn.CloseNow()
				_ = conn.Write(r.Context(), websocket.MessageText, []byte("pronto"))
				<-r.Context().Done()
				close(ended)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			conn, resp, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(h.ts.URL, "http")+"/api/v1/sandboxes/"+sb.ID+"/sessions/s1/terminal",
				&websocket.DialOptions{HTTPClient: client, HTTPHeader: http.Header{"Origin": {localUI}}})
			if err != nil {
				t.Fatalf("%v %v", err, resp)
			}
			defer conn.CloseNow()
			if _, _, err := conn.Read(ctx); err != nil {
				t.Fatal(err)
			}
			c.do(t, h, client, sb.OwnerID)
			wait := 5 * time.Second
			if !c.ends {
				wait = 200 * time.Millisecond
			}
			select {
			case <-ended:
				if !c.ends {
					t.Error("caiu com o login valendo")
				}
			case <-time.After(wait):
				if c.ends {
					t.Error("continuou aberto")
				}
			}
		})
	}
}

// Sem o banco, não se sabe se o login vale: um 401 tiraria a pessoa da tela.
func TestBancoForaNaoPedeLoginDeNovo(t *testing.T) {
	h := newFaultyHarness(t)
	c := h.login(t, ana)
	h.db.Fail("FindWebLogin")
	if status, body := do(t, c, "GET", h.ts.URL+"/api/v1/me", "", nil); status != http.StatusInternalServerError {
		t.Errorf("%d %s", status, body)
	}
	if status, _ := do(t, c, "GET", h.ts.URL+"/api/v1/sandboxes/x/previews/80", "", nil); status != http.StatusInternalServerError {
		t.Errorf("a página do preview: %d", status)
	}
	if status, _ := do(t, c, "POST", h.ts.URL+"/api/auth/logout", "", csrf); status != http.StatusInternalServerError {
		t.Errorf("sair sem ter saído: %d", status)
	}
}

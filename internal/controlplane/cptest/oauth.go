package cptest

import (
	"crypto/subtle"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"remote-agents/internal/controlplane/scm"
)

// Aplicação que o servidor simulado conhece.
const (
	OAuthClientID     = "app-acme"
	OAuthClientSecret = "segredo-da-aplicacao"
	OAuthCallback     = "https://agentes.example.com/api/auth/connection"
)

// OAuthServer é um GitLab ou GitHub simulado, só com o OAuth, o usuário do
// token e, no GitHub, o App instalado. Como os de verdade, cada código e cada token de renovação valem uma vez,
// e renovar derruba na hora o acesso anterior.
type OAuthServer struct {
	*httptest.Server
	GitHub bool
	// Life é quanto vale cada acesso.
	Life time.Duration
	// Now é o relógio que decide o que venceu.
	Now func() time.Time
	// BeforeRenew, se houver, roda antes de cada renovação ser atendida.
	BeforeRenew func()
	// BeforeApp roda antes de cada pedido assinado pelo App sobre uma instalação; nil, nada.
	BeforeApp func()

	mu     sync.Mutex
	status int // responde isto na troca de tokens; 0, atende
	secret string
	codes  map[string]oauthCode
	grants []*oauthGrant
	seq    int
	// asked conta os pedidos de troca, renovação e revogação, aceitos ou não.
	asked int
	// Renewals conta as renovações aceitas.
	renewals int
	app      githubApp
}

type oauthCode struct{ username, challenge string }

type oauthGrant struct {
	username, access, refresh string
	expires                   time.Time
}

// NewOAuthServer sobe o servidor simulado.
func NewOAuthServer(t *testing.T, github bool) *OAuthServer {
	t.Helper()
	s := &OAuthServer{GitHub: github, Life: 2 * time.Hour, Now: time.Now, secret: OAuthClientSecret, codes: map[string]oauthCode{}, app: githubApp{slug: "acme-agentes"}}
	s.Server = httptest.NewTLSServer(http.HandlerFunc(s.serve))
	t.Cleanup(s.Close)
	return s
}

// Break faz a troca de tokens responder status; 0 volta ao normal.
func (s *OAuthServer) Break(status int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status = status
}

// ChangeSecret troca o segredo que o servidor aceita.
func (s *OAuthServer) ChangeSecret(secret string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.secret = secret
}

// Renewals é quantas renovações foram aceitas.
func (s *OAuthServer) Renewals() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.renewals
}

// Asked é quantas vezes a plataforma pediu para trocar, renovar ou revogar.
func (s *OAuthServer) Asked() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.asked
}

// Live são os usuários com uma autorização que ainda vale, na ordem em que a deram.
func (s *OAuthServer) Live() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []string{}
	for _, g := range s.grants {
		out = append(out, g.username)
	}
	return out
}

// RevokeAll é a pessoa revogando a aplicação na página do servidor.
func (s *OAuthServer) RevokeAll() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.grants = nil
}

// DropAccess derruba os acessos sem tocar na autorização: o próximo pedido leva 401,
// e a renovação ainda vale.
func (s *OAuthServer) DropAccess() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, g := range s.grants {
		g.expires = time.Time{}
	}
}

// Valid diz se o servidor aceita o token de acesso.
func (s *OAuthServer) Valid(access string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.find(access) != nil
}

// find acha a autorização por um acesso que ainda vale.
func (s *OAuthServer) find(access string) *oauthGrant {
	for _, g := range s.grants {
		if g.access == access && s.Now().Before(g.expires) {
			return g
		}
	}
	return nil
}

// Approve é a pessoa username autorizando na página para onde a plataforma a
// mandou. Devolve o que o servidor manda na volta.
func (s *OAuthServer) Approve(t *testing.T, page, username string) (state, code string) {
	t.Helper()
	u, err := url.Parse(page)
	if err != nil {
		t.Fatal(err)
	}
	path := "/oauth/authorize"
	if s.GitHub {
		path = "/login/oauth/authorize"
	}
	q := u.Query()
	if !strings.HasPrefix(page, s.URL+path+"?") || q.Get("client_id") != OAuthClientID || q.Get("redirect_uri") != OAuthCallback ||
		q.Get("response_type") != "code" || q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" || len(q.Get("state")) < 32 {
		t.Fatalf("página de autorização: %s", page)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seq++
	code = "codigo-" + strconv.Itoa(s.seq)
	s.codes[code] = oauthCode{username, q.Get("code_challenge")}
	return q.Get("state"), code
}

func (s *OAuthServer) serve(w http.ResponseWriter, r *http.Request) {
	reply := func(status int, v any) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
	access := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if s.serveApp(r, access, reply) {
		return
	}
	switch r.Method + " " + r.URL.Path {
	case "GET /api/v4/user", "GET /api/v3/user":
		s.mu.Lock()
		defer s.mu.Unlock()
		if g := s.find(access); g != nil {
			reply(http.StatusOK, map[string]string{"username": g.username, "login": g.username})
			return
		}
		reply(http.StatusUnauthorized, map[string]string{"message": "401 Unauthorized"})
	case "POST /oauth/token", "POST /login/oauth/access_token":
		s.issue(r, reply)
	case "POST /oauth/revoke":
		body := s.body(r)
		s.mu.Lock()
		s.asked++
		s.mu.Unlock()
		s.drop(body["client_secret"], reply, func(g *oauthGrant) bool { return g.access == body["token"] || g.refresh == body["token"] })
	case "DELETE /api/v3/applications/" + OAuthClientID + "/token", "DELETE /api/v3/applications/" + OAuthClientID + "/grant":
		_, secret, _ := r.BasicAuth()
		s.mu.Lock()
		s.asked++
		g := s.find(s.body(r)["access_token"])
		s.mu.Unlock()
		if g == nil {
			reply(http.StatusNotFound, map[string]string{"message": "Not Found"})
			return
		}
		all := strings.HasSuffix(r.URL.Path, "/grant")
		s.drop(secret, reply, func(o *oauthGrant) bool { return o == g || all && o.username == g.username })
	default:
		reply(http.StatusNotFound, map[string]string{"message": "404"})
	}
}

func (s *OAuthServer) body(r *http.Request) map[string]string {
	out := map[string]string{}
	_ = json.NewDecoder(r.Body).Decode(&out)
	return out
}

func (s *OAuthServer) drop(secret string, reply func(int, any), match func(*oauthGrant) bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.status != 0 {
		reply(s.status, map[string]string{"message": "fora do ar"})
		return
	}
	if secret != s.secret {
		reply(http.StatusUnauthorized, map[string]string{"error": "invalid_client"})
		return
	}
	kept := []*oauthGrant{}
	for _, g := range s.grants {
		if !match(g) {
			kept = append(kept, g)
		}
	}
	s.grants = kept
	reply(http.StatusOK, map[string]string{})
}

func (s *OAuthServer) issue(r *http.Request, reply func(int, any)) {
	body := s.body(r)
	renewing := body["grant_type"] == "refresh_token"
	if renewing && s.BeforeRenew != nil {
		s.BeforeRenew()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.asked++
	// O GitHub recusa com 200 e o motivo no corpo.
	refuse := func(status int, gitlab, github string) {
		if s.GitHub {
			reply(http.StatusOK, map[string]string{"error": github, "error_description": body["code"] + body["refresh_token"]})
			return
		}
		reply(status, map[string]string{"error": gitlab, "error_description": body["code"] + body["refresh_token"]})
	}
	if s.status != 0 {
		reply(s.status, map[string]string{"message": "fora do ar"})
		return
	}
	if body["client_id"] != OAuthClientID || subtle.ConstantTimeCompare([]byte(body["client_secret"]), []byte(s.secret)) != 1 || body["redirect_uri"] != OAuthCallback {
		refuse(http.StatusUnauthorized, "invalid_client", "incorrect_client_credentials")
		return
	}
	var g *oauthGrant
	if renewing {
		i := slices.IndexFunc(s.grants, func(g *oauthGrant) bool { return g.refresh == body["refresh_token"] })
		if i < 0 {
			refuse(http.StatusBadRequest, "invalid_grant", "bad_refresh_token")
			return
		}
		g = s.grants[i]
		s.renewals++
	} else {
		code, ok := s.codes[body["code"]]
		delete(s.codes, body["code"])
		if !ok || scm.Challenge(body["code_verifier"]) != code.challenge {
			refuse(http.StatusBadRequest, "invalid_grant", "bad_verification_code")
			return
		}
		g = &oauthGrant{username: code.username}
		s.grants = append(s.grants, g)
	}
	s.seq++
	g.access, g.refresh = "acesso-"+strconv.Itoa(s.seq), "renovacao-"+strconv.Itoa(s.seq)
	g.expires = s.Now().Add(s.Life)
	out := map[string]any{"access_token": g.access, "token_type": "bearer"}
	if s.Life <= 0 {
		g.expires = s.Now().AddDate(100, 0, 0)
	} else {
		out["refresh_token"], out["expires_in"] = g.refresh, int(s.Life.Seconds())
	}
	reply(http.StatusOK, out)
}

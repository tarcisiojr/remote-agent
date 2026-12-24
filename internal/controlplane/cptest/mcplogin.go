package cptest

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"remote-agents/internal/controlplane/scm"
)

// Endereços do servidor MCP e do servidor de login simulados.
const (
	MCPLoginServer = "https://mcp.example.com/mcp"
	MCPLoginIssuer = "https://login.example.com"
	// MCPLoginCallback é o começo do endereço de retorno; o id do servidor MCP vem depois.
	MCPLoginCallback = "https://agentes.example.com/api/auth/mcp"
)

// MCPLogin simula o login de um servidor MCP, pela especificação de 2026-07-28: diz onde ele é
// feito, cadastra a plataforma e dá, renova e revoga tokens. Como nos servidores mais estritos,
// cada código e cada token de renovação valem uma vez.
type MCPLogin struct {
	mu sync.Mutex
	// Tudo aqui se muda com Set.
	State MCPLoginState
	now   func() time.Time

	clients map[string]string // o segredo de cada client
	codes   map[string]mcpCode
	grants  []*mcpGrant
	seq     int
	asked   map[string]int    // pedidos por caminho
	last    url.Values        // o último pedido de token
	landed  map[string]string // o endereço de retorno de cada autorização, pelo estado
}

// MCPLoginState é como os servidores se comportam.
type MCPLoginState struct {
	// Resource e Issuer trocam campos dos documentos; nil apaga o campo.
	Resource, Issuer map[string]any
	// Pages responde por um endereço (host e caminho) antes de tudo.
	Pages map[string]http.HandlerFunc
	// Challenge é o que o servidor MCP diz ao recusar.
	Challenge string
	// Life é quanto vale cada acesso; zero, o servidor não diz, e ele não vence.
	Life time.Duration
	// NoRefresh não dá o token de renovação.
	NoRefresh bool
	// Status é o que a troca de tokens responde; zero, atende.
	Status int
	// BeforeRenew roda antes de cada renovação.
	BeforeRenew func()
}

type mcpCode struct{ user, challenge, client, resource, redirect string }

type mcpGrant struct {
	user, access, refresh, client string
	expires                       time.Time
}

// NewMCPLogin cria o login simulado, que se guia pelo relógio dado.
func NewMCPLogin(now func() time.Time) *MCPLogin {
	return &MCPLogin{
		now: now, clients: map[string]string{}, codes: map[string]mcpCode{}, asked: map[string]int{}, landed: map[string]string{},
		State: MCPLoginState{Life: time.Hour, Challenge: `Bearer resource_metadata="https://mcp.example.com/.well-known/oauth-protected-resource/mcp", scope="docs:ler"`},
	}
}

// Set muda o comportamento.
func (m *MCPLogin) Set(change func(*MCPLoginState)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	change(&m.State)
}

// AddClient é alguém cadastrando a plataforma à mão.
func (m *MCPLogin) AddClient(id, secret string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.clients[id] = secret
}

// DropClients esquece todos os cadastros.
func (m *MCPLogin) DropClients() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.clients = map[string]string{}
}

// DropAccess derruba os acessos, sem as renovações; DropAll, tudo.
func (m *MCPLogin) DropAccess() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, g := range m.grants {
		g.access = ""
	}
}

// DropAll é a pessoa revogando a plataforma na página do servidor.
func (m *MCPLogin) DropAll() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.grants = nil
}

// Asked é quantos pedidos um caminho do servidor de login recebeu.
func (m *MCPLogin) Asked(path string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.asked[path]
}

// Last é o último formulário mandado ao servidor de login.
func (m *MCPLogin) Last() url.Values {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.last
}

// Users são as pessoas com uma autorização que vale.
func (m *MCPLogin) Users() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []string{}
	for _, g := range m.grants {
		out = append(out, g.user)
	}
	return strings.Join(out, " ")
}

// User é de quem é o acesso; vazio, ele não vale.
func (m *MCPLogin) User(access string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, g := range m.grants {
		if g.access != "" && g.access == access && (g.expires.IsZero() || m.now().Before(g.expires)) {
			return g.user
		}
	}
	return ""
}

// Approve é a pessoa user autorizando na página a que a plataforma a mandou. Devolve o que o
// servidor manda na volta.
func (m *MCPLogin) Approve(t *testing.T, page, user string) url.Values {
	t.Helper()
	u, err := url.Parse(page)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if !strings.HasPrefix(page, MCPLoginIssuer+"/authorize?") || !strings.HasPrefix(q.Get("redirect_uri"), MCPLoginCallback+"/mcp-") || q.Get("response_type") != "code" ||
		q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" || len(q.Get("state")) < 32 || q.Get("resource") != MCPLoginServer {
		t.Fatalf("página de autorização: %s", page)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.seq++
	code := "codigo-" + strconv.Itoa(m.seq)
	m.codes[code] = mcpCode{user, q.Get("code_challenge"), q.Get("client_id"), q.Get("resource"), q.Get("redirect_uri")}
	m.landed[q.Get("state")] = q.Get("redirect_uri")
	return url.Values{"state": {q.Get("state")}, "code": {code}, "iss": {MCPLoginIssuer}}
}

// Landed é o servidor MCP do endereço de retorno a que a autorização voltou.
func (m *MCPLogin) Landed(state string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return strings.TrimPrefix(m.landed[state], MCPLoginCallback+"/")
}

func mcpReply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func changed(doc, change map[string]any) map[string]any {
	for name, value := range change {
		if doc[name] = value; value == nil {
			delete(doc, name)
		}
	}
	return doc
}

// Wrap atende os dois servidores num só endereço, pelo Host, e entrega a next os pedidos ao
// servidor MCP que trazem um token que vale.
func (m *MCPLogin) Wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		at := r.Host + r.URL.Path
		m.asked[r.URL.Path]++
		page, state := m.State.Pages[at], m.State
		m.mu.Unlock()
		switch {
		case page != nil:
			page(w, r)
		case at == "mcp.example.com/.well-known/oauth-protected-resource/mcp":
			mcpReply(w, http.StatusOK, changed(map[string]any{
				"resource": MCPLoginServer, "authorization_servers": []string{MCPLoginIssuer}, "scopes_supported": []string{"docs:ler", "docs:escrever"},
			}, state.Resource))
		case r.Host == "mcp.example.com":
			if m.User(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")) == "" {
				w.Header().Set("WWW-Authenticate", state.Challenge)
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			next.ServeHTTP(w, r)
		case at == "login.example.com/.well-known/oauth-authorization-server":
			mcpReply(w, http.StatusOK, changed(map[string]any{
				"issuer": MCPLoginIssuer, "authorization_endpoint": MCPLoginIssuer + "/authorize", "token_endpoint": MCPLoginIssuer + "/token",
				"registration_endpoint": MCPLoginIssuer + "/register", "revocation_endpoint": MCPLoginIssuer + "/revoke",
				"code_challenge_methods_supported": []string{"S256"}, "token_endpoint_auth_methods_supported": []string{"none", "client_secret_basic"},
				"authorization_response_iss_parameter_supported": true,
			}, state.Issuer))
		case at == "login.example.com/register" && r.Method == http.MethodPost:
			m.register(w, r)
		case at == "login.example.com/token" && r.Method == http.MethodPost:
			m.token(w, r)
		case at == "login.example.com/revoke" && r.Method == http.MethodPost:
			m.revoke(w, r)
		default:
			mcpReply(w, http.StatusNotFound, map[string]string{"error": "not_found"})
		}
	})
}

func (m *MCPLogin) register(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Redirects []string `json:"redirect_uris"`
		Method    string   `json:"token_endpoint_auth_method"`
	}
	if json.NewDecoder(r.Body).Decode(&in) != nil || len(in.Redirects) != 1 || !strings.HasPrefix(in.Redirects[0], MCPLoginCallback+"/mcp-") {
		mcpReply(w, http.StatusBadRequest, map[string]string{"error": "invalid_redirect_uri"})
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.seq++
	id, secret := "client-"+strconv.Itoa(m.seq), ""
	if in.Method != "none" {
		secret = "segredo-" + strconv.Itoa(m.seq)
	}
	m.clients[id] = secret
	out := map[string]any{"client_id": id, "token_endpoint_auth_method": in.Method}
	if secret != "" {
		out["client_secret"], out["client_secret_expires_at"] = secret, m.now().Add(24*time.Hour).Unix()
	}
	mcpReply(w, http.StatusCreated, out)
}

// client confere quem pede, pelos três jeitos.
func (m *MCPLogin) client(r *http.Request) (string, bool) {
	id, secret := r.PostForm.Get("client_id"), r.PostForm.Get("client_secret")
	if user, pass, ok := r.BasicAuth(); ok {
		id, _ = url.QueryUnescape(user)
		secret, _ = url.QueryUnescape(pass)
	}
	want, ok := m.clients[id]
	return id, ok && want == secret
}

func (m *MCPLogin) token(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	renewing := r.PostForm.Get("grant_type") == "refresh_token"
	m.mu.Lock()
	before := m.State.BeforeRenew
	m.mu.Unlock()
	if renewing && before != nil {
		before()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.last = r.PostForm
	if m.State.Status != 0 {
		mcpReply(w, m.State.Status, map[string]string{"error": "server_error", "error_description": r.PostForm.Encode()})
		return
	}
	id, ok := m.client(r)
	if !ok {
		mcpReply(w, http.StatusUnauthorized, map[string]string{"error": "invalid_client"})
		return
	}
	var g *mcpGrant
	if renewing {
		for _, one := range m.grants {
			if one.refresh != "" && one.refresh == r.PostForm.Get("refresh_token") && one.client == id {
				g = one
			}
		}
	} else if code, ok := m.codes[r.PostForm.Get("code")]; ok && code.client == id && code.resource == r.PostForm.Get("resource") && code.redirect == r.PostForm.Get("redirect_uri") && scm.Challenge(r.PostForm.Get("code_verifier")) == code.challenge {
		delete(m.codes, r.PostForm.Get("code"))
		g = &mcpGrant{user: code.user, client: id}
		m.grants = append(m.grants, g)
	}
	if g == nil {
		mcpReply(w, http.StatusBadRequest, map[string]string{"error": "invalid_grant", "error_description": r.PostForm.Encode()})
		return
	}
	m.seq++
	g.access, g.refresh, g.expires = "acesso-"+strconv.Itoa(m.seq), "renovacao-"+strconv.Itoa(m.seq), time.Time{}
	out := map[string]any{"access_token": g.access, "token_type": "Bearer"}
	if m.State.Life > 0 {
		g.expires = m.now().Add(m.State.Life)
		out["expires_in"] = int(m.State.Life.Seconds())
	}
	if m.State.NoRefresh {
		g.refresh = ""
	} else {
		out["refresh_token"] = g.refresh
	}
	mcpReply(w, http.StatusOK, out)
}

func (m *MCPLogin) revoke(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.State.Status != 0 {
		mcpReply(w, m.State.Status, map[string]string{"error": "server_error"})
		return
	}
	if _, ok := m.client(r); !ok {
		mcpReply(w, http.StatusUnauthorized, map[string]string{"error": "invalid_client"})
		return
	}
	kept := []*mcpGrant{}
	for _, g := range m.grants {
		if token := r.PostForm.Get("token"); g.access != token && g.refresh != token {
			kept = append(kept, g)
		}
	}
	m.grants = kept
	w.WriteHeader(http.StatusOK)
}

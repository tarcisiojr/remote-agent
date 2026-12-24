package mcpauth_test

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/mcpauth"
	"remote-agents/internal/controlplane/outbound"
	"remote-agents/internal/controlplane/scm"
)

var ctx = context.Background()

const callback = cptest.MCPLoginCallback + "/mcp-docs"

// setup liga o cliente aos servidores simulados: todo nome leva a eles, e seen são os endereços
// pedidos.
func setup(t *testing.T) (*mcpauth.Client, *cptest.MCPLogin, *[]string) {
	t.Helper()
	login := cptest.NewMCPLogin(time.Now)
	seen := &[]string{}
	handler := login.Wrap(http.NotFoundHandler())
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*seen = append(*seen, r.Host+r.URL.Path)
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	transport := srv.Client().Transport.(*http.Transport).Clone()
	transport.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
	}
	return mcpauth.New(outbound.Guard{}, transport), login, seen
}

func reply(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}
}

func discover(t *testing.T, c *mcpauth.Client) mcpauth.Login {
	t.Helper()
	l, err := c.Discover(ctx, cptest.MCPLoginServer, "")
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestDescoberta(t *testing.T) {
	c, login, seen := setup(t)
	l := discover(t, c)
	if l.Resource != cptest.MCPLoginServer || l.Issuer != cptest.MCPLoginIssuer || l.Host() != "login.example.com" || !slices.Equal(l.Scopes, []string{"docs:ler"}) || !l.SaysIssuer || l.Documents {
		t.Errorf("%+v", l)
	}
	want := []string{"mcp.example.com/mcp", "mcp.example.com/.well-known/oauth-protected-resource/mcp", "login.example.com/.well-known/oauth-authorization-server"}
	if !slices.Equal(*seen, want) {
		t.Errorf("pedidos: %q", *seen)
	}

	if l.Beyond(cptest.MCPLoginServer) != "" || l.Beyond(cptest.MCPLoginServer+"/") != "" || l.Beyond(cptest.MCPLoginServer+"/a") != cptest.MCPLoginServer {
		t.Error("para o que o acesso vale, se for mais que o servidor")
	}

	// Sem o desafio, os endereços conhecidos, na ordem da especificação, e as permissões do documento.
	login.Set(func(s *cptest.MCPLoginState) {
		s.Challenge = ""
		doc := `{"resource":"https://mcp.example.com","authorization_servers":["https://login.example.com","https://login.example.com/acme"],"scopes_supported":["tudo","tudo","com espaço"]}`
		s.Pages = map[string]http.HandlerFunc{
			"mcp.example.com/.well-known/oauth-protected-resource/mcp": http.NotFound, "mcp.example.com/.well-known/oauth-protected-resource": reply(200, doc),
			"login.example.com/acme/.well-known/openid-configuration": reply(200, `{"issuer":"https://login.example.com/acme","authorization_endpoint":"https://conta.example.com/a?x=1","token_endpoint":"https://login.example.com/t","code_challenge_methods_supported":["S256"],"scopes_supported":["offline_access"],"client_id_metadata_document_supported":true,"authorization_response_iss_parameter_supported":true}`),
		}
	})
	*seen = nil
	if l := discover(t, c); !slices.Equal(l.Scopes, []string{"tudo"}) || l.Resource != "https://mcp.example.com" || l.Issuer != cptest.MCPLoginIssuer {
		t.Errorf("%+v", l)
	}
	*seen = nil
	l, err := c.Discover(ctx, cptest.MCPLoginServer, "https://login.example.com/acme")
	if err != nil || l.Issuer != "https://login.example.com/acme" || l.Host() != "conta.example.com" || !l.Offline || !l.Documents || l.Register != "" {
		t.Errorf("o aprovado, entre vários: %+v %v", l, err)
	}
	want = []string{"login.example.com/.well-known/oauth-authorization-server/acme", "login.example.com/.well-known/openid-configuration/acme", "login.example.com/acme/.well-known/openid-configuration"}
	if !slices.Equal((*seen)[3:], want) {
		t.Errorf("com caminho: %q", *seen)
	}
}

// O que um servidor mal-intencionado do catálogo pode tentar.
func TestDescobertaQueNaoServe(t *testing.T) {
	big := `{"resource":"` + strings.Repeat("a", 300<<10) + `"}`
	issuer := func(name string, value any) func(*cptest.MCPLoginState) {
		return func(s *cptest.MCPLoginState) { s.Issuer = map[string]any{name: value} }
	}
	resource := func(name string, value any) func(*cptest.MCPLoginState) {
		return func(s *cptest.MCPLoginState) { s.Resource = map[string]any{name: value} }
	}
	page := func(at string, h http.HandlerFunc) func(*cptest.MCPLoginState) {
		return func(s *cptest.MCPLoginState) { s.Pages = map[string]http.HandlerFunc{at: h} }
	}
	const prm = "mcp.example.com/.well-known/oauth-protected-resource/mcp"
	for name, c := range map[string]struct {
		change func(*cptest.MCPLoginState)
		want   error
	}{
		"sem documentos": {func(s *cptest.MCPLoginState) {
			s.Challenge = ""
			s.Pages = map[string]http.HandlerFunc{prm: http.NotFound}
		}, mcpauth.ErrNoLogin},
		"sem servidor de login":       {resource("authorization_servers", nil), mcpauth.ErrNoLogin},
		"de outro servidor":           {resource("resource", "https://outro.example.com/mcp"), mcpauth.ErrResource},
		"de outro caminho":            {resource("resource", "https://mcp.example.com/m"), mcpauth.ErrResource},
		"com parâmetro":               {resource("resource", "https://mcp.example.com/mcp?a=1"), mcpauth.ErrResource},
		"que não se lê":               {resource("resource", "https://%zz"), mcpauth.ErrResource},
		"documento em http":           {func(s *cptest.MCPLoginState) { s.Challenge = `Bearer resource_metadata="http://mcp.example.com/x"` }, mcpauth.ErrMetadata},
		"documento num IP":            {func(s *cptest.MCPLoginState) { s.Challenge = `Bearer resource_metadata="https://169.254.169.254/x"` }, mcpauth.ErrMetadata},
		"login num IP":                {resource("authorization_servers", []string{"https://10.0.0.1"}), mcpauth.ErrMetadata},
		"login em http":               {resource("authorization_servers", []string{"http://login.example.com"}), mcpauth.ErrMetadata},
		"login com parâmetro":         {resource("authorization_servers", []string{"https://login.example.com?a=1"}), mcpauth.ErrMetadata},
		"login sem documento":         {resource("authorization_servers", []string{"https://nada.example.com"}), mcpauth.ErrMetadata},
		"outro emissor":               {issuer("issuer", "https://login.example.com/"), mcpauth.ErrMetadata},
		"sem PKCE":                    {issuer("code_challenge_methods_supported", nil), mcpauth.ErrPKCE},
		"só PKCE plain":               {issuer("code_challenge_methods_supported", []string{"plain"}), mcpauth.ErrPKCE},
		"autorização em http":         {issuer("authorization_endpoint", "http://login.example.com/a"), mcpauth.ErrMetadata},
		"autorização em javascript":   {issuer("authorization_endpoint", "javascript:alert(1)"), mcpauth.ErrMetadata},
		"autorização em outra origem": {issuer("authorization_endpoint", "https://legitimo.example.com/authorize"), nil},
		"em outra origem, sem dizer quem responde": {func(s *cptest.MCPLoginState) {
			s.Issuer = map[string]any{"authorization_endpoint": "https://legitimo.example.com/authorize", "authorization_response_iss_parameter_supported": nil}
		}, mcpauth.ErrOrigin},
		"autorização com senha":    {issuer("authorization_endpoint", "https://a:b@login.example.com/a"), mcpauth.ErrMetadata},
		"autorização com âncora":   {issuer("authorization_endpoint", "https://login.example.com/a#b"), mcpauth.ErrMetadata},
		"sem token":                {issuer("token_endpoint", nil), mcpauth.ErrMetadata},
		"token na rede interna":    {issuer("token_endpoint", "https://localhost/t"), mcpauth.ErrMetadata},
		"cadastro num IP":          {issuer("registration_endpoint", "https://127.0.0.1/r"), mcpauth.ErrMetadata},
		"revogação num IP":         {issuer("revocation_endpoint", "https://[::1]/r"), mcpauth.ErrMetadata},
		"grande demais":            {page(prm, reply(200, big)), mcpauth.ErrNoLogin},
		"que não é JSON":           {page(prm, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("<html>")) }), mcpauth.ErrNoLogin},
		"mandado para outro lugar": {page(prm, http.RedirectHandler("https://outro.example.com/x", http.StatusFound).ServeHTTP), mcpauth.ErrNoLogin},
		"em voltas":                {page(prm, http.RedirectHandler("/.well-known/oauth-protected-resource/mcp", http.StatusFound).ServeHTTP), mcpauth.ErrNoLogin},
		"conexão cortada":          {page(prm, func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }), mcpauth.ErrUnreachable},
	} {
		t.Run(name, func(t *testing.T) {
			client, login, seen := setup(t)
			login.Set(c.change)
			_, err := client.Discover(ctx, cptest.MCPLoginServer, "")
			if !errors.Is(err, c.want) {
				t.Errorf("%v, esperado %v", err, c.want)
			}
			if slices.ContainsFunc(*seen, func(at string) bool { return strings.HasPrefix(at, "outro.") }) {
				t.Errorf("foi aonde o servidor mandou: %q", *seen)
			}
		})
	}
	c, _, _ := setup(t)
	if _, err := c.Discover(ctx, "http://mcp.example.com", ""); !errors.Is(err, mcpauth.ErrMetadata) {
		t.Errorf("servidor em http: %v", err)
	}
}

// Um redirecionamento que fica no mesmo servidor é seguido, e um POST nunca é.
func TestRedirecionamentos(t *testing.T) {
	c, login, seen := setup(t)
	login.Set(func(s *cptest.MCPLoginState) {
		s.Pages = map[string]http.HandlerFunc{
			"login.example.com/.well-known/oauth-authorization-server": http.RedirectHandler("/metadados", http.StatusFound).ServeHTTP,
			"login.example.com/metadados":                              reply(200, `{"issuer":"https://login.example.com","authorization_endpoint":"https://login.example.com/authorize","token_endpoint":"https://login.example.com/token","registration_endpoint":"https://login.example.com/register","code_challenge_methods_supported":["S256"]}`),
			"login.example.com/token":                                  http.RedirectHandler("https://outro.example.com/token", http.StatusTemporaryRedirect).ServeHTTP,
		}
	})
	l := discover(t, c)
	if _, err := c.Exchange(ctx, l, cp.MCPApp{ID: "a"}, callback, "c", "v"); !errors.Is(err, mcpauth.ErrReply) {
		t.Errorf("a troca seguiu para outro lugar: %v", err)
	}
	if slices.Contains(*seen, "outro.example.com/token") {
		t.Error("o código foi a outro servidor")
	}
}

// Do cadastro à revogação, com cada jeito de se identificar.
func TestTokens(t *testing.T) {
	for name, methods := range map[string][]string{mcpauth.MethodNone: {"none"}, mcpauth.MethodBasic: nil, mcpauth.MethodPost: {"client_secret_post"}} {
		t.Run(name, func(t *testing.T) {
			c, login, _ := setup(t)
			login.Set(func(s *cptest.MCPLoginState) {
				s.Issuer = map[string]any{"token_endpoint_auth_methods_supported": nil}
				if methods != nil {
					s.Issuer["token_endpoint_auth_methods_supported"] = methods
				}
			})
			l := discover(t, c)
			app, err := c.NewApp(ctx, l, callback)
			if err != nil || app.Method != name || app.Issuer != l.Issuer || app.Callback != callback || (app.Secret == "") != (name == mcpauth.MethodNone) || app.ExpiresAt.IsZero() != (app.Secret == "") {
				t.Fatalf("%+v %v", app, err)
			}
			back := login.Approve(t, l.AuthorizeURL(app, callback, strings.Repeat("s", 32), "verificador", l.Scopes), "ana")
			if _, err := c.Exchange(ctx, l, app, callback, back.Get("code"), "outro"); !errors.Is(err, mcpauth.ErrRefused) {
				t.Errorf("com outro verificador: %v", err)
			}
			got, err := c.Exchange(ctx, l, app, callback, back.Get("code"), "verificador")
			if err != nil || login.User(got.Access) != "ana" || got.Life != time.Hour {
				t.Fatalf("%+v %v", got, err)
			}
			if login.Last().Get("resource") != cptest.MCPLoginServer {
				t.Error("o token precisa ser pedido só para este servidor")
			}
			g := cp.MCPGrant{Access: got.Access, Refresh: got.Refresh, Resource: l.Resource, TokenURL: l.Token, RevokeURL: l.Revoke}
			next, err := c.Renew(ctx, app, g)
			if err != nil || login.User(next.Access) != "ana" || login.User(got.Access) != "" || login.Last().Get("resource") != l.Resource {
				t.Fatalf("%+v %v", next, err)
			}
			if _, err := c.Renew(ctx, app, g); !errors.Is(err, mcpauth.ErrRefused) {
				t.Errorf("o token de renovação vale uma vez: %v", err)
			}
			g.Access, g.Refresh = next.Access, next.Refresh
			if _, err := c.Renew(ctx, cp.MCPApp{ID: "x", Method: mcpauth.MethodNone}, g); !errors.Is(err, mcpauth.ErrApp) {
				t.Errorf("client desconhecido: %v", err)
			}
			login.Set(func(s *cptest.MCPLoginState) { s.Status = 500 })
			if _, err := c.Renew(ctx, app, g); !errors.Is(err, mcpauth.ErrReply) || strings.Contains(err.Error(), g.Refresh) {
				t.Errorf("o servidor falha e repete o pedido: %v", err)
			}
			if err := c.Revoke(ctx, app, g); !errors.Is(err, mcpauth.ErrReply) {
				t.Errorf("revogação que falha: %v", err)
			}
			login.Set(func(s *cptest.MCPLoginState) { s.Status = 0 })
			if err := c.Revoke(ctx, app, g); err != nil || login.Users() != "" {
				t.Errorf("%v %q", err, login.Users())
			}
			g.Refresh, g.RevokeURL = "", "https://10.0.0.1/r"
			if err := c.Revoke(ctx, app, g); !errors.Is(err, mcpauth.ErrMetadata) {
				t.Errorf("revogação num IP: %v", err)
			}
		})
	}
}

func TestRespostasDeTokenQueNaoServem(t *testing.T) {
	c, login, _ := setup(t)
	l := discover(t, c)
	for name, one := range map[string]struct {
		status int
		body   string
		want   error
	}{
		"vazia":             {200, `{}`, mcpauth.ErrReply},
		"outro tipo":        {200, `{"access_token":"a","token_type":"mac"}`, mcpauth.ErrReply},
		"com quebra":        {200, `{"access_token":"a\nb","token_type":"bearer"}`, mcpauth.ErrReply},
		"renovação errada":  {200, `{"access_token":"a","token_type":"bearer","refresh_token":"b c"}`, mcpauth.ErrReply},
		"token enorme":      {200, `{"access_token":"` + strings.Repeat("a", 9<<10) + `","token_type":"bearer"}`, mcpauth.ErrReply},
		"recusa com 200":    {200, `{"error":"invalid_grant"}`, mcpauth.ErrRefused},
		"client sem acesso": {400, `{"error":"unauthorized_client"}`, mcpauth.ErrApp},
		"não é JSON":        {200, `oi`, mcpauth.ErrReply},
	} {
		login.Set(func(s *cptest.MCPLoginState) {
			s.Pages = map[string]http.HandlerFunc{"login.example.com/token": reply(one.status, one.body)}
		})
		if _, err := c.Exchange(ctx, l, cp.MCPApp{ID: "a"}, "", "c", "v"); !errors.Is(err, one.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for life, want := range map[string]time.Duration{"-5": 0, "1e30": 366 * 24 * time.Hour, "60": time.Minute} {
		login.Set(func(s *cptest.MCPLoginState) {
			s.Pages = map[string]http.HandlerFunc{"login.example.com/token": reply(200, `{"access_token":"a","token_type":"bearer","scope":"x y","expires_in":`+life+`}`)}
		})
		if got, err := c.Exchange(ctx, l, cp.MCPApp{ID: "a"}, "", "c", "v"); err != nil || got.Life != want || !slices.Equal(got.Scopes, []string{"x", "y"}) {
			t.Errorf("prazo %s: %+v %v", life, got, err)
		}
	}
	login.Set(func(s *cptest.MCPLoginState) {
		s.Pages = map[string]http.HandlerFunc{"login.example.com/token": func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }}
	})
	if _, err := c.Exchange(ctx, l, cp.MCPApp{ID: "a"}, "", "o-codigo", "v"); !errors.Is(err, mcpauth.ErrUnreachable) || strings.Contains(err.Error(), "login.example.com") {
		t.Errorf("sem o endereço no erro: %v", err)
	}
}

func TestCadastroRecusado(t *testing.T) {
	c, login, _ := setup(t)
	l := discover(t, c)
	if _, err := c.NewApp(ctx, l, "https://outra.example.com/volta"); !errors.Is(err, mcpauth.ErrRegistration) {
		t.Errorf("recusado: %v", err)
	}
	for name, h := range map[string]http.HandlerFunc{
		"sem client":        reply(201, `{}`),
		"client com espaço": reply(201, `{"client_id":"a b"}`),
		"não é JSON":        reply(201, `oi`),
	} {
		login.Set(func(s *cptest.MCPLoginState) { s.Pages = map[string]http.HandlerFunc{"login.example.com/register": h} })
		if _, err := c.NewApp(ctx, l, callback); !errors.Is(err, mcpauth.ErrRegistration) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// O servidor pode escolher outro jeito de se identificar, e o que não se conhece não vale.
	for said, want := range map[string]string{"client_secret_post": mcpauth.MethodPost, "private_key_jwt": mcpauth.MethodBasic} {
		login.Set(func(s *cptest.MCPLoginState) {
			s.Pages = map[string]http.HandlerFunc{"login.example.com/register": reply(200, `{"client_id":"a","client_secret":"b","token_endpoint_auth_method":"`+said+`"}`)}
		})
		if app, err := c.NewApp(ctx, l, callback); err != nil || app.Method != want {
			t.Errorf("%s: %+v %v", said, app, err)
		}
	}
	login.Set(func(s *cptest.MCPLoginState) {
		s.Pages = map[string]http.HandlerFunc{"login.example.com/register": func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }}
	})
	if _, err := c.NewApp(ctx, l, callback); !errors.Is(err, mcpauth.ErrUnreachable) {
		t.Errorf("fora do ar: %v", err)
	}
}

func TestAutorizacaoEDocumento(t *testing.T) {
	l := mcpauth.Login{Issuer: "https://i.example.com", Authorize: "https://i.example.com/a?tenant=1", Resource: "https://mcp.example.com/mcp", Scopes: []string{"ler"}, Offline: true}
	u, err := url.Parse(l.AuthorizeURL(cp.MCPApp{ID: "c&d"}, "https://p.example.com/v", "estado", "verificador", nil))
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if q.Get("tenant") != "1" || q.Get("client_id") != "c&d" || q.Has("scope") || q.Get("code_challenge") != scm.Challenge("verificador") || strings.Contains(u.String(), "verificador") {
		t.Errorf("%s", u)
	}
	for _, c := range []struct{ chosen, wanted, want []string }{
		{nil, nil, []string{"ler", "offline_access"}},
		{nil, []string{"escrever", "ler"}, []string{"ler", "escrever", "offline_access"}},
		{[]string{"só"}, []string{"escrever"}, []string{"só"}},
	} {
		if got := l.Asks(c.chosen, c.wanted); !slices.Equal(got, c.want) {
			t.Errorf("%v e %v: %v", c.chosen, c.wanted, got)
		}
	}
	if app := l.Given(cp.MCPApp{ID: "a", Secret: "b"}); app.Issuer != l.Issuer || app.Method != mcpauth.MethodBasic {
		t.Errorf("%+v", app)
	}
	for callback, kind := range map[string]string{"https://p.example.com/v": "web", "http://localhost:5173/v": "native"} {
		text, _ := json.Marshal(mcpauth.Describe("https://p.example.com/c.json", callback, "none"))
		if !strings.Contains(string(text), `"application_type":"`+kind+`"`) || !strings.Contains(string(text), `"client_id":"https://p.example.com/c.json"`) {
			t.Errorf("%s", text)
		}
	}
	h := http.Header{"Www-Authenticate": {`Basic realm="x"`, `Bearer error="insufficient_scope", scope="a b"`}}
	if got := mcpauth.Bearer(h); got["scope"] != "a b" || mcpauth.Bearer(http.Header{}) != nil {
		t.Errorf("%v", got)
	}
}

// Se o servidor de login não encerra um token, o outro ainda é encerrado.
func TestRevogarOsDois(t *testing.T) {
	c, login, _ := setup(t)
	var asked []string
	login.Set(func(s *cptest.MCPLoginState) {
		s.Pages = map[string]http.HandlerFunc{"login.example.com/revoke": func(w http.ResponseWriter, r *http.Request) {
			asked = append(asked, r.PostFormValue("token"))
			if r.PostFormValue("token_type_hint") == "refresh_token" {
				w.WriteHeader(http.StatusServiceUnavailable)
			}
		}}
	})
	err := c.Revoke(ctx, cp.MCPApp{ID: "a"}, cp.MCPGrant{Access: "a1", Refresh: "r1", RevokeURL: cptest.MCPLoginIssuer + "/revoke"})
	if !errors.Is(err, mcpauth.ErrReply) || !slices.Equal(asked, []string{"r1", "a1"}) {
		t.Errorf("%v %q", err, asked)
	}
}

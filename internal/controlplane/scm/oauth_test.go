package scm

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestTrocaDeTokens(t *testing.T) {
	var status int
	var body string
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("o segredo foi a outro endereço") }))
	defer other.Close()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/fora" {
			http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
			return
		}
		if r.URL.Path == "/dentro" {
			http.Redirect(w, r, "/token", http.StatusTemporaryRedirect)
			return
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	defer ts.Close()
	c := NewCaller("Teste", ts.Client(), func(b []byte) string { return string(b) })
	app := App{BaseURL: ts.URL, ClientID: "id", Secret: "s3gredo", Callback: "https://x/volta"}
	for name, step := range map[string]struct {
		status int
		body   string
		want   error
	}{
		"certo":                   {200, `{"access_token":"a","refresh_token":"r","expires_in":7200}`, nil},
		"sem validade":            {200, `{"access_token":"a"}`, ErrNoExpiry},
		"recusa do GitLab":        {400, `{"error":"invalid_grant","error_description":"segredo-na-descricao"}`, ErrGrantRefused},
		"recusa do GitHub":        {200, `{"error":"bad_refresh_token"}`, ErrGrantRefused},
		"aplicação errada":        {401, `{"error":"invalid_client"}`, ErrAppRefused},
		"aplicação, no GitHub":    {200, `{"error":"incorrect_client_credentials"}`, ErrAppRefused},
		"proxy no caminho":        {403, `<html>segredo-na-descricao</html>`, errors.ErrUnsupported},
		"erro desconhecido":       {200, `{"error":"segredo-na-descricao"}`, errors.ErrUnsupported},
		"erro que é um objeto":    {500, `{"error":{"x":"segredo-na-descricao"}}`, errors.ErrUnsupported},
		"resposta que não é JSON": {200, `segredo-na-descricao`, errors.ErrUnsupported},
	} {
		status, body = step.status, step.body
		g, err := c.RequestGrant(context.Background(), app, "/token", map[string]string{"code": "c0digo"})
		switch {
		case step.want == nil:
			if err != nil || g.Access != "a" || g.Refresh != "r" || g.ExpiresIn != 2*time.Hour {
				t.Errorf("%s: %+v %v", name, g, err)
			}
		case errors.Is(step.want, errors.ErrUnsupported): // passageira: nem recusa da pessoa, nem do token
			if err == nil || errors.Is(err, ErrGrantRefused) || errors.Is(err, ErrAppRefused) || errors.Is(err, ErrUnauthorized) || StatusOf(err) != 0 {
				t.Errorf("%s: %v", name, err)
			}
		case !errors.Is(err, step.want):
			t.Errorf("%s: %v", name, err)
		}
		if err != nil && strings.Contains(err.Error(), "segredo-na-descricao") {
			t.Errorf("%s: o erro repete a resposta: %v", name, err)
		}
	}
	for _, path := range []string{"/fora", "/dentro"} {
		if _, err := c.RequestGrant(context.Background(), app, path, nil); err == nil || strings.Contains(err.Error(), "s3gredo") {
			t.Errorf("redirecionamento %s: %v", path, err)
		}
	}
}

func TestEnderecoDeInstalacao(t *testing.T) {
	for _, c := range []struct{ base, slug, want string }{
		{"https://github.com", "acme", "https://github.com/apps/acme/installations/new"},
		{"https://git.acme.com", "acme", "https://git.acme.com/github-apps/acme/installations/new"},
		{"https://github.com", "", ""},
	} {
		if got := InstallURL(c.base, c.slug); got != c.want {
			t.Errorf("%+v: %s", c, got)
		}
	}
}

// O pedido recusado com 401 segue com o token novo, uma vez e no mesmo endereço.
func TestTokenTrocadoNoMeioDoPedido(t *testing.T) {
	calls := 0
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		_, pass, _ := r.BasicAuth()
		if body, _ := io.ReadAll(r.Body); r.Header.Get("Authorization") != "Bearer novo" && pass != "novo" || r.Method == http.MethodPost && string(body) != "corpo" {
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	defer ts.Close()
	stopped := errors.New("a conta parou")
	r := NewRotations()
	client := &http.Client{Transport: r.Transport(nil)}
	send := func(authorization string, change func(*http.Request)) (int, error) {
		t.Helper()
		calls = 0
		req, _ := http.NewRequest(http.MethodPost, ts.URL, strings.NewReader("corpo"))
		req.Header.Set("Authorization", authorization)
		if change != nil {
			change(req)
		}
		resp, err := client.Do(req)
		if err != nil {
			return 0, err
		}
		resp.Body.Close()
		return resp.StatusCode, nil
	}
	if got, err := send("Bearer velho", nil); got != 401 || calls != 1 || err != nil {
		t.Errorf("sem ninguém para responder: %d %v", got, err)
	}
	asked := 0
	r.Use(func(_ context.Context, token string) (string, error) {
		asked++
		switch token {
		case "velho":
			return "novo", nil
		case "ainda-ruim":
			return "ruim", nil
		case "parada":
			return "", stopped
		}
		return "", nil
	})
	basic := func(req *http.Request) { req.SetBasicAuth("oauth2", "velho") }
	for name, step := range map[string]struct {
		authorization       string
		change              func(*http.Request)
		status, calls, asks int
	}{
		"bearer":             {"Bearer velho", nil, 200, 2, 1},
		"basic, como o git":  {"", basic, 200, 2, 1},
		"desconhecido":       {"Bearer outro", nil, 401, 1, 1},
		"novo que não serve": {"Bearer ainda-ruim", nil, 401, 2, 1},
		"corpo já enviado":   {"Bearer velho", func(req *http.Request) { req.GetBody = nil }, 401, 1, 1},
		"corpo que falha":    {"Bearer velho", func(req *http.Request) { req.GetBody = func() (io.ReadCloser, error) { return nil, io.EOF } }, 401, 1, 1},
		"sem token":          {"", nil, 401, 1, 0},
		"outro esquema":      {"Outro x", nil, 401, 1, 0},
		"basic malfeito":     {"Basic %%%", nil, 401, 1, 0},
	} {
		asked = 0
		if got, err := send(step.authorization, step.change); err != nil || got != step.status || calls != step.calls || asked != step.asks {
			t.Errorf("%s: %d em %d pedidos, %d perguntas, %v", name, got, calls, asked, err)
		}
	}
	if _, err := send("Bearer parada", nil); !errors.Is(err, stopped) || calls != 1 {
		t.Errorf("conta parada: %v", err)
	}
	c := NewCaller("Teste", client, func(b []byte) string { return string(b) })
	if err := c.Do(context.Background(), http.MethodGet, ts.URL, http.Header{"Authorization": {"Bearer parada"}}, nil, nil); err != stopped { //nolint:errorlint // sem nada em volta
		t.Errorf("o erro devia chegar como veio: %v", err)
	}
}

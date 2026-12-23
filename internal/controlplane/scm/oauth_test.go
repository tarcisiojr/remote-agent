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

// Quem leu o token antes da renovação segue com o novo, uma vez e no mesmo endereço.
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
	r, now := NewRotations(), time.Now()
	r.now = func() time.Time { return now }
	client := &http.Client{Transport: r.Transport(nil)}
	send := func(token string, basic, stream bool) int {
		t.Helper()
		calls = 0
		req, _ := http.NewRequest(http.MethodGet, ts.URL, nil)
		if stream || !basic {
			req, _ = http.NewRequest(http.MethodPost, ts.URL, strings.NewReader("corpo"))
		}
		if stream {
			req.GetBody = nil
		}
		if req.Header.Set("Authorization", "Bearer "+token); basic {
			req.SetBasicAuth("oauth2", token)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if send("velho", false, false) != 401 || calls != 1 {
		t.Error("um token que ninguém trocou não se repete")
	}
	r.Replaced("velho", "meio")
	r.Replaced("meio", "novo")
	for _, basic := range []bool{false, true} {
		if got := send("velho", basic, false); got != 200 || calls != 2 {
			t.Errorf("basic=%t: %d em %d pedidos", basic, got, calls)
		}
	}
	if send("velho", false, true) != 401 || calls != 1 {
		t.Error("um corpo que já foi lido não se repete")
	}
	if now = now.Add(time.Hour); send("velho", false, false) != 401 {
		t.Error("a troca antiga ainda vale")
	}
	r.Replaced("velho", "novo")
	if r.Forget("novo"); send("velho", false, false) != 401 {
		t.Error("a conta desconectada ainda leva ao token novo")
	}
	for _, header := range []string{"", "Outro x", "Basic %%%"} {
		if _, ok := r.renewed(header); ok {
			t.Errorf("%q", header)
		}
	}
}

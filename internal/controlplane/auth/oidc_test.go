package auth

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/auth/authtest"
)

const publicIssuer = "http://idp.publico/realms/empresa"

func oidcClient(t *testing.T, f *authtest.IdP) *OIDC {
	t.Helper()
	o, err := NewOIDC(context.Background(), OIDCConfig{
		IssuerURL: publicIssuer, DiscoveryURL: f.URL, ClientID: "remote-agents", ClientSecret: "s",
		RedirectURL: "http://app/api/auth/callback", AdminRole: "admin",
	})
	if err != nil {
		t.Fatal(err)
	}
	return o
}

// Pedir um escopo que o provedor não conhece pode fazê-lo recusar o login.
func TestOEscopoDosGruposSoVaiParaQuemOAnuncia(t *testing.T) {
	for _, c := range []struct {
		scopes []string
		groups bool
		want   string
	}{
		{[]string{"openid", "groups"}, true, "openid profile email groups"},
		{[]string{"openid", "groups"}, false, "openid profile email"},
		{[]string{"openid"}, true, "openid profile email"},
		{nil, true, "openid profile email"},
	} {
		f := authtest.New(t, publicIssuer)
		f.Scopes = c.scopes
		o := oidcClient(t, f)
		for range 2 { // um login não muda o que o seguinte pede
			u, _ := url.Parse(o.AuthCodeURL("st", "n1", c.groups))
			if got := u.Query().Get("scope"); got != c.want {
				t.Errorf("%v, com grupos %v: pediu %q", c.scopes, c.groups, got)
			}
		}
	}
}

func TestOIDCLoginCompleto(t *testing.T) {
	f := authtest.New(t, publicIssuer)
	o := oidcClient(t, f)
	u, err := url.Parse(o.AuthCodeURL("st", "n1", false))
	if err != nil || !strings.HasPrefix(u.String(), publicIssuer+"/auth?") {
		t.Fatalf("o navegador deve ir para a URL pública: %v %v", u, err)
	}
	if q := u.Query(); q.Get("state") != "st" || q.Get("nonce") != "n1" || !strings.Contains(q.Get("scope"), "openid") {
		t.Fatalf("parâmetros: %v", u.Query())
	}

	id, err := o.Exchange(context.Background(), "bom", "n1")
	if err != nil || id.Subject != "kc-1" || id.Email != "ana@x.com" || id.Name != "Ana" || id.Role != cp.RoleDev {
		t.Fatalf("Exchange = %+v, %v", id, err)
	}

	if id.Claims["preferred_username"] != "ana" || id.Claims["sub"] != "kc-1" {
		t.Fatalf("os campos do token: %v", id.Claims)
	}

	f.Claims["roles"] = []string{"outro", "admin"}
	delete(f.Claims, "name")
	id, err = o.Exchange(context.Background(), "bom", "n1")
	if err != nil || id.Role != cp.RoleAdmin || id.Name != "ana" {
		t.Fatalf("admin sem nome completo = %+v, %v", id, err)
	}

	logout, _ := url.Parse(o.LogoutURL("http://app/"))
	if logout.Query().Get("post_logout_redirect_uri") != "http://app/" || logout.Query().Get("client_id") != "remote-agents" {
		t.Fatalf("logout = %v", logout)
	}
}

func TestOIDCRecusaTokensInvalidos(t *testing.T) {
	other, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name        string
		code, nonce string
		mutate      func(*authtest.IdP)
	}{
		{"código recusado", "ruim", "n1", func(*authtest.IdP) {}},
		{"nonce de outro login", "bom", "n2", func(*authtest.IdP) {}},
		{"nonce vazio", "bom", "", func(f *authtest.IdP) { delete(f.Claims, "nonce") }},
		{"outro emissor", "bom", "n1", func(f *authtest.IdP) { f.Claims["iss"] = "http://falso" }},
		{"outra aplicação", "bom", "n1", func(f *authtest.IdP) { f.Claims["aud"] = "outro-app" }},
		{"expirado", "bom", "n1", func(f *authtest.IdP) { f.Claims["exp"] = time.Now().Add(-time.Hour).Unix() }},
		{"assinatura de outra chave", "bom", "n1", func(f *authtest.IdP) { f.SignKey = other }},
		{"sem id_token", "bom", "n1", func(f *authtest.IdP) { f.NoIDToken = true }},
		{"claims fora do formato", "bom", "n1", func(f *authtest.IdP) { f.Claims["roles"] = 5 }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := authtest.New(t, publicIssuer)
			tt.mutate(f)
			if _, err := oidcClient(t, f).Exchange(context.Background(), tt.code, tt.nonce); !errors.Is(err, ErrAuth) {
				t.Fatalf("deveria recusar: %v", err)
			}
		})
	}
}

func TestOIDCDescoberta(t *testing.T) {
	f := authtest.New(t, publicIssuer)
	f.NoLogout = true
	if got := oidcClient(t, f).LogoutURL("/"); got != "" {
		t.Fatalf("provedor sem logout: %q", got)
	}
	if _, err := NewOIDC(context.Background(), OIDCConfig{IssuerURL: f.URL}); err == nil {
		t.Fatal("emissor diferente do anunciado deveria falhar")
	}
}

func TestOIDCExigeOSegundoFator(t *testing.T) {
	enter := func(acr, amr []string, claims map[string]any) error {
		f := authtest.New(t, publicIssuer)
		for k, v := range claims {
			f.Claims[k] = v
		}
		o, err := NewOIDC(context.Background(), OIDCConfig{
			IssuerURL: publicIssuer, DiscoveryURL: f.URL, ClientID: "remote-agents", ClientSecret: "s", RedirectURL: "http://app/cb", RequireACR: acr, RequireAMR: amr,
		})
		if err != nil {
			t.Fatal(err)
		}
		u, _ := url.Parse(o.AuthCodeURL("st", "n1", false))
		if got := u.Query().Get("acr_values"); got != strings.Join(acr, " ") {
			t.Errorf("acr_values = %q, exigido %q", got, acr)
		}
		_, err = o.Exchange(context.Background(), "bom", "n1")
		return err
	}
	gold, mfa := []string{"silver", "gold"}, []string{"mfa", "otp"}
	for name, c := range map[string]struct {
		acr, amr []string
		claims   map[string]any
		ok       bool
	}{
		"nada exigido":            {nil, nil, nil, true},
		"acr certo":               {gold, nil, map[string]any{"acr": "gold"}, true},
		"acr de menos":            {gold, nil, map[string]any{"acr": "bronze"}, false},
		"acr ausente":             {gold, nil, nil, false},
		"acr em lista":            {gold, nil, map[string]any{"acr": []string{"gold"}}, false},
		"acr com outro junto":     {gold, nil, map[string]any{"acr": "gold silver"}, false},
		"amr com um deles":        {nil, mfa, map[string]any{"amr": []string{"pwd", "otp"}}, true},
		"amr só com a senha":      {nil, mfa, map[string]any{"amr": []string{"pwd"}}, false},
		"amr ausente":             {nil, mfa, nil, false},
		"amr vazio":               {nil, mfa, map[string]any{"amr": []string{}}, false},
		"amr em texto":            {nil, mfa, map[string]any{"amr": "mfa"}, true},
		"amr em texto, só senha":  {nil, mfa, map[string]any{"amr": "pwd"}, false},
		"amr em texto com outro":  {nil, mfa, map[string]any{"amr": "mfa pwd"}, false},
		"amr num objeto":          {nil, mfa, map[string]any{"amr": map[string]any{"mfa": true}}, false},
		"amr com outras coisas":   {nil, mfa, map[string]any{"amr": []any{1, nil}}, false},
		"os dois, e só veio um":   {gold, mfa, map[string]any{"acr": "gold"}, false},
		"os dois":                 {gold, mfa, map[string]any{"acr": "gold", "amr": []string{"mfa"}}, true},
		"o valor no campo errado": {gold, nil, map[string]any{"amr": []string{"gold"}}, false},
	} {
		if err := enter(c.acr, c.amr, c.claims); (err == nil) != c.ok || err != nil && !errors.Is(err, ErrSecondFactor) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// O log diz o que veio, mesmo num formato que não serve, e sem deixar o provedor enchê-lo.
	if err := enter(gold, nil, map[string]any{"acr": 7, "amr": "pwd"}); err == nil || !strings.Contains(err.Error(), `acr "7"`) || !strings.Contains(err.Error(), `amr "pwd"`) {
		t.Errorf("o que o provedor mandou: %v", err)
	}
	if err := enter(gold, nil, map[string]any{"acr": strings.Repeat("a", 9000), "amr": strings.Repeat("b", 9000)}); err == nil || len(err.Error()) > 500 {
		t.Errorf("a recusa sem limite de tamanho: %d", len(err.Error()))
	}
}

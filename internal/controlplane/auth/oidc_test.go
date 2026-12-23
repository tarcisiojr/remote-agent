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

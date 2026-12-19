package auth

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"

	cp "remote-agents/internal/controlplane"
)

const publicIssuer = "http://idp.publico/realms/empresa"

// fakeIdP é um provedor OIDC mínimo que assina ID tokens de verdade (RS256).
type fakeIdP struct {
	t         *testing.T
	key       *rsa.PrivateKey
	signKey   *rsa.PrivateKey
	url       string
	claims    map[string]any
	noIDToken bool
	noLogout  bool
}

func newFakeIdP(t *testing.T) *fakeIdP {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeIdP{t: t, key: key, signKey: key}
	f.claims = map[string]any{
		"iss": publicIssuer, "aud": "remote-agents", "sub": "kc-1", "nonce": "n1",
		"exp": time.Now().Add(time.Hour).Unix(), "iat": time.Now().Unix(),
		"email": "ana@x.com", "name": "Ana", "preferred_username": "ana",
	}
	ts := httptest.NewServer(f)
	t.Cleanup(ts.Close)
	f.url = ts.URL
	return f
}

func (f *fakeIdP) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch r.URL.Path {
	case "/.well-known/openid-configuration":
		meta := map[string]any{
			"issuer": publicIssuer, "authorization_endpoint": publicIssuer + "/auth",
			"token_endpoint": f.url + "/token", "jwks_uri": f.url + "/certs",
			"id_token_signing_alg_values_supported": []string{"RS256"},
		}
		if !f.noLogout {
			meta["end_session_endpoint"] = publicIssuer + "/logout"
		}
		_ = json.NewEncoder(w).Encode(meta)
	case "/certs":
		_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{
			{Key: &f.key.PublicKey, KeyID: "k1", Algorithm: "RS256", Use: "sig"},
		}})
	case "/token":
		if r.FormValue("code") != "bom" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
			return
		}
		body := map[string]any{"access_token": "at", "token_type": "Bearer", "expires_in": 60}
		if !f.noIDToken {
			body["id_token"] = f.sign()
		}
		_ = json.NewEncoder(w).Encode(body)
	}
}

func (f *fakeIdP) sign() string {
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: jose.JSONWebKey{Key: f.signKey, KeyID: "k1"}}, nil)
	if err != nil {
		f.t.Error(err)
		return ""
	}
	payload, _ := json.Marshal(f.claims)
	obj, err := signer.Sign(payload)
	if err != nil {
		f.t.Error(err)
		return ""
	}
	raw, _ := obj.CompactSerialize()
	return raw
}

func (f *fakeIdP) client(t *testing.T) *OIDC {
	t.Helper()
	o, err := NewOIDC(context.Background(), OIDCConfig{
		IssuerURL: publicIssuer, DiscoveryURL: f.url, ClientID: "remote-agents", ClientSecret: "s",
		RedirectURL: "http://app/api/auth/callback", AdminRole: "admin",
	})
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func TestOIDCLoginCompleto(t *testing.T) {
	f := newFakeIdP(t)
	o := f.client(t)
	u, err := url.Parse(o.AuthCodeURL("st", "n1"))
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

	f.claims["roles"] = []string{"outro", "admin"}
	delete(f.claims, "name")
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
		mutate      func(*fakeIdP)
	}{
		{"código recusado", "ruim", "n1", func(*fakeIdP) {}},
		{"nonce de outro login", "bom", "n2", func(*fakeIdP) {}},
		{"nonce vazio", "bom", "", func(f *fakeIdP) { delete(f.claims, "nonce") }},
		{"outro emissor", "bom", "n1", func(f *fakeIdP) { f.claims["iss"] = "http://falso" }},
		{"outra aplicação", "bom", "n1", func(f *fakeIdP) { f.claims["aud"] = "outro-app" }},
		{"expirado", "bom", "n1", func(f *fakeIdP) { f.claims["exp"] = time.Now().Add(-time.Hour).Unix() }},
		{"assinatura de outra chave", "bom", "n1", func(f *fakeIdP) { f.signKey = other }},
		{"sem id_token", "bom", "n1", func(f *fakeIdP) { f.noIDToken = true }},
		{"claims fora do formato", "bom", "n1", func(f *fakeIdP) { f.claims["roles"] = 5 }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeIdP(t)
			tt.mutate(f)
			if _, err := f.client(t).Exchange(context.Background(), tt.code, tt.nonce); !errors.Is(err, ErrAuth) {
				t.Fatalf("deveria recusar: %v", err)
			}
		})
	}
}

func TestOIDCDescoberta(t *testing.T) {
	f := newFakeIdP(t)
	f.noLogout = true
	if got := f.client(t).LogoutURL("/"); got != "" {
		t.Fatalf("provedor sem logout: %q", got)
	}
	if _, err := NewOIDC(context.Background(), OIDCConfig{IssuerURL: f.url}); err == nil {
		t.Fatal("emissor diferente do anunciado deveria falhar")
	}
}

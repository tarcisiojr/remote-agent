// Package authtest traz um provedor OIDC para os testes de login.
package authtest

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
)

// IdP é um provedor OIDC mínimo que assina ID tokens de verdade (RS256).
type IdP struct {
	t *testing.T
	// Issuer é o endereço que o provedor diz ter; URL é onde ele responde.
	Issuer, URL string
	// Key é a chave publicada; SignKey, a que assina.
	Key, SignKey *rsa.PrivateKey
	Claims       map[string]any
	NoIDToken    bool
	NoLogout     bool
	// Scopes são os escopos que ele anuncia; vazio não anuncia nenhum.
	Scopes []string
}

// New cria o provedor. Só o código "bom" é aceito.
func New(t *testing.T, issuer string) *IdP {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	f := &IdP{t: t, Issuer: issuer, Key: key, SignKey: key}
	f.Claims = map[string]any{
		"iss": f.Issuer, "aud": "remote-agents", "sub": "kc-1", "nonce": "n1",
		"exp": time.Now().Add(time.Hour).Unix(), "iat": time.Now().Unix(),
		"email": "ana@x.com", "name": "Ana", "preferred_username": "ana",
	}
	ts := httptest.NewServer(f)
	t.Cleanup(ts.Close)
	f.URL = ts.URL
	return f
}

func (f *IdP) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch r.URL.Path {
	case "/.well-known/openid-configuration":
		meta := map[string]any{
			"issuer": f.Issuer, "authorization_endpoint": f.Issuer + "/auth",
			"token_endpoint": f.URL + "/token", "jwks_uri": f.URL + "/certs",
			"id_token_signing_alg_values_supported": []string{"RS256"},
		}
		if !f.NoLogout {
			meta["end_session_endpoint"] = f.Issuer + "/logout"
		}
		if len(f.Scopes) > 0 {
			meta["scopes_supported"] = f.Scopes
		}
		_ = json.NewEncoder(w).Encode(meta)
	case "/certs":
		_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{
			{Key: &f.Key.PublicKey, KeyID: "k1", Algorithm: "RS256", Use: "sig"},
		}})
	case "/token":
		if r.FormValue("code") != "bom" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
			return
		}
		body := map[string]any{"access_token": "at", "token_type": "Bearer", "expires_in": 60}
		if !f.NoIDToken {
			body["id_token"] = f.sign()
		}
		_ = json.NewEncoder(w).Encode(body)
	}
}

func (f *IdP) sign() string {
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: jose.JSONWebKey{Key: f.SignKey, KeyID: "k1"}}, nil)
	if err != nil {
		f.t.Error(err)
		return ""
	}
	payload, _ := json.Marshal(f.Claims)
	obj, err := signer.Sign(payload)
	if err != nil {
		f.t.Error(err)
		return ""
	}
	raw, _ := obj.CompactSerialize()
	return raw
}

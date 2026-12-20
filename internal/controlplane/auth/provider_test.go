package auth

import (
	"context"
	"errors"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/auth/authtest"
)

func TestProvedorCadastradoSoAceitaLiberados(t *testing.T) {
	ctx := context.Background()
	f := authtest.New(t, publicIssuer)
	for name, c := range map[string]struct {
		kind    string
		allowed []string
		claims  map[string]any
		ok      bool
	}{
		"sem lista":                  {cp.LoginOIDC, nil, nil, true},
		"domínio verificado":         {cp.LoginOIDC, []string{"x.com"}, map[string]any{"email_verified": true}, true},
		"verificado em texto":        {cp.LoginOIDC, []string{"x.com"}, map[string]any{"email_verified": "true"}, true},
		"e-mail não verificado":      {cp.LoginOIDC, []string{"x.com"}, map[string]any{"email_verified": false}, false},
		"sem a marca":                {cp.LoginOIDC, []string{"x.com"}, nil, false},
		"outro domínio":              {cp.LoginOIDC, []string{"y.com"}, map[string]any{"email_verified": true}, false},
		"domínio parecido":           {cp.LoginOIDC, []string{"com"}, map[string]any{"email_verified": true}, false},
		"e-mail liberado":            {cp.LoginGoogle, []string{"ana@x.com"}, map[string]any{"email_verified": true}, true},
		"google da empresa":          {cp.LoginGoogle, []string{"x.com"}, map[string]any{"email_verified": true, "hd": "x.com"}, true},
		"conta pessoal com o e-mail": {cp.LoginGoogle, []string{"x.com"}, map[string]any{"email_verified": true}, false},
	} {
		delete(f.Claims, "email_verified")
		delete(f.Claims, "hd")
		for k, v := range c.claims {
			f.Claims[k] = v
		}
		p := cp.LoginProvider{ID: "idp-1", Kind: c.kind, IssuerURL: publicIssuer, ClientID: "remote-agents", Allowed: c.allowed}
		r, err := NewRegistered(ctx, p, "s", "http://app/cb", f.URL)
		if err != nil {
			t.Fatal(err)
		}
		id, err := r.Exchange(ctx, "bom", "n1")
		if c.ok && (err != nil || id.Subject != "idp-1|kc-1" || id.Role != "") || !c.ok && !errors.Is(err, ErrNotAllowed) {
			t.Errorf("%s: %+v %v", name, id, err)
		}
	}
	f.Claims["roles"] = []string{"chefe"}
	r, _ := NewRegistered(ctx, cp.LoginProvider{ID: "idp-1", Kind: cp.LoginOIDC, IssuerURL: publicIssuer, ClientID: "remote-agents", AdminRole: "chefe"}, "s", "http://app/cb", f.URL)
	if id, err := r.Exchange(ctx, "bom", "n1"); err != nil || id.Role != cp.RoleAdmin {
		t.Errorf("papel do provedor: %+v %v", id, err)
	}
	if _, err := r.Exchange(ctx, "ruim", "n1"); !errors.Is(err, ErrAuth) || r.LogoutURL("x") != "" {
		t.Errorf("código ruim: %v", err)
	}
	if _, err := NewRegistered(ctx, cp.LoginProvider{IssuerURL: "http://127.0.0.1:1"}, "", "", ""); err == nil {
		t.Error("provedor fora do ar")
	}
}

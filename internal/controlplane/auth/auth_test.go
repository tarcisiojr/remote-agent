package auth

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestDev(t *testing.T) {
	d := NewDev("/api/auth/callback")
	if u := d.AuthCodeURL("st", "n", true); !strings.HasPrefix(u, "/api/auth/callback?") || !strings.Contains(u, "state=st") {
		t.Fatalf("AuthCodeURL = %q", u)
	}
	id, err := d.Exchange(context.Background(), "dev", "")
	if err != nil || id.Email != "dev@localhost" {
		t.Fatalf("Exchange = %+v, %v", id, err)
	}
	if _, err := d.Exchange(context.Background(), "outro", ""); !errors.Is(err, ErrAuth) {
		t.Fatalf("código errado: %v", err)
	}
	if d.LogoutURL("/") != "" {
		t.Fatal("dev não tem logout no provedor")
	}
}

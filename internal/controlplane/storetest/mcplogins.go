package storetest

import (
	"errors"
	"slices"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
)

func testMCPLogins(t *testing.T, s cp.Store) {
	ana, _ := s.UpsertUser(ctx, cp.User{Subject: "ana", Email: "ana@x.com", Name: "Ana"})
	bia, _ := s.UpsertUser(ctx, cp.User{Subject: "bia", Email: "bia@x.com", Name: "Bia"})
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.CreateTeam(ctx, cp.Team{ID: "web", Name: "Web"}))
	for id, ref := range map[string]cp.ProfileRef{"o": {Level: cp.ProfileOrg}, "t": {Level: cp.ProfileTeam, TeamID: "web"}} {
		must(s.CreateMCPServer(ctx, cp.MCPServer{
			ID: id, ProfileRef: ref, Name: "docs", Description: "Busca.", URL: "https://mcp.example.com/v1",
			Auth: cp.MCPOAuth, Scopes: []string{"ler"}, ClientID: "acme",
		}, 9))
	}
	srv, err := s.GetMCPServer(ctx, "o")
	if err != nil || srv.Auth != cp.MCPOAuth || !slices.Equal(srv.Scopes, []string{"ler"}) || srv.ClientID != "acme" || srv.Issuer != "" {
		t.Errorf("o servidor: %+v %v", srv, err)
	}
	srv.Issuer, srv.ClientID, srv.Scopes = "https://login.example.com", "outro", nil
	must(s.UpdateMCPServer(ctx, srv))
	if now, _ := s.GetMCPServer(ctx, "o"); now.Issuer != srv.Issuer || now.ClientID != "outro" || now.Scopes == nil || len(now.Scopes) != 0 {
		t.Errorf("mudado: %+v", now)
	}

	login := func(id, server string, u cp.User) cp.MCPLogin {
		return cp.MCPLogin{ID: id, ServerID: server, UserID: u.ID, URL: srv.URL, Issuer: srv.Issuer}
	}
	if _, err := s.GetMCPLogin(ctx, "o", ana.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("sem conexão: %v", err)
	}
	must(s.PutMCPLogin(ctx, login("l1", "o", ana)))
	must(s.PutMCPLogin(ctx, login("l2", "o", bia)))
	must(s.PutMCPLogin(ctx, login("l3", "t", ana)))
	first, err := s.GetMCPLogin(ctx, "o", ana.ID)
	if err != nil || first.ID != "l1" || first.Scopes == nil || first.Wanted == nil || first.EndsAt != nil || first.CreatedAt.IsZero() || first.URL != srv.URL || first.Issuer != srv.Issuer {
		t.Errorf("como nasce: %+v %v", first, err)
	}
	ends := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	again := login("outro-id", "o", ana)
	again.Scopes, again.Wanted, again.Reconnect, again.EndsAt, again.Unattended = []string{"ler"}, []string{"escrever"}, cp.MCPLoginRefused, &ends, true
	must(s.PutMCPLogin(ctx, again))
	now, err := s.GetMCPLogin(ctx, "o", ana.ID)
	if err != nil || now.ID != "l1" || !now.CreatedAt.Equal(first.CreatedAt) || now.UpdatedAt.Before(first.UpdatedAt) || !slices.Equal(now.Scopes, again.Scopes) ||
		!slices.Equal(now.Wanted, again.Wanted) || now.Reconnect != cp.MCPLoginRefused || now.EndsAt == nil || !now.EndsAt.Equal(ends) || !now.Unattended {
		t.Errorf("trocada, continua a mesma: %+v %v", now, err)
	}
	if err := s.PutMCPLogin(ctx, login("x", "nenhum", ana)); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("num servidor que não existe: %v", err)
	}

	ids := func(list []cp.MCPLogin, err error) []string {
		t.Helper()
		must(err)
		out := []string{}
		for _, l := range list {
			out = append(out, l.ID)
		}
		slices.Sort(out)
		return out
	}
	if got := ids(s.MCPLogins(ctx, ana.ID)); !slices.Equal(got, []string{"l1", "l3"}) {
		t.Errorf("as da ana: %v", got)
	}
	if got := ids(s.MCPServerLogins(ctx, "o")); !slices.Equal(got, []string{"l1", "l2"}) {
		t.Errorf("as do servidor: %v", got)
	}
	must(s.DeleteMCPLogin(ctx, "l2"))
	if err := s.DeleteMCPLogin(ctx, "l2"); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("apagar de novo: %v", err)
	}
	must(s.DeleteTeam(ctx, "web"))
	must(s.DeleteMCPServer(ctx, "o"))
	if got := ids(s.MCPLogins(ctx, ana.ID)); len(got) != 0 {
		t.Errorf("o servidor leva as conexões dele: %v", got)
	}
}

package storetest

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	cp "remote-agents/internal/controlplane"
)

func testMCPServers(t *testing.T, s cp.Store) {
	ana, _ := s.UpsertUser(ctx, cp.User{Subject: "ana", Email: "ana@x.com", Name: "Ana"})
	bia, _ := s.UpsertUser(ctx, cp.User{Subject: "bia", Email: "bia@x.com", Name: "Bia"})
	if err := s.CreateTeam(ctx, cp.Team{ID: "web", Name: "Web"}); err != nil {
		t.Fatal(err)
	}
	org := cp.ProfileRef{Level: cp.ProfileOrg}
	team := cp.ProfileRef{Level: cp.ProfileTeam, TeamID: "web"}
	mine, other := cp.ProfileRef{Level: cp.ProfilePerson, OwnerID: ana.ID}, cp.ProfileRef{Level: cp.ProfilePerson, OwnerID: bia.ID}
	server := func(id string, ref cp.ProfileRef, name string) cp.MCPServer {
		return cp.MCPServer{
			ID: id, ProfileRef: ref, Name: name, Description: "Busca.", URL: "https://mcp.example.com/v1", Headers: []string{"Authorization"},
			Enabled: true, SavedBy: ana.ID,
		}
	}
	for _, srv := range []cp.MCPServer{
		server("o", org, "busca"), server("t2", team, "docs"), server("t1", team, "busca"), server("p", mine, "busca"), server("b", other, "busca"),
	} {
		if err := s.CreateMCPServer(ctx, srv, 2); err != nil {
			t.Fatal(srv.ID, err)
		}
	}
	ids := func(refs ...cp.ProfileRef) string {
		t.Helper()
		list, err := s.MCPServers(ctx, refs)
		if err != nil || list == nil {
			t.Fatal(list, err)
		}
		out := []string{}
		for _, srv := range list {
			out = append(out, srv.ID)
		}
		return strings.Join(out, " ")
	}
	if got := ids(org, team, mine); got != "o t1 t2 p" {
		t.Errorf("na ordem dos perfis e por nome: %q", got)
	}
	if ids() != "" || ids(cp.ProfileRef{Level: cp.ProfileTeam, TeamID: "outro"}) != "" {
		t.Error("sem perfil, nada")
	}

	got, err := s.GetMCPServer(ctx, "t1")
	if err != nil || got.ProfileRef != team || got.Ready || got.SavedBy != ana.ID || got.CreatedAt.IsZero() ||
		got.Tools == nil || got.Changed == nil || got.Seen == nil || !slices.Equal(got.Headers, []string{"Authorization"}) {
		t.Errorf("como nasce: %+v %v", got, err)
	}
	if err := s.CreateMCPServer(ctx, server("x", team, "outro"), 2); !errors.Is(err, cp.ErrMCPLimit) {
		t.Errorf("no limite: %v", err)
	}
	if err := s.CreateMCPServer(ctx, server("x", team, "docs"), 9); !errors.Is(err, cp.ErrConflict) || errors.Is(err, cp.ErrMCPLimit) {
		t.Errorf("nome repetido: %v", err)
	}
	if err := s.CreateMCPServer(ctx, server("x", cp.ProfileRef{Level: cp.ProfileTeam, TeamID: "nenhum"}, "docs"), 9); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("time que não existe: %v", err)
	}

	if err := errors.Join(s.ReadyMCPServer(ctx, "t1"), s.SetMCPServerTools(ctx, "t1", map[string]string{"buscar": "a"}, []string{"buscar"}, true)); err != nil {
		t.Fatal(err)
	}
	got, _ = s.GetMCPServer(ctx, "t1")
	if !got.Ready || !maps.Equal(got.Seen, map[string]string{"buscar": "a"}) || !slices.Equal(got.Changed, []string{"buscar"}) || !got.Noticed || got.Version != 2 {
		t.Errorf("conferido: %+v", got)
	}
	got.Name, got.Tools, got.Enabled, got.Unattended, got.Ready, got.Seen, got.Changed, got.Noticed, got.SavedBy = "novo", []string{"buscar"}, false, true, false, nil, nil, false, bia.ID
	got.ProfileRef = org // o perfil não muda
	if err := s.UpdateMCPServer(ctx, got); err != nil {
		t.Fatal(err)
	}
	now, err := s.GetMCPServer(ctx, "t1")
	if err != nil || now.ProfileRef != team || now.Name != "novo" || now.Enabled || !now.Unattended || now.Ready || len(now.Seen)+len(now.Changed) > 0 || now.Noticed || now.Version != 2 ||
		now.SavedBy != bia.ID || !now.CreatedAt.Equal(got.CreatedAt) || now.UpdatedAt.Before(got.UpdatedAt) || !slices.Equal(now.Tools, []string{"buscar"}) {
		t.Errorf("mudado: %+v %v", now, err)
	}
	now.Name = "docs"
	if err := s.UpdateMCPServer(ctx, now); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("para um nome que já existe: %v", err)
	}
	if err := s.SetMCPServerTools(ctx, "t1", nil, nil, false); err != nil {
		t.Fatal(err)
	}

	// O problema dos logins só muda por SetMCPLoginProblem, que diz a um só que mudou.
	var firsts atomic.Int32
	var tries sync.WaitGroup
	for range 5 {
		tries.Go(func() {
			if first, err := s.SetMCPLoginProblem(ctx, "t1", cp.MCPProblemClient); err != nil {
				t.Error(err)
			} else if first {
				firsts.Add(1)
			}
		})
	}
	tries.Wait()
	now, _ = s.GetMCPServer(ctx, "t1")
	if now.LoginProblem != cp.MCPProblemClient || firsts.Load() != 1 {
		t.Errorf("%+v, %d avisos", now, firsts.Load())
	}
	now.HasSecret, now.LoginHost, now.LoginResource, now.LoginProblem = true, "entrar.example.com", "https://mcp.example.com", ""
	if err := s.UpdateMCPServer(ctx, now); err != nil {
		t.Fatal(err)
	}
	if now, _ = s.GetMCPServer(ctx, "t1"); !now.HasSecret || now.LoginHost != "entrar.example.com" || now.LoginResource != "https://mcp.example.com" || now.LoginProblem != cp.MCPProblemClient {
		t.Errorf("%+v", now)
	}
	if first, err := s.SetMCPLoginProblem(ctx, "nenhum", cp.MCPProblemClient); first || err != nil {
		t.Errorf("servidor que não existe: %t %v", first, err)
	}

	for what, err := range map[string]error{
		"UpdateMCPServer": s.UpdateMCPServer(ctx, server("nenhum", org, "x")), "ReadyMCPServer": s.ReadyMCPServer(ctx, "nenhum"),
		"SetMCPServerTools": s.SetMCPServerTools(ctx, "nenhum", nil, nil, false), "DeleteMCPServer": s.DeleteMCPServer(ctx, "nenhum"),
	} {
		if !errors.Is(err, cp.ErrNotFound) {
			t.Errorf("%s do que não existe: %v", what, err)
		}
	}
	if err := s.DeleteMCPServer(ctx, "o"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetMCPServer(ctx, "o"); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("apagado: %v", err)
	}

	// Ao mesmo tempo, o limite continua valendo, também no da organização, que não tem titular.
	var wg sync.WaitGroup
	for _, name := range []string{"um", "dois", "tres", "quatro"} {
		wg.Go(func() { _ = s.CreateMCPServer(ctx, server("c-"+name, org, name), 2) })
	}
	wg.Wait()
	if got := ids(org); len(strings.Fields(got)) != 2 {
		t.Errorf("no limite de 2: %q", got)
	}
	if err := s.DeleteTeam(ctx, "web"); err != nil {
		t.Fatal(err)
	}
	if ids(team) != "" || ids(mine, other) != "p b" {
		t.Error("os do time vão com ele, e só eles")
	}
}

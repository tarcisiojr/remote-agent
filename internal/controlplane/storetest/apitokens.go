package storetest

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
)

func testAPITokens(t *testing.T, s cp.Store) {
	check := func(what string, ok bool) {
		t.Helper()
		if !ok {
			t.Errorf("%s", what)
		}
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	policy, err := s.APITokenPolicy(ctx)
	check("regras de fábrica", err == nil && policy == cp.DefaultAPITokenPolicy && !policy.Enabled)
	for _, p := range []cp.APITokenPolicy{{Enabled: true, MaxDays: 10, LoginDays: 7}, {MaxDays: 20}} {
		must(s.SetAPITokenPolicy(ctx, p))
		policy, err = s.APITokenPolicy(ctx)
		check("regras trocadas", err == nil && policy == p)
	}

	ana, _ := s.UpsertUser(ctx, cp.User{Subject: "kc|k1", Email: "ana@x.com", Name: "Ana", Role: cp.RoleDev})
	bia, _ := s.UpsertUser(ctx, cp.User{Subject: "kc|k2", Email: "bia@x.com", Name: "Bia", Role: cp.RoleDev})
	at := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	token := func(id, owner, name string, age time.Duration) cp.APIToken {
		return cp.APIToken{ID: id, OwnerID: owner, Name: name, Hint: "abcd", CreatedAt: at.Add(-age), ExpiresAt: at.Add(time.Hour),
			Scopes: []cp.Scope{cp.SandboxesRead, cp.AuditRead}}
	}
	must(s.CreateAPIToken(ctx, token("tok-1", ana.ID, "CI", time.Hour), "rat_1", 2))
	check("nome repetido", errors.Is(s.CreateAPIToken(ctx, token("tok-x", ana.ID, "ci", 0), "rat_x", 9), cp.ErrConflict))
	must(s.CreateAPIToken(ctx, token("tok-2", bia.ID, "CI", 0), "rat_2", 2))
	must(s.CreateAPIToken(ctx, token("tok-3", ana.ID, "Script", 0), "rat_3", 2))
	check("limite por pessoa", errors.Is(s.CreateAPIToken(ctx, token("tok-4", ana.ID, "Outro", 0), "rat_4", 2), cp.ErrConflict))
	check("dono que não existe", errors.Is(s.CreateAPIToken(ctx, token("tok-5", "nao", "Outro", 0), "rat_5", 2), cp.ErrNotFound))

	got, err := s.FindAPIToken(ctx, "rat_1")
	check("pelo valor", err == nil && got.ID == "tok-1" && got.OwnerID == ana.ID && got.Owner == "Ana" && got.OwnerEmail == "ana@x.com" &&
		got.Name == "CI" && got.Hint == "abcd" && got.CreatedAt.Equal(at.Add(-time.Hour)) && got.ExpiresAt.Equal(at.Add(time.Hour)) &&
		got.LastUsedAt.IsZero() && slices.Equal(got.Scopes, []cp.Scope{cp.SandboxesRead, cp.AuditRead}))
	for _, secret := range []string{"", "1", "rat_", "tok-1", "RAT_1"} {
		_, err = s.FindAPIToken(ctx, secret)
		check("valor que não existe: "+secret, errors.Is(err, cp.ErrNotFound))
	}
	must(s.SetAPITokenUsed(ctx, "tok-1", at))
	got, err = s.GetAPIToken(ctx, "tok-1")
	check("último uso", err == nil && got.LastUsedAt.Equal(at))

	names := func(owner string) []string {
		list, err := s.ListAPITokens(ctx, owner)
		must(err)
		out := []string{}
		for _, t := range list {
			out = append(out, t.ID)
		}
		return out
	}
	check("os da pessoa, o mais novo antes", slices.Equal(names(ana.ID), []string{"tok-3", "tok-1"}))
	check("os de todos", slices.Equal(names(""), []string{"tok-3", "tok-2", "tok-1"}))
	check("de ninguém", len(names("nao")) == 0)

	must(s.DeleteAPIToken(ctx, "tok-1"))
	_, err = s.FindAPIToken(ctx, "rat_1")
	check("revogado", errors.Is(err, cp.ErrNotFound))
	_, err = s.GetAPIToken(ctx, "tok-1")
	check("lido depois de revogado", errors.Is(err, cp.ErrNotFound))
	check("revogar de novo", errors.Is(s.DeleteAPIToken(ctx, "tok-1"), cp.ErrNotFound))
	check("uso de um revogado", errors.Is(s.SetAPITokenUsed(ctx, "tok-1", at), cp.ErrNotFound))
	check("a vaga volta", s.CreateAPIToken(ctx, token("tok-6", ana.ID, "CI", 0), "rat_6", 2) == nil)
	testTokensAndLogin(t, s, token)
}

// O token acompanha a conta do dono: quando ele entrou e se a senha foi trocada.
func testTokensAndLogin(t *testing.T, s cp.Store, token func(id, owner, name string, age time.Duration) cp.APIToken) {
	at := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	gil := cp.User{Subject: "kc|k3", Email: "gil@x.com", Name: "Gil", Role: cp.RoleDev}
	first, _ := s.UpsertUser(ctx, gil)
	gil.LastLoginAt = at
	in, _ := s.UpsertUser(ctx, gil)
	gil.LastLoginAt = time.Time{}
	kept, _ := s.UpsertUser(ctx, gil)
	read, _ := s.GetUser(ctx, first.ID)
	if !first.LastLoginAt.IsZero() || !in.LastLoginAt.Equal(at) || !kept.LastLoginAt.Equal(at) || !read.LastLoginAt.Equal(at) {
		t.Errorf("último login: %v %v %v %v", first.LastLoginAt, in.LastLoginAt, kept.LastLoginAt, read.LastLoginAt)
	}
	lia, err := s.CreateLocalUser(ctx, cp.User{Subject: "local|lia@x.com", Email: "lia@x.com", Name: "Lia", Role: cp.RoleDev}, "h")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CreateAPIToken(ctx, token("tok-l0", lia.ID, "CI", 0), "rat_l0", 9); !errors.Is(err, cp.ErrForbidden) {
		t.Errorf("token de quem ainda tem a senha provisória: %v", err)
	}
	password := func(mustChange, drop bool, want int) {
		t.Helper()
		if n, err := s.SetPassword(ctx, lia.ID, "h", mustChange, drop); err != nil || n != (cp.DroppedAccess{Tokens: want}) {
			t.Errorf("senha: %+v apagados, esperado %d: %v", n, want, err)
		}
	}
	password(false, false, 0)
	for _, id := range []string{"tok-l1", "tok-l2"} {
		if err := s.CreateAPIToken(ctx, token(id, lia.ID, id, 0), "rat_"+id, 9); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.CreateAPIToken(ctx, token("tok-g", first.ID, "CI", 0), "rat_g", 9); err != nil {
		t.Fatal(err)
	}
	local, err1 := s.GetAPIToken(ctx, "tok-l1")
	external, err2 := s.GetAPIToken(ctx, "tok-g")
	if err := errors.Join(err1, err2); err != nil || !local.OwnerLocal || !local.OwnerLogin.IsZero() || external.OwnerLocal || !external.OwnerLogin.Equal(at) {
		t.Errorf("como o dono entrou: %+v %+v %v", local, external, err)
	}
	password(false, false, 0)
	password(true, true, 2)
	left, _ := s.ListAPITokens(ctx, lia.ID)
	others, _ := s.ListAPITokens(ctx, first.ID)
	if len(left) != 0 || len(others) != 1 {
		t.Errorf("depois da redefinição: %+v %+v", left, others)
	}
	if err := s.SetUserAccess(ctx, first.ID, cp.RoleDev, true); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateAPIToken(ctx, token("tok-g2", first.ID, "Outro", 0), "rat_g2", 9); !errors.Is(err, cp.ErrForbidden) {
		t.Errorf("token de quem foi bloqueado: %v", err)
	}
}

// Falhas dos tokens de API.

func (f *Faulty) APITokenPolicy(ctx context.Context) (cp.APITokenPolicy, error) {
	return query(f, "APITokenPolicy", func() (cp.APITokenPolicy, error) { return f.Store.APITokenPolicy(ctx) })
}

func (f *Faulty) SetAPITokenPolicy(ctx context.Context, p cp.APITokenPolicy) error {
	return run(f, "SetAPITokenPolicy", func() error { return f.Store.SetAPITokenPolicy(ctx, p) })
}

func (f *Faulty) CreateAPIToken(ctx context.Context, t cp.APIToken, secret string, limit int) error {
	return run(f, "CreateAPIToken", func() error { return f.Store.CreateAPIToken(ctx, t, secret, limit) })
}

func (f *Faulty) FindAPIToken(ctx context.Context, secret string) (cp.APIToken, error) {
	return query(f, "FindAPIToken", func() (cp.APIToken, error) { return f.Store.FindAPIToken(ctx, secret) })
}

func (f *Faulty) ListAPITokens(ctx context.Context, ownerID string) ([]cp.APIToken, error) {
	return query(f, "ListAPITokens", func() ([]cp.APIToken, error) { return f.Store.ListAPITokens(ctx, ownerID) })
}

func (f *Faulty) SetAPITokenUsed(ctx context.Context, id string, at time.Time) error {
	return run(f, "SetAPITokenUsed", func() error { return f.Store.SetAPITokenUsed(ctx, id, at) })
}

func (f *Faulty) DeleteAPIToken(ctx context.Context, id string) error {
	return run(f, "DeleteAPIToken", func() error { return f.Store.DeleteAPIToken(ctx, id) })
}

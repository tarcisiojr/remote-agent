package scm

import (
	"context"
	"errors"
	"maps"
	"slices"
	"testing"
)

type fakeResolver struct{ why error }

func (f fakeResolver) Resolve(_ context.Context, ref, project string, _ RepoAccess) (string, error) {
	return "token de " + project + " por " + ref, f.why
}
func (f fakeResolver) Refused(context.Context, string, string, RepoAccess) error { return f.why }
func (f fakeResolver) Report(context.Context, string, []string) (TokenReport, error) {
	return TokenReport{Kind: "App"}, f.why
}

func TestReferencias(t *testing.T) {
	ctx, refs, ref := context.Background(), NewReferences(), NewRef("x")
	lab := Provider{ID: GitLab}
	if got, err := lab.ResolveGit(ctx, "glpat", "acme/api", true); err != nil || got != "glpat" || lab.GitRefused(ctx, "glpat", "acme/api", true) != nil {
		t.Errorf("sem instalações, o token passa como veio: %q %v", got, err)
	}
	hub := Provider{ID: GitHub, References: refs, GitAccess: func(bool) RepoAccess { return RepoAccess{} }}
	if _, err := hub.ResolveGit(ctx, ref, "acme/api", false); err == nil {
		t.Error("sem ninguém que a resolva, a referência não vale")
	}
	if _, err := refs.Report(ctx, ref, nil); err == nil {
		t.Error("relatório sem ninguém que a resolva")
	}
	refs.Use(fakeResolver{})
	if got, err := hub.ResolveGit(ctx, ref, "acme/api", false); err != nil || got != "token de acme/api por "+ref {
		t.Errorf("%q %v", got, err)
	}
	if got, err := hub.ResolveGit(ctx, "ghp_x", "acme/api", false); err != nil || got != "ghp_x" {
		t.Errorf("um token comum passa como veio: %q %v", got, err)
	}
	gone := errors.New("suspensa")
	refs.Use(fakeResolver{gone})
	if err := hub.GitRefused(ctx, ref, "acme/api", false); !errors.Is(err, gone) {
		t.Errorf("o motivo: %v", err)
	}
	if err := hub.GitRefused(ctx, "ghp_x", "acme/api", false); err != nil {
		t.Errorf("um token comum não tem instalação: %v", err)
	}
}

func TestPermissoesQueSePedem(t *testing.T) {
	access := RepoAccess{Need: Permissions{"contents": "write", "issues": "read"}, Want: Permissions{"workflows": "write"}}
	for name, c := range map[string]struct {
		has, ask Permissions
		missing  []string
	}{
		"todas":        {Permissions{"contents": "admin", "issues": "write", "workflows": "write", "checks": "write"}, Permissions{"contents": "write", "issues": "read", "workflows": "write"}, nil},
		"sem a opção":  {Permissions{"contents": "write", "issues": "read"}, Permissions{"contents": "write", "issues": "read"}, nil},
		"falta nível":  {Permissions{"contents": "read", "issues": "read"}, Permissions{"issues": "read"}, []string{"contents"}},
		"falta tudo":   {nil, Permissions{}, []string{"contents", "issues"}},
		"nível errado": {Permissions{"contents": "write", "issues": "x"}, Permissions{"contents": "write"}, []string{"issues"}},
	} {
		ask, missing := access.Grantable(c.has)
		slices.Sort(missing)
		if !maps.Equal(ask, c.ask) || !slices.Equal(missing, c.missing) {
			t.Errorf("%s: %v %v", name, ask, missing)
		}
	}
}

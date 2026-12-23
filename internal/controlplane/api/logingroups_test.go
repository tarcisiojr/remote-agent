package api

import (
	"context"
	"net/http"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/auth/authtest"
	"remote-agents/internal/controlplane/storetest"
)

// TestGruposDoProvedorNoLogin entra por dois provedores que têm um grupo de mesmo nome: só
// vale o do provedor em que a ligação foi feita.
func TestGruposDoProvedorNoLogin(t *testing.T) {
	h := newHarness(t)
	idp := authtest.New(t, "https://idp.example.com")
	h.logins.Discovery = idp.URL
	admin := h.login(t, ops)
	v1 := h.ts.URL + "/api/v1"
	provider := func(name string) string {
		return decode[struct{ ID string }](t, want(t, admin, "POST", v1+"/access/providers",
			`{"name":"`+name+`","kind":"oidc","issuerUrl":"https://idp.example.com","clientId":"remote-agents","enabled":true,"clientSecret":"s"}`, 201)).ID
	}
	first, second := provider("Um"), provider("Outro")
	web := decode[struct{ ID string }](t, want(t, admin, "POST", v1+"/teams", `{"name":"Web"}`, 201)).ID
	rules := `{"claim":"groups","links":[{"group":"web","teamId":"` + web + `","role":"member"}]`
	want(t, admin, "PUT", v1+"/access/groups/"+first, rules+`}`, 200)
	want(t, admin, "PUT", v1+"/access/groups/"+second, `{"claim":"groups","links":[]}`, 200)
	want(t, admin, "PUT", v1+"/access/groups/"+first, `{`, 400)
	want(t, admin, "GET", v1+"/access/groups/nada", "", 404)

	members := func() []cp.Member {
		return decode[struct{ Results []cp.Member }](t, want(t, admin, "GET", v1+"/teams/"+web+"/members", "", 200)).Results
	}
	enter := func(provider string, groups any) *http.Client {
		t.Helper()
		delete(idp.Claims, "groups")
		if groups != nil {
			idp.Claims["groups"] = groups
		}
		b, to := enterWith(t, h, idp, provider)
		if to != "/" {
			t.Fatalf("login: %s", to)
		}
		return b
	}
	enter(second, []string{"web"})
	if got := members(); len(got) != 0 {
		t.Fatalf("o grupo de outro provedor deu o time: %+v", got)
	}
	b := enter(first, []string{"web"})
	got := members()
	if len(got) != 1 || !got[0].Fixed || !strings.Contains(want(t, b, "GET", v1+"/me", "", 200), web) {
		t.Fatalf("%+v", got)
	}
	if out := want(t, admin, "DELETE", v1+"/teams/"+web+"/members/"+got[0].UserID, "", 409); !strings.Contains(out, "grupo do provedor") {
		t.Error(out)
	}
	enter(first, nil)
	if got := members(); len(got) != 1 || got[0].Fixed {
		t.Fatalf("o campo que falta não tira ninguém: %+v", got)
	}
	if out := want(t, admin, "GET", v1+"/access/groups/"+first, "", 200); !strings.Contains(out, "o token não trouxe o campo") {
		t.Error(out)
	}
	enter(first, []string{})
	if got := members(); len(got) != 0 {
		t.Fatalf("saiu do grupo: %+v", got)
	}

	// O papel de administrador só com a opção à parte, e a saída do grupo o tira.
	role := func() cp.Role {
		me, _ := h.store.GetUser(context.Background(), got[0].UserID)
		return me.Role
	}
	enter(first, []string{"chefia"})
	if role() != cp.RoleDev {
		t.Fatal("administrador sem a opção")
	}
	want(t, admin, "PUT", v1+"/access/groups/"+first, rules+`,"adminGroup":"chefia"}`, 200)
	for _, c := range []struct {
		groups any
		want   cp.Role
	}{{[]string{"chefia"}, cp.RoleAdmin}, {nil, cp.RoleAdmin}, {[]string{"web"}, cp.RoleDev}} {
		if enter(first, c.groups); role() != c.want {
			t.Errorf("com %v: %s", c.groups, role())
		}
	}
}

// TestSemOsGruposNinguemEntra confere que a falha ao tirar alguém de um time não o deixa
// entrar ainda com ele.
func TestSemOsGruposNinguemEntra(t *testing.T) {
	h := newFaultyHarness(t)
	ctx := context.Background()
	h.login(t, ana)
	person, err := h.store.UpsertUser(ctx, cp.User{Subject: ana.Subject, Email: ana.Email, Name: ana.Name, Role: ana.Role})
	if err != nil {
		t.Fatal(err)
	}
	for _, err := range []error{
		h.store.CreateTeam(ctx, cp.Team{ID: "web", Name: "Web"}),
		h.store.PutLoginGroups(ctx, cp.LoginGroups{Provider: cp.SSOProvider, Claim: "groups"}),
		h.store.PutGroupMember(ctx, "web", person.ID, cp.SSOProvider, cp.TeamMember),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	id := ana
	id.Claims = map[string]any{"groups": []any{}}
	for _, method := range []string{"LoginGroups", "RemoveMember"} {
		h.db.Fail(method)
		h.authn.Identity = id
		b := newBrowser()
		if status, body := do(t, b, "GET", h.ts.URL+"/api/auth/login", "", nil); status != 500 || strings.Contains(body, storetest.ErrInjected.Error()) {
			t.Errorf("%s: %d %s", method, status, body)
		}
		h.db.Fail()
		want(t, b, "GET", h.ts.URL+"/api/v1/me", "", 401)
	}
	h.login(t, id)
	if list, _ := h.store.ListMembers(ctx, "web"); len(list) != 0 {
		t.Errorf("continua no time: %+v", list)
	}
}

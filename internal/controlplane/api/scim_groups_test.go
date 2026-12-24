package api

import (
	"net/http"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/scim"
)

func scimMembers(ids ...string) string {
	return `[{"value":"` + strings.Join(ids, `"},{"value":"`) + `"}]`
}

func scimPatch(op, members string) string {
	return `{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[{"op":"` + op + `","path":"members","value":` + members + `}]}`
}

// O provedor muda o grupo, e a pessoa ganha e perde o time com a sessão aberta.
func TestSCIMMudaOTimeNaHora(t *testing.T) {
	h := newSCIM(t)
	h.idp.Claims["email_verified"] = true
	h.idp.Claims["groups"] = []string{"Web"}
	browser, _ := enterWith(t, h.harness, h.idp, h.id)
	sub := h.idp.Claims["sub"].(string)
	team := decode[cp.Team](t, want(t, h.admin, "POST", h.ts.URL+"/api/v1/teams", `{"name":"Web"}`, 201)).ID
	mine := func() string {
		t.Helper()
		return want(t, browser, "GET", h.ts.URL+"/api/v1/teams", "", 200)
	}
	u := decode[scim.User](t, h.call(t, "POST", "/Users", `{"externalId":"`+sub+`","userName":"ana@example.com"}`, 201))
	g := decode[scim.Group](t, h.call(t, "POST", "/Groups", `{"displayName":"Web","members":`+scimMembers(u.ID, "scu-nada")+`}`, 201))

	rulesURL := h.ts.URL + "/api/v1/access/groups/" + h.id
	rules := decode[cp.LoginGroups](t, want(t, h.admin, "GET", rulesURL, "", 200))
	if !rules.SCIM || rules.Source != cp.GroupsFromLogin || len(rules.Received) != 1 || rules.Received[0].Pending[cp.MemberUnknown] != 1 {
		t.Fatalf("%+v", rules)
	}
	want(t, h.admin, "PUT", rulesURL, `{"source":"scim","claim":"","links":[{"group":"Web","groupId":"`+g.ID+`","teamId":"`+team+`","role":"member"}]}`, 200)
	if !strings.Contains(mine(), team) {
		t.Fatal("ligar o grupo não deu o time")
	}
	if out := want(t, h.admin, "GET", h.ts.URL+"/api/v1/teams/"+team+"/members", "", 200); !strings.Contains(out, `"via":["Web"]`) {
		t.Errorf("a tela não sabe de que grupo veio: %s", out)
	}

	// O login não devolve pelo token o que o provedor tirou.
	h.call(t, "PATCH", "/Groups/"+g.ID, scimPatch("remove", scimMembers(u.ID)), 204)
	if strings.Contains(mine(), team) {
		t.Error("saiu do grupo e continua no time")
	}
	enterWith(t, h.harness, h.idp, h.id)
	if strings.Contains(mine(), team) {
		t.Error("o token devolveu o time que o SCIM tirou")
	}
	h.call(t, "PATCH", "/Groups/"+g.ID, scimPatch("add", scimMembers(u.ID)), 204)
	if !strings.Contains(mine(), team) {
		t.Error("voltou ao grupo e não ao time")
	}
	h.call(t, "DELETE", "/Groups/"+g.ID, "", 204)
	if strings.Contains(mine(), team) {
		t.Error("o grupo apagado ainda dá o time")
	}
}

func TestSCIMGruposNaBorda(t *testing.T) {
	h := newSCIM(t)
	// Um grupo cheio passa do limite de uma pessoa, e cabe no dele.
	big := `{"displayName":"Grande","members":` + scimMembers("scu-1") + strings.Repeat(" ", maxSCIMBody) + `}`
	req, _ := http.NewRequest("POST", h.ts.URL+scimPath+"/Groups", strings.NewReader(big))
	req.Header.Set("Authorization", "Bearer "+h.secret)
	req.Header.Set("Content-Type", scim.MediaType)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	at := resp.Header.Get("Location")
	if resp.StatusCode != 201 || !strings.Contains(at, "/Groups/scg-") {
		t.Fatalf("%d %q", resp.StatusCode, at)
	}
	h.call(t, "POST", "/Groups", strings.Repeat("x", maxSCIMGroup+1), 413)
	id := at[strings.LastIndex(at, "/"):]
	if out := h.call(t, "GET", "/Groups?count=1", "", 200); strings.Contains(out, "scu-1") || !strings.Contains(out, "Grande") {
		t.Errorf("a lista não traz os membros: %s", out)
	}
	if out := h.call(t, "GET", "/Groups"+id, "", 200); !strings.Contains(out, "scu-1") {
		t.Error(out)
	}
	if out := h.call(t, "GET", "/Groups"+id+"?excludedAttributes=members", "", 200); strings.Contains(out, "scu-1") {
		t.Error(out)
	}
	h.call(t, "PUT", "/Groups"+id, `{"displayName":"Grande","members":[]}`, 200)
	for _, path := range []string{"/Groups", "/Groups" + id} {
		if status, _ := do(t, h.admin, "GET", h.ts.URL+scimPath+path, "", nil); status != 401 {
			t.Errorf("%s com o cookie de quem administra: %d", path, status)
		}
	}
	h.call(t, "GET", "/Groups/%00", "", 404)
}

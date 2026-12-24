package scim_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/scim"
)

func TestBuscas(t *testing.T) {
	c := setup(t)
	caller := c.on("", 10)
	for i := range 3 {
		c.create(caller, fmt.Sprintf("p%d", i))
	}
	for _, q := range []struct {
		q                 scim.Query
		total, page, from int
	}{
		{scim.Query{}, 3, 3, 1},
		{scim.Query{StartIndex: "2", Count: "1"}, 3, 1, 2},
		{scim.Query{StartIndex: "-4", Count: "-1"}, 3, 0, 1},
		{scim.Query{StartIndex: "9"}, 3, 0, 9},
		{scim.Query{Count: "0"}, 3, 0, 1},
		{scim.Query{Filter: `userName eq "P1@example.com"`}, 1, 1, 1},
		{scim.Query{Filter: ` urn:ietf:params:scim:schemas:core:2.0:User:externalID  EQ "p2" `}, 1, 1, 1},
		{scim.Query{Filter: `externalId eq "p\u0032"`}, 1, 1, 1},
		{scim.Query{Filter: `userName eq "x' OR 1=1 --"`}, 0, 0, 1},
		{scim.Query{Filter: `id eq "nada"`}, 0, 0, 1},
	} {
		got, err := c.s.Find(ctx, caller, q.q, base)
		if err != nil || got.TotalResults != q.total || got.ItemsPerPage != q.page || got.StartIndex != q.from {
			t.Errorf("%+v: %+v %v", q.q, got, err)
		}
	}
	for _, f := range []string{`userName co "a"`, `userName eq "a" or id eq "b"`, `active eq true`, `emails.value eq "a"`, `account eq "x"`, `userName eq "a`, `userName eq "\q"`, `userName eq "\u0000"`, `userName eq "` + strings.Repeat("a", 1000) + `"`} {
		_, err := c.s.Find(ctx, caller, scim.Query{Filter: f}, base)
		scimErr(t, err, 400, "invalidFilter")
	}
	for _, q := range []scim.Query{{StartIndex: "x"}, {Count: "x"}} {
		_, err := c.s.Find(ctx, caller, q, base)
		scimErr(t, err, 400, "invalidValue")
	}
	if v, _ := c.s.Show(ctx, c.Admin, c.provider); !strings.Contains(v.Problem, "filtro") || len(c.notices.sent) != 0 {
		t.Errorf("a recusa aparece na tela, sem aviso: %q %v", v.Problem, c.notices.sent)
	}
}

func TestPessoasRecusadas(t *testing.T) {
	c := setup(t)
	caller := c.on("", 10)
	c.create(caller, "ana")
	long := strings.Repeat("a", 257)
	for raw, want := range map[string]struct {
		status int
		kind   string
	}{
		`{`:                                  {400, "invalidSyntax"},
		`{"userName":7}`:                     {400, "invalidSyntax"},
		`{"active":"talvez"}`:                {400, "invalidSyntax"},
		`{"externalId":"x"}`:                 {400, "invalidValue"},
		`{"userName":"x"}`:                   {400, "invalidValue"},
		`{"userName":"x","externalId":" x"}`: {400, "invalidValue"},
		`{"userName":"x\u0000","externalId":"x"}`:                           {400, "invalidValue"},
		`{"userName":"x","externalId":"` + long + `"}`:                      {400, "invalidValue"},
		`{"userName":"x","externalId":"x","displayName":"` + long + `"}`:    {400, "invalidValue"},
		`{"userName":"x","externalId":"x","name":{"givenName":"a\u202eb"}}`: {400, "invalidValue"},
		string(body("ana")): {409, "uniqueness"},
	} {
		_, err := c.s.Create(ctx, caller, []byte(raw), base)
		scimErr(t, err, want.status, want.kind)
	}
	_, err := c.s.Replace(ctx, caller, "nada", body("x"), base)
	scimErr(t, err, 404, "")
	_, err = c.s.Replace(ctx, caller, "nada", []byte(`[]`), base)
	scimErr(t, err, 400, "invalidSyntax")
}

func TestPatch(t *testing.T) {
	c := setup(t)
	caller := c.on("", 10)
	u := c.create(caller, "ana", `"displayName":"Ana","name":{"givenName":"Ana","familyName":"Lima"},"emails":[{"value":"a@example.com"}]`)
	show := func(u scim.User) string {
		out := fmt.Sprintf("%s|%s|%s|%v", u.UserName, u.ExternalID, u.DisplayName, u.Active)
		if u.Name != nil {
			out += fmt.Sprintf("|%s %s %s", u.Name.Formatted, u.Name.GivenName, u.Name.FamilyName)
		}
		for _, e := range u.Emails {
			out += "|" + e.Value
		}
		return out
	}
	for _, p := range []struct{ ops, want string }{
		{`{"op":"replace","value":{"displayName":"Ana L","name.familyName":"L","urn:ietf:params:scim:schemas:extension:enterprise:2.0:User:department":"TI","id":"x","schemas":[],"emails":[{"value":"b@example.com"}]}}`, "ana@example.com|ana|Ana L|true| Ana L|b@example.com"},
		{`{"op":"Add","path":"emails[type eq \"work\"].value","value":"c@example.com"},{"op":"replace","path":"emails[primary eq true].type","value":"work"},{"op":"replace","path":"emails[type eq \"home\"].value","value":"casa@example.com"}`, "ana@example.com|ana|Ana L|true| Ana L|c@example.com"},
		{`{"op":"replace","path":"emails[primary eq true]","value":{"value":"d@example.com"}}`, "ana@example.com|ana|Ana L|true| Ana L|d@example.com"},
		{`{"op":"replace","path":"emails","value":"e@example.com"},{"op":"replace","path":"name","value":{"formatted":"Ana Lima"}}`, "ana@example.com|ana|Ana L|true|Ana Lima Ana L|e@example.com"},
		{`{"op":"replace","path":"urn:ietf:params:scim:schemas:core:2.0:User:userName","value":"ana2@example.com"},{"op":"replace","path":"externalId","value":"ana2"}`, "ana2@example.com|ana2|Ana L|true|Ana Lima Ana L|e@example.com"},
		{`{"op":"replace","value":{"urn:ietf:params:scim:schemas:core:2.0:User":{"displayName":"Ana N"},"urn:acme:params:scim:schemas:extension:rh:1.0:User":{"centro":"7"},"urn:acme:rh:cargo":"x"}}`, "ana2@example.com|ana2|Ana N|true|Ana Lima Ana L|e@example.com"},
		{`{"op":"add","path":"urn:ietf:params:scim:schemas:core:2.0:User","value":{"displayName":"Ana P"}},{"op":"remove","path":"urn:acme:rh"},{"op":"add","path":"urn:acme:rh:cargo","value":"x"}`, "ana2@example.com|ana2|Ana P|true|Ana Lima Ana L|e@example.com"},
		{`{"op":"remove","path":"name"},{"op":"remove","path":"emails"},{"op":"remove","path":"displayName"},{"op":"add","path":"active","value":"FALSE"}`, "ana2@example.com|ana2||false"},
		{`{"op":"replace","path":"name.formatted","value":"F"},{"op":"replace","path":"name.givenName","value":"G"},{"op":"replace","path":"displayName","value":null},{"op":"add","path":"title","value":"x"},{"op":"add","path":"addresses[type eq \"work\"].locality","value":"x"},{"op":"add","path":"phoneNumbers[type eq \"work\"].value","value":"1"},{"op":"add","path":"name.middleName","value":"x"},{"op":"add","path":"roles","value":[{"value":"admin"}]}`, "ana2@example.com|ana2||false|F G "},
	} {
		got, err := c.s.Patch(ctx, caller, u.ID, patchOf(p.ops), base)
		if err != nil || show(got) != p.want {
			t.Errorf("%s\nveio %s\nquer %s (%v)", p.ops, show(got), p.want, err)
		}
	}
	for ops, kind := range map[string]string{
		`{"op":"move","path":"active"}`: "invalidSyntax", `{"op":"remove"}`: "noTarget", `{"op":"replace","value":7}`: "invalidValue", `{"op":"replace","value":null}`: "invalidValue",
		`{"op":"remove","path":"active"}`: "invalidValue", `{"op":"replace","path":"active","value":"talvez"}`: "invalidValue", `{"op":"replace","value":{"active":7}}`: "invalidValue",
		`{"op":"replace","path":"userName","value":7}`: "invalidValue", `{"op":"replace","path":"externalId","value":7}`: "invalidValue", `{"op":"remove","path":"userName"}`: "invalidValue",
		`{"op":"replace","path":"name","value":7}`: "invalidValue", `{"op":"replace","path":"emails","value":7}`: "invalidValue",
		`{"op":"replace","path":"id","value":"x"}`: "mutability", `{"op":"add","path":"groups","value":[]}`: "mutability", `{"op":"add","path":"inventado","value":"x"}`: "invalidPath",
		// Um erro no fim não deixa valer o começo.
		`{"op":"replace","path":"displayName","value":"meio"},{"op":"replace","path":"inventado","value":1}`:                        "invalidPath",
		`{"op":"remove","path":"urn:ietf:params:scim:schemas:core:2.0:User"}`:                                                       "noTarget",
		`{"op":"replace","value":{"urn:ietf:params:scim:schemas:core:2.0:User":{"urn:ietf:params:scim:schemas:core:2.0:User":{}}}}`: "invalidPath",
		``: "invalidValue", strings.TrimSuffix(strings.Repeat(turnOff+",", 101), ","): "invalidValue",
	} {
		_, err := c.s.Patch(ctx, caller, u.ID, patchOf(ops), base)
		scimErr(t, err, 400, kind)
	}
	_, err := c.s.Patch(ctx, caller, u.ID, []byte(`{"Operations":[]}`), base)
	scimErr(t, err, 400, "invalidSyntax")
	if got, _ := c.s.Get(ctx, caller, u.ID, base); got.DisplayName != "" {
		t.Errorf("ficou pela metade: %+v", got)
	}

	// Ligada a uma conta, ela não vira outra pessoa.
	c.person("bia", cp.RoleDev)
	b := c.create(caller, "bia")
	_, err = c.s.Patch(ctx, caller, b.ID, patchOf(`{"op":"replace","path":"externalId","value":"ana"}`), base)
	scimErr(t, err, 400, "mutability")
}

func TestDescricaoDoServico(t *testing.T) {
	all, err := json.Marshal([]any{scim.Config(base), scim.ResourceTypes(base), scim.Schemas(base), scim.AsError(cp.ErrNotFound)})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"patch":{"supported":true}`, `"changePassword":{"supported":false}`, `"maxResults":100`, `"endpoint":"/Users"`, `"location":"` + base + `/ResourceTypes/User"`, `"name":"externalId"`, `"status":"404"`, `"endpoint":"/Groups"`, `"id":"urn:ietf:params:scim:schemas:core:2.0:Group"`, `"name":"members"`, `"totalResults":2`} {
		if !strings.Contains(string(all), want) {
			t.Errorf("falta %s em %s", want, all)
		}
	}
}

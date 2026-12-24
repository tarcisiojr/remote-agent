package scim_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/access"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/scim"
	"remote-agents/internal/controlplane/storetest"
)

const base = "https://agents.example.com/api/scim/v2"

var ctx = context.Background()

type notices struct {
	cp.Auditor
	sent []string
}

func (n *notices) NotifyAdmins(_ context.Context, text string) { n.sent = append(n.sent, text) }

// scene é a plataforma com um provedor de login que fala SCIM.
type scene struct {
	*testing.T
	cptest.AutoEnv
	db       *storetest.Faulty
	logins   *access.Service
	s        *scim.Service
	notices  *notices
	provider string
	cut      []string
	ended    int
}

func setup(t *testing.T) *scene {
	t.Helper()
	a, db := cptest.SetupFaulty(t, nil)
	c := &scene{T: t, AutoEnv: a, db: db, logins: access.New(a.Svc, db, nil), notices: &notices{Auditor: a.Svc}}
	p := cp.LoginProvider{ID: "idp-acme", Name: "Acme <b>", Kind: cp.LoginOIDC, IssuerURL: "https://login.example.com", ClientID: "c", Allowed: []string{}, Enabled: true}
	c.must(db.PutLoginProvider(ctx, p))
	c.provider = p.ID
	c.s = scim.New(db, c.notices, cptest.QuietLog())
	c.s.CutOff = func(_ context.Context, id string) { c.cut = append(c.cut, id) }
	c.s.LoginsEnded = func(context.Context) { c.ended++ }
	return c
}

func (c *scene) must(err error) {
	c.Helper()
	if err != nil {
		c.Fatal(err)
	}
}

func (c *scene) on(claim string, brake int) scim.Caller {
	c.Helper()
	_, err := c.s.Configure(ctx, c.Admin, c.provider, scim.Settings{Enabled: true, Claim: claim, MaxBlocks: &brake})
	c.must(err)
	_, secret, err := c.s.NewToken(ctx, c.Admin, c.provider, 0)
	c.must(err)
	caller, err := c.s.Caller(ctx, secret)
	c.must(err)
	return caller
}

func (c *scene) person(sub string, role cp.Role) cp.User {
	c.Helper()
	u, err := c.Store.UpsertUser(ctx, cp.User{Subject: c.provider + "|" + sub, Email: sub + "@example.com", Name: sub, Role: role})
	c.must(err)
	return u
}

func (c *scene) account(id string) cp.User {
	c.Helper()
	u, err := c.Store.GetUser(ctx, id)
	c.must(err)
	return u
}

func body(external string, more ...string) []byte {
	return []byte(fmt.Sprintf(`{"schemas":["urn:ietf:params:scim:schemas:core:2.0:User"],"externalId":%q,"userName":"%s@example.com"%s}`, external, external, strings.Join(append([]string{""}, more...), ",")))
}

func (c *scene) create(caller scim.Caller, external string, more ...string) scim.User {
	c.Helper()
	u, err := c.s.Create(ctx, caller, body(external, more...), base)
	c.must(err)
	return u
}

func patchOf(ops string) []byte {
	return []byte(`{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[` + ops + `]}`)
}

const turnOff = `{"op":"Replace","path":"active","value":"False"}`
const turnOn = `{"op":"replace","value":{"active":true}}`

func (c *scene) audited() []string {
	c.Helper()
	list, err := c.Store.PageAudit(ctx, cp.PageQuery{Limit: 200})
	c.must(err)
	out := []string{}
	for _, e := range slices.Backward(list) {
		if strings.HasPrefix(e.Action, "directory.") {
			out = append(out, e.Action+" "+e.Actor+": "+e.Detail)
		}
	}
	return out
}

func scimErr(t *testing.T, err error, status int, kind string) {
	t.Helper()
	if e := scim.AsError(err); e == nil || e.Status != status || e.Type != kind {
		t.Errorf("quer %d %s: %v", status, kind, err)
	}
}

func TestConfiguracao(t *testing.T) {
	c := setup(t)
	v, err := c.s.Show(ctx, c.Admin, c.provider)
	if err != nil || v.Enabled || v.Claim != "sub" || v.MaxBlocks != cp.DefaultMaxBlocks || len(v.Tokens) != 0 {
		t.Fatalf("de fábrica: %+v %v", v, err)
	}
	n := func(i int) *int { return &i }
	for name, set := range map[string]scim.Settings{
		"campo que muda de mãos": {Claim: "Email"}, "campo com quebra": {Claim: "a\nb"}, "campo enorme": {Claim: strings.Repeat("x", 201)},
		"freio negativo": {MaxBlocks: n(-1)}, "freio enorme": {MaxBlocks: n(10001)},
	} {
		if _, err := c.s.Configure(ctx, c.Admin, c.provider, set); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := c.s.Configure(ctx, c.Admin, "idp-nada", scim.Settings{}); !errors.Is(err, cp.ErrNotFound) {
		t.Error(err)
	}
	if _, err := c.s.Show(ctx, c.Admin, "idp-nada"); !errors.Is(err, cp.ErrNotFound) {
		t.Error(err)
	}
	for name, err := range map[string]error{
		"ver":     func() error { _, err := c.s.Show(ctx, c.Ana, c.provider); return err }(),
		"mudar":   func() error { _, err := c.s.Configure(ctx, c.Ana, c.provider, scim.Settings{}); return err }(),
		"criar":   func() error { _, _, err := c.s.NewToken(ctx, c.Ana, c.provider, 0); return err }(),
		"revogar": c.s.RevokeToken(ctx, c.Ana, c.provider, "x"),
	} {
		if !errors.Is(err, cp.ErrForbidden) {
			t.Errorf("%s sem administrar: %v", name, err)
		}
	}
	v, err = c.s.Configure(ctx, c.Admin, c.provider, scim.Settings{Enabled: true, Claim: " oid ", MaxBlocks: n(0)})
	if err != nil || !v.Enabled || v.Claim != "oid" || v.MaxBlocks != 0 {
		t.Fatalf("%+v %v", v, err)
	}
	_, err = c.s.Configure(ctx, c.Admin, c.provider, scim.Settings{Enabled: true, Claim: "oid"})
	c.must(err)
	p, err := c.logins.Provider(ctx, c.provider)
	c.must(err)
	p.IssuerURL = "https://outro.example.com"
	c.must(c.db.PutLoginProvider(ctx, p))
	v, err = c.s.Configure(ctx, c.Admin, c.provider, scim.Settings{Enabled: false})
	if err != nil || v.Stopped != "" || v.Claim != "sub" {
		t.Fatalf("%+v %v", v, err)
	}
	if got := strings.Join(c.audited(), "\n"); !strings.Contains(got, `ligou; campo de "sub" para "oid"; freio de 10 para 0 por hora`) || !strings.Contains(got, "sem mudanças") || !strings.Contains(got, "endereço novo do provedor") {
		t.Error(got)
	}
	// Sem o SSO na instalação, não há quem mande pessoas.
	c.Env.Store.SSOIssuer = ""
	if _, err := c.s.Configure(ctx, c.Admin, cp.SSOProvider, scim.Settings{Enabled: true}); !errors.Is(err, cp.ErrConflict) {
		t.Error(err)
	}
}

func TestTokens(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := setup(t)
		if _, _, err := c.s.NewToken(ctx, c.Admin, c.provider, 0); !errors.Is(err, cp.ErrConflict) {
			t.Errorf("desligado: %v", err)
		}
		_, err := c.s.Configure(ctx, c.Admin, c.provider, scim.Settings{Enabled: true})
		c.must(err)
		if _, _, err := c.s.NewToken(ctx, c.Admin, c.provider, 731); !errors.Is(err, cp.ErrInvalidInput) {
			t.Error(err)
		}
		if _, _, err := c.s.NewToken(ctx, c.Admin, "idp-nada", 1); !errors.Is(err, cp.ErrNotFound) {
			t.Error(err)
		}
		first, old, err := c.s.NewToken(ctx, c.Admin, c.provider, 0)
		c.must(err)
		if !strings.HasPrefix(old, "rsc_") || !strings.HasSuffix(old, first.Hint) || first.ExpiresAt != nil || !cp.LooksLikeSecret(old) {
			t.Fatalf("%+v", first)
		}
		second, current, err := c.s.NewToken(ctx, c.Admin, c.provider, 30)
		c.must(err)
		if _, _, err := c.s.NewToken(ctx, c.Admin, c.provider, 0); !errors.Is(err, cp.ErrConflict) {
			t.Errorf("o terceiro: %v", err)
		}
		valid := func(secret string) error { _, err := c.s.Caller(ctx, secret); return err }
		if valid(old) != nil || valid(current) != nil {
			t.Fatal("na troca, os dois valem")
		}
		for _, wrong := range []string{"", "rat_" + current[4:], "rsc_nada"} {
			scimErr(t, valid(wrong), 401, "")
		}
		v, err := c.s.Show(ctx, c.Admin, c.provider)
		if err != nil || len(v.Tokens) != 2 || v.Tokens[0].LastUsedAt == nil {
			t.Fatalf("%+v %v", v.Tokens, err)
		}
		time.Sleep(7 * 24 * time.Hour)
		scimErr(t, valid(old), 401, "")
		if v, _ := c.s.Show(ctx, c.Admin, c.provider); len(v.Tokens) != 1 {
			t.Errorf("o vencido aparece: %+v", v.Tokens)
		}
		// O último uso não gravado não recusa ninguém.
		c.db.Fail("SetDirectoryTokenUsed")
		c.must(valid(current))
		c.db.Fail("Directory")
		if err := valid(current); !errors.Is(err, storetest.ErrInjected) || scim.AsError(err) != nil {
			t.Error(err)
		}
		c.db.Fail("FindDirectoryToken")
		if err := valid(current); !errors.Is(err, storetest.ErrInjected) {
			t.Error(err)
		}
		c.db.Fail("ListLoginProviders")
		if err := valid(current); !errors.Is(err, storetest.ErrInjected) {
			t.Error(err)
		}
		c.db.Fail()
		time.Sleep(time.Minute)

		// O limite de pedidos é do provedor, e passa.
		refused := 0
		for range 300 {
			if err := valid(current); err != nil {
				scimErr(t, err, 429, "")
				refused++
			}
		}
		if refused != 200 {
			t.Errorf("recusados: %d", refused)
		}
		time.Sleep(time.Second)
		c.must(valid(current))

		_, err = c.s.Configure(ctx, c.Admin, c.provider, scim.Settings{})
		c.must(err)
		scimErr(t, valid(current), 403, "")
		_, err = c.s.Configure(ctx, c.Admin, c.provider, scim.Settings{Enabled: true})
		c.must(err)
		p, _ := c.logins.Provider(ctx, c.provider)
		p.IssuerURL = "https://outro.example.com"
		c.must(c.db.PutLoginProvider(ctx, p))
		scimErr(t, valid(current), 403, "")

		c.must(c.s.RevokeToken(ctx, c.Admin, c.provider, second.ID))
		if err := c.s.RevokeToken(ctx, c.Admin, c.provider, second.ID); !errors.Is(err, cp.ErrNotFound) {
			t.Error(err)
		}
		scimErr(t, valid(current), 401, "")
		if got := strings.Join(c.audited(), "\n"); strings.Contains(got, current) || strings.Contains(got, old) || !strings.Contains(got, "por 30 dias") || !strings.Contains(got, "sem prazo") {
			t.Error(got)
		}
	})
}

func TestCicloDeUmaPessoa(t *testing.T) {
	c := setup(t)
	caller := c.on("", 10)
	ana := c.person("ana", "")
	other, err := c.Store.UpsertUser(ctx, cp.User{Subject: "local|ana@example.com", Email: "ANA@example.com", Name: "Ana", Role: cp.RoleDev})
	c.must(err)
	u := c.create(caller, "ana", `"displayName":"Ana","name":{"givenName":"Ana","familyName":"Lima"},"emails":[{"value":"b@example.com"},{"value":"ana@example.com","primary":true}],"title":"Dev","password":"x","roles":[{"value":"admin"}]`)
	raw, _ := json.Marshal(u)
	if u.Meta.Location != base+"/Users/"+u.ID || !u.Active || u.Emails[0].Value != "ana@example.com" || strings.Contains(string(raw), ana.ID) || strings.Contains(string(raw), "password") || strings.Contains(string(raw), "admin") {
		t.Fatalf("%s", raw)
	}
	if c.account(ana.ID).Role != cp.RoleDev || len(c.cut) != 0 {
		t.Error("criar não muda o papel nem encerra nada")
	}
	off, err := c.s.Patch(ctx, caller, u.ID, patchOf(turnOff), base)
	if err != nil || off.Active || !c.account(ana.ID).Disabled || c.account(other.ID).Disabled {
		t.Fatalf("%+v %v", off, err)
	}
	if !slices.Equal(c.cut, []string{ana.ID}) || c.ended != 1 || len(c.notices.sent) != 1 || !strings.Contains(c.notices.sent[0], "Acme ‹b›") {
		t.Errorf("%v %d %v", c.cut, c.ended, c.notices.sent)
	}
	// O provedor repete: o que ficou pela metade se completa, e nada é registrado outra vez.
	audited := len(c.audited())
	_, err = c.s.Patch(ctx, caller, u.ID, patchOf(turnOff), base)
	if err != nil || len(c.cut) != 2 || len(c.audited()) != audited || len(c.notices.sent) != 1 {
		t.Errorf("%v %v %v", err, c.cut, c.audited())
	}
	if v, err := c.s.Show(ctx, c.Admin, c.provider); err != nil || v.Off != 1 || v.Pending[scim.OtherAccount] != 1 || v.Attention[0].UserID != other.ID {
		t.Errorf("%+v %v", v, err)
	}

	// Trocar sem dizer active não religa.
	put, err := c.s.Replace(ctx, caller, u.ID, []byte(`{"userName":"ana.lima@example.com"}`), base)
	if err != nil || put.Active || put.ExternalID != "ana" || put.DisplayName != "" || !c.account(ana.ID).Disabled {
		t.Fatalf("%+v %v", put, err)
	}
	if err := c.logins.SetAccess(ctx, c.Admin, ana.ID, cp.RoleDev, false); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("só o provedor libera: %v", err)
	}
	c.must(c.logins.SetAccess(ctx, c.Admin, ana.ID, cp.RoleAuditor, true))
	if got := c.account(ana.ID); got.BlockedByAdmin || got.Role != cp.RoleAuditor {
		t.Errorf("mudar o papel criou um bloqueio à mão: %+v", got)
	}
	_, err = c.s.Patch(ctx, caller, u.ID, patchOf(turnOn), base)
	if err != nil || c.account(ana.ID).Disabled {
		t.Fatalf("religar: %v", err)
	}
	c.must(c.logins.SetAccess(ctx, c.Admin, ana.ID, cp.RoleDev, true))
	c.must(c.s.Delete(ctx, caller, u.ID))
	if _, err := c.s.Get(ctx, caller, u.ID, base); !errors.Is(err, cp.ErrNotFound) {
		t.Error(err)
	}
	scimErr(t, c.s.Delete(ctx, caller, u.ID), 404, "")
	again := c.create(caller, "ana")
	if got := c.account(ana.ID); again.ID == u.ID || !got.Disabled || got.BlockedByProvider {
		t.Errorf("o bloqueio da administração continua: %+v", got)
	}
	if got := strings.Join(c.audited(), "\n"); !strings.Contains(got, "directory.user_off SCIM de Acme <b>: ana@example.com") || !strings.Contains(got, "que continua bloqueada pela administração") ||
		!strings.Contains(got, "directory.user_link") || !strings.Contains(got, "directory.user_delete") {
		t.Error(got)
	}

	// Desligado o SCIM, ninguém mais responde pela pessoa, e a administração libera.
	_, err = c.s.Patch(ctx, caller, again.ID, patchOf(turnOff), base)
	c.must(err)
	c.db.Fail("FindDirectoryUsers")
	if err := c.logins.SetAccess(ctx, c.Admin, ana.ID, cp.RoleDev, false); !errors.Is(err, storetest.ErrInjected) {
		t.Error(err)
	}
	c.db.Fail("Directory")
	if err := c.logins.SetAccess(ctx, c.Admin, ana.ID, cp.RoleDev, false); !errors.Is(err, storetest.ErrInjected) {
		t.Error(err)
	}
	c.db.Fail()
	_, err = c.s.Configure(ctx, c.Admin, c.provider, scim.Settings{})
	c.must(errors.Join(err, c.logins.SetAccess(ctx, c.Admin, ana.ID, cp.RoleDev, false)))
	if c.account(ana.ID).Disabled {
		t.Error("não foi liberada")
	}
}

func TestFreioEUltimoAdministrador(t *testing.T) {
	c := setup(t)
	caller := c.on("", 1)
	c.person("ana", cp.RoleDev)
	bia := c.person("bia", cp.RoleDev)
	a, b := c.create(caller, "ana"), c.create(caller, "bia")
	_, err := c.s.Patch(ctx, caller, a.ID, patchOf(turnOff), base)
	c.must(err)
	for range 2 {
		_, err = c.s.Patch(ctx, caller, b.ID, patchOf(turnOff), base)
		scimErr(t, err, 429, "")
		if scim.AsError(err).RetryAfter() != "600" {
			t.Error(scim.AsError(err).RetryAfter())
		}
	}
	v, err := c.s.Show(ctx, c.Admin, c.provider)
	if err != nil || c.account(bia.ID).Disabled || len(c.notices.sent) != 1 || !strings.Contains(v.Problem, "freio") {
		t.Fatalf("um aviso por hora: %v %q %v", c.notices.sent, v.Problem, err)
	}

	chief := c.person("chefe", cp.RoleAdmin)
	c.must(c.logins.SetAccess(ctx, c.Bia, c.Admin.ID, cp.RoleAdmin, true))
	u := c.create(caller, "chefe")
	err = c.s.Delete(ctx, caller, u.ID)
	scimErr(t, err, 409, "")
	if c.account(chief.ID).Disabled {
		t.Error("a plataforma ficou sem administrador")
	}
	// Se o provedor a desligou antes de ela entrar, também não.
	late := c.create(caller, "outra", `"active":false`)
	c.must(c.Store.SetUserAccess(ctx, bia.ID, cp.RoleDev, false))
	last := c.person("outra", cp.RoleAdmin)
	c.must(c.Store.SetUserAccess(ctx, chief.ID, cp.RoleDev, false))
	got, err := c.s.Met(ctx, last, nil)
	if err != nil || got.Disabled || late.Active {
		t.Errorf("%+v %v", got, err)
	}
}

func TestLoginDeQuemOProvedorMandou(t *testing.T) {
	c := setup(t)
	ana := c.person("ana", cp.RoleDev)
	if got, err := c.s.Met(ctx, ana, nil); err != nil || got.ID != ana.ID {
		t.Fatalf("sem SCIM: %+v %v", got, err)
	}
	caller := c.on("oid", 10)
	if got, err := c.s.Met(ctx, ana, map[string]any{"oid": 7}); err != nil || got.Disabled || len(c.cut) != 0 || len(c.notices.sent) != 1 {
		t.Fatalf("sem o campo: %+v %v %v %v", got, err, c.cut, c.notices.sent)
	}
	c.create(caller, "o-1", `"active":false`)
	got, err := c.s.Met(ctx, ana, map[string]any{"oid": "o-1"})
	if err != nil || !got.Disabled || !slices.Equal(c.cut, []string{ana.ID}) {
		t.Fatalf("desligada antes de entrar: %+v %v", got, err)
	}
	// O mesmo identificador em duas contas não liga nenhuma, e quem administra fica sabendo.
	bia, leo := c.person("bia", cp.RoleDev), c.person("leo", cp.RoleDev)
	for _, u := range []cp.User{bia, leo} {
		_, err := c.s.Met(ctx, u, map[string]any{"oid": "o-2"})
		c.must(err)
	}
	c.create(caller, "o-2")
	c.create(caller, "o-3")
	v, err := c.s.Show(ctx, c.Admin, c.provider)
	if err != nil || v.Pending[scim.Conflict] != 1 || v.Pending[scim.Waiting] != 1 || v.Pending[scim.Unmanaged] != 2 || v.Total != 3 || v.Off != 1 || !strings.Contains(v.Problem, "mais de uma conta") {
		t.Errorf("%+v %v", v, err)
	}
	c.create(caller, "o-9")
	for range 2 {
		_, err = c.s.Met(ctx, leo, map[string]any{"oid": "o-9"})
		c.must(err)
	}
	gone := c.person("gil", cp.RoleDev)
	_, err = c.s.Met(ctx, gone, map[string]any{"oid": "o-gil"})
	c.must(errors.Join(err, c.s.Delete(ctx, caller, c.create(caller, "o-gil").ID)))
	managed, err := c.s.Managed(ctx)
	if err != nil || !managed[gone.ID] || !managed[ana.ID] || !managed[leo.ID] || managed[bia.ID] || managed[""] {
		t.Errorf("%v %v", managed, err)
	}
	for _, method := range []string{"Directory", "MeetDirectory"} {
		c.db.Fail(method)
		if _, err := c.s.Met(ctx, ana, nil); !errors.Is(err, storetest.ErrInjected) {
			t.Errorf("%s: %v", method, err)
		}
	}
	last := c.create(caller, "o-10")
	c.must(c.s.Delete(ctx, caller, last.ID))
	c.db.Fail("ListLoginProviders") // só tira o nome da auditoria
	if _, err := c.s.Met(ctx, bia, map[string]any{"oid": "x"}); err != nil {
		t.Error(err)
	}
}

func TestRestauradaEsperaOProvedor(t *testing.T) {
	c := setup(t)
	caller := c.on("", 10)
	ana := c.person("ana", cp.RoleDev)
	u := c.create(caller, "ana")
	_, err := c.db.ChangeDirectoryUser(ctx, c.provider, u.ID, time.Now(), func(u *cp.DirectoryUser) error { u.Active, u.Restored = false, true; return nil })
	c.must(err)
	if v, _ := c.s.Show(ctx, c.Admin, c.provider); v.Pending[scim.Restored] != 1 || v.Off != 0 {
		t.Errorf("%+v", v)
	}
	_, err = c.s.Patch(ctx, caller, u.ID, patchOf(turnOn), base)
	if v, _ := c.s.Show(ctx, c.Admin, c.provider); err != nil || v.Pending[scim.Restored] != 0 || c.account(ana.ID).Disabled {
		t.Errorf("%+v %v", v, err)
	}
}

func TestFalhasDoBanco(t *testing.T) {
	c := setup(t)
	caller := c.on("", 10)
	c.person("ana", cp.RoleDev)
	u := c.create(caller, "ana")
	for _, f := range []struct {
		method string
		do     func() error
	}{
		{"Directory", func() error { _, err := c.s.Show(ctx, c.Admin, c.provider); return err }},
		{"ListDirectoryTokens", func() error { _, err := c.s.Show(ctx, c.Admin, c.provider); return err }},
		{"FindDirectoryUsers", func() error { _, err := c.s.Show(ctx, c.Admin, c.provider); return err }},
		{"ListUsers", func() error { _, err := c.s.Show(ctx, c.Admin, c.provider); return err }},
		{"ListLoginProviders", func() error { _, err := c.s.Show(ctx, c.Admin, c.provider); return err }},
		{"Directory", func() error { _, err := c.s.Configure(ctx, c.Admin, c.provider, scim.Settings{}); return err }},
		{"PutDirectory", func() error {
			_, err := c.s.Configure(ctx, c.Admin, c.provider, scim.Settings{Enabled: true})
			return err
		}},
		{"Directory", func() error { _, _, err := c.s.NewToken(ctx, c.Admin, c.provider, 0); return err }},
		{"CreateDirectoryToken", func() error { _, _, err := c.s.NewToken(ctx, c.Admin, c.provider, 0); return err }},
		{"ListLoginProviders", func() error { _, err := c.s.Managed(ctx); return err }},
		{"Directory", func() error { _, err := c.s.Managed(ctx); return err }},
		{"ManagedAccounts", func() error { _, err := c.s.Managed(ctx); return err }},
		{"FindDirectoryUsers", func() error { _, err := c.s.Find(ctx, caller, scim.Query{}, base); return err }},
		{"FindDirectoryUsers", func() error { _, err := c.s.Get(ctx, caller, u.ID, base); return err }},
		{"FindDirectoryUsers", func() error { _, err := c.s.Create(ctx, caller, body("x"), base); return err }},
		{"CreateDirectoryUser", func() error { _, err := c.s.Create(ctx, caller, body("x"), base); return err }},
		{"DeleteDirectoryToken", func() error { return c.s.RevokeToken(ctx, c.Admin, c.provider, "x") }},
		{"ChangeDirectoryUser", func() error { return c.s.Delete(ctx, caller, u.ID) }},
		{"ListLoginProviders", func() error { return c.s.Maintain(ctx) }},
		{"Directory", func() error { return c.s.Maintain(ctx) }},
		{"SweepDirectoryUsers", func() error { return c.s.Maintain(ctx) }},
		{"ListDirectoryTokens", func() error { return c.s.Maintain(ctx) }},
	} {
		c.db.Fail(f.method)
		if err := f.do(); !errors.Is(err, storetest.ErrInjected) {
			t.Errorf("%s: %v", f.method, err)
		}
	}
	// O que só avisa não desfaz o desligamento.
	c.create(caller, "sem-conta", `"active":false`)
	c.db.Fail("ListUsers", "NoteDirectoryProblem", "ClaimDirectoryNotice")
	if _, err := c.s.Patch(ctx, caller, u.ID, patchOf(turnOff), base); err != nil {
		t.Error(err)
	}
	if _, err := c.s.Patch(ctx, caller, u.ID, []byte(`{`), base); err == nil {
		t.Error("corpo quebrado")
	}
}

// O provedor desliga alguém que a plataforma não sabe quem é: ele não vê erro, e quem
// administra fica sabendo que nada foi bloqueado.
func TestDesligadaSemContaAchada(t *testing.T) {
	c := setup(t)
	caller := c.on("oid", 10)
	ana := c.person("ana", cp.RoleDev) // entrou antes de o SCIM ser ligado
	c.create(caller, "nunca-entrou", `"active":false`)
	if len(c.notices.sent) != 0 {
		t.Errorf("sem uma conta parecida, não há o que avisar: %v", c.notices.sent)
	}
	u := c.create(caller, "o-ana", `"emails":[{"value":"ANA@example.com"}]`)
	for range 2 {
		off, err := c.s.Patch(ctx, caller, u.ID, patchOf(turnOff), base)
		if err != nil || off.Active {
			t.Fatalf("%+v %v", off, err)
		}
	}
	v, err := c.s.Show(ctx, c.Admin, c.provider)
	c.must(err)
	if c.account(ana.ID).Disabled || len(c.notices.sent) != 1 || !strings.Contains(c.notices.sent[0], "não sabe qual é a conta") || !strings.Contains(v.Problem, "nenhuma foi bloqueada") {
		t.Errorf("%v %q", c.notices.sent, v.Problem)
	}
	if v.Pending[scim.Lost] != 2 || v.Attention[0].Problem != scim.Lost || v.Attention[0].UserID != ana.ID || v.Attention[1].UserID != "" {
		t.Errorf("primeiro quem parece ter conta: %+v", v.Attention)
	}
	if got := strings.Join(c.audited(), "\n"); strings.Count(got, "user_lost") != 2 || !strings.Contains(got, "nunca-entrou@example.com") {
		t.Error(got)
	}
	// Quem entra com o identificador é recusada, como sempre.
	if got, err := c.s.Met(ctx, ana, map[string]any{"oid": "o-ana"}); err != nil || !got.Disabled {
		t.Errorf("%+v %v", got, err)
	}
	// Apagar tira os dados, e o aviso sai com os que havia.
	bia := c.create(caller, "o-bia", `"emails":[{"value":"bia@example.com"}]`)
	c.person("bia", cp.RoleDev)
	c.must(c.s.Delete(ctx, caller, bia.ID))
	if last := c.notices.sent[len(c.notices.sent)-1]; !strings.Contains(last, "o-bia@example.com") {
		t.Error(last)
	}
	// Muitas ao mesmo tempo não viram uma enxurrada.
	for i := range 15 {
		name := fmt.Sprint("p", i)
		c.person(name, cp.RoleDev)
		c.create(caller, "o-"+name, `"active":false,"emails":[{"value":"`+name+`@example.com"}]`)
	}
	if n := len(c.notices.sent); n != 10 || !strings.Contains(c.notices.sent[9], "Pode haver outras") {
		t.Errorf("%d avisos: %v", n, c.notices.sent)
	}
}

func TestLoginEmConflito(t *testing.T) {
	c := setup(t)
	caller := c.on("oid", 10)
	ana, bia := c.person("ana", cp.RoleDev), c.person("bia", cp.RoleDev)
	key := map[string]any{"oid": "o-1"}
	for _, u := range []cp.User{ana, bia} {
		_, err := c.s.Met(ctx, u, key)
		c.must(err)
	}
	u := c.create(caller, "o-1")
	for range 2 {
		for _, want := range []cp.User{ana, bia} {
			if got, err := c.s.Met(ctx, want, key); err != nil || got.ID != want.ID || got.Disabled {
				t.Fatalf("ligada, quem entrou continua sendo quem é: %+v %v", got, err)
			}
		}
	}
	_, err := c.s.Patch(ctx, caller, u.ID, patchOf(turnOff), base)
	c.must(err)
	for range 2 {
		if _, err := c.s.Met(ctx, bia, key); !errors.Is(err, cp.ErrForbidden) {
			t.Fatalf("desligada: %v", err)
		}
	}
	all := strings.Join(c.notices.sent, "\n")
	for _, want := range []string{"mais de uma conta", "nenhuma foi bloqueada", "o login de bia@example.com foi recusado"} {
		if strings.Count(all, want) != 1 {
			t.Errorf("%q: %s", want, all)
		}
	}
	if c.account(ana.ID).Disabled || c.account(bia.ID).Disabled || len(c.cut) != 0 {
		t.Error("nenhuma é bloqueada: não se sabe qual é")
	}
}

// Um aviso de rotina não pode esconder o do freio nem o do último administrador.
func TestCadaAssuntoTemOSeuAviso(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := setup(t)
		caller := c.on("", 1)
		c.person("ana", cp.RoleDev)
		c.person("bia", cp.RoleDev)
		chief := c.person("chefe", cp.RoleAdmin)
		c.must(c.logins.SetAccess(ctx, c.Bia, c.Admin.ID, cp.RoleAdmin, true))
		_, err := c.s.Met(ctx, chief, nil) // um login sem o campo
		c.must(err)
		a, b, last := c.create(caller, "ana"), c.create(caller, "bia"), c.create(caller, "chefe")
		off := func(id string) error {
			_, err := c.s.Patch(ctx, caller, id, patchOf(turnOff), base)
			return err
		}
		c.must(off(a.ID))
		for range 3 {
			err := off(b.ID)
			scimErr(t, err, 429, "")
			if strings.Contains(scim.AsError(err).Detail, "avisad") {
				t.Errorf("não diz que avisou alguém: %v", err)
			}
			scimErr(t, off(last.ID), 409, "")
		}
		all := strings.Join(c.notices.sent, "\n")
		if len(c.notices.sent) != 3 || !strings.Contains(all, "não trouxe o campo") || !strings.Contains(all, "o freio segurou") || !strings.Contains(all, "último administrador") {
			t.Error(all)
		}
		count := func(what string) int { return strings.Count(strings.Join(c.audited(), "\n"), what) }
		if count("o freio segurou o desligamento de bia") != 1 || count("quis desligar chefe") != 1 {
			t.Error(c.audited())
		}
		time.Sleep(time.Minute)
		scimErr(t, off(b.ID), 429, "")
		if count("o freio segurou o desligamento de bia") != 2 || len(c.notices.sent) != 3 {
			t.Errorf("a tentativa seguinte fica na auditoria, sem outro aviso: %v %v", c.audited(), c.notices.sent)
		}
	})
}

type rounds chan error

func (r rounds) Routine(name string, err error) {
	if name == cp.RoutineDirectory {
		r <- err
	}
}

// Sem token que valha, ou parado, o provedor não chama: quem avisa é a rotina.
func TestAvisaDoSCIMQueParou(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := setup(t)
		day := 24 * time.Hour
		told := func(want ...string) {
			t.Helper()
			c.must(c.s.Maintain(ctx))
			c.must(c.s.Maintain(ctx)) // a rodada seguinte não repete
			if len(c.notices.sent) != len(want) {
				t.Fatalf("quer %v: %v", want, c.notices.sent)
			}
			for i, w := range want {
				if !strings.Contains(c.notices.sent[i], w) {
					t.Errorf("quer %q: %s", w, c.notices.sent[i])
				}
			}
			c.notices.sent = nil
		}
		token := func(days int) string {
			t.Helper()
			_, secret, err := c.s.NewToken(ctx, c.Admin, c.provider, days)
			c.must(err)
			return secret
		}
		told()
		_, err := c.s.Configure(ctx, c.Admin, c.provider, scim.Settings{Enabled: true})
		c.must(err)
		told() // acabou de ser ligado: a tela pede o token
		caller, err := c.s.Caller(ctx, token(30))
		c.must(err)
		c.create(caller, "ana")
		time.Sleep(22 * day)
		told()
		time.Sleep(2 * day)
		told("vence em")
		time.Sleep(6 * day)
		told("nenhum token vale")
		time.Sleep(8 * day)
		told("nenhum token vale") // lembra a cada semana

		// Na troca, o anterior vence sozinho, e isso não é um problema.
		token(0)
		token(0)
		told()
		time.Sleep(8 * day)
		told()
		p, err := c.logins.Provider(ctx, c.provider)
		c.must(err)
		p.IssuerURL = "https://outro.example.com"
		c.must(c.db.PutLoginProvider(ctx, p))
		told("o SCIM parou")
		_, err = c.s.Configure(ctx, c.Admin, c.provider, scim.Settings{})
		c.must(err)
		told()

		done := make(rounds)
		c.s.Meter = done
		run, stop := context.WithCancel(ctx)
		go c.s.Watch(run, time.Minute)
		if err := <-done; err != nil {
			t.Error(err)
		}
		c.db.Fail("ListLoginProviders")
		if err := <-done; !errors.Is(err, storetest.ErrInjected) {
			t.Error(err)
		}
		stop()
		synctest.Wait()
	})
}

func TestIdentificadorQueNaoExiste(t *testing.T) {
	c := setup(t)
	caller := c.on("", 10)
	c.db.Fail("FindDirectoryUsers", "ChangeDirectoryUser", "DeleteDirectoryToken") // nem chega ao banco
	for _, id := range []string{"\x00", "\xff", "", strings.Repeat("a", 65), "a b"} {
		_, get := c.s.Get(ctx, caller, id, base)
		_, put := c.s.Replace(ctx, caller, id, body("x"), base)
		_, patch := c.s.Patch(ctx, caller, id, patchOf(turnOff), base)
		for _, err := range []error{get, put, patch, c.s.Delete(ctx, caller, id), c.s.RevokeToken(ctx, c.Admin, c.provider, id)} {
			if !errors.Is(err, cp.ErrNotFound) {
				t.Errorf("%q: %v", id, err)
			}
		}
	}
}

// Quem o provedor não mandou entra sem que nada seja dito sobre desligamento.
func TestLoginDeQuemNaoFoiMandado(t *testing.T) {
	c := setup(t)
	c.on("oid", 10)
	ana := c.person("ana", cp.RoleDev)
	if got, err := c.s.Met(ctx, ana, map[string]any{"oid": "o-ana"}); err != nil || got.ID != ana.ID {
		t.Errorf("%+v %v", got, err)
	}
	v, err := c.s.Show(ctx, c.Admin, c.provider)
	c.must(err)
	if log := strings.Join(c.audited(), "\n"); strings.Contains(log, "user_lost") || v.Problem != "" || len(c.notices.sent) != 0 {
		t.Errorf("%s %q %v", log, v.Problem, c.notices.sent)
	}
}

// Mudar o papel de quem o provedor bloqueou não vira um bloqueio da administração, que ele
// não desfaria.
func TestPapelNaoTomaOBloqueioDoProvedor(t *testing.T) {
	c := setup(t)
	caller := c.on("", 10)
	ana := c.person("ana", "") // o papel é da administração
	u := c.create(caller, "ana")
	turn := func(ops string) {
		t.Helper()
		_, err := c.s.Patch(ctx, caller, u.ID, patchOf(ops), base)
		c.must(err)
	}
	turn(turnOff)
	c.must(c.logins.SetAccess(ctx, c.Admin, ana.ID, cp.RoleAuditor, true))
	if got := c.account(ana.ID); got.BlockedByAdmin || !got.BlockedByProvider || got.Role != cp.RoleAuditor {
		t.Errorf("%+v", got)
	}
	turn(turnOn)
	if got := c.account(ana.ID); got.Disabled {
		t.Errorf("o provedor não conseguiu religar: %+v", got)
	}
	c.must(c.logins.SetAccess(ctx, c.Admin, ana.ID, cp.RoleAuditor, true))
	if got := c.account(ana.ID); !got.BlockedByAdmin {
		t.Errorf("a administração não bloqueou: %+v", got)
	}
}

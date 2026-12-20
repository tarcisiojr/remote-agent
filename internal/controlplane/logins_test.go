package controlplane_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/secrets"
	"remote-agents/internal/controlplane/storetest"
	"remote-agents/internal/controlplane/toolhook"
)

func setupLogins(t *testing.T) (autoEnv, *storetest.Faulty, *cp.Logins, *secrets.Store) {
	t.Helper()
	a, db := setupFaulty(t, nil)
	vault := secrets.NewStore(secrets.NewMemory())
	return a, db, cp.NewLogins(a.svc, db, vault), vault
}

const strong = "uma senha bem comprida"

func TestLoginComSenha(t *testing.T) {
	ctx := context.Background()
	a, db, l, _ := setupLogins(t)
	u, initial, err := l.CreatePerson(ctx, a.admin, " Lia@X.com ", "Lia", cp.RoleDev)
	if err != nil || u.Email != "lia@x.com" || len(initial) < 16 {
		t.Fatalf("%+v %v", u, err)
	}
	login := func(email, password, next string) error {
		_, err := l.CheckPassword(ctx, email, password, next)
		return err
	}
	if err := login("lia@x.com", initial, ""); !errors.Is(err, cp.ErrWrongPassword) {
		t.Fatalf("login próprio desligado: %v", err)
	}
	if err := l.SetLocalEnabled(ctx, a.admin, true); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		email, password, next string
		want                  error
	}{
		"sem conta":        {"x@x.com", initial, "", cp.ErrWrongPassword},
		"conta do SSO":     {"ana@x.com", initial, "", cp.ErrWrongPassword},
		"senha errada":     {"lia@x.com", "errada", strong, cp.ErrWrongPassword},
		"senha enorme":     {"lia@x.com", strings.Repeat("x", 300), "", cp.ErrWrongPassword},
		"precisa trocar":   {"lia@x.com", initial, "", cp.ErrMustChangePassword},
		"nova curta":       {"lia@x.com", initial, "curta", cp.ErrInvalidInput},
		"nova igual":       {"lia@x.com", initial, initial, cp.ErrInvalidInput},
		"nova é o e-mail":  {"lia@x.com", initial, "LIA@x.com12345"[:9], cp.ErrInvalidInput},
		"troca e já entra": {"LIA@x.com", initial, strong, nil},
	} {
		if name == "troca e já entra" {
			continue
		}
		if err := login(c.email, c.password, c.next); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := login("LIA@x.com", initial, strong); err != nil {
		t.Fatal(err)
	}
	if login("lia@x.com", initial, "") == nil || login("lia@x.com", strong, "") != nil {
		t.Fatal("só a senha nova vale")
	}
	if err := l.ChangePassword(ctx, u, "errada", "outra senha comprida"); !errors.Is(err, cp.ErrInvalidInput) {
		t.Fatalf("senha atual errada: %v", err)
	}
	if err := l.ChangePassword(ctx, u, strong, "outra senha comprida"); err != nil {
		t.Fatal(err)
	}
	reset, err := l.ResetPassword(ctx, a.admin, u.ID)
	if err != nil || !errors.Is(login("lia@x.com", reset, ""), cp.ErrMustChangePassword) {
		t.Fatalf("senha refeita pelo administrador: %v", err)
	}
	if _, err := l.ResetPassword(ctx, a.admin, a.ana.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("conta do SSO não tem senha: %v", err)
	}
	if _, err := l.ResetPassword(ctx, a.admin, "nao"); !errors.Is(err, cp.ErrNotFound) {
		t.Fatal(err)
	}
	if err := l.SetAccess(ctx, a.admin, u.ID, cp.RoleDev, true); err != nil || !errors.Is(login("lia@x.com", reset, strong), cp.ErrWrongPassword) {
		t.Fatalf("bloqueada: %v", err)
	}
	for _, method := range []string{"LocalUser", "LocalLogin"} {
		db.Fail(method)
		if err := login("lia@x.com", reset, ""); !errors.Is(err, storetest.ErrInjected) {
			t.Errorf("%s: %v", method, err)
		}
	}
	db.Fail("LocalUser")
	if err := l.ChangePassword(ctx, u, "a", "b"); !errors.Is(err, storetest.ErrInjected) {
		t.Error(err)
	}
	db.Fail("SetPassword")
	if _, err := l.ResetPassword(ctx, a.admin, u.ID); !errors.Is(err, storetest.ErrInjected) {
		t.Error(err)
	}
	if err := l.ChangePassword(ctx, u, reset, strong); !errors.Is(err, storetest.ErrInjected) {
		t.Error(err)
	}
}

func TestMuitasTentativasDeSenha(t *testing.T) {
	ctx := context.Background()
	a, _, l, _ := setupLogins(t)
	u, password, _ := l.CreatePerson(ctx, a.admin, "lia@x.com", "Lia", cp.RoleDev)
	_ = l.SetLocalEnabled(ctx, a.admin, true)
	for range 10 {
		if _, err := l.CheckPassword(ctx, "lia@x.com", "errada", ""); !errors.Is(err, cp.ErrWrongPassword) {
			t.Fatal(err)
		}
	}
	if _, err := l.CheckPassword(ctx, "lia@x.com", password, strong); !errors.Is(err, cp.ErrTooManyAttempts) {
		t.Fatalf("nem a senha certa passa: %v", err)
	}
	if err := l.ChangePassword(ctx, u, password, strong); !errors.Is(err, cp.ErrTooManyAttempts) {
		t.Fatal(err)
	}
	if _, err := l.CheckPassword(ctx, "outra@x.com", "x", ""); !errors.Is(err, cp.ErrWrongPassword) {
		t.Fatalf("as outras contas continuam: %v", err)
	}
	// O administrador libera ao refazer a senha.
	password, _ = l.ResetPassword(ctx, a.admin, u.ID)
	if _, err := l.CheckPassword(ctx, "lia@x.com", password, strong); err != nil {
		t.Fatal(err)
	}
}

func TestPessoas(t *testing.T) {
	ctx := context.Background()
	a, db, l, _ := setupLogins(t)
	for _, c := range []struct {
		email, name string
		role        cp.Role
	}{{"x", "X", cp.RoleDev}, {"X <x@x.com>", "X", cp.RoleDev}, {"x@x.com", " ", cp.RoleDev}, {"x@x.com", "X", "dono"}} {
		if _, _, err := l.CreatePerson(ctx, a.admin, c.email, c.name, c.role); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%+v: %v", c, err)
		}
	}
	u, _, err := l.CreatePerson(ctx, a.admin, "lia@x.com", "Lia", cp.RoleDev)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := l.CreatePerson(ctx, a.admin, "LIA@x.com", "Lia", cp.RoleDev); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("repetida: %v", err)
	}
	access := func(id string, role cp.Role) error { return l.SetAccess(ctx, a.admin, id, role, false) }
	if access(u.ID, "dono") == nil || !errors.Is(access(a.admin.ID, cp.RoleDev), cp.ErrConflict) ||
		!errors.Is(access(a.ana.ID, cp.RoleAdmin), cp.ErrConflict) || !errors.Is(access("nao", cp.RoleDev), cp.ErrNotFound) {
		t.Error("papel desconhecido, o próprio acesso, papel do SSO ou pessoa inexistente foram aceitos")
	}
	if err := access(u.ID, cp.RoleAdmin); err != nil {
		t.Fatal(err)
	}
	if people, err := l.People(ctx); err != nil || len(people) != 4 {
		t.Fatalf("%v %v", people, err)
	}
	db.Fail("SetUserAccess")
	if err := access(u.ID, cp.RoleDev); !errors.Is(err, storetest.ErrInjected) {
		t.Error(err)
	}
}

func TestPrimeiraContaDaInstalacao(t *testing.T) {
	ctx := context.Background()
	a, db, l, _ := setupLogins(t)
	if l.EnsureAdmin(ctx, "ops@x.com", "curta") == nil || l.EnsureAdmin(ctx, "ops", strong) == nil {
		t.Fatal("senha curta ou e-mail inválido")
	}
	for range 2 { // reiniciar não refaz a conta
		if err := l.EnsureAdmin(ctx, "ops@x.com", strong); err != nil {
			t.Fatal(err)
		}
	}
	l.LocalRequired = true
	if err := l.SetLocalEnabled(ctx, a.admin, false); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("é a única forma de entrar: %v", err)
	}
	if u, err := l.CheckPassword(ctx, "ops@x.com", strong, "outra senha comprida"); err != nil || !u.IsAdmin() {
		t.Fatalf("%+v %v", u, err)
	}
	l.LocalRequired = false
	db.Fail("SetLocalLogin")
	if err := l.SetLocalEnabled(ctx, a.admin, false); !errors.Is(err, storetest.ErrInjected) {
		t.Error(err)
	}
	db.Fail()
	if err := l.SetLocalEnabled(ctx, a.admin, false); err != nil {
		t.Error(err)
	}
}

func TestProvedoresDeLogin(t *testing.T) {
	ctx := context.Background()
	a, db, l, vault := setupLogins(t)
	oidc := cp.LoginProvider{Name: "Okta", Kind: cp.LoginOIDC, IssuerURL: "https://empresa.okta.com", ClientID: "c"}
	for name, change := range map[string]func(*cp.LoginProvider){
		"http":                func(p *cp.LoginProvider) { p.IssuerURL = "http://x" },
		"endereço com senha":  func(p *cp.LoginProvider) { p.IssuerURL = "https://u:s@x" },
		"sem nome":            func(p *cp.LoginProvider) { p.Name = " " },
		"sem client":          func(p *cp.LoginProvider) { p.ClientID = "" },
		"tipo desconhecido":   func(p *cp.LoginProvider) { p.Kind = "saml" },
		"domínio inválido":    func(p *cp.LoginProvider) { p.Allowed = []string{"a b"} },
		"google sem domínios": func(p *cp.LoginProvider) { p.Kind = cp.LoginGoogle },
		"google disfarçado":   func(p *cp.LoginProvider) { p.IssuerURL = "https://accounts.google.com/" },
		"lista enorme": func(p *cp.LoginProvider) {
			for i := range 201 {
				p.Allowed = append(p.Allowed, strings.Repeat("a", i+1)+".com")
			}
		},
	} {
		p := oidc
		change(&p)
		if _, err := cp.NormalizeProvider(p); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%s: %v", name, err)
		}
	}
	g, err := cp.NormalizeProvider(cp.LoginProvider{Kind: cp.LoginGoogle, ClientID: "c", AdminRole: "x", Allowed: []string{"@Empresa.com", "lia@x.com", "", "empresa.com"}})
	if err != nil || g.Name != "Google" || g.AdminRole != "" || strings.Join(g.Allowed, ",") != "empresa.com,lia@x.com" {
		t.Fatalf("%+v %v", g, err)
	}
	if _, err := l.SaveProvider(ctx, a.admin, g, ""); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("sem segredo: %v", err)
	}
	g, err = l.SaveProvider(ctx, a.admin, g, "s1")
	if err != nil || !strings.HasPrefix(g.ID, cp.LoginProviderPrefix) {
		t.Fatalf("%+v %v", g, err)
	}
	g.Name = "Outro"
	if _, err := l.SaveProvider(ctx, a.admin, g, ""); err != nil {
		t.Fatal(err)
	}
	if secret, _ := vault.LoginSecret(ctx, g.ID); secret != "s1" {
		t.Errorf("editar sem segredo mantém o atual: %q", secret)
	}
	if list, err := l.Providers(ctx); err != nil || len(list) != 1 || list[0].Name != "Outro" {
		t.Errorf("%+v %v", list, err)
	}
	for _, method := range []string{"PutLoginProvider", "ListLoginProviders", "DeleteLoginProvider"} {
		db.Fail(method)
		_, err := l.SaveProvider(ctx, a.admin, g, "")
		if method != "PutLoginProvider" {
			err = l.DeleteProvider(ctx, a.admin, g.ID)
		}
		if !errors.Is(err, storetest.ErrInjected) {
			t.Errorf("%s: %v", method, err)
		}
	}
	db.Fail()
	if err := l.DeleteProvider(ctx, a.admin, g.ID); err != nil {
		t.Fatal(err)
	}
	if secret, _ := vault.LoginSecret(ctx, g.ID); secret != "" {
		t.Error("o segredo precisa sair do cofre")
	}
	if err := l.DeleteProvider(ctx, a.admin, g.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Error(err)
	}
}

func TestDonoBloqueadoNaoDisparaAgentes(t *testing.T) {
	ctx := context.Background()
	a, _ := setupFaulty(t, nil)
	if err := a.store.SetUserAccess(ctx, a.ana.ID, cp.RoleDev, true); err != nil {
		t.Fatal(err)
	}
	tr := cp.Trigger{ID: "trg-1", Provider: cp.ProviderGitLab, OwnerID: a.ana.ID, RepoURL: "https://gitlab.com/grupo/api", Label: "agent", Blueprint: "linux-claude"}
	if err := a.store.CreateTrigger(ctx, tr); err != nil {
		t.Fatal(err)
	}
	if _, err := a.auto.StartEventTask(ctx, tr, toolhook.Event{Key: "k"}); !errors.Is(err, cp.ErrForbidden) {
		t.Fatalf("evento de ferramenta: %v", err)
	}
	_, err := a.auto.StartIssueTask(ctx, tr, cp.IssueInput{Project: "grupo/api", IID: 99, Title: "x", Author: "ana"})
	if !errors.Is(err, cp.ErrForbidden) {
		t.Fatalf("%v", err)
	}
}

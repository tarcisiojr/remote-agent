package access_test

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/access"
	"remote-agents/internal/controlplane/automation"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/secrets"
	"remote-agents/internal/controlplane/storetest"
	"remote-agents/internal/controlplane/toolhook"
)

func setupLogins(t *testing.T) (cptest.AutoEnv, *storetest.Faulty, *access.Service, *secrets.Store) {
	t.Helper()
	a, db := cptest.SetupFaulty(t, nil)
	vault := secrets.NewStore(secrets.NewMemory())
	return a, db, access.New(a.Svc, db, vault), vault
}

const strong = "uma senha bem comprida"

func TestLoginComSenha(t *testing.T) {
	ctx := context.Background()
	a, db, l, _ := setupLogins(t)
	u, initial, err := l.CreatePerson(ctx, a.Admin, " Lia@X.com ", "Lia", cp.RoleDev)
	if err != nil || u.Email != "lia@x.com" || len(initial) < 16 {
		t.Fatalf("%+v %v", u, err)
	}
	login := func(email, password, next string) error {
		_, err := l.CheckPassword(ctx, email, password, next)
		return err
	}
	if err := login("lia@x.com", initial, ""); !errors.Is(err, access.ErrWrongPassword) {
		t.Fatalf("login próprio desligado: %v", err)
	}
	if err := l.SetLocalEnabled(ctx, a.Admin, true); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		email, password, next string
		want                  error
	}{
		"sem conta":        {"x@x.com", initial, "", access.ErrWrongPassword},
		"conta do SSO":     {"ana@x.com", initial, "", access.ErrWrongPassword},
		"senha errada":     {"lia@x.com", "errada", strong, access.ErrWrongPassword},
		"senha enorme":     {"lia@x.com", strings.Repeat("x", 300), "", access.ErrWrongPassword},
		"precisa trocar":   {"lia@x.com", initial, "", access.ErrMustChangePassword},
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
	if err := l.ChangePassword(ctx, u, "errada", "outra senha comprida", false); !errors.Is(err, cp.ErrInvalidInput) {
		t.Fatalf("senha atual errada: %v", err)
	}
	token := cp.APIToken{ID: "tok-1", OwnerID: u.ID, Name: "CI", Scopes: []cp.Scope{cp.TasksRead}}
	tokens := func() int { list, _ := db.ListAPITokens(ctx, u.ID); return len(list) }
	if err := db.CreateAPIToken(ctx, token, "rat_1", 9); err != nil {
		t.Fatal(err)
	}
	chats := func() int { list, _ := db.ChatLinks(ctx, u.ID); return len(list) }
	linkChat := func() {
		t.Helper()
		at := time.Now()
		_, err := db.TakeChatCode(ctx, "h", cp.ChatLink{Service: "slack", Account: "U1", Channel: "D1", CreatedAt: at})
		if !errors.Is(err, cp.ErrNotFound) {
			t.Fatalf("o código não podia valer: %v", err)
		}
		err = errors.Join(db.PutChatChannel(ctx, cp.ChatChannel{Service: "slack", Enabled: true, Account: "T1", UpdatedAt: at}), db.PutChatCode(ctx, u.ID, "slack", "h", at.Add(time.Minute)))
		if err == nil {
			_, err = db.TakeChatCode(ctx, "h", cp.ChatLink{Service: "slack", Account: "U1", Channel: "D1", CreatedAt: at})
		}
		if err = errors.Join(err, db.PutChatCode(ctx, u.ID, "slack", "h", at.Add(time.Minute))); err != nil || chats() != 1 {
			t.Fatal(chats(), err)
		}
	}
	linkChat()
	if err := l.ChangePassword(ctx, u, strong, "outra senha comprida", false); err != nil || tokens() != 1 || chats() != 1 {
		t.Fatalf("trocar a própria senha deixa os tokens e o chat: %d %d %v", tokens(), chats(), err)
	}
	if err := l.ChangePassword(ctx, u, "outra senha comprida", strong, true); err != nil || tokens() != 0 || chats() != 0 {
		t.Fatalf("trocar e apagar os dois: %d %d %v", tokens(), chats(), err)
	}
	linkChat() // o código que sobrou da vez anterior foi apagado também
	reset, err := l.ResetPassword(ctx, a.Admin, u.ID)
	if chats() != 0 {
		t.Error("quem tinha a senha antiga pode ter ligado a conta de chat dele")
	}
	for action, detail := range map[string]string{"login.password_change": "1 token de API apagado, 1 conta de chat desligada", "person.password_reset": "1 conta de chat desligada"} {
		trail, err := db.PageAudit(ctx, cp.PageQuery{Limit: 50})
		if err != nil || !slices.ContainsFunc(trail, func(e cp.AuditEntry) bool { return e.Action == action && e.Detail == detail }) {
			t.Errorf("a auditoria não diz %q: %+v %v", detail, trail, err)
		}
	}
	if err != nil || !errors.Is(login("lia@x.com", reset, ""), access.ErrMustChangePassword) {
		t.Fatalf("senha refeita pelo administrador: %v", err)
	}
	if _, err := l.ResetPassword(ctx, a.Admin, a.Ana.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("conta do SSO não tem senha: %v", err)
	}
	if _, err := l.ResetPassword(ctx, a.Admin, "nao"); !errors.Is(err, cp.ErrNotFound) {
		t.Fatal(err)
	}
	if err := l.SetAccess(ctx, a.Admin, u.ID, cp.RoleDev, true); err != nil || !errors.Is(login("lia@x.com", reset, strong), access.ErrWrongPassword) {
		t.Fatalf("bloqueada: %v", err)
	}
	for _, method := range []string{"LocalUser", "LocalLogin"} {
		db.Fail(method)
		if err := login("lia@x.com", reset, ""); !errors.Is(err, storetest.ErrInjected) {
			t.Errorf("%s: %v", method, err)
		}
	}
	db.Fail("LocalUser")
	if err := l.ChangePassword(ctx, u, "a", "b", false); !errors.Is(err, storetest.ErrInjected) {
		t.Error(err)
	}
	db.Fail("SetPassword")
	if _, err := l.ResetPassword(ctx, a.Admin, u.ID); !errors.Is(err, storetest.ErrInjected) {
		t.Error(err)
	}
	if err := l.ChangePassword(ctx, u, reset, strong, false); !errors.Is(err, storetest.ErrInjected) {
		t.Error(err)
	}
}

func TestMuitasTentativasDeSenha(t *testing.T) {
	ctx := context.Background()
	a, _, l, _ := setupLogins(t)
	u, password, _ := l.CreatePerson(ctx, a.Admin, "lia@x.com", "Lia", cp.RoleDev)
	_ = l.SetLocalEnabled(ctx, a.Admin, true)
	for range 10 {
		if _, err := l.CheckPassword(ctx, "lia@x.com", "errada", ""); !errors.Is(err, access.ErrWrongPassword) {
			t.Fatal(err)
		}
	}
	if _, err := l.CheckPassword(ctx, "lia@x.com", password, strong); !errors.Is(err, access.ErrTooManyAttempts) {
		t.Fatalf("nem a senha certa passa: %v", err)
	}
	if err := l.ChangePassword(ctx, u, password, strong, false); !errors.Is(err, access.ErrTooManyAttempts) {
		t.Fatal(err)
	}
	if _, err := l.CheckPassword(ctx, "outra@x.com", "x", ""); !errors.Is(err, access.ErrWrongPassword) {
		t.Fatalf("as outras contas continuam: %v", err)
	}
	// O administrador libera ao refazer a senha.
	password, _ = l.ResetPassword(ctx, a.Admin, u.ID)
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
		if _, _, err := l.CreatePerson(ctx, a.Admin, c.email, c.name, c.role); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%+v: %v", c, err)
		}
	}
	u, _, err := l.CreatePerson(ctx, a.Admin, "lia@x.com", "Lia", cp.RoleDev)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := l.CreatePerson(ctx, a.Admin, "LIA@x.com", "Lia", cp.RoleDev); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("repetida: %v", err)
	}
	access := func(id string, role cp.Role) error { return l.SetAccess(ctx, a.Admin, id, role, false) }
	if access(u.ID, "dono") == nil || !errors.Is(access(a.Admin.ID, cp.RoleDev), cp.ErrConflict) ||
		!errors.Is(access(a.Ana.ID, cp.RoleAdmin), cp.ErrConflict) || !errors.Is(access("nao", cp.RoleDev), cp.ErrNotFound) {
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
	if err := l.SetLocalEnabled(ctx, a.Admin, false); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("é a única forma de entrar: %v", err)
	}
	if u, err := l.CheckPassword(ctx, "ops@x.com", strong, "outra senha comprida"); err != nil || u.User.Role != cp.RoleAdmin {
		t.Fatalf("%+v %v", u, err)
	}
	l.LocalRequired = false
	db.Fail("SetLocalLogin")
	if err := l.SetLocalEnabled(ctx, a.Admin, false); !errors.Is(err, storetest.ErrInjected) {
		t.Error(err)
	}
	db.Fail()
	if err := l.SetLocalEnabled(ctx, a.Admin, false); err != nil {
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
		if _, err := access.NormalizeProvider(p); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%s: %v", name, err)
		}
	}
	g, err := access.NormalizeProvider(cp.LoginProvider{Kind: cp.LoginGoogle, ClientID: "c", AdminRole: "x", Allowed: []string{"@Empresa.com", "lia@x.com", "", "empresa.com"}})
	if err != nil || g.Name != "Google" || g.AdminRole != "" || strings.Join(g.Allowed, ",") != "empresa.com,lia@x.com" {
		t.Fatalf("%+v %v", g, err)
	}
	if _, err := l.SaveProvider(ctx, a.Admin, g, ""); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("sem segredo: %v", err)
	}
	g, err = l.SaveProvider(ctx, a.Admin, g, "s1")
	if err != nil || !strings.HasPrefix(g.ID, cp.LoginProviderPrefix) {
		t.Fatalf("%+v %v", g, err)
	}
	g.Name = "Outro"
	if _, err := l.SaveProvider(ctx, a.Admin, g, ""); err != nil {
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
		_, err := l.SaveProvider(ctx, a.Admin, g, "")
		if method != "PutLoginProvider" {
			err = l.DeleteProvider(ctx, a.Admin, g.ID)
		}
		if !errors.Is(err, storetest.ErrInjected) {
			t.Errorf("%s: %v", method, err)
		}
	}
	db.Fail()
	if err := l.DeleteProvider(ctx, a.Admin, g.ID); err != nil {
		t.Fatal(err)
	}
	if secret, _ := vault.LoginSecret(ctx, g.ID); secret != "" {
		t.Error("o segredo precisa sair do cofre")
	}
	if err := l.DeleteProvider(ctx, a.Admin, g.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Error(err)
	}
}

func TestDonoBloqueadoNaoDisparaAgentes(t *testing.T) {
	ctx := context.Background()
	a, _ := cptest.SetupFaulty(t, nil)
	if err := a.Store.SetUserAccess(ctx, a.Ana.ID, cp.RoleDev, true); err != nil {
		t.Fatal(err)
	}
	tr := cp.Trigger{ID: "trg-1", Provider: cp.ProviderGitLab, OwnerID: a.Ana.ID, RepoURL: "https://gitlab.com/grupo/api", Label: "agent", Blueprint: "linux-claude"}
	if err := a.Store.CreateTrigger(ctx, tr); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Auto.StartEventTask(ctx, tr, toolhook.Event{Key: "k"}); !errors.Is(err, cp.ErrForbidden) {
		t.Fatalf("evento de ferramenta: %v", err)
	}
	_, err := a.Auto.StartIssueTask(ctx, tr, automation.IssueInput{Project: "grupo/api", IID: 99, Title: "x", Author: "ana"})
	if !errors.Is(err, cp.ErrForbidden) {
		t.Fatalf("%v", err)
	}
}

// O provedor de login não deixa a plataforma sem administrador: o papel fica, e
// a recusa aparece na auditoria e no log.
func TestProvedorNaoRebaixaOUltimoAdministrador(t *testing.T) {
	ctx := context.Background()
	a := cptest.SetupAuto(t, cptest.Accounts{})
	var out strings.Builder
	s := access.NewSessions(a.Store, a.Svc, slog.New(slog.NewTextHandler(&out, nil)))
	enter := func(subject string, role cp.Role) cp.User {
		t.Helper()
		u, err := s.SignIn(ctx, subject, subject+"@x.com", subject, role)
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	refused := func() int {
		list, _ := a.Store.PageAudit(ctx, cp.PageQuery{Limit: 50, Filters: []cp.Filter{{Field: "action", Op: cp.OpEq, Values: []any{"person.last_admin"}}}})
		return len(list)
	}
	if u := enter("c", cp.RoleDev); u.Role != cp.RoleAdmin || refused() != 1 || !strings.Contains(out.String(), "administrador") {
		t.Errorf("o último: %+v, %d registros, log %q", u, refused(), out.String())
	}
	enter("outra", cp.RoleAdmin)
	if u := enter("c", cp.RoleDev); u.Role != cp.RoleDev || refused() != 1 {
		t.Errorf("com outra pessoa no lugar: %+v, %d registros", u, refused())
	}
}

func TestPerderOAcessoCortaAsSandboxes(t *testing.T) {
	ctx := context.Background()
	a, _, l, _ := setupLogins(t)
	var cut []string
	l.CutOff = func(_ context.Context, id string) { cut = append(cut, id) }
	u, _, err := l.CreatePerson(ctx, a.Admin, "lia@x.com", "Lia", cp.RoleDev)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		role     cp.Role
		disabled bool
		cuts     int
	}{{cp.RoleAdmin, false, 0}, {cp.RoleDev, true, 1}, {cp.RoleDev, false, 1}, {cp.RoleAuditor, false, 2}} {
		if err := l.SetAccess(ctx, a.Admin, u.ID, c.role, c.disabled); err != nil {
			t.Fatal(err)
		}
		if len(cut) != c.cuts {
			t.Errorf("%v bloqueada=%v: %v", c.role, c.disabled, cut)
		}
	}
}

// O provedor de login também tira o direito de usar agentes.
func TestRebaixarPeloProvedorCortaOAcesso(t *testing.T) {
	ctx := context.Background()
	a, _, _, _ := setupLogins(t)
	s := access.NewSessions(a.Store, a.Svc, cptest.QuietLog())
	if _, err := s.SignIn(ctx, "kc|x", "x@example.com", "X", cp.RoleAuditor); err != nil {
		t.Fatalf("sem quem cortar: %v", err)
	}
	var cut []string
	s.CutOff = func(_ context.Context, id string) { cut = append(cut, id) }
	for _, role := range []cp.Role{cp.RoleDev, cp.RoleAuditor} {
		u, err := s.SignIn(ctx, "kc|lia", "lia@example.com", "Lia", role)
		if err != nil {
			t.Fatal(err)
		}
		if want := role == cp.RoleAuditor; (len(cut) == 1 && cut[0] == u.ID) != want {
			t.Errorf("%s: %v", role, cut)
		}
	}
}

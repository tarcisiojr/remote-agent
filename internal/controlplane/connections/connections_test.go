package connections_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/connections"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/scm"
	"remote-agents/internal/controlplane/secrets"
	"remote-agents/internal/controlplane/storetest"
)

// server é um servidor de código em que o token "tok-ana" é de "ana".
type server struct {
	scm.Client
	down  bool
	bases []string // endereços que receberam um token
	repos []string // repositórios da última conferência de permissões
	// A busca de repositórios: o que ela acha, o que foi pedido e se nunca responde.
	found   scm.RepoPage
	mu      sync.Mutex
	queries []scm.RepoQuery
	slow    bool
}

func (s *server) CurrentUser(_ context.Context, base, token string) (string, error) {
	s.bases = append(s.bases, base)
	if s.down {
		return "", errors.New("conexão recusada")
	}
	username, ok := strings.CutPrefix(token, "tok-")
	if !ok {
		return "", scm.ErrUnauthorized
	}
	return username, nil
}

func (s *server) Permissions(_ context.Context, _, token string, repos []string) (scm.TokenReport, error) {
	s.repos = repos
	if !strings.HasPrefix(token, "tok-") {
		return scm.TokenReport{}, scm.ErrUnauthorized
	}
	return scm.TokenReport{Kind: "classic"}, nil
}

// vault é um cofre em que uma operação falha a partir da n-ésima.
type vault struct {
	secrets.KV
	mu   sync.Mutex
	fail string // "read", "write" ou "delete"
	at   int    // quantas dessa operação ainda passam
	kept map[string]bool
}

// keep registra que o cofre tem (ou não) algo em path.
func (v *vault) keep(path string, has bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.kept == nil {
		v.kept = map[string]bool{}
	}
	if v.kept[path] = has; !has {
		delete(v.kept, path)
	}
}

// paths são os caminhos que têm algo.
func (v *vault) paths() []string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return slices.Collect(maps.Keys(v.kept))
}

func (v *vault) check(op string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.fail != op {
		return nil
	}
	if v.at--; v.at < 0 {
		return errors.New("cofre fora do ar")
	}
	return nil
}

func (v *vault) recover() {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.fail = ""
}

func (v *vault) Read(ctx context.Context, path string) (map[string]string, error) {
	if err := v.check("read"); err != nil {
		return nil, err
	}
	return v.KV.Read(ctx, path)
}

func (v *vault) Write(ctx context.Context, path string, data map[string]string) error {
	if err := v.check("write"); err != nil {
		return err
	}
	v.keep(path, true)
	return v.KV.Write(ctx, path, data)
}

func (v *vault) Delete(ctx context.Context, path string) error {
	if err := v.check("delete"); err != nil {
		return err
	}
	v.keep(path, false)
	return v.KV.Delete(ctx, path)
}

type env struct {
	cptest.Env
	db    *storetest.Faulty
	vault *vault
	sec   *secrets.Store
	code  *server
	conns *connections.Service
	logs  *bytes.Buffer
}

func setup(t *testing.T) env {
	t.Helper()
	e := env{Env: cptest.Setup(t, nil, nil), vault: &vault{KV: secrets.NewMemory()}, code: &server{}, logs: &bytes.Buffer{}}
	e.db, e.sec = storetest.NewFaulty(e.Store), secrets.NewStore(e.vault)
	e.conns = connections.New(e.db, e.sec, cptest.SCM(e.code), e.Svc, slog.New(slog.NewTextHandler(e.logs, nil)))
	return e
}

func (e env) connect(t *testing.T, req connections.Request) cp.Connection {
	t.Helper()
	if req.Provider == "" {
		req.Provider = cp.ProviderGitLab
	}
	if req.Repositories == nil {
		req.Repositories = &cp.AllRepos
	}
	c, err := e.conns.Create(context.Background(), e.Ana, req)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// token é o que o cofre tem para a conta, qualquer que seja o servidor dele.
func (e env) token(t *testing.T, id string) string {
	t.Helper()
	data, err := e.vault.KV.Read(context.Background(), "connections/"+id)
	if err != nil {
		t.Fatal(err)
	}
	return data["token"]
}

func TestConectarContas(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	first := e.connect(t, connections.Request{Token: " tok-ana ", Scopes: []string{" /acme/ ", "ACME", "acme/web.git"}})
	if first.Name != "ana em gitlab.com" || !first.Default || first.BaseURL != "https://gitlab.com" || strings.Join(first.Scopes, " ") != "acme acme/web" || e.token(t, first.ID) != "tok-ana" {
		t.Fatalf("primeira: %+v", first)
	}
	// Outra conta no mesmo servidor, escrito de outro jeito.
	second := e.connect(t, connections.Request{Token: "tok-ana", BaseURL: "https://GitLab.com:443/"})
	if second.Name != "ana em gitlab.com (2)" || second.Default || second.BaseURL != first.BaseURL {
		t.Fatalf("segunda: %+v", second)
	}
	third := e.connect(t, connections.Request{Token: "tok-robo", Name: "  Robô   da Acme ", Default: true})
	if third.Name != "Robô da Acme" || !third.Default || third.Username != "robo" {
		t.Fatalf("terceira: %+v", third)
	}
	list, err := e.conns.List(ctx, e.Ana)
	if err != nil || len(list) != 3 || list[0].Default || list[1].Default || !list[2].Default {
		t.Fatalf("lista: %+v %v", list, err)
	}
	if list, _ := e.conns.List(ctx, e.Bia); len(list) != 0 {
		t.Errorf("a Bia vê as contas da Ana: %+v", list)
	}

	many := make([]string, 21)
	for i := range many {
		many[i] = fmt.Sprintf("g%d", i)
	}
	auditor := e.Ana
	auditor.Role = cp.RoleAuditor
	for name, c := range map[string]struct {
		user cp.User
		req  connections.Request
		want error
	}{
		"quem não opera agentes": {auditor, connections.Request{Provider: "gitlab", Token: "tok-x", Repositories: &cp.AllRepos}, cp.ErrForbidden},
		"servidor desconhecido":  {e.Ana, connections.Request{Provider: "outro", Token: "tok-x"}, cp.ErrInvalidInput},
		"sem token":              {e.Ana, connections.Request{Provider: "gitlab", Token: " "}, cp.ErrInvalidInput},
		"sem HTTPS":              {e.Ana, connections.Request{Provider: "gitlab", Token: "tok-x", BaseURL: "http://gitlab.com"}, cp.ErrInvalidInput},
		"endereço com senha":     {e.Ana, connections.Request{Provider: "gitlab", Token: "tok-x", BaseURL: "https://a:b@gitlab.com"}, cp.ErrInvalidInput},
		"nome repetido":          {e.Ana, connections.Request{Provider: "gitlab", Token: "tok-x", Name: "robô da acme"}, cp.ErrConflict},
		"nome longo":             {e.Ana, connections.Request{Provider: "gitlab", Token: "tok-x", Name: strings.Repeat("n", 61)}, cp.ErrInvalidInput},
		"nome com invisível":     {e.Ana, connections.Request{Provider: "gitlab", Token: "tok-x", Name: "a\u202eb"}, cp.ErrInvalidInput},
		"alcance com URL":        {e.Ana, connections.Request{Provider: "gitlab", Token: "tok-x", Scopes: []string{"https://gitlab.com/acme"}}, cp.ErrInvalidInput},
		"alcance vazio":          {e.Ana, connections.Request{Provider: "gitlab", Token: "tok-x", Scopes: []string{"/"}}, cp.ErrInvalidInput},
		"alcances demais":        {e.Ana, connections.Request{Provider: "gitlab", Token: "tok-x", Scopes: many}, cp.ErrInvalidInput},
		"token recusado":         {e.Ana, connections.Request{Provider: "gitlab", Token: "ruim"}, scm.ErrUnauthorized},
	} {
		c.req.Repositories = &cp.AllRepos // o resto do pedido é que está errado
		if _, err := e.conns.Create(ctx, c.user, c.req); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	e.code.down = true
	var rejected *connections.RejectedError
	if _, err := e.conns.Create(ctx, e.Ana, connections.Request{Provider: "gitlab", Token: "tok-x", Repositories: &cp.AllRepos}); !errors.As(err, &rejected) || rejected.BadToken() {
		t.Errorf("servidor fora do ar: %v", err)
	}
	e.code.down = false
	for i := 3; i < cp.MaxConnections; i++ {
		e.connect(t, connections.Request{Token: "tok-x"})
	}
	if _, err := e.conns.Create(ctx, e.Ana, connections.Request{Provider: "gitlab", Token: "tok-x", Repositories: &cp.AllRepos}); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("acima do limite: %v", err)
	}
}

// Uma falha no meio não deixa registro sem token nem tira a padrão do lugar.
func TestConectarComFalhas(t *testing.T) {
	ctx := context.Background()
	req := connections.Request{Provider: "gitlab", Token: "tok-robo", Default: true, Repositories: &cp.AllRepos}
	for name, fail := range map[string]func(env){
		"gravar no cofre":   func(e env) { e.vault.fail = "write" },
		"gravar no banco":   func(e env) { e.db.Fail("CreateConnection") },
		"conferir o nome":   func(e env) { e.db.Fail("ListConnections") },
		"virar a padrão":    func(e env) { e.db.Fail("UpdateConnection") },
		"ler a conta feita": func(e env) { e.db.Fail("GetConnection") },
	} {
		e := setup(t)
		first := e.connect(t, connections.Request{Token: "tok-ana"})
		fail(e)
		if _, err := e.conns.Create(ctx, e.Ana, req); err == nil || strings.Contains(err.Error(), "tok-") {
			t.Errorf("%s: %v", name, err)
		}
		list, _ := e.Store.ListConnections(ctx, e.Ana.ID)
		if len(list) != 1 || list[0].ID != first.ID || !list[0].Default {
			t.Errorf("%s: sobrou %+v", name, list)
		}
	}
	// Se nem desfazer der certo, fica no log para o administrador.
	e := setup(t)
	e.vault.fail = "write"
	e.db.Fail("DeleteConnection")
	if _, err := e.conns.Create(ctx, e.Ana, req); !errors.Is(err, cp.ErrSecretsUnavailable) || !strings.Contains(e.logs.String(), "ficou sem token") {
		t.Errorf("%v %s", err, e.logs)
	}
	e = setup(t)
	e.db.Fail("GetConnection", "DeleteConnection")
	if _, err := e.conns.Create(ctx, e.Ana, req); err == nil || !strings.Contains(e.logs.String(), "pela metade") {
		t.Errorf("%v %s", err, e.logs)
	}
}

func TestAlterarConta(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	other := e.connect(t, connections.Request{Token: "tok-robo", Name: "Robô"})
	c := e.connect(t, connections.Request{Token: "tok-ana"})
	update := func(p connections.Patch) (cp.Connection, error) { return e.conns.Update(ctx, e.Ana, c.ID, p) }

	got, err := update(connections.Patch{Name: new("Trabalho"), Scopes: &[]string{"acme"}, Default: new(true)})
	if err != nil || got.ID != c.ID || got.Name != "Trabalho" || !got.Default || strings.Join(got.Scopes, "") != "acme" || e.token(t, c.ID) != "tok-ana" {
		t.Fatalf("sem token: %+v %v", got, err)
	}
	if o, _ := e.Store.GetConnection(ctx, other.ID); o.Default {
		t.Error("duas padrões no mesmo servidor")
	}
	if got, err = update(connections.Patch{Name: new("")}); err != nil || got.Name != "ana em gitlab.com" {
		t.Errorf("nome vazio volta ao automático: %+v %v", got, err)
	}
	// Um token novo da mesma pessoa troca sem perguntar.
	if _, err := update(connections.Patch{Token: new("tok-ANA")}); err != nil || e.token(t, c.ID) != "tok-ANA" {
		t.Errorf("trocar o token: %v", err)
	}
	// De outra pessoa ou servidor, só com a confirmação.
	robot := connections.Patch{Token: new("tok-robo")}
	if _, err := update(robot); !errors.Is(err, connections.ErrIdentityChange) || e.token(t, c.ID) != "tok-ANA" {
		t.Errorf("outra pessoa sem confirmar: %v", err)
	}
	robot.Confirm = true
	if got, err := update(robot); err != nil || got.ID != c.ID || got.Username != "robo" || e.token(t, c.ID) != "tok-robo" {
		t.Errorf("outra pessoa: %+v %v", got, err)
	}
	// O token guardado nunca vai a outro endereço.
	e.code.bases = nil
	move := connections.Patch{BaseURL: new("https://git.example.com"), Confirm: true}
	if _, err := update(move); !errors.Is(err, cp.ErrInvalidInput) || len(e.code.bases) != 0 {
		t.Errorf("endereço novo sem token: %v %v", err, e.code.bases)
	}
	move.Token = new("tok-robo")
	if got, err := update(move); err != nil || got.BaseURL != "https://git.example.com" || !got.Default {
		t.Errorf("endereço novo: %+v %v", got, err)
	}

	for name, c := range map[string]struct {
		user  cp.User
		patch connections.Patch
		want  error
	}{
		"de outra pessoa":   {e.Bia, connections.Patch{Name: new("x")}, cp.ErrNotFound},
		"do admin":          {e.Admin, connections.Patch{Name: new("x")}, cp.ErrNotFound},
		"nome de outra":     {e.Ana, connections.Patch{Name: new("ANA em gitlab.com")}, cp.ErrConflict},
		"endereço inválido": {e.Ana, connections.Patch{BaseURL: new("x")}, cp.ErrInvalidInput},
		"alcance inválido":  {e.Ana, connections.Patch{Scopes: &[]string{"a b"}}, cp.ErrInvalidInput},
		"token vazio":       {e.Ana, connections.Patch{Token: new("")}, cp.ErrInvalidInput},
		"token recusado":    {e.Ana, connections.Patch{Token: new("ruim")}, scm.ErrUnauthorized},
	} {
		if _, err := e.conns.Update(ctx, c.user, other.ID, c.patch); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := e.conns.Update(ctx, e.Ana, "con-x", connections.Patch{}); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("a que não existe: %v", err)
	}

	audit, _ := e.Store.PageAudit(ctx, cp.PageQuery{Limit: 50})
	all := fmt.Sprintf("%+v", audit)
	if strings.Contains(all, "tok-") || !strings.Contains(all, "token trocado (era ANA em gitlab.com)") || !strings.Contains(all, "alcance acme") || !strings.Contains(all, "padrão=true") {
		t.Errorf("auditoria: %s", all)
	}
	if strings.Contains(e.logs.String(), "tok-") {
		t.Errorf("o token foi ao log: %s", e.logs)
	}
}

// Uma troca que para no meio nunca deixa um token agindo com a identidade errada.
func TestTrocarTokenComFalhas(t *testing.T) {
	ctx := context.Background()
	robot := connections.Patch{Token: new("tok-robo"), Confirm: true}
	for name, c := range map[string]struct {
		fail   func(env)
		usable bool
	}{
		"banco":              {func(e env) { e.db.Fail("UpdateConnection") }, true},
		"cofre":              {func(e env) { e.vault.fail = "write" }, true},
		"cofre e a reversão": {func(e env) { e.vault.fail = "write"; e.failUndo() }, false},
	} {
		e := setup(t)
		acc := e.connect(t, connections.Request{Token: "tok-ana"})
		c.fail(e)
		if _, err := e.conns.Update(ctx, e.Ana, acc.ID, robot); err == nil {
			t.Fatalf("%s: deveria falhar", name)
		}
		now, err := e.Store.GetConnection(ctx, acc.ID)
		if err != nil {
			t.Fatal(err)
		}
		token, err := e.sec.ConnectionToken(ctx, now)
		if err != nil || (token == "tok-ana") != c.usable || c.usable && now.Username != "ana" || !c.usable && token != "" {
			t.Errorf("%s: %+v com %q (%v)", name, now, token, err)
		}
	}
	e := setup(t)
	acc := e.connect(t, connections.Request{Token: "tok-ana"})
	e.db.Fail("ListConnections")
	if _, err := e.conns.Update(ctx, e.Ana, acc.ID, connections.Patch{Name: new("x")}); !errors.Is(err, storetest.ErrInjected) {
		t.Errorf("conferindo o nome: %v", err)
	}
}

// failUndo deixa o banco cair depois que a troca foi gravada.
func (e env) failUndo() { e.vault.KV = &fallsWith{KV: e.vault.KV, db: e.db}; e.vault.fail = "" }

type fallsWith struct {
	secrets.KV
	db *storetest.Faulty
}

func (f *fallsWith) Write(context.Context, string, map[string]string) error {
	f.db.Fail("GetConnection")
	return errors.New("cofre fora do ar")
}

func TestApagarConta(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	c := e.connect(t, connections.Request{Token: "tok-ana"})
	for name, user := range map[string]cp.User{"outra pessoa": e.Bia, "admin": e.Admin} {
		if _, err := e.conns.Delete(ctx, user, c.ID); !errors.Is(err, cp.ErrNotFound) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Com o cofre fora, a conta continua lá para apagar de novo.
	e.vault.fail = "delete"
	if _, err := e.conns.Delete(ctx, e.Ana, c.ID); !errors.Is(err, cp.ErrSecretsUnavailable) {
		t.Errorf("cofre fora do ar: %v", err)
	}
	e.vault.fail = ""
	e.db.Fail("DeleteConnection")
	if _, err := e.conns.Delete(ctx, e.Ana, c.ID); !errors.Is(err, storetest.ErrInjected) || e.token(t, c.ID) != "" {
		t.Errorf("banco fora do ar: %v", err)
	}
	e.db.Fail()
	if _, err := e.conns.Permissions(ctx, e.Ana, c.ID); err == nil || !strings.Contains(err.Error(), "troque o token") {
		t.Errorf("sem token: %v", err)
	}
	if _, err := e.conns.Delete(ctx, e.Ana, c.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.conns.Delete(ctx, e.Ana, c.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("apagar de novo: %v", err)
	}
}

func TestUsoEPermissoesDaConta(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	const repo = "https://gitlab.com/acme/api"
	main := e.connect(t, connections.Request{Token: "tok-ana"})
	robot := e.connect(t, connections.Request{Token: "tok-robo", Scopes: []string{"bots"}})
	sandbox := func(id, conn, repoURL, pool string, state cp.SandboxState) error {
		return e.Store.CreateSandbox(ctx, cp.Sandbox{ID: id, OwnerID: e.Ana.ID, Title: "T " + id, Blueprint: "linux", RepoURL: repoURL, ConnectionID: conn, Pool: pool, State: state}, cp.Quota{})
	}
	trigger := func(id, provider, conn, repoURL string) error {
		return e.Store.CreateTrigger(ctx, cp.Trigger{ID: id, Provider: provider, OwnerID: e.Ana.ID, Name: "N " + id, RepoURL: repoURL, ConnectionID: conn})
	}
	err := errors.Join(
		sandbox("s1", main.ID, repo, "", cp.StateRunning), sandbox("s2", robot.ID, repo, "", cp.StateSuspended),
		sandbox("s3", "", repo, "", cp.StateRunning), sandbox("s4", "", "", "", cp.StateRunning),
		sandbox("s5", main.ID, repo, "t1", cp.StateSuspended), sandbox("s6", main.ID, repo, "", cp.StateDeleting),
		trigger("t1", cp.ProviderGitLab, main.ID, repo), trigger("t2", cp.ProviderGitLab, "", "https://gitlab.com/bots/api.git"),
		trigger("t3", cp.ProviderSchedule, robot.ID, repo),
	)
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{main.ID: "s1 s3 t1", robot.ID: "s2 t2 t3"} {
		usage, err := e.conns.Usage(ctx, e.Ana, id)
		if err != nil {
			t.Fatal(err)
		}
		got := []string{}
		for _, s := range usage.Sandboxes {
			got = append(got, s.ID)
		}
		for _, tr := range usage.Triggers {
			if tr.Schedule != (tr.ID == "t3") {
				t.Errorf("%+v", tr)
			}
			got = append(got, tr.ID)
		}
		if strings.Join(got, " ") != want {
			t.Errorf("%s: %v, esperado %s", id, got, want)
		}
	}
	if report, err := e.conns.Permissions(ctx, e.Ana, robot.ID); err != nil || report.Kind != "classic" || strings.Join(e.code.repos, " ") != "bots/api" {
		t.Errorf("permissões: %+v %v %v", report, e.code.repos, err)
	}
	for _, id := range []string{main.ID, "con-x"} {
		if _, err := e.conns.Usage(ctx, e.Bia, id); !errors.Is(err, cp.ErrNotFound) {
			t.Errorf("uso, para outra pessoa: %v", err)
		}
		if _, err := e.conns.Permissions(ctx, e.Bia, id); !errors.Is(err, cp.ErrNotFound) {
			t.Errorf("permissões, para outra pessoa: %v", err)
		}
	}
	for _, method := range []string{"ListConnections", "ListSandboxes", "ListTriggers"} {
		e.db.Fail(method)
		if _, err := e.conns.Usage(ctx, e.Ana, main.ID); !errors.Is(err, storetest.ErrInjected) {
			t.Errorf("uso com %s: %v", method, err)
		}
		if _, err := e.conns.Permissions(ctx, e.Ana, main.ID); !errors.Is(err, storetest.ErrInjected) {
			t.Errorf("permissões com %s: %v", method, err)
		}
	}
	e.db.Fail()
	if err := e.sec.SetConnectionToken(ctx, main, "vencido"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.conns.Permissions(ctx, e.Ana, main.ID); !errors.Is(err, scm.ErrUnauthorized) {
		t.Errorf("token vencido: %v", err)
	}
	e.vault.fail = "read"
	if _, err := e.conns.Permissions(ctx, e.Ana, main.ID); !errors.Is(err, cp.ErrSecretsUnavailable) {
		t.Errorf("cofre fora do ar: %v", err)
	}
}

func TestContaDeUmRepositorio(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	main := e.connect(t, connections.Request{Token: "tok-ana"})
	robot := e.connect(t, connections.Request{Token: "tok-robo", Scopes: []string{"bots"}})
	for repo, want := range map[string]struct {
		id, reason string
		candidates int
	}{
		"https://gitlab.com/acme/api": {main.ID, "", 2},
		"https://gitlab.com/bots/api": {robot.ID, "", 2},
		"https://github.com/acme/api": {"", cp.AccountNone, 0},
		"":                            {"", cp.AccountNone, 0},
	} {
		got, err := e.conns.Match(ctx, e.Ana, connections.MatchQuery{RepoURL: repo})
		if err != nil || got.ConnectionID != want.id || got.Reason != want.reason || got.Candidates == nil || len(got.Candidates) != want.candidates {
			t.Errorf("%q: %+v %v", repo, got, err)
		}
	}
	if _, err := e.conns.Match(ctx, e.Ana, connections.MatchQuery{RepoURL: "x"}); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("endereço inválido: %v", err)
	}
	e.db.Fail("ListConnections")
	if _, err := e.conns.Match(ctx, e.Ana, connections.MatchQuery{RepoURL: "https://gitlab.com/a/b"}); !errors.Is(err, storetest.ErrInjected) {
		t.Errorf("banco fora do ar: %v", err)
	}
}

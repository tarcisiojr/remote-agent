package connections_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/connections"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/scm"
	"remote-agents/internal/controlplane/storetest"
)

const lab = "https://gitlab.com"

func only(entries ...string) *cp.RepoRule { return &cp.RepoRule{Only: entries} }

func (s *server) SearchRepositories(ctx context.Context, _, token string, q scm.RepoQuery) (scm.RepoPage, error) {
	switch {
	case s.slow:
		<-ctx.Done()
		return scm.RepoPage{}, errors.New("conexão cortada")
	case !strings.HasPrefix(token, "tok-"):
		return scm.RepoPage{}, scm.ErrUnauthorized
	}
	s.mu.Lock() // a busca de um membro faz várias perguntas juntas
	defer s.mu.Unlock()
	s.queries = append(s.queries, q)
	return s.found, nil
}

func TestBuscaDeRepositorios(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	e.Team(t, "web", map[*cp.User]cp.TeamRole{&e.Ana: cp.TeamMember})
	c := e.connect(t, connections.Request{Token: "tok-ana", Repositories: only("acme")})
	if err := cptest.SetTeamRepos(ctx, e.Store, "web", *only("gitlab.com/acme/site")); err != nil {
		t.Fatal(err)
	}
	// Um servidor não escolhe o endereço que a tela mostra nem o que ela abre.
	e.code.found = scm.RepoPage{Paths: []string{"acme/api", "acme/site", "outro/x", "<img src=x>/y", "../../etc", "", "a/%2e%2e"}, Next: 3}
	search := func(q connections.RepoSearch) string {
		t.Helper()
		got, err := e.conns.Repositories(ctx, e.Ana, c.ID, q)
		if err != nil {
			t.Fatal(err)
		}
		out, _ := json.Marshal(got)
		return string(out)
	}
	want := `{"items":[{"name":"gitlab.com/acme/api","url":"https://gitlab.com/acme/api","allowed":true},` +
		`{"name":"gitlab.com/acme/site","url":"https://gitlab.com/acme/site","allowed":true},` +
		`{"name":"gitlab.com/outro/x","url":"https://gitlab.com/outro/x","allowed":false}],"nextPage":3}`
	if got := search(connections.RepoSearch{Term: "  a ", Page: 2}); got != want {
		t.Errorf("resultado: %s", got)
	}
	if q := e.code.queries[0]; q.Term != "a" || q.Page != 2 {
		t.Errorf("busca: %+v", q)
	}
	if got := search(connections.RepoSearch{Page: 1, TeamID: "web"}); !strings.Contains(got, `/acme/api","allowed":false`) || !strings.Contains(got, `/acme/site","allowed":true`) {
		t.Errorf("com o time: %s", got)
	}
	e.code.found = scm.RepoPage{}
	if got := search(connections.RepoSearch{Page: 1}); got != `{"items":[],"nextPage":null}` {
		t.Errorf("nada encontrado: %s", got)
	}

	for name, run := range map[string]struct {
		user cp.User
		q    connections.RepoSearch
		want error
	}{
		"de outra pessoa":     {e.Bia, connections.RepoSearch{Page: 1}, cp.ErrNotFound},
		"nem quem administra": {e.Admin, connections.RepoSearch{Page: 1}, cp.ErrNotFound},
		"time alheio":         {e.Ana, connections.RepoSearch{Page: 1, TeamID: "outro"}, cp.ErrInvalidInput},
		"página zero":         {e.Ana, connections.RepoSearch{}, cp.ErrInvalidInput},
		"página distante":     {e.Ana, connections.RepoSearch{Page: 1001}, cp.ErrInvalidInput},
		"termo longo":         {e.Ana, connections.RepoSearch{Page: 1, Term: strings.Repeat("a", 101)}, cp.ErrInvalidInput},
		"termo invisível":     {e.Ana, connections.RepoSearch{Page: 1, Term: "a\u202eb"}, cp.ErrInvalidInput},
	} {
		if _, err := e.conns.Repositories(ctx, run.user, c.ID, run.q); !errors.Is(err, run.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// O que a pessoa procurou e achou não vai para os registros nem para a auditoria.
	audit, _ := e.Store.PageAudit(ctx, cp.PageQuery{Limit: 50})
	for _, entry := range audit {
		if strings.Contains(entry.Detail, "acme") {
			t.Errorf("auditoria: %+v", entry)
		}
	}
	if strings.Contains(e.logs.String(), "acme") {
		t.Errorf("registros: %s", e.logs)
	}
}

func TestBuscaComFalhas(t *testing.T) {
	e := setup(t)
	c := e.connect(t, connections.Request{Token: "tok-ana"})
	e.code.found = scm.RepoPage{Paths: []string{"acme/api"}}
	search := func(ctx context.Context) error {
		_, err := e.conns.Repositories(ctx, e.Ana, c.ID, connections.RepoSearch{Page: 1})
		return err
	}
	ctx := context.Background()
	e.code.slow = true
	short, cancel := context.WithTimeout(ctx, 10*time.Millisecond)
	defer cancel()
	var rejected *connections.RejectedError
	if err := search(short); !errors.As(err, &rejected) || !strings.Contains(err.Error(), "demorou demais") {
		t.Errorf("tempo esgotado: %v", err)
	}
	e.code.slow = false
	e.db.Fail("OrganizationRepos")
	if err := search(ctx); !errors.Is(err, storetest.ErrInjected) {
		t.Errorf("sem ler a lista: %v", err)
	}
	e.db.Fail()
	if err := e.sec.SetConnectionToken(ctx, c, "vencido"); err != nil {
		t.Fatal(err)
	}
	if err := search(ctx); !errors.As(err, &rejected) || !rejected.BadToken() {
		t.Errorf("token recusado: %v", err)
	}
	e.vault.fail = "read"
	if err := search(ctx); !errors.Is(err, cp.ErrSecretsUnavailable) {
		t.Errorf("cofre fora do ar: %v", err)
	}
	e.vault.recover()
	if err := e.sec.DeleteConnectionToken(ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	var missing *cp.AccountMissingError
	if err := search(ctx); !errors.As(err, &missing) || missing.Reason != cp.AccountTokenMissing {
		t.Errorf("sem token: %v", err)
	}
}

// change troca a lista de uma conta que está em "todos".
func change(r *cp.RepoRule) *cp.RepoRuleChange {
	return &cp.RepoRuleChange{All: r.All, Only: r.Only, Previous: cp.AllRepos}
}

func TestListaDaConta(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	if _, err := e.conns.Create(ctx, e.Ana, connections.Request{Provider: "gitlab", Token: "tok-ana"}); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("sem dizer os repositórios: %v", err)
	}
	if _, err := e.conns.Create(ctx, e.Ana, connections.Request{Provider: "gitlab", Token: "tok-ana", Repositories: only("https://github.com/acme")}); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("de outro servidor: %v", err)
	}
	c := e.connect(t, connections.Request{Token: "tok-ana", Repositories: only("acme/segredo", "gitlab.com/ACME/segredo")})
	if len(c.Repositories.Only) != 1 || c.Repositories.Only[0] != "gitlab.com/acme/segredo" {
		t.Fatalf("lista: %+v", c.Repositories)
	}
	update := func(p connections.Patch) (cp.Connection, error) {
		if now, err := e.Store.GetConnection(ctx, c.ID); err == nil && p.Repositories != nil {
			p.Repositories.Previous = now.Repositories
		}
		return e.conns.Update(ctx, e.Ana, c.ID, p)
	}

	// O que o pedido não diz fica como está: nada reabre a lista por engano.
	for name, p := range map[string]connections.Patch{
		"nome": {Name: new("Outra")}, "padrão": {Default: new(true)}, "token": {Token: new("tok-ana")},
	} {
		if got, err := update(p); err != nil || got.Repositories.All || len(got.Repositories.Only) != 1 {
			t.Errorf("%s: %+v %v", name, got.Repositories, err)
		}
	}
	moved := connections.Patch{BaseURL: new("https://git.example.com"), Token: new("tok-ana"), Confirm: true}
	if _, err := update(moved); !errors.Is(err, cp.ErrInvalidInput) || !strings.Contains(err.Error(), "endereço antigo") {
		t.Errorf("servidor novo com a lista do antigo: %v", err)
	}
	if _, err := update(connections.Patch{Repositories: change(only("https://github.com/x/y"))}); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("lista inválida: %v", err)
	}
	if got, err := update(connections.Patch{Repositories: change(only())}); err != nil || got.Repositories.All || len(got.Repositories.Only) != 0 {
		t.Errorf("fechar: %+v %v", got, err)
	}
	moved.Repositories = change(only("acme"))
	if got, err := update(moved); err != nil || got.Repositories.Only[0] != "git.example.com/acme" {
		t.Errorf("servidor e lista novos: %+v %v", got, err)
	}
	if got, err := update(connections.Patch{Repositories: change(&cp.RepoRule{All: true})}); err != nil || !got.Repositories.All {
		t.Errorf("abrir: %+v %v", got, err)
	}
	// Outra aba, com a lista que já não vale, não a reabre nem fecha.
	stale := connections.Patch{Repositories: &cp.RepoRuleChange{All: true, Previous: *only("gitlab.com/x")}}
	if _, err := e.conns.Update(ctx, e.Ana, c.ID, stale); !errors.Is(err, cp.ErrRepoRuleChanged) {
		t.Errorf("lista que mudou no meio: %v", err)
	}
	// A conta é pessoal: a auditoria diz quantos, e não quais.
	audit, _ := e.Store.PageAudit(ctx, cp.PageQuery{Limit: 50})
	details := ""
	for _, a := range audit {
		details += a.Detail + "\n"
	}
	if strings.Contains(details, "segredo") || !strings.Contains(details, "repositórios=só 1") || !strings.Contains(details, "repositórios=só 0 (era só 1)") || !strings.Contains(details, "repositórios=todos (era só 1)") {
		t.Errorf("auditoria: %s", details)
	}
}

func TestImpactoDaListaDaConta(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	c := e.connect(t, connections.Request{Token: "tok-ana"})
	for id, repo := range map[string]string{"api": lab + "/acme/api", "site": lab + "/acme/site", "fora": lab + "/outro/x"} {
		err := errors.Join(
			e.Store.CreateSandbox(ctx, cp.Sandbox{ID: "sbx-" + id, OwnerID: e.Ana.ID, RepoURL: repo, ConnectionID: c.ID, State: cp.StateRunning}, cp.Quota{}),
			e.Store.CreateTrigger(ctx, cp.Trigger{ID: "trg-" + id, OwnerID: e.Ana.ID, Provider: cp.ProviderGitLab, RepoURL: repo, ConnectionID: c.ID}),
		)
		if err != nil {
			t.Fatal(err)
		}
	}
	impact := func(rule *cp.RepoRule) (int, int) {
		t.Helper()
		got, err := e.conns.Impact(ctx, e.Ana, c.ID, *rule)
		if err != nil || got.Sandboxes == nil || got.Triggers == nil {
			t.Fatalf("%+v %v", got, err)
		}
		return len(got.Sandboxes), len(got.Triggers)
	}
	for name, tt := range map[string]struct {
		rule *cp.RepoRule
		want int
	}{"todos": {&cp.AllRepos, 0}, "o grupo": {only("acme"), 1}, "um": {only("acme/api"), 2}, "nenhum": {only(), 3}} {
		if sandboxes, triggers := impact(tt.rule); sandboxes != tt.want || triggers != tt.want {
			t.Errorf("%s: %d %d", name, sandboxes, triggers)
		}
	}
	// O que já está fora não conta de novo.
	if _, err := e.conns.Update(ctx, e.Ana, c.ID, connections.Patch{Repositories: change(only("acme"))}); err != nil {
		t.Fatal(err)
	}
	if sandboxes, _ := impact(only("acme/api")); sandboxes != 1 {
		t.Errorf("só o que muda: %d", sandboxes)
	}
	// As permissões do token só são sondadas onde a conta pode trabalhar.
	if _, err := e.conns.Permissions(ctx, e.Ana, c.ID); err != nil || len(e.code.repos) != 2 {
		t.Errorf("sondados: %q %v", e.code.repos, err)
	}
	if _, err := e.conns.Impact(ctx, e.Bia, c.ID, cp.AllRepos); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("de outra pessoa: %v", err)
	}
	if _, err := e.conns.Impact(ctx, e.Ana, c.ID, *only("x y")); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("lista inválida: %v", err)
	}
	e.db.Fail("ListSandboxes")
	if _, err := e.conns.Impact(ctx, e.Ana, c.ID, cp.AllRepos); !errors.Is(err, storetest.ErrInjected) {
		t.Errorf("banco fora do ar: %v", err)
	}
}

func TestCorrespondenciaDizQuemRecusa(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	e.Team(t, "web", map[*cp.User]cp.TeamRole{&e.Ana: cp.TeamMember})
	c := e.connect(t, connections.Request{Token: "tok-ana", Repositories: only("acme")})
	if err := cptest.SetTeamRepos(ctx, e.Store, "web", *only()); err != nil {
		t.Fatal(err)
	}
	for name, tt := range map[string]struct{ repo, team, conn, blocked, reason string }{
		"liberado":        {lab + "/acme/api", "", "", "", ""},
		"o time recusa":   {lab + "/acme/api", "web", "", "o time não deixa", ""},
		"a conta recusa":  {lab + "/outro/x", "", "", "a conta de código não está liberada", cp.AccountRefused},
		"conta escolhida": {lab + "/outro/x", "", c.ID, "a conta de código não está liberada", cp.AccountRefused},
		"sem conta":       {"https://github.com/a/b", "", "", "", cp.AccountNone},
	} {
		got, err := e.conns.Match(ctx, e.Ana, connections.MatchQuery{RepoURL: tt.repo, TeamID: tt.team, ConnectionID: tt.conn})
		if err != nil || got.Reason != tt.reason || !strings.HasPrefix(got.Blocked, tt.blocked) || (got.Blocked == "") != (tt.blocked == "") {
			t.Errorf("%s: %+v %v", name, got, err)
		}
	}
	if _, err := e.conns.Match(ctx, e.Ana, connections.MatchQuery{RepoURL: lab + "/acme/api", TeamID: "alheio"}); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("time alheio: %v", err)
	}
	e.db.Fail("OrganizationRepos")
	if _, err := e.conns.Match(ctx, e.Ana, connections.MatchQuery{RepoURL: lab + "/acme/api"}); !errors.Is(err, storetest.ErrInjected) {
		t.Errorf("sem ler a lista: %v", err)
	}
}

package connections_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/connections"
	"remote-agents/internal/controlplane/scm"
	"remote-agents/internal/controlplane/storetest"
)

// robotToken é um token que não pode aparecer em lugar nenhum além do cofre.
const robotToken = "tok-acme-bot"

type teamEnv struct {
	env
	web *connections.Service
}

// setupTeam tem o time web, com a Bia de maintainer e a Ana de membro, e as
// contas de time ligadas na organização.
func setupTeam(t *testing.T) *teamEnv {
	t.Helper()
	e := &teamEnv{env: setup(t)}
	e.policy(t, cp.TeamPolicy{TeamAccounts: true})
	e.Team(t, "web", map[*cp.User]cp.TeamRole{&e.Ana: cp.TeamMember, &e.Bia: cp.TeamMaintainer})
	e.web = e.conns.Team("web")
	return e
}

func (e *teamEnv) policy(t *testing.T, p cp.TeamPolicy) {
	t.Helper()
	if err := e.Store.SetOrganization(context.Background(), cp.Organization{Name: "Acme", Policy: p}); err != nil {
		t.Fatal(err)
	}
}

func robot(repos *cp.RepoRule) connections.Request {
	return connections.Request{Provider: cp.ProviderGitLab, Name: "Robô", Token: robotToken, Repositories: repos}
}

func (e *teamEnv) robot(t *testing.T, repos *cp.RepoRule) cp.Connection {
	t.Helper()
	c, err := e.web.Create(context.Background(), e.Bia, robot(repos))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func (e *teamEnv) audit(t *testing.T) string {
	t.Helper()
	list, err := e.Store.PageAudit(context.Background(), cp.PageQuery{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	out, _ := json.Marshal(list)
	return string(out)
}

func TestContaDoTimeDoCadastroAoFim(t *testing.T) {
	e := setupTeam(t)
	ctx := context.Background()
	c := e.robot(t, only("acme", "acme/site"))
	if c.TeamID != "web" || c.OwnerID != "" || c.CreatedBy != e.Bia.ID || c.Username != "acme-bot" || !c.Default || e.token(t, c.ID) != robotToken {
		t.Fatalf("%+v", c)
	}
	if got := e.audit(t); !strings.Contains(got, "team.connection_create") || !strings.Contains(got, "[gitlab.com/acme gitlab.com/acme/site]") {
		t.Errorf("a auditoria deveria trazer a lista por extenso: %s", got)
	}

	// Só quem cuida das contas sabe quem cadastrou; ninguém recebe o token.
	for who, want := range map[*cp.User]string{&e.Ana: "", &e.Bia: "Bia", &e.Admin: "Bia"} {
		got, err := e.web.Accounts(ctx, *who)
		if err != nil || len(got.Items) != 1 || got.Items[0].CreatedBy != want || !got.Rules.Enabled || got.Rules.AnyRepo {
			t.Errorf("%s: %+v %v", who.Name, got, err)
		}
		if out, _ := json.Marshal(got); strings.Contains(string(out), robotToken) || strings.Contains(string(out), e.Bia.ID) {
			t.Errorf("%s recebeu demais: %s", who.Name, out)
		}
	}

	name, token := "Robô novo", "tok-acme-bot"
	next, err := e.web.Update(ctx, e.Bia, c.ID, connections.Patch{Name: &name, Token: &token, Repositories: &cp.RepoRuleChange{Only: []string{"acme/site"}, Previous: c.Repositories}})
	if err != nil || next.ID != c.ID || next.Name != name || next.TeamID != "web" {
		t.Fatalf("%+v %v", next, err)
	}
	other := "tok-outro-bot"
	if _, err := e.web.Update(ctx, e.Bia, c.ID, connections.Patch{Token: &other}); !errors.Is(err, connections.ErrIdentityChange) {
		t.Errorf("trocar de usuário sem confirmar: %v", err)
	}
	if _, err := e.web.Delete(ctx, e.Bia, c.ID); err != nil || e.token(t, c.ID) != "" {
		t.Errorf("apagar: %v", err)
	}
	all := e.audit(t)
	for _, want := range []string{"team.connection_update", "team.connection_delete"} {
		if !strings.Contains(all, want) {
			t.Errorf("sem %s: %s", want, all)
		}
	}
	if strings.Contains(all, robotToken) || strings.Contains(e.logs.String(), robotToken) {
		t.Error("o token foi parar na auditoria ou nos registros")
	}
}

// Uma conta só é achada pelo titular dela, mesmo por quem pode mexer nas duas.
func TestContaPessoalEDoTimeNaoSeMisturam(t *testing.T) {
	e := setupTeam(t)
	ctx := context.Background()
	bot := e.robot(t, only("acme"))
	mine, err := e.conns.Create(ctx, e.Bia, connections.Request{Provider: cp.ProviderGitLab, Token: "tok-bia", Repositories: &cp.AllRepos})
	if err != nil {
		t.Fatal(err)
	}
	e.Team(t, "dados", map[*cp.User]cp.TeamRole{&e.Bia: cp.TeamMaintainer})
	for name, c := range map[string]struct {
		conns *connections.Service
		id    string
	}{"a do time pela pessoal": {e.conns, bot.ID}, "a pessoal pelo time": {e.web, mine.ID}, "a de outro time": {e.conns.Team("dados"), bot.ID}} {
		_, err1 := c.conns.Update(ctx, e.Bia, c.id, connections.Patch{})
		_, err2 := c.conns.Permissions(ctx, e.Bia, c.id)
		_, err3 := c.conns.Usage(ctx, e.Bia, c.id)
		_, err4 := c.conns.Repositories(ctx, e.Bia, c.id, connections.RepoSearch{Page: 1})
		_, err5 := c.conns.Impact(ctx, e.Bia, c.id, cp.RepoRule{})
		_, err6 := c.conns.Delete(ctx, e.Bia, c.id)
		for i, err := range []error{err1, err2, err3, err4, err5, err6} {
			if !errors.Is(err, cp.ErrNotFound) {
				t.Errorf("%s, operação %d: %v", name, i, err)
			}
		}
	}
	if list, err := e.conns.List(ctx, e.Bia); err != nil || len(list) != 1 || list[0].ID != mine.ID {
		t.Errorf("a lista pessoal: %+v %v", list, err)
	}
}

func TestCadastroRecusadoNoTime(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		org  cp.TeamPolicy
		who  func(e *teamEnv) cp.User
		req  connections.Request
		want error
	}{
		"membro":               {cp.TeamPolicy{TeamAccounts: true}, func(e *teamEnv) cp.User { return e.Ana }, robot(only("acme")), cp.ErrNotFound},
		"desligado":            {cp.TeamPolicy{}, func(e *teamEnv) cp.User { return e.Bia }, robot(only("acme")), cp.ErrTeamAccountsOff},
		"desligado, admin":     {cp.TeamPolicy{}, func(e *teamEnv) cp.User { return e.Admin }, robot(only("acme")), cp.ErrTeamAccountsOff},
		"todos os da conta":    {cp.TeamPolicy{TeamAccounts: true}, func(e *teamEnv) cp.User { return e.Bia }, robot(&cp.AllRepos), cp.ErrInvalidInput},
		"sem dizer a lista":    {cp.TeamPolicy{TeamAccounts: true}, func(e *teamEnv) cp.User { return e.Bia }, robot(nil), cp.ErrInvalidInput},
		"todos, com permissão": {cp.TeamPolicy{TeamAccounts: true, TeamAccountsAnyRepo: true}, func(e *teamEnv) cp.User { return e.Bia }, robot(&cp.AllRepos), nil},
	} {
		t.Run(name, func(t *testing.T) {
			e := setupTeam(t)
			e.policy(t, c.org)
			if _, err := e.web.Create(ctx, c.who(e), c.req); !errors.Is(err, c.want) {
				t.Errorf("%v", err)
			}
		})
	}
	e := setupTeam(t)
	c := e.robot(t, only("acme"))
	if _, err := e.web.Update(ctx, e.Bia, c.ID, connections.Patch{Repositories: &cp.RepoRuleChange{All: true, Only: []string{}, Previous: c.Repositories}}); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("abrir a lista depois: %v", err)
	}
	if _, err := e.web.Create(ctx, e.Bia, robot(only("acme"))); !errors.Is(err, cp.ErrConflict) || !strings.Contains(err.Error(), "o time já tem") {
		t.Errorf("nome repetido: %v", err)
	}
	for i := 1; i < cp.MaxTeamConnections; i++ {
		req := robot(only("acme"))
		req.Name = fmt.Sprintf("Robô %d", i)
		if _, err := e.web.Create(ctx, e.Bia, req); err != nil {
			t.Fatal(err)
		}
	}
	req := robot(only("acme"))
	req.Name = "Demais"
	if _, err := e.web.Create(ctx, e.Bia, req); !errors.Is(err, cp.ErrConflict) || !strings.Contains(err.Error(), "por time") {
		t.Errorf("além do limite: %v", err)
	}
	e.code.down = true
	if _, err := e.web.Create(ctx, e.Bia, req); err == nil || strings.Contains(err.Error(), robotToken) {
		t.Errorf("servidor fora do ar: %v", err)
	}
}

// Pôr no time a conta pessoal de alguém pede confirmação.
func TestContaPessoalDeAlguemPedeConfirmacao(t *testing.T) {
	e := setupTeam(t)
	ctx := context.Background()
	e.connect(t, connections.Request{Token: "tok-ana"})
	req := robot(only("acme"))
	req.Token = "tok-ana"
	if _, err := e.web.Create(ctx, e.Bia, req); !errors.Is(err, connections.ErrPersonalAccount) {
		t.Fatalf("sem confirmar: %v", err)
	}
	req.Confirm = true
	if _, err := e.web.Create(ctx, e.Bia, req); err != nil {
		t.Fatalf("confirmada: %v", err)
	}
	req = robot(only("acme"))
	req.Name = "Outro"
	bot, err := e.web.Create(ctx, e.Bia, req)
	if err != nil {
		t.Fatal(err)
	}
	token := "tok-ana"
	if _, err := e.web.Update(ctx, e.Bia, bot.ID, connections.Patch{Token: &token}); !errors.Is(err, connections.ErrPersonalAccount) {
		t.Errorf("a troca pela conta de alguém precisa dizer isso: %v", err)
	}
	if _, err := e.web.Update(ctx, e.Bia, bot.ID, connections.Patch{Token: &token, Confirm: true}); err != nil {
		t.Errorf("a troca confirmada: %v", err)
	}
	// Renovar o token da mesma conta não pergunta de novo.
	if _, err := e.web.Update(ctx, e.Bia, bot.ID, connections.Patch{Token: &token}); err != nil {
		t.Errorf("token novo da mesma conta: %v", err)
	}
	e.db.Fail("PersonalConnectionExists")
	if _, err := e.web.Create(ctx, e.Bia, robot(only("acme"))); !errors.Is(err, storetest.ErrInjected) {
		t.Errorf("sem saber de quem é, não cadastra: %v", err)
	}
}

// O membro não descobre, nem pelo que volta nem pelo que se pergunta ao
// servidor, que existe um repositório fora da lista.
func TestBuscaDoMembroNaoRevelaOQueEstaFora(t *testing.T) {
	e := setupTeam(t)
	ctx := context.Background()
	c := e.robot(t, only("acme/api", "acme/site"))
	hidden := scm.RepoPage{Paths: []string{"acme/api", "acme/segredo", "outro/api"}, Next: 2}
	search := func(who cp.User, term string) (string, []scm.RepoQuery) {
		t.Helper()
		e.code.queries = nil
		got, err := e.web.Repositories(ctx, who, c.ID, connections.RepoSearch{Term: term, Page: 1})
		if err != nil {
			t.Fatal(err)
		}
		out, _ := json.Marshal(got)
		slices.SortFunc(e.code.queries, func(a, b scm.RepoQuery) int { return strings.Compare(a.Term, b.Term) })
		return string(out), e.code.queries
	}
	e.code.found = hidden
	if got, _ := search(e.Bia, "segredo"); !strings.Contains(got, "acme/segredo") || !strings.Contains(got, `"nextPage":2`) {
		t.Errorf("quem cuida da conta vê tudo: %s", got)
	}
	const nothing = `{"items":[],"nextPage":null}`
	exists, asked := search(e.Ana, "segredo")
	absent, askedToo := search(e.Ana, "não existe")
	if exists != nothing || absent != nothing || !slices.Equal(asked, askedToo) {
		t.Errorf("existir fez diferença: %s %v, %s %v", exists, asked, absent, askedToo)
	}
	if want := []scm.RepoQuery{{Term: "acme/api", Page: 1}, {Term: "acme/site", Page: 1}}; !slices.Equal(asked, want) {
		t.Errorf("a pergunta deveria sair só da lista: %v", asked)
	}
	if got, _ := search(e.Ana, "API"); got != `{"items":[{"name":"gitlab.com/acme/api","url":"https://gitlab.com/acme/api","allowed":true}],"nextPage":null}` {
		t.Errorf("o liberado: %s", got)
	}

	// Escolher o que está fora responde igual, exista ou não.
	messages := map[string]bool{}
	for _, path := range []string{"acme/segredo", "acme/nao-existe"} {
		m, err := e.conns.Match(ctx, e.Ana, connections.MatchQuery{RepoURL: lab + "/" + path, TeamID: "web", ConnectionID: c.ID})
		if err != nil || len(m.Candidates) != 0 || m.ConnectionID != "" {
			t.Errorf("%s: %+v %v", path, m, err)
		}
		messages[strings.ReplaceAll(m.Blocked, path, "X")] = true
	}
	if len(messages) != 1 {
		t.Errorf("mensagens diferentes: %v", messages)
	}

	e.code.slow = true
	short, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := e.web.Repositories(short, e.Ana, c.ID, connections.RepoSearch{Page: 1}); err == nil || strings.Contains(err.Error(), "conexão cortada") {
		t.Errorf("a falha repassa o que o servidor disse: %v", err)
	}
}

func TestBuscaDoMembroNumaListaLonga(t *testing.T) {
	e := setupTeam(t)
	entries := []string{}
	for i := range 30 {
		entries = append(entries, fmt.Sprintf("acme/r%d", i), fmt.Sprintf("dados/r%d", i))
	}
	entries = append(entries, "acme/grupo", "sozinho")
	c := e.robot(t, only(entries...))
	e.code.found = scm.RepoPage{Paths: []string{"acme/R1", "acme/grupo/site"}, Next: 2}
	all, err := e.web.Repositories(context.Background(), e.Ana, c.ID, connections.RepoSearch{Page: 1})
	if err != nil || len(e.code.queries) != 3 {
		t.Errorf("deveria perguntar pelos grupos: %v %v", e.code.queries, err)
	}
	// A página do servidor não trouxe quase nada: o resto vem da própria lista, sem
	// repetir e sem oferecer um grupo como se fosse um repositório.
	names := map[string]bool{}
	for _, r := range all.Items {
		names[r.Name] = true
	}
	if len(all.Items) != 61 || !names["gitlab.com/dados/r29"] || !names["gitlab.com/acme/grupo/site"] || names["gitlab.com/acme/grupo"] || names["gitlab.com/sozinho"] {
		t.Errorf("a lista inteira: %d %v", len(all.Items), names)
	}
	if got, err := e.web.Repositories(context.Background(), e.Ana, c.ID, connections.RepoSearch{Term: "dados/r29", Page: 1}); err != nil || len(got.Items) != 1 || got.Items[0].URL != lab+"/dados/r29" {
		t.Errorf("pelo termo: %+v %v", got, err)
	}
	// Com "todos" permitido, uma pergunta sem o termo; retirada a permissão, nada.
	e.policy(t, cp.TeamPolicy{TeamAccounts: true, TeamAccountsAnyRepo: true})
	req := robot(&cp.AllRepos)
	req.Name = "Aberto"
	open, err := e.web.Create(context.Background(), e.Bia, req)
	if err != nil {
		t.Fatal(err)
	}
	e.code.queries, e.code.found = nil, scm.RepoPage{Paths: []string{"acme/api"}}
	got, err := e.web.Repositories(context.Background(), e.Ana, open.ID, connections.RepoSearch{Term: "api", Page: 1})
	if err != nil || len(got.Items) != 1 || !slices.Equal(e.code.queries, []scm.RepoQuery{{Page: 1}}) {
		t.Errorf("%+v %v %v", got, e.code.queries, err)
	}
	// Desligadas, o token do robô não é usado nem para procurar.
	e.policy(t, cp.TeamPolicy{})
	e.code.queries = nil
	for _, who := range []cp.User{e.Ana, e.Bia} {
		if _, err := e.web.Repositories(context.Background(), who, c.ID, connections.RepoSearch{Page: 1}); !errors.Is(err, cp.ErrTeamAccountsOff) || len(e.code.queries) != 0 {
			t.Errorf("desligadas: %v %v", err, e.code.queries)
		}
	}
	e.policy(t, cp.TeamPolicy{TeamAccounts: true})
	if got, err := e.web.Repositories(context.Background(), e.Ana, open.ID, connections.RepoSearch{Page: 1}); err != nil || len(got.Items) != 0 {
		t.Errorf("sem a permissão: %+v %v", got, err)
	}
}

func TestOQueUsaAContaDoTime(t *testing.T) {
	e := setupTeam(t)
	ctx := context.Background()
	c := e.robot(t, only("acme"))
	for _, sb := range []cp.Sandbox{
		{ID: "sbx-1", TeamID: "web", ConnectionID: c.ID, Title: "Ajuste", RepoURL: lab + "/acme/api"},
		{ID: "sbx-2", TeamID: "web", RepoURL: lab + "/acme/api"},
		{ID: "sbx-3", RepoURL: lab + "/acme/api"},
		{ID: "sbx-4", TeamID: "web", ConnectionID: c.ID, RepoURL: lab + "/acme/api", Pool: "trg-1"},
	} {
		sb.OwnerID, sb.Blueprint, sb.State = e.Ana.ID, "linux-claude", cp.StateRunning
		if err := e.Store.CreateSandbox(ctx, sb, cp.Quota{}); err != nil {
			t.Fatal(err)
		}
	}
	for _, tr := range []cp.Trigger{
		{ID: "trg-1", Provider: cp.ProviderGitLab, TeamID: "web", ConnectionID: c.ID, RepoURL: lab + "/acme/site"},
		{ID: "trg-2", Provider: cp.ProviderSchedule, Name: "Toda manhã", TeamID: "web", ConnectionID: c.ID, RepoURL: lab + "/acme/api"},
		{ID: "trg-3", Provider: cp.ProviderGitLab, TeamID: "web", RepoURL: lab + "/acme/api"},
	} {
		tr.OwnerID, tr.Blueprint = e.Ana.ID, "linux-claude"
		if err := e.Store.CreateTrigger(ctx, tr); err != nil {
			t.Fatal(err)
		}
	}
	got, err := e.web.Usage(ctx, e.Bia, c.ID)
	if err != nil || len(got.Sandboxes) != 1 || got.Sandboxes[0].ID != "sbx-1" || got.Sandboxes[0].Owner != "Ana" ||
		len(got.Triggers) != 2 || got.Triggers[0].ID != "trg-1" || got.Triggers[0].Owner != "Ana" || !got.Triggers[1].Schedule {
		t.Errorf("uso: %+v %v", got, err)
	}
	if got, err := e.web.Impact(ctx, e.Bia, c.ID, *only("acme/site")); err != nil || len(got.Sandboxes) != 1 || len(got.Triggers) != 1 {
		t.Errorf("impacto: %+v %v", got, err)
	}
	if _, err := e.web.Permissions(ctx, e.Bia, c.ID); err != nil || !slices.Equal(e.code.repos, []string{"acme/site", "acme/api"}) {
		t.Errorf("permissões: %v %v", e.code.repos, err)
	}
	for _, op := range []string{"ListSandboxes", "ListTriggers", "ListMembers"} {
		e.db.Fail(op)
		if _, err := e.web.Usage(ctx, e.Bia, c.ID); !errors.Is(err, storetest.ErrInjected) {
			t.Errorf("%s: %v", op, err)
		}
	}
}

func TestContaDoTimeNaEscolha(t *testing.T) {
	e := setupTeam(t)
	ctx := context.Background()
	c := e.robot(t, only("acme"))
	m, err := e.conns.Match(ctx, e.Ana, connections.MatchQuery{RepoURL: lab + "/acme/api", TeamID: "web"})
	if err != nil || m.ConnectionID != c.ID || len(m.Candidates) != 1 || m.Candidates[0].TeamID != "web" || m.Blocked != "" {
		t.Errorf("sem conta pessoal: %+v %v", m, err)
	}
	mine := e.connect(t, connections.Request{Token: "tok-ana"})
	if m, err := e.conns.Match(ctx, e.Ana, connections.MatchQuery{RepoURL: lab + "/acme/api", TeamID: "web"}); err != nil || m.ConnectionID != mine.ID || len(m.Candidates) != 2 {
		t.Errorf("com a pessoal: %+v %v", m, err)
	}
	if m, err := e.conns.Match(ctx, e.Ana, connections.MatchQuery{RepoURL: lab + "/acme/api"}); err != nil || len(m.Candidates) != 1 {
		t.Errorf("fora do time: %+v %v", m, err)
	}
	if m, err := e.conns.Match(ctx, e.Ana, connections.MatchQuery{RepoURL: lab + "/acme/api", TeamID: "web", Unattended: true}); err != nil || m.ConnectionID != c.ID || len(m.Candidates) != 2 {
		t.Errorf("num gatilho novo: %+v %v", m, err)
	}
	if m, err := e.conns.Match(ctx, e.Ana, connections.MatchQuery{RepoURL: lab + "/acme/api", TeamID: "web", Unattended: true, Existing: true}); err != nil || m.ConnectionID != mine.ID || len(m.Candidates) != 2 {
		t.Errorf("num gatilho que já existe: %+v %v", m, err)
	}
	e.policy(t, cp.TeamPolicy{})
	if m, err := e.conns.Match(ctx, e.Ana, connections.MatchQuery{RepoURL: lab + "/acme/api", TeamID: "web"}); err != nil || len(m.Candidates) != 1 {
		t.Errorf("desligado: %+v %v", m, err)
	}
}

// Apagar o time não deixa token no cofre; se o cofre não responde, o time fica.
func TestApagarOTimeLimpaOCofre(t *testing.T) {
	e := setupTeam(t)
	ctx := context.Background()
	c := e.robot(t, only("acme"))
	drop := func() error { return e.Store.DeleteTeam(ctx, "web") }
	e.vault.fail, e.vault.at = "delete", 0
	if err := e.conns.DropTeam(ctx, "web", drop); !errors.Is(err, cp.ErrSecretsUnavailable) {
		t.Fatalf("cofre fora do ar: %v", err)
	}
	if _, err := e.Store.GetTeam(ctx, "web"); err != nil {
		t.Fatalf("o time deveria ficar: %v", err)
	}
	e.vault.recover()
	e.db.Fail("TeamConnections")
	if err := e.conns.DropTeam(ctx, "web", drop); !errors.Is(err, storetest.ErrInjected) {
		t.Errorf("banco fora do ar: %v", err)
	}
	e.db.Fail()

	// Um cadastro no meio não deixa um token para trás.
	var wg sync.WaitGroup
	wg.Go(func() {
		req := robot(only("acme"))
		req.Name = "No meio"
		_, _ = e.web.Create(ctx, e.Bia, req)
	})
	err := e.conns.DropTeam(ctx, "web", drop)
	wg.Wait()
	if err != nil || e.token(t, c.ID) != "" {
		t.Errorf("%v", err)
	}
	if left := e.vault.paths(); len(left) != 0 {
		t.Errorf("ficaram no cofre: %v", left)
	}
}

func TestFalhasDoBancoNasContasDoTime(t *testing.T) {
	e := setupTeam(t)
	ctx := context.Background()
	c := e.robot(t, only("acme"))
	for _, op := range []string{"Organization", "GetTeam"} {
		e.db.Fail(op)
		_, err1 := e.web.Accounts(ctx, e.Bia)
		_, err2 := e.web.Create(ctx, e.Bia, robot(only("acme")))
		_, err3 := e.web.Repositories(ctx, e.Bia, c.ID, connections.RepoSearch{Page: 1})
		for i, err := range []error{err1, err2, err3} {
			if !errors.Is(err, storetest.ErrInjected) {
				t.Errorf("%s, operação %d: %v", op, i, err)
			}
		}
	}
	e.db.Fail("GetUser")
	if _, err := e.web.Accounts(ctx, e.Bia); !errors.Is(err, storetest.ErrInjected) {
		t.Errorf("quem cadastrou: %v", err)
	}
	e.db.Fail("TeamConnections")
	if _, err := e.web.Accounts(ctx, e.Bia); !errors.Is(err, storetest.ErrInjected) {
		t.Errorf("lista: %v", err)
	}
	e.db.Fail()
	if _, err := e.conns.Team("não existe").Create(ctx, e.Admin, robot(only("acme"))); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("time que não existe: %v", err)
	}
}

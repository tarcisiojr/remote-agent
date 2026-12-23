package connections_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/connections"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/github"
	"remote-agents/internal/controlplane/gitlab"
	"remote-agents/internal/controlplane/scm"
	"remote-agents/internal/controlplane/secrets"
	"remote-agents/internal/controlplane/storetest"
)

// oauthEnv é a plataforma com um servidor de código simulado e a aplicação dele.
type oauthEnv struct {
	env
	server    *cptest.OAuthServer
	app       connections.App
	rotations *scm.Rotations
	mu        sync.Mutex
	now       time.Time
	notices   []string
}

func (e *oauthEnv) clock() time.Time { e.mu.Lock(); defer e.mu.Unlock(); return e.now }

func (e *oauthEnv) pass(d time.Duration) { e.mu.Lock(); defer e.mu.Unlock(); e.now = e.now.Add(d) }

func (e *oauthEnv) told() []string { e.mu.Lock(); defer e.mu.Unlock(); return slices.Clone(e.notices) }

// start liga o serviço ao mesmo banco e cofre, como uma partida da plataforma.
func (e *oauthEnv) start() {
	provider := gitlab.Provider(e.server.URL, gitlab.NewWithHTTP(e.server.Client()))
	if e.server.GitHub {
		provider = github.Provider(e.server.URL, github.NewWithHTTP(e.server.Client()))
	}
	e.conns = connections.New(e.db, e.sec, scm.Registry{provider}, e.Svc, slog.New(slog.NewTextHandler(e.logs, nil)))
	e.conns.UseOAuth(connections.OAuthDeps{Callback: cptest.OAuthCallback, Rotations: e.rotations, Now: e.clock, Notify: func(userID, text string) {
		e.mu.Lock()
		defer e.mu.Unlock()
		e.notices = append(e.notices, userID+": "+text)
	}})
}

func setupOAuth(t *testing.T, onGitHub bool) *oauthEnv {
	t.Helper()
	e := &oauthEnv{server: cptest.NewOAuthServer(t, onGitHub), now: time.Now(), rotations: scm.NewRotations()}
	e.env = env{Env: cptest.Setup(t, nil, nil), vault: &vault{KV: secrets.NewMemory()}, logs: &bytes.Buffer{}}
	e.db, e.sec = storetest.NewFaulty(e.Store), secrets.NewStore(e.vault)
	e.start()
	req := connections.AppRequest{Provider: "gitlab", ClientID: cptest.OAuthClientID, ClientSecret: cptest.OAuthClientSecret}
	if onGitHub {
		req.Provider, req.Slug = "github", "acme-agentes"
	}
	var err error
	if e.app, err = e.conns.CreateApp(context.Background(), e.Admin, req); err != nil {
		t.Fatal(err)
	}
	return e
}

const session = "sessao-da-ana"

// authorize leva a pessoa até o servidor e de volta.
func (e *oauthEnv) authorize(t *testing.T, req connections.AuthorizeRequest, username string) (string, connections.Authorization) {
	t.Helper()
	ctx := context.Background()
	if req.ConnectionID == "" {
		req.AppID, req.Repositories = e.app.ID, &cp.AllRepos
	}
	started, err := e.conns.Authorize(ctx, e.Ana, session, req)
	if err != nil {
		t.Fatal(err)
	}
	state, code := e.server.Approve(t, started.URL, username)
	id, err := e.conns.Return(ctx, e.Ana, session, state, code)
	if err != nil {
		t.Fatal(err)
	}
	got, err := e.conns.Authorization(e.Ana, session, id)
	if err != nil {
		t.Fatal(err)
	}
	return id, got
}

func (e *oauthEnv) connected(t *testing.T, username string) cp.Connection {
	t.Helper()
	_, got := e.authorize(t, connections.AuthorizeRequest{}, username)
	if got.State != connections.AuthorizationConnected {
		t.Fatalf("%+v", got)
	}
	return *got.Connection
}

// use é o token que quem usa a conta recebe.
func (e *oauthEnv) use(t *testing.T, id string) (string, error) {
	t.Helper()
	c, err := e.Store.GetConnection(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return e.conns.ConnectionToken(context.Background(), c)
}

func (e *oauthEnv) mustUse(t *testing.T, id string) string {
	t.Helper()
	token, err := e.use(t, id)
	if err != nil || !e.server.Valid(token) {
		t.Fatalf("token %q: %v", token, err)
	}
	return token
}

// both roda o teste nos dois servidores.
func both(t *testing.T, test func(t *testing.T, e *oauthEnv)) {
	for name, onGitHub := range map[string]bool{"GitLab": false, "GitHub": true} {
		t.Run(name, func(t *testing.T) { test(t, setupOAuth(t, onGitHub)) })
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 400 {
		if ok() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("não aconteceu: " + what)
}

func TestConectarPelaAplicacao(t *testing.T) {
	both(t, func(t *testing.T, e *oauthEnv) {
		c := e.connected(t, "ana")
		if c.Auth != cp.AuthOAuth || c.Username != "ana" || !c.Default || c.BaseURL != e.server.URL || c.Reconnect != "" {
			t.Fatalf("%+v", c)
		}
		token := e.mustUse(t, c.ID)
		usage, err := e.conns.Options(context.Background())
		if err != nil || len(usage.Apps) != 1 || usage.Apps[0].ID != e.app.ID || usage.TokensOff {
			t.Errorf("opções: %+v %v", usage, err)
		}
		e.server.Life = 0 // a aplicação deixou de emitir tokens que vencem
		if _, got := e.authorize(t, connections.AuthorizeRequest{}, "bia"); got.State != connections.AuthorizationFailed || !strings.Contains(got.Message, "não vencem") {
			t.Errorf("sem validade: %+v", got)
		}
		eventually(t, "o token que não vence é revogado", func() bool { return slices.Equal(e.server.Live(), []string{"ana"}) })
		for _, secret := range []string{token, "renovacao-", "codigo-", cptest.OAuthClientSecret} {
			if strings.Contains(e.logs.String(), secret) {
				t.Errorf("o registro tem %q: %s", secret, e.logs)
			}
		}
	})
}

// A volta só vale uma vez, na sessão que a começou e enquanto não vence.
func TestVoltaDoServidor(t *testing.T) {
	e := setupOAuth(t, false)
	ctx := context.Background()
	start := func() (string, string) {
		t.Helper()
		started, err := e.conns.Authorize(ctx, e.Ana, session, connections.AuthorizeRequest{AppID: e.app.ID, Repositories: &cp.AllRepos})
		if err != nil {
			t.Fatal(err)
		}
		return e.server.Approve(t, started.URL, "ana")
	}
	state, code := start()
	if _, err := e.conns.Return(ctx, e.Bia, session, state, code); !errors.Is(err, connections.ErrAuthorizationOther) {
		t.Errorf("outra pessoa: %v", err)
	}
	if _, err := e.conns.Return(ctx, e.Ana, session, state, code); !errors.Is(err, connections.ErrAuthorizationExpired) {
		t.Errorf("depois de outra pessoa tentar, não vale mais: %v", err)
	}
	state, code = start()
	if _, err := e.conns.Return(ctx, e.Ana, "outra-sessao", state, code); !errors.Is(err, connections.ErrAuthorizationOther) {
		t.Errorf("outra sessão: %v", err)
	}
	state, code = start()
	e.pass(11 * time.Minute)
	if _, err := e.conns.Return(ctx, e.Ana, session, state, code); !errors.Is(err, connections.ErrAuthorizationExpired) {
		t.Errorf("vencida: %v", err)
	}
	for _, state := range []string{"", "inventado", strings.Repeat("0", 64)} {
		if _, err := e.conns.Return(ctx, e.Ana, session, state, "x"); !errors.Is(err, connections.ErrAuthorizationExpired) {
			t.Errorf("estado %q: %v", state, err)
		}
	}
	if len(e.server.Live()) != 0 {
		t.Errorf("nenhum código devia ter sido trocado: %v", e.server.Live())
	}

	state, _ = start()
	id, err := e.conns.Return(ctx, e.Ana, session, state, "")
	if got, _ := e.conns.Authorization(e.Ana, session, id); err != nil || got.State != connections.AuthorizationFailed || got.Connection != nil {
		t.Errorf("recusada pela pessoa: %+v %v", got, err)
	}
	if _, err := e.conns.Authorization(e.Bia, session, id); !errors.Is(err, connections.ErrAuthorizationExpired) {
		t.Errorf("o resultado é só de quem começou: %v", err)
	}
	state, code = start()
	if _, err := e.conns.Return(ctx, e.Ana, session, state, code); err != nil {
		t.Fatal(err)
	}
	if _, err := e.conns.Return(ctx, e.Ana, session, state, code); !errors.Is(err, connections.ErrAuthorizationExpired) {
		t.Errorf("segunda volta: %v", err)
	}
	if list, _ := e.conns.List(ctx, e.Ana); len(list) != 1 {
		t.Errorf("contas: %+v", list)
	}

	// A sexta aberta tira a primeira.
	first, code := start()
	for range 5 {
		e.pass(time.Second)
		start()
	}
	if _, err := e.conns.Return(ctx, e.Ana, session, first, code); !errors.Is(err, connections.ErrAuthorizationExpired) {
		t.Errorf("a mais antiga devia ter saído: %v", err)
	}
}

func TestAutorizacaoRecusadaAntesDeSair(t *testing.T) {
	e := setupOAuth(t, false)
	ctx := context.Background()
	auditor := e.Ana
	auditor.Role = cp.RoleAuditor
	mine := e.connected(t, "ana")
	ok := connections.AuthorizeRequest{AppID: e.app.ID, Repositories: &cp.AllRepos}
	named := ok
	named.Name = strings.ToUpper(mine.Name)
	for name, c := range map[string]struct {
		user cp.User
		req  connections.AuthorizeRequest
		want error
	}{
		"quem não opera":     {auditor, ok, cp.ErrForbidden},
		"sem aplicação":      {e.Ana, connections.AuthorizeRequest{AppID: "nada", Repositories: &cp.AllRepos}, cp.ErrInvalidInput},
		"sem repositórios":   {e.Ana, connections.AuthorizeRequest{AppID: e.app.ID}, cp.ErrInvalidInput},
		"nome repetido":      {e.Ana, named, cp.ErrConflict},
		"conta de outro":     {e.Bia, connections.AuthorizeRequest{ConnectionID: mine.ID}, cp.ErrNotFound},
		"conta que não há":   {e.Ana, connections.AuthorizeRequest{ConnectionID: "nada"}, cp.ErrNotFound},
		"administrar não dá": {e.Admin, connections.AuthorizeRequest{ConnectionID: mine.ID}, cp.ErrNotFound},
	} {
		if _, err := e.conns.Authorize(ctx, c.user, session, c.req); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	e.vault.fail = "read"
	if _, err := e.conns.Authorize(ctx, e.Ana, session, ok); !errors.Is(err, cp.ErrSecretsUnavailable) {
		t.Errorf("cofre fora do ar: %v", err)
	}
	e.vault.recover()
	for _, method := range []string{"CodeApps", "ListConnections"} {
		e.db.Fail(method)
		if _, err := e.conns.Authorize(ctx, e.Ana, session, ok); !errors.Is(err, storetest.ErrInjected) {
			t.Errorf("%s: %v", method, err)
		}
		e.db.Fail()
	}
}

// Uma conta por token passa para a aplicação sem deixar de ser a mesma, e trocar
// de usuário pede confirmação.
func TestMigrarParaAAplicacao(t *testing.T) {
	both(t, func(t *testing.T, e *oauthEnv) {
		ctx := context.Background()
		c := cp.Connection{ID: "con-antiga", OwnerID: e.Ana.ID, Provider: e.app.Provider, Name: "Trabalho", BaseURL: e.server.URL, Username: "ana", Repositories: cp.AllRepos}
		if err := errors.Join(e.Store.CreateConnection(ctx, c, 0), e.sec.SetConnectionToken(ctx, c, "pat-da-ana")); err != nil {
			t.Fatal(err)
		}
		if token, err := e.use(t, c.ID); err != nil || token != "pat-da-ana" {
			t.Fatalf("por token: %q %v", token, err)
		}
		if err := e.Store.CreateSandbox(ctx, cp.Sandbox{ID: "s1", OwnerID: e.Ana.ID, Title: "T", Blueprint: "linux", RepoURL: e.server.URL + "/acme/api", ConnectionID: c.ID, State: cp.StateRunning}, cp.Quota{}); err != nil {
			t.Fatal(err)
		}
		_, got := e.authorize(t, connections.AuthorizeRequest{ConnectionID: c.ID}, "Ana")
		if got.State != connections.AuthorizationConnected || got.Connection.ID != c.ID || got.Connection.Auth != cp.AuthOAuth || got.Connection.Name != "Trabalho" {
			t.Fatalf("%+v", got)
		}
		e.mustUse(t, c.ID)
		if usage, err := e.conns.Usage(ctx, e.Ana, c.ID); err != nil || len(usage.Sandboxes) != 1 {
			t.Errorf("a sandbox segue com a conta: %+v %v", usage, err)
		}

		// Conectar de novo troca a autorização e encerra a anterior.
		_, got = e.authorize(t, connections.AuthorizeRequest{ConnectionID: c.ID}, "ana")
		if got.State != connections.AuthorizationConnected {
			t.Fatalf("%+v", got)
		}
		eventually(t, "a autorização anterior é revogada", func() bool { return slices.Equal(e.server.Live(), []string{"ana"}) })
		e.mustUse(t, c.ID)

		id, got := e.authorize(t, connections.AuthorizeRequest{ConnectionID: c.ID}, "bia")
		if got.State != connections.AuthorizationConfirm || got.Connection != nil || !strings.Contains(got.Message, "bia") {
			t.Fatalf("outro usuário: %+v", got)
		}
		if now, _ := e.Store.GetConnection(ctx, c.ID); !strings.EqualFold(now.Username, "ana") {
			t.Fatalf("mudou sem confirmar: %+v", now)
		}
		if err := e.conns.CancelAuthorization(e.Bia, session, id); !errors.Is(err, connections.ErrAuthorizationExpired) {
			t.Errorf("cancelar a de outra pessoa: %v", err)
		}
		if err := e.conns.CancelAuthorization(e.Ana, session, id); err != nil {
			t.Fatal(err)
		}
		eventually(t, "a não confirmada é revogada", func() bool { return slices.Equal(e.server.Live(), []string{"ana"}) })

		id, _ = e.authorize(t, connections.AuthorizeRequest{ConnectionID: c.ID}, "bia")
		if _, err := e.conns.ConfirmAuthorization(ctx, e.Bia, session, id); !errors.Is(err, connections.ErrAuthorizationExpired) {
			t.Errorf("confirmar a de outra pessoa: %v", err)
		}
		got, err := e.conns.ConfirmAuthorization(ctx, e.Ana, session, id)
		if err != nil || got.State != connections.AuthorizationConnected || got.Connection.Username != "bia" || got.Connection.ID != c.ID {
			t.Fatalf("confirmada: %+v %v", got, err)
		}
		if _, err := e.conns.ConfirmAuthorization(ctx, e.Ana, session, id); !errors.Is(err, cp.ErrConflict) {
			t.Errorf("confirmar de novo: %v", err)
		}
		eventually(t, "só resta a nova", func() bool { return slices.Equal(e.server.Live(), []string{"bia"}) })
		e.mustUse(t, c.ID)
	})
}

// O acesso é renovado antes de vencer, uma vez só, por mais que o peçam ao mesmo tempo.
func TestRenovar(t *testing.T) {
	both(t, func(t *testing.T, e *oauthEnv) {
		c := e.connected(t, "ana")
		first := e.mustUse(t, c.ID)
		if e.pass(time.Hour); e.mustUse(t, c.ID) != first || e.server.Renewals() != 0 {
			t.Fatal("renovou cedo demais")
		}
		e.pass(51 * time.Minute) // faltam 9
		tokens := make([]string, 20)
		var wait sync.WaitGroup
		for i := range tokens {
			wait.Go(func() { tokens[i], _ = e.use(t, c.ID) })
		}
		wait.Wait()
		if slices.Sort(tokens); tokens[0] == "" || tokens[0] == first || tokens[0] != tokens[19] || e.server.Renewals() != 1 {
			t.Fatalf("%d renovações: %v", e.server.Renewals(), tokens)
		}
		// O acesso novo está no cofre: outra partida da plataforma segue com ele.
		e.start()
		if e.mustUse(t, c.ID) != tokens[0] {
			t.Error("o acesso novo não estava no cofre")
		}
	})
}

// Quem pediu o token pode desistir; a renovação vai até o fim e é gravada.
func TestRenovarSemQuemPediu(t *testing.T) {
	e := setupOAuth(t, false)
	c := e.connected(t, "ana")
	first := e.mustUse(t, c.ID)
	e.pass(3 * time.Hour)
	ctx, cancel := context.WithCancel(context.Background())
	proceed := make(chan struct{})
	e.server.BeforeRenew = func() { cancel(); <-proceed }
	if _, err := e.conns.ConnectionToken(ctx, c); !errors.Is(err, context.Canceled) {
		t.Fatalf("desistiu: %v", err)
	}
	close(proceed)
	e.server.BeforeRenew = nil
	eventually(t, "o acesso novo chega ao cofre", func() bool { return e.token(t, c.ID) != first })
	e.mustUse(t, c.ID)
	if e.server.Renewals() != 1 {
		t.Errorf("%d renovações", e.server.Renewals())
	}
}

// Uma falha que passa não desconecta ninguém.
func TestRenovarComOServidorForaDoAr(t *testing.T) {
	both(t, func(t *testing.T, e *oauthEnv) {
		c := e.connected(t, "ana")
		first := e.mustUse(t, c.ID)
		e.pass(115 * time.Minute)
		for _, fail := range []func(){func() { e.server.Break(503) }, func() { e.server.Break(401) }, func() { e.server.Break(0); e.server.ChangeSecret("outro") }} {
			fail()
			e.pass(16 * time.Second)
			if e.mustUse(t, c.ID) != first {
				t.Fatal("devia seguir com o acesso que ainda vale")
			}
		}
		e.pass(10 * time.Minute)
		_, err := e.use(t, c.ID)
		var renewal *cp.RenewError
		if !errors.As(err, &renewal) || !errors.Is(err, cp.ErrSecretsUnavailable) || errors.Is(err, scm.ErrUnauthorized) || !errors.Is(err, scm.ErrAppRefused) {
			t.Fatalf("vencido e sem renovar: %v", err)
		}
		if now, _ := e.Store.GetConnection(context.Background(), c.ID); now.Reconnect != "" || len(e.told()) != 0 {
			t.Fatalf("a conta foi desconectada: %+v %v", now, e.told())
		}
		// O segredo novo da aplicação resolve, sem ninguém conectar de novo.
		secret := "outro"
		if _, err := e.conns.UpdateApp(context.Background(), e.Admin, e.app.ID, connections.AppPatch{ClientSecret: &secret}); err != nil {
			t.Fatal(err)
		}
		e.pass(16 * time.Second)
		e.mustUse(t, c.ID)
	})
}

// O cofre que para depois de o servidor gastar o token não perde a conta.
func TestRenovarComOCofreForaDoAr(t *testing.T) {
	e := setupOAuth(t, false)
	c := e.connected(t, "ana")
	first := e.mustUse(t, c.ID)
	e.pass(115 * time.Minute)
	e.vault.fail = "write"
	if e.mustUse(t, c.ID) != first || e.server.Renewals() != 0 {
		t.Fatal("não podia gastar o token de renovação sem ter onde guardar o novo")
	}
	e.pass(time.Minute)
	e.vault.recover()
	e.server.BeforeRenew = func() { // a prova passou; agora o cofre cai
		e.vault.mu.Lock()
		e.vault.fail = "write"
		e.vault.mu.Unlock()
	}
	next := e.mustUse(t, c.ID)
	if next == first || e.token(t, c.ID) != first {
		t.Fatal("o acesso novo devia estar só na memória")
	}
	if e.mustUse(t, c.ID) != next {
		t.Error("a memória não foi usada")
	}
	e.server.BeforeRenew = nil
	e.vault.recover()
	e.conns.Close() // a última tentativa, ao parar
	if e.token(t, c.ID) != next {
		t.Fatal("o acesso novo não chegou ao cofre")
	}
	e.start()
	e.mustUse(t, c.ID)
}

// Sem volta, a conta fica, diz por quê e avisa o dono uma vez.
func TestConectarDeNovo(t *testing.T) {
	both(t, func(t *testing.T, e *oauthEnv) {
		ctx := context.Background()
		c := e.connected(t, "ana")
		e.server.RevokeAll()
		e.pass(3 * time.Hour)
		for range 3 {
			_, err := e.use(t, c.ID)
			var missing *cp.AccountMissingError
			if !errors.As(err, &missing) || missing.Reason != cp.AccountReconnect || !errors.Is(cp.TokenError(err), missing) {
				t.Fatalf("%v", err)
			}
		}
		if told := e.told(); len(told) != 1 || !strings.HasPrefix(told[0], e.Ana.ID) || !strings.Contains(told[0], "conectada de novo") {
			t.Errorf("avisos: %v", told)
		}
		if now, _ := e.Store.GetConnection(ctx, c.ID); now.Reconnect != cp.ReconnectRefused {
			t.Errorf("%+v", now)
		}
		if _, got := e.authorize(t, connections.AuthorizeRequest{ConnectionID: c.ID}, "ana"); got.State != connections.AuthorizationConnected || got.Connection.Reconnect != "" {
			t.Fatalf("%+v", got)
		}
		e.mustUse(t, c.ID)
	})
}

func TestDesconectarRevoga(t *testing.T) {
	both(t, func(t *testing.T, e *oauthEnv) {
		ctx := context.Background()
		remove := func(c cp.Connection) string {
			t.Helper()
			got, err := e.conns.Delete(ctx, e.Ana, c.ID)
			if err != nil || e.token(t, c.ID) != "" {
				t.Fatalf("%+v %v", got, err)
			}
			return got.Revocation
		}
		// Duas contas com a mesma autorização: apagar uma não derruba a outra.
		a, b := e.connected(t, "ana"), e.connected(t, "ana")
		if got := remove(a); got != connections.RevocationDone || len(e.server.Live()) != 1 {
			t.Errorf("%s %v", got, e.server.Live())
		}
		e.mustUse(t, b.ID)
		e.pass(3 * time.Hour) // vencida, precisa renovar para revogar
		if got := remove(b); got != connections.RevocationDone || len(e.server.Live()) != 0 {
			t.Errorf("%s %v", got, e.server.Live())
		}
		c := e.connected(t, "ana")
		e.server.Break(503)
		if got := remove(c); got != connections.RevocationFailed {
			t.Errorf("servidor fora do ar: %s", got)
		}
		e.server.Break(0)
		d := e.connected(t, "bia")
		e.server.RevokeAll()
		e.pass(3 * time.Hour)
		if got := remove(d); got != connections.RevocationDone {
			t.Errorf("já revogada: %s", got)
		}
		// De volta de um backup, o servidor recusar o que estava nele não quer dizer
		// que o acesso de agora acabou.
		restored := e.connected(t, "caio")
		if _, err := e.Store.SetReconnect(ctx, restored.ID, restored.AppID, cp.ReconnectRestored); err != nil {
			t.Fatal(err)
		}
		e.server.RevokeAll()
		if got := remove(restored); got != connections.RevocationFailed {
			t.Errorf("restaurada: %s", got)
		}
	})
}

func TestAplicacoes(t *testing.T) {
	e := setupOAuth(t, true)
	ctx := context.Background()
	if e.app.InstallURL != e.server.URL+"/github-apps/acme-agentes/installations/new" || e.app.Accounts != 0 {
		t.Errorf("%+v", e.app)
	}
	c := e.connected(t, "ana")
	list, err := e.conns.Apps(ctx, e.Admin)
	if err != nil || len(list) != 1 || list[0].Accounts != 1 {
		t.Fatalf("%+v %v", list, err)
	}
	_, err1 := e.conns.Apps(ctx, e.Ana)
	_, err2 := e.conns.CreateApp(ctx, e.Ana, connections.AppRequest{})
	_, err3 := e.conns.UpdateApp(ctx, e.Ana, e.app.ID, connections.AppPatch{})
	for i, err := range []error{err1, err2, err3, e.conns.DeleteApp(ctx, e.Ana, e.app.ID)} {
		if !errors.Is(err, cp.ErrForbidden) {
			t.Errorf("operação %d por quem não administra: %v", i, err)
		}
	}
	good := connections.AppRequest{Provider: "github", BaseURL: "https://github.example.com", ClientID: "Iv1.abc", ClientSecret: "s"}
	for name, change := range map[string]func(*connections.AppRequest){
		"servidor desconhecido": func(r *connections.AppRequest) { r.Provider = "outro" },
		"sem HTTPS":             func(r *connections.AppRequest) { r.BaseURL = "http://github.example.com" },
		"sem id":                func(r *connections.AppRequest) { r.ClientID = " " },
		"sem segredo":           func(r *connections.AppRequest) { r.ClientSecret = "" },
		"segredo com quebra":    func(r *connections.AppRequest) { r.ClientSecret = "a\nb" },
		"nome com barra":        func(r *connections.AppRequest) { r.Slug = "acme/../x" },
	} {
		req := good
		change(&req)
		if _, err := e.conns.CreateApp(ctx, e.Admin, req); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%s: %v", name, err)
		}
	}
	twice := good
	twice.BaseURL = ""
	if _, err := e.conns.CreateApp(ctx, e.Admin, twice); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("segunda no servidor: %v", err)
	}
	if n := len(e.vault.paths()); n != 2 { // a aplicação e a conta
		t.Errorf("sobrou segredo no cofre: %v", e.vault.paths())
	}
	slug := "outro-nome"
	if a, err := e.conns.UpdateApp(ctx, e.Admin, e.app.ID, connections.AppPatch{Slug: &slug}); err != nil || a.Slug != slug {
		t.Errorf("%+v %v", a, err)
	}
	for _, p := range []connections.AppPatch{{Slug: new("A B")}, {ClientSecret: new("")}} {
		if _, err := e.conns.UpdateApp(ctx, e.Admin, e.app.ID, p); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%+v: %v", p, err)
		}
	}
	e.vault.fail = "write"
	_, err1 = e.conns.CreateApp(ctx, e.Admin, good)
	_, err2 = e.conns.UpdateApp(ctx, e.Admin, e.app.ID, connections.AppPatch{ClientSecret: new("x")})
	e.vault.fail = "delete"
	for i, err := range []error{err1, err2, e.conns.DeleteApp(ctx, e.Admin, e.app.ID)} {
		if !errors.Is(err, cp.ErrSecretsUnavailable) {
			t.Errorf("operação %d com o cofre fora do ar: %v", i, err)
		}
	}
	e.vault.recover()

	// Apagada, as contas ficam e pedem outra autorização.
	if err := e.conns.DeleteApp(ctx, e.Admin, e.app.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.conns.DeleteApp(ctx, e.Admin, e.app.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("apagar de novo: %v", err)
	}
	var missing *cp.AccountMissingError
	if _, err := e.use(t, c.ID); !errors.As(err, &missing) || !strings.Contains(err.Error(), "aplicação") {
		t.Errorf("conta da aplicação apagada: %v", err)
	}
	if told := e.told(); len(told) != 1 || !strings.HasPrefix(told[0], e.Ana.ID) {
		t.Errorf("avisos: %v", told)
	}
	if got, err := e.conns.Delete(ctx, e.Ana, c.ID); err != nil || got.Revocation != connections.RevocationFailed {
		t.Errorf("sem a aplicação não há como revogar: %+v %v", got, err)
	}
	entries, err := e.Store.PageAudit(ctx, cp.PageQuery{Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.Contains(entry.Detail, cptest.OAuthClientSecret) || strings.Contains(entry.Detail, "acesso-") {
			t.Errorf("segredo na auditoria: %+v", entry)
		}
	}
}

// Com a exigência, ninguém cadastra nem troca token pessoal, mas os que existem
// seguem valendo e podem passar para a aplicação.
func TestExigirAAplicacao(t *testing.T) {
	e := setupOAuth(t, false)
	ctx := context.Background()
	c := cp.Connection{ID: "con-antiga", OwnerID: e.Ana.ID, Provider: "gitlab", Name: "Trabalho", BaseURL: e.server.URL, Username: "ana", Repositories: cp.AllRepos}
	o, _ := e.Store.Organization(ctx)
	o.Policy.PersonalTokensOff = true
	if err := errors.Join(e.Store.CreateConnection(ctx, c, 0), e.sec.SetConnectionToken(ctx, c, "pat"), e.Store.SetOrganization(ctx, o)); err != nil {
		t.Fatal(err)
	}
	_, err := e.conns.Create(ctx, e.Ana, connections.Request{Provider: "gitlab", Token: "tok-x", Repositories: &cp.AllRepos})
	if !errors.Is(err, connections.ErrTokensOff) {
		t.Errorf("token novo: %v", err)
	}
	if _, err := e.conns.Update(ctx, e.Ana, c.ID, connections.Patch{Token: new("tok-x")}); !errors.Is(err, connections.ErrTokensOff) {
		t.Errorf("trocar o token: %v", err)
	}
	if _, err := e.conns.Update(ctx, e.Ana, c.ID, connections.Patch{Name: new("Outro")}); err != nil {
		t.Errorf("mudar o nome: %v", err)
	}
	if token, err := e.use(t, c.ID); err != nil || token != "pat" {
		t.Errorf("o que existe segue: %q %v", token, err)
	}
	if opts, err := e.conns.Options(ctx); err != nil || !opts.TokensOff {
		t.Errorf("%+v %v", opts, err)
	}
	if _, got := e.authorize(t, connections.AuthorizeRequest{ConnectionID: c.ID}, "ana"); got.State != connections.AuthorizationConnected {
		t.Errorf("%+v", got)
	}
}

// Uma falha do banco ou do cofre aparece para quem pediu, e não custa a conta.
func TestAplicacaoComOBancoForaDoAr(t *testing.T) {
	ctx := context.Background()
	other := connections.AppRequest{Provider: "gitlab", BaseURL: "https://git.example.com", ClientID: "outra", ClientSecret: "s"}
	slug := "acme"
	for name, tt := range map[string]struct {
		op string
		do func(e *oauthEnv) error
	}{
		"opções, aplicações": {"CodeApps", func(e *oauthEnv) error { _, err := e.conns.Options(ctx); return err }},
		"opções, regra":      {"Organization", func(e *oauthEnv) error { _, err := e.conns.Options(ctx); return err }},
		"listar":             {"CodeApps", func(e *oauthEnv) error { _, err := e.conns.Apps(ctx, e.Admin); return err }},
		"listar os usos":     {"CodeAppUses", func(e *oauthEnv) error { _, err := e.conns.Apps(ctx, e.Admin); return err }},
		"cadastrar":          {"CreateCodeApp", func(e *oauthEnv) error { _, err := e.conns.CreateApp(ctx, e.Admin, other); return err }},
		"mudar o nome": {"SetCodeAppSlug", func(e *oauthEnv) error {
			_, err := e.conns.UpdateApp(ctx, e.Admin, e.app.ID, connections.AppPatch{Slug: &slug})
			return err
		}},
		"apagar": {"DeleteCodeApp", func(e *oauthEnv) error { return e.conns.DeleteApp(ctx, e.Admin, e.app.ID) }},
		"autorizar": {"CodeApps", func(e *oauthEnv) error {
			_, err := e.conns.Authorize(ctx, e.Ana, session, connections.AuthorizeRequest{AppID: e.app.ID, Repositories: &cp.RepoRule{All: true}})
			return err
		}},
	} {
		t.Run(name, func(t *testing.T) {
			e := setupOAuth(t, true)
			e.db.Fail(tt.op)
			if err := tt.do(e); err == nil {
				t.Error("a falha não apareceu")
			}
		})
	}
}

func TestRenovarComOBancoForaDoAr(t *testing.T) {
	ctx := context.Background()
	for _, op := range []string{"GetConnection", "CodeApps"} {
		t.Run(op, func(t *testing.T) {
			e := setupOAuth(t, false)
			c := e.connected(t, "ana")
			e.pass(3 * time.Hour)
			e.db.Fail(op)
			if token, err := e.conns.ConnectionToken(ctx, c); err == nil {
				t.Fatalf("renovou sem o banco: %q", token)
			}
			if e.server.Renewals() != 0 || len(e.told()) != 0 {
				t.Fatal("gastou a renovação ou desconectou a conta")
			}
			e.db.Fail()
			e.pass(16 * time.Second)
			e.mustUse(t, c.ID)
		})
	}
	t.Run("ao marcar a conta", func(t *testing.T) {
		e := setupOAuth(t, false)
		c := e.connected(t, "ana")
		e.server.RevokeAll()
		e.pass(3 * time.Hour)
		e.db.Fail("SetReconnect")
		var missing *cp.AccountMissingError
		if _, err := e.conns.ConnectionToken(ctx, c); !errors.As(err, &missing) || missing.Reason != cp.AccountReconnect {
			t.Errorf("%v", err)
		}
	})
}

// Quem leu a conta antes de ela mudar recebe o que vale agora.
func TestRenovarUmaContaQueMudou(t *testing.T) {
	ctx := context.Background()
	e := setupOAuth(t, false)
	stopped := e.connected(t, "ana")
	e.pass(3 * time.Hour)
	if _, err := e.Store.SetReconnect(ctx, stopped.ID, stopped.AppID, cp.ReconnectRefused); err != nil {
		t.Fatal(err)
	}
	var missing *cp.AccountMissingError
	if _, err := e.conns.ConnectionToken(ctx, stopped); !errors.As(err, &missing) || e.server.Renewals() != 0 {
		t.Errorf("parada no meio: %v", err)
	}
	gone := e.connected(t, "bia")
	e.pass(3 * time.Hour)
	if err := e.Store.DeleteConnection(ctx, gone.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.conns.ConnectionToken(ctx, gone); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("apagada no meio: %v", err)
	}
}

// O cofre que não volta antes de a plataforma parar custa a conta, e o registro diz isso.
func TestPararSemOCofre(t *testing.T) {
	e := setupOAuth(t, false)
	c := e.connected(t, "ana")
	e.pass(115 * time.Minute)
	e.server.BeforeRenew = func() { e.vault.mu.Lock(); e.vault.fail = "write"; e.vault.mu.Unlock() }
	next := e.mustUse(t, c.ID)
	e.conns.Close()
	if !strings.Contains(e.logs.String(), "parou sem gravar o acesso renovado") || strings.Contains(e.logs.String(), next) {
		t.Errorf("registro: %s", e.logs)
	}
	// Na volta, a renovação do cofre já foi gasta.
	e.server.BeforeRenew = nil
	e.vault.recover()
	e.start()
	e.pass(time.Hour)
	if _, err := e.use(t, c.ID); err == nil {
		t.Error("a renovação gasta voltou a valer")
	}
	if now, _ := e.Store.GetConnection(context.Background(), c.ID); now.Reconnect != cp.ReconnectRefused {
		t.Errorf("%+v", now)
	}
}

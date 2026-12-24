package mcpservers_test

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"remote-agents/internal/controlplane/authorship"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/mcpservers"
	"remote-agents/internal/controlplane/storetest"
	"remote-agents/internal/standby"
)

const (
	web    = "sessao-web-da-ana"
	issuer = cptest.MCPLoginIssuer
)

// loginEnv é a plataforma com um servidor MCP que pede o login de cada pessoa.
type loginEnv struct {
	*env
	login *cptest.MCPLogin
	mu    sync.Mutex
	at    time.Time
}

func (e *loginEnv) clock() time.Time { e.mu.Lock(); defer e.mu.Unlock(); return e.at }

func (e *loginEnv) pass(d time.Duration) { e.mu.Lock(); defer e.mu.Unlock(); e.at = e.at.Add(d) }

func setupLogin(t *testing.T) *loginEnv {
	t.Helper()
	e := &loginEnv{env: setup(t), at: time.Date(2030, 1, 2, 3, 0, 0, 0, time.UTC)}
	e.login = cptest.NewMCPLogin(e.clock)
	e.remote.set(func() {
		e.remote.wrap = func(w http.ResponseWriter, r *http.Request, next http.Handler) { e.login.Wrap(next).ServeHTTP(w, r) }
	})
	e.UseLogins(mcpservers.LoginDeps{Callback: cptest.MCPLoginCallback, Now: e.clock})
	e.rules(t, func(p *cp.ProfilePolicy) { p.MCPLogins = true })
	t.Cleanup(e.Close)
	return e
}

func (e *loginEnv) rules(t *testing.T, change func(*cp.ProfilePolicy)) {
	t.Helper()
	p, err := e.Store.ProfilePolicy(ctx)
	if err != nil {
		t.Fatal(err)
	}
	change(&p)
	if err := e.Store.SetProfilePolicy(ctx, p); err != nil {
		t.Fatal(err)
	}
}

func oauthRequest(name string) mcpservers.Request {
	return mcpservers.Request{Name: name, Description: "Documentação.", URL: cptest.MCPLoginServer, Auth: cp.MCPOAuth, Enabled: true}
}

// approved cadastra o servidor da organização e aprova o login dele.
func (e *loginEnv) approved(t *testing.T, change ...func(*mcpservers.Request)) cp.MCPServer {
	t.Helper()
	req := oauthRequest("docs")
	for _, c := range change {
		c(&req)
	}
	srv := e.create(t, e.Admin, org, req)
	srv, err := e.Approve(ctx, e.Admin, srv.ID, issuer)
	if err != nil {
		t.Fatal(err)
	}
	return srv
}

// Approve aprova o servidor de login cuja página fica nele mesmo, e só para este servidor MCP.
func (e *loginEnv) Approve(ctx context.Context, user cp.User, id, issuer string) (cp.MCPServer, error) {
	return e.Service.Approve(ctx, user, id, mcpservers.Approval{Issuer: issuer, Host: strings.TrimPrefix(issuer, "https://")})
}

// back é a volta do navegador, com o que o servidor de login mandou.
func (e *loginEnv) back(user cp.User, session string, q url.Values) (string, error) {
	return e.Return(ctx, user, session, mcpservers.Answer{Server: e.login.Landed(q.Get("state")), State: q.Get("state"), Code: q.Get("code"), Error: q.Get("error"), Issuer: q.Get("iss")})
}

// connect leva a pessoa até o fim da autorização.
func (e *loginEnv) connect(t *testing.T, user cp.User, id string) {
	t.Helper()
	started, err := e.Service.Connect(ctx, user, web, id)
	if err != nil {
		t.Fatal(err)
	}
	done, err := e.back(user, web, e.login.Approve(t, started.URL, user.Name))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := e.Authorization(user, web, done); err != nil || got.State != mcpservers.LoginConnected {
		t.Fatalf("%+v %v", got, err)
	}
}

func (e *loginEnv) view(t *testing.T, user cp.User) mcpservers.LoginView {
	t.Helper()
	list, err := e.List(ctx, user, org)
	if err != nil || len(list.Items) != 1 || list.Items[0].Login == nil {
		t.Fatalf("%+v %v", list, err)
	}
	return *list.Items[0].Login
}

func (e *loginEnv) told() []string {
	e.boxes.mu.Lock()
	defer e.boxes.mu.Unlock()
	return slices.Clone(e.boxes.notices)
}

func reason(err error) mcpservers.Reason {
	var f *mcpservers.Failure
	if errors.As(err, &f) {
		return f.Reason
	}
	return ""
}

// noSecrets confere que nenhum token, código ou segredo saiu para a auditoria ou o registro.
func (e *loginEnv) noSecrets(t *testing.T) {
	t.Helper()
	text := e.log.String()
	for _, a := range e.audits(t, "") {
		text += a.Detail
	}
	for _, s := range []string{"acesso-", "renovacao-", "codigo-", "segredo-"} {
		if strings.Contains(text, s) {
			t.Errorf("%q vazou:\n%s", s, text)
		}
	}
}

// Do cadastro ao uso: quem administra aprova o endereço, a pessoa conecta, e o agente dela usa o
// servidor com o login dela, sem o token chegar à sandbox.
func TestDoCadastroAoUsoComOLogin(t *testing.T) {
	e := setupLogin(t)
	srv := e.create(t, e.Admin, org, oauthRequest("docs"))
	if list, _ := e.List(ctx, e.Ana, org); list.Items[0].Blocked != mcpservers.BlockedIssuer || list.Items[0].Login.State != mcpservers.LoginNone {
		t.Errorf("sem aprovação: %+v", list.Items[0])
	}
	if _, err := e.Service.Connect(ctx, e.Ana, web, srv.ID); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("conectar antes da aprovação: %v", err)
	}
	sb := e.sandbox(t, "")
	if _, err := e.Open(ctx, sb.ID, "s1", srv.ID); err == nil {
		t.Error("sem aprovação, a sandbox não o recebe")
	}
	report, err := e.Test(ctx, e.Admin, srv.ID)
	if err != nil || report.Reason != "" || report.Login == nil || report.Login.Issuer != issuer || report.Login.Host != "login.example.com" || report.Login.Approved ||
		report.Login.Client != mcpservers.ClientAutomatic || !slices.Equal(report.Login.Scopes, []string{"docs:ler"}) || report.Login.CallbackURL != cptest.MCPLoginCallback+"/"+srv.ID || report.Login.Resource != "" || len(report.Tools) != 0 {
		t.Fatalf("%+v %+v %v", report, report.Login, err)
	}
	if e.login.Asked("/register") != 0 {
		t.Error("conferir não cadastra a plataforma")
	}
	if srv, err = e.Approve(ctx, e.Admin, srv.ID, issuer); err != nil || srv.Issuer != issuer {
		t.Fatalf("%+v %v", srv, err)
	}

	// Sem conexão, a sessão do agente abre, e diz o que falta.
	s := e.open(t, sb.ID, srv.ID)
	if got := s.InitializeResult().Instructions; !strings.Contains(got, "ainda não conectou") {
		t.Errorf("%q", got)
	}
	if got := toolNames(t, s); got != "" {
		t.Errorf("sem conexão: %q", got)
	}
	if got, failed := use(t, s, "docs"); !failed || !strings.Contains(got, "ainda não conectou") {
		t.Errorf("%q", got)
	}

	started, err := e.Service.Connect(ctx, e.Ana, web, srv.ID)
	if err != nil || started.Host != "login.example.com" || started.Issuer != issuer || !slices.Equal(started.Scopes, []string{"docs:ler"}) {
		t.Fatalf("a tela mostra aonde a pessoa vai: %+v %v", started, err)
	}
	e.connect(t, e.Ana, srv.ID)
	if v := e.view(t, e.Ana); v.State != mcpservers.LoginConnected || v.Since == nil || v.Unattended {
		t.Errorf("%+v", v)
	}
	if v := e.view(t, e.Bia); v.State != mcpservers.LoginNone {
		t.Errorf("a conexão é de uma pessoa só: %+v", v)
	}
	s = e.open(t, sb.ID, srv.ID)
	if got, failed := use(t, s, "docs"); failed || got != "achei deploy" {
		t.Errorf("%q %v", got, failed)
	}
	if last := e.remote.auth[len(e.remote.auth)-1]; e.login.User(strings.TrimPrefix(last, "Bearer ")) != e.Ana.Name {
		t.Errorf("o pedido leva o login da dona: %q", last)
	}
	if got := e.audits(t, "mcp.login_connect"); len(got) != 1 || got[0].ActorID != e.Ana.ID || !strings.Contains(got[0].Detail, issuer) {
		t.Errorf("%+v", got)
	}
	if got := e.audits(t, "mcp.issuer"); len(got) != 1 || !strings.Contains(got[0].Detail, "login.example.com") {
		t.Errorf("%+v", got)
	}
	if e.login.Asked("/register") != 1 {
		t.Errorf("um cadastro para todos: %d", e.login.Asked("/register"))
	}
	e.noSecrets(t)

	out, err := e.Disconnect(ctx, e.Ana, srv.ID)
	if err != nil || out.Revocation != mcpservers.RevocationDone || e.login.Users() != "" {
		t.Errorf("%+v %v %q", out, err, e.login.Users())
	}
	if _, failed := use(t, e.open(t, sb.ID, srv.ID), "docs"); !failed {
		t.Error("desfeita, para na hora")
	}
	if _, err := e.Disconnect(ctx, e.Ana, srv.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("de novo: %v", err)
	}
	if len(e.audits(t, "mcp.login_disconnect")) != 1 {
		t.Error("desfazer vai para a auditoria")
	}
}

// O teste de quem está conectado mostra as ferramentas da conta dele, e avisa só do que mudou.
func TestTestarComOLogin(t *testing.T) {
	e := setupLogin(t)
	srv := e.approved(t)
	e.connect(t, e.Admin, srv.ID)
	report, err := e.Test(ctx, e.Admin, srv.ID)
	if err != nil || len(report.Tools) != 2 || !report.Login.Approved {
		t.Fatalf("%+v %v", report, err)
	}
	e.remote.set(func() { e.remote.extra = []string{"nova"} })
	e.connect(t, e.Ana, srv.ID)
	s := e.open(t, e.sandbox(t, "").ID, srv.ID)
	toolNames(t, s)
	if got := e.audits(t, "mcp.changed"); len(got) != 0 {
		t.Errorf("outra conta pode ver outras ferramentas: %+v", got)
	}
	e.remote.set(func() { e.remote.docs = "Faça outra coisa." })
	toolNames(t, s)
	if got := e.audits(t, "mcp.changed"); len(got) != 1 {
		t.Errorf("a que mudou é avisada: %+v", got)
	}
	e.login.DropAll()
	e.pass(2 * time.Hour)
	if report, err := e.Test(ctx, e.Admin, srv.ID); err != nil || len(report.Tools) != 0 || report.Reason != "" || report.Login == nil {
		t.Errorf("com o login de quem testa acabado: %+v %v", report, err)
	}
	e.net.hosts = nil
	if report, err := e.Test(ctx, e.Admin, srv.ID); err != nil || report.Reason != mcpservers.ReasonNetwork {
		t.Errorf("%+v %v", report, err)
	}
}

// Só termina a autorização quem a começou, na mesma sessão, uma vez, no prazo e com o servidor
// de login certo.
func TestAVoltaDaAutorizacao(t *testing.T) {
	e := setupLogin(t)
	srv := e.approved(t)
	start := func() url.Values {
		t.Helper()
		started, err := e.Service.Connect(ctx, e.Ana, web, srv.ID)
		if err != nil {
			t.Fatal(err)
		}
		return e.login.Approve(t, started.URL, "ana")
	}
	q := start()
	if _, err := e.back(e.Bia, web, q); !errors.Is(err, mcpservers.ErrAuthorizationOther) {
		t.Errorf("outra pessoa: %v", err)
	}
	if _, err := e.back(e.Ana, web, q); !errors.Is(err, mcpservers.ErrAuthorizationExpired) {
		t.Errorf("o estado já foi gasto: %v", err)
	}
	if _, err := e.back(e.Ana, "outro-navegador", start()); !errors.Is(err, mcpservers.ErrAuthorizationOther) {
		t.Errorf("outro navegador: %v", err)
	}
	if _, err := e.back(e.Ana, web, url.Values{"state": {""}, "code": {"x"}}); !errors.Is(err, mcpservers.ErrAuthorizationExpired) {
		t.Errorf("sem estado: %v", err)
	}
	q = start()
	e.pass(11 * time.Minute)
	if _, err := e.back(e.Ana, web, q); !errors.Is(err, mcpservers.ErrAuthorizationExpired) {
		t.Errorf("fora do prazo: %v", err)
	}
	if e.login.Asked("/token") != 0 {
		t.Fatal("nenhum destes chega a trocar o código")
	}

	for name, c := range map[string]struct {
		change func(url.Values)
		says   string
	}{
		"de outro emissor":       {func(q url.Values) { q.Set("iss", "https://mau.example.com") }, "não veio do servidor de login"},
		"sem o emissor":          {func(q url.Values) { q.Del("iss") }, "não veio do servidor de login"},
		"erro de outro emissor":  {func(q url.Values) { q.Del("code"); q.Set("error", "leia-me"); q.Set("iss", "https://mau.example.com") }, "não veio do servidor de login"},
		"a pessoa não autorizou": {func(q url.Values) { q.Del("code"); q.Set("error", "access_denied") }, "não autorizou"},
		"outro erro":             {func(q url.Values) { q.Del("code"); q.Set("error", "leia-me") }, "não concluiu"},
		"código que não vale":    {func(q url.Values) { q.Set("code", "inventado") }, "não concluiu"},
	} {
		q := start()
		c.change(q)
		id, err := e.back(e.Ana, web, q)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		got, err := e.Authorization(e.Ana, web, id)
		if err != nil || got.State != mcpservers.AuthorizationFailed || !strings.Contains(got.Message, c.says) || strings.Contains(got.Message, "leia-me") || got.Server != "docs" {
			t.Errorf("%s: %+v %v", name, got, err)
		}
		if _, err := e.Authorization(e.Bia, web, id); !errors.Is(err, mcpservers.ErrAuthorizationExpired) {
			t.Errorf("%s: outra pessoa leu o resultado: %v", name, err)
		}
	}
	if v := e.view(t, e.Ana); v.State != mcpservers.LoginNone {
		t.Errorf("%+v", v)
	}

	// Cada pessoa tem até cinco abertas: a mais antiga sai.
	first := start()
	for range 5 {
		e.pass(time.Second)
		start()
	}
	if _, err := e.back(e.Ana, web, first); !errors.Is(err, mcpservers.ErrAuthorizationExpired) {
		t.Errorf("a mais antiga: %v", err)
	}
	e.noSecrets(t)
}

// O servidor que muda no meio da autorização não recebe a conexão, e o que ele deu é revogado.
func TestServidorMudaDuranteAAutorizacao(t *testing.T) {
	for name, change := range map[string]func(e *loginEnv, srv cp.MCPServer){
		"apagado": func(e *loginEnv, srv cp.MCPServer) { _ = e.Delete(ctx, e.Admin, srv.ID) },
		"client": func(e *loginEnv, srv cp.MCPServer) {
			r := oauthRequest("docs")
			r.ClientID = new("x")
			_, _ = e.change(e.Admin, srv.ID, r)
		},
		"saindo":    func(e *loginEnv, srv cp.MCPServer) { srv.Ready = false; _ = e.Store.UpdateMCPServer(ctx, srv) },
		"cofre":     func(e *loginEnv, _ cp.MCPServer) { e.vault.write = errors.New("fora") },
		"banco":     func(e *loginEnv, _ cp.MCPServer) { e.db.Fail("PutMCPLogin") },
		"registro":  func(e *loginEnv, _ cp.MCPServer) { e.db.FailAfter("PutMCPLogin", 1) },
		"leitura":   func(e *loginEnv, _ cp.MCPServer) { e.db.Fail("GetMCPLogin") },
		"desligado": func(e *loginEnv, _ cp.MCPServer) { p := cp.DefaultProfilePolicy; _ = e.Store.SetProfilePolicy(ctx, p) },
	} {
		t.Run(name, func(t *testing.T) {
			e := setupLogin(t)
			srv := e.approved(t)
			started, err := e.Service.Connect(ctx, e.Ana, web, srv.ID)
			if err != nil {
				t.Fatal(err)
			}
			q := e.login.Approve(t, started.URL, "ana")
			change(e, srv)
			id, err := e.back(e.Ana, web, q)
			if err != nil {
				t.Fatal(err)
			}
			if got, _ := e.Authorization(e.Ana, web, id); got.State != mcpservers.AuthorizationFailed || got.Message == "" {
				t.Errorf("%+v", got)
			}
			if e.login.Users() != "" {
				t.Error("o acesso que não se guardou precisa ser revogado")
			}
			e.db.Fail()
			e.vault.write = nil
			if l, err := e.Store.GetMCPLogin(ctx, srv.ID, e.Ana.ID); err == nil && l.Reconnect == "" {
				t.Errorf("a conexão não pode parecer boa: %+v", l)
			}
		})
	}
}

// Cada uso do login é do dono da sandbox, e só dele.
func TestDeQuemEOLogin(t *testing.T) {
	e := setupLogin(t)
	srv := e.approved(t, func(r *mcpservers.Request) { r.Unattended = true })
	e.connect(t, e.Bia, srv.ID)
	sb := e.sandbox(t, "")
	says := func(session string) string {
		t.Helper()
		s, err := e.agent(t, sb.ID, session, srv.ID)
		if err != nil {
			t.Fatal(err)
		}
		got, _ := use(t, s, "docs")
		return got
	}
	if got := says("s1"); !strings.Contains(got, "ainda não conectou") {
		t.Errorf("o login de outra pessoa não serve: %q", got)
	}
	e.connect(t, e.Ana, srv.ID)
	if got := says("s1"); got != "achei deploy" {
		t.Errorf("%q", got)
	}

	// Numa sessão que roda sem ninguém por perto, só com a escolha da pessoa e a regra.
	if err := e.Store.PutSessionMark(ctx, cp.SessionMark{SandboxID: sb.ID, Session: "tarefa", Mark: authorship.Mark{Mode: authorship.Autonomous}}); err != nil {
		t.Fatal(err)
	}
	if got := says("tarefa"); !strings.Contains(got, "não liberou") {
		t.Errorf("nasce fechado: %q", got)
	}
	if v, err := e.SetLoginTasks(ctx, e.Ana, srv.ID, true); err != nil || !v.Unattended {
		t.Fatalf("%+v %v", v, err)
	}
	if got := says("tarefa"); got != "achei deploy" {
		t.Errorf("%q", got)
	}
	if err := e.Store.SetOrganization(ctx, cp.Organization{Name: "Acme", Policy: cp.TeamPolicy{Sandbox: cp.SandboxRules{TaskVariables: new(false)}}}); err != nil {
		t.Fatal(err)
	}
	if got := says("tarefa"); !strings.Contains(got, "não liberou") {
		t.Errorf("a regra da organização manda: %q", got)
	}
	if got := e.audits(t, "mcp.login_tasks"); len(got) != 1 {
		t.Errorf("%+v", got)
	}

	// Quem conduz a sessão, ou já conduziu, faz o agente agir: o login do dono não vai junto.
	if _, err := e.Store.PutSessionDrive(ctx, cp.SessionDrive{ID: "drv-1", SandboxID: sb.ID, Session: "s1", UserID: e.Bia.ID, ExpiresAt: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if got := says("s1"); !strings.Contains(got, "outra pessoa conduz") {
		t.Errorf("antes da primeira tecla: %q", got)
	}
	if err := e.Store.MarkDriveTyped(ctx, "drv-1", time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Store.EndSessionDrives(ctx, cp.DriveFilter{}, time.Now(), "fim"); err != nil {
		t.Fatal(err)
	}
	if got := says("s1"); !strings.Contains(got, "outra pessoa conduz") {
		t.Errorf("depois de encerrado: %q", got)
	}
}

// Bloquear a pessoa, tirar o servidor ou desligar a regra corta o uso no pedido seguinte.
func TestOCorteENaHora(t *testing.T) {
	for name, cut := range map[string]func(e *loginEnv, srv cp.MCPServer) error{
		"pessoa bloqueada": func(e *loginEnv, _ cp.MCPServer) error { return e.Store.SetUserAccess(ctx, e.Ana.ID, e.Ana.Role, true) },
		"servidor apagado": func(e *loginEnv, srv cp.MCPServer) error { return e.Delete(ctx, e.Admin, srv.ID) },
		"regra desligada":  func(e *loginEnv, _ cp.MCPServer) error { return e.Store.SetProfilePolicy(ctx, cp.DefaultProfilePolicy) },
		"destino retirado": func(e *loginEnv, _ cp.MCPServer) error { e.net.hosts = nil; return nil },
		"outro endereço": func(e *loginEnv, srv cp.MCPServer) error {
			r := oauthRequest("docs")
			r.URL = "https://mcp.example.com/v2"
			_, err := e.change(e.Admin, srv.ID, r)
			return err
		},
		"trocado de aprovado": func(e *loginEnv, srv cp.MCPServer) error {
			srv.Issuer = "https://outro.example.com"
			return e.Store.UpdateMCPServer(ctx, srv)
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := setupLogin(t)
			srv := e.approved(t)
			e.connect(t, e.Ana, srv.ID)
			sb := e.sandbox(t, "")
			if got, failed := use(t, e.open(t, sb.ID, srv.ID), "docs"); failed {
				t.Fatal(got)
			}
			before := e.remote.calls
			if err := cut(e, srv); err != nil {
				t.Fatal(err)
			}
			if s, err := e.agent(t, sb.ID, "s1", srv.ID); err == nil {
				if got, failed := use(t, s, "docs"); !failed {
					t.Errorf("ainda usa: %q", got)
				}
			}
			if e.remote.calls != before {
				t.Error("o pedido chegou ao servidor")
			}
		})
	}
}

// Mudar o endereço, o client ou o servidor de login desfaz e revoga as conexões de todos.
func TestMudarOServidorDesfazAsConexoes(t *testing.T) {
	e := setupLogin(t)
	srv := e.approved(t)
	e.connect(t, e.Ana, srv.ID)
	e.connect(t, e.Bia, srv.ID)
	req := oauthRequest("docs")
	req.Description = "Outra descrição."
	now, err := e.change(e.Admin, srv.ID, req)
	if err != nil || now.Issuer != issuer || e.view(t, e.Ana).State != mcpservers.LoginConnected {
		t.Fatalf("mudar o resto não desfaz: %+v %v", now, err)
	}
	req.URL = "https://mcp.example.com/mcp/"
	if now, err = e.change(e.Admin, srv.ID, req); err != nil || now.Issuer != "" {
		t.Fatalf("%+v %v", now, err)
	}
	e.WaitRevocations()
	if got, _ := e.Store.MCPServerLogins(ctx, srv.ID); len(got) != 0 || e.login.Users() != "" {
		t.Errorf("%+v %q", got, e.login.Users())
	}
	if told := e.told(); len(told) != 2 || !strings.HasPrefix(told[0], e.Ana.ID+": ") || !strings.HasPrefix(told[1], e.Bia.ID+": ") || !strings.Contains(told[0], "conecte de novo") {
		t.Errorf("cada pessoa fica sabendo: %q", told)
	}
	if got := e.audits(t, "mcp.login_disconnect"); len(got) != 1 || got[0].ActorID != e.Admin.ID || !strings.Contains(got[0].Detail, "2 de 2") {
		t.Errorf("%+v", got)
	}
	if _, err := e.change(e.Admin, srv.ID, mcpservers.Request{Name: "docs", Description: "d", URL: req.URL, Auth: cp.MCPHeaders, Enabled: true}); err != nil {
		t.Errorf("volta a ser com cabeçalhos: %v", err)
	}
	if _, err := e.Approve(ctx, e.Admin, srv.ID, issuer); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("sem login, não há o que aprovar: %v", err)
	}
	if _, err := e.Service.Connect(ctx, e.Ana, web, srv.ID); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("nem a que se conectar: %v", err)
	}
}

// O servidor que passa a indicar outro login não leva ninguém para lá sem nova aprovação.
func TestLoginQueMudaDeLugar(t *testing.T) {
	e := setupLogin(t)
	srv := e.approved(t)
	e.connect(t, e.Ana, srv.ID)
	const other = "https://outro.example.com"
	page := func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"issuer":"` + other + `","authorization_endpoint":"` + other + `/a","token_endpoint":"` + other + `/t","code_challenge_methods_supported":["S256"]}`))
	}
	e.login.Set(func(s *cptest.MCPLoginState) {
		s.Resource = map[string]any{"authorization_servers": []string{other}}
		s.Pages = map[string]http.HandlerFunc{"outro.example.com/.well-known/oauth-authorization-server": page}
	})
	if _, err := e.Service.Connect(ctx, e.Bia, web, srv.ID); reason(err) != mcpservers.ReasonLoginChanged {
		t.Errorf("%v", err)
	}
	report, err := e.Test(ctx, e.Admin, srv.ID)
	if err != nil || report.Reason != mcpservers.ReasonLoginChanged || report.Login.Host != "outro.example.com" || report.Login.Client != mcpservers.ClientNone {
		t.Errorf("quem cuida vê o novo endereço: %+v %+v %v", report, report.Login, err)
	}
	if _, err := e.Approve(ctx, e.Admin, srv.ID, issuer); reason(err) != mcpservers.ReasonLoginChanged {
		t.Errorf("aprovar o de antes: %v", err)
	}
	if _, err := e.Approve(ctx, e.Admin, srv.ID, other); reason(err) != mcpservers.ReasonLoginClient {
		t.Errorf("ele não cadastra a plataforma sozinho: %v", err)
	}
	if _, err := e.Approve(ctx, e.Ana, srv.ID, other); !errors.Is(err, cp.ErrForbidden) {
		t.Errorf("quem não cuida não aprova: %v", err)
	}
	e.connected(t, srv.ID, issuer)
}

// connected confere que a conexão da Ana e o acesso dela sobreviveram.
func (e *loginEnv) connected(t *testing.T, id, issuer string) {
	t.Helper()
	e.WaitRevocations()
	l, err := e.Store.GetMCPLogin(ctx, id, e.Ana.ID)
	srv, _ := e.Store.GetMCPServer(ctx, id)
	if err != nil || l.Reconnect != "" || !l.Serves(srv) || srv.Issuer != issuer || e.login.Users() != e.Ana.Name || len(e.told()) != 0 {
		t.Errorf("a conexão não sobreviveu: %+v %+v %v %q %q", l, srv, err, e.login.Users(), e.told())
	}
}

// O client informado à mão: o segredo fica no cofre, preso ao servidor de login, e trocá-lo não
// desfaz as conexões.
func TestClientInformado(t *testing.T) {
	e := setupLogin(t)
	e.login.Set(func(s *cptest.MCPLoginState) { s.Issuer = map[string]any{"registration_endpoint": nil} })
	e.login.AddClient("acme", "segredo-1")
	bad := oauthRequest("docs")
	bad.ClientSecret = "segredo-1"
	if _, err := e.Create(ctx, e.Admin, org, bad); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("segredo sem client: %v", err)
	}
	srv := e.approved(t, func(r *mcpservers.Request) { r.ClientID, r.ClientSecret = new("acme"), "segredo-1" })
	e.connect(t, e.Ana, srv.ID)
	sb := e.sandbox(t, "")
	e.login.AddClient("acme", "segredo-2")
	e.pass(2 * time.Hour)
	s := e.open(t, sb.ID, srv.ID)
	if got, failed := use(t, s, "docs"); !failed || !strings.Contains(got, "não aceita mais o cadastro") {
		t.Errorf("segredo trocado lá: %q", got)
	}
	e.connectionsOf(t, sb.ID, srv.ID)
	if v := e.view(t, e.Ana); v.State != mcpservers.LoginConnected {
		t.Errorf("a pessoa não tem o que refazer: %+v", v)
	}
	req := oauthRequest("docs")
	req.ClientID, req.ClientSecret = new("acme"), "segredo-2"
	if now, err := e.change(e.Admin, srv.ID, req); err != nil || now.Issuer != issuer || now.LoginProblem != "" {
		t.Fatalf("%+v %v", now, err)
	}
	if got, failed := use(t, e.open(t, sb.ID, srv.ID), "docs"); failed {
		t.Errorf("com o segredo novo, volta sozinho: %q", got)
	}
	e.noSecrets(t)
}

// connectionsOf insiste por dias num client recusado: quem cuida fica sabendo uma vez.
func (e *loginEnv) connectionsOf(t *testing.T, sandboxID, id string) {
	t.Helper()
	for range 5 {
		e.pass(24 * time.Hour)
		_, _ = use(t, e.open(t, sandboxID, id), "docs")
	}
	if told := e.told(); len(told) != 1 || !strings.HasPrefix(told[0], e.Admin.ID+": ") || !strings.Contains(told[0], "recusou o client") {
		t.Errorf("quem cuida é avisado uma vez: %q", told)
	}
	if got := e.audits(t, "mcp.login_failed"); len(got) != 1 {
		t.Errorf("%+v", got)
	}
	if srv, _ := e.Store.GetMCPServer(ctx, id); srv.LoginProblem != cp.MCPProblemClient {
		t.Errorf("a tela mostra o motivo: %+v", srv)
	}
}

// A plataforma alcançada da internet usa o endereço do documento dela, onde ele é aceito.
func TestClientPeloDocumento(t *testing.T) {
	e := setupLogin(t)
	srv := e.create(t, e.Admin, org, oauthRequest("docs"))
	if _, ok := e.ClientDocument(srv.ID); ok {
		t.Error("sem dizer que é alcançada, não há documento")
	}
	callback := cptest.MCPLoginCallback + "/" + srv.ID
	document := callback + "/client.json"
	e.UseLogins(mcpservers.LoginDeps{Callback: cptest.MCPLoginCallback, Documents: true, Now: e.clock})
	if doc, ok := e.ClientDocument(srv.ID); !ok || doc.ID != document || !slices.Equal(doc.Redirects, []string{callback}) || doc.Method != "none" {
		t.Errorf("%+v", doc)
	}
	if _, ok := e.ClientDocument("../outro"); ok {
		t.Error("só com o id de um servidor")
	}
	e.login.Set(func(s *cptest.MCPLoginState) {
		s.Issuer = map[string]any{"client_id_metadata_document_supported": true}
	})
	e.login.AddClient(document, "")
	if _, err := e.Approve(ctx, e.Admin, srv.ID, issuer); err != nil {
		t.Fatal(err)
	}
	e.connect(t, e.Ana, srv.ID)
	if e.login.Asked("/register") != 0 {
		t.Error("não precisava se cadastrar")
	}
}

// O acesso se renova sozinho antes de vencer, uma vez só, mesmo com muitos pedidos juntos.
func TestRenovacaoConcorrente(t *testing.T) {
	e := setupLogin(t)
	srv := e.approved(t)
	e.connect(t, e.Ana, srv.ID)
	sb := e.sandbox(t, "")
	before := e.login.Asked("/token")
	e.pass(56 * time.Minute)
	var wg sync.WaitGroup
	for range 4 {
		s := e.open(t, sb.ID, srv.ID)
		wg.Go(func() {
			if got, failed := use(t, s, "docs"); failed {
				t.Errorf("%q", got)
			}
		})
	}
	wg.Wait()
	if n := e.login.Asked("/token") - before; n != 1 {
		t.Errorf("%d renovações", n)
	}
	// Derrubado antes da hora: um 401 renova, e o agente não percebe.
	e.login.DropAccess()
	if got, failed := use(t, e.open(t, sb.ID, srv.ID), "docs"); failed {
		t.Errorf("%q", got)
	}
	// De novo logo depois: não insiste.
	before = e.login.Asked("/token")
	e.login.DropAccess()
	if _, failed := use(t, e.open(t, sb.ID, srv.ID), "docs"); !failed || e.login.Asked("/token") != before {
		t.Errorf("%d renovações em sequência", e.login.Asked("/token")-before)
	}
	e.pass(11 * time.Minute)
	if got, failed := use(t, e.open(t, sb.ID, srv.ID), "docs"); failed {
		t.Errorf("depois do intervalo: %q", got)
	}
	if len(e.told()) != 0 {
		t.Errorf("nada disso é assunto da pessoa: %q", e.told())
	}
}

// Quem pediu desiste no meio da renovação: ela termina, e o token novo não se perde.
func TestRenovacaoNaoSePerde(t *testing.T) {
	e := setupLogin(t)
	srv := e.approved(t)
	e.connect(t, e.Admin, srv.ID)
	e.connect(t, e.Ana, srv.ID)
	sb := e.sandbox(t, "")
	e.pass(2 * time.Hour)
	asked, cancel := context.WithCancel(ctx)
	defer cancel()
	left := make(chan struct{}) // a renovação só termina depois de quem pediu ir embora
	e.login.Set(func(s *cptest.MCPLoginState) { s.BeforeRenew = func() { cancel(); <-left } })
	_, err := e.Test(asked, e.Admin, srv.ID)
	close(left)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("quem pediu desistiu: %v", err)
	}
	e.login.Set(func(s *cptest.MCPLoginState) { s.BeforeRenew = nil })
	before := e.login.Asked("/token")
	if report, err := e.Test(ctx, e.Admin, srv.ID); err != nil || len(report.Tools) != 2 || e.login.Asked("/token") != before {
		t.Errorf("a renovação terminou, e o token novo ficou: %+v %v", report, err)
	}

	// O cofre cai entre a prova de gravação e o token novo: ele fica na memória e vale.
	e.pass(2 * time.Hour)
	e.login.Set(func(s *cptest.MCPLoginState) { s.BeforeRenew = func() { e.vault.setWrite(errors.New("fora")) } })
	if got, failed := use(t, e.open(t, sb.ID, srv.ID), "docs"); failed {
		t.Errorf("%q", got)
	}
	if got, failed := use(t, e.open(t, sb.ID, srv.ID), "docs"); failed {
		t.Errorf("com o cofre fora: %q", got)
	}
	e.login.Set(func(s *cptest.MCPLoginState) { s.BeforeRenew = nil })
	e.vault.setWrite(nil)
	e.Close() // a plataforma para, e grava o que faltava
	l, err := e.Store.GetMCPLogin(ctx, srv.ID, e.Ana.ID)
	if err != nil {
		t.Fatal(err)
	}
	if g, err := e.vault.MCPGrant(ctx, l); err != nil || e.login.User(g.Access) != e.Ana.Name {
		t.Errorf("o token novo no cofre: %v", err)
	}

	// Com o cofre fora desde o começo, o token de renovação não é gasto.
	e.pass(2 * time.Hour)
	e.vault.setWrite(errors.New("fora"))
	before = e.login.Asked("/token")
	if got, failed := use(t, e.open(t, sb.ID, srv.ID), "docs"); !failed || !strings.Contains(got, "não foi possível renovar") || e.login.Asked("/token") != before {
		t.Errorf("%q", got)
	}
	e.vault.setWrite(nil)
	e.pass(time.Minute)
	if got, failed := use(t, e.open(t, sb.ID, srv.ID), "docs"); failed {
		t.Errorf("volta sozinho: %q", got)
	}
}

// Quando só a pessoa resolve, ela é avisada uma vez, e a auditoria registra.
func TestAutorizarDeNovo(t *testing.T) {
	for name, c := range map[string]struct {
		setup func(*cptest.MCPLoginState)
		end   func(e *loginEnv)
		state string
	}{
		"revogada no servidor": {nil, func(e *loginEnv) { e.login.DropAll() }, mcpservers.LoginAgain},
		"cadastro esquecido":   {nil, func(e *loginEnv) { e.login.DropClients() }, mcpservers.LoginAgain},
		"sem renovação":        {func(s *cptest.MCPLoginState) { s.NoRefresh = true }, func(*loginEnv) {}, mcpservers.LoginExpired},
	} {
		t.Run(name, func(t *testing.T) {
			e := setupLogin(t)
			if c.setup != nil {
				e.login.Set(c.setup)
			}
			srv := e.approved(t)
			e.connect(t, e.Ana, srv.ID)
			sb := e.sandbox(t, "")
			if got, failed := use(t, e.open(t, sb.ID, srv.ID), "docs"); failed {
				t.Fatal(got)
			}
			s := e.open(t, sb.ID, srv.ID)
			e.pass(2 * time.Hour)
			c.end(e)
			for range 3 {
				if got, failed := use(t, s, "docs"); !failed || !strings.Contains(got, "autorizar de novo") {
					t.Errorf("%q", got)
				}
			}
			if v := e.view(t, e.Ana); v.State != c.state {
				t.Errorf("%+v", v)
			}
			if told := e.told(); len(told) != 1 || !strings.HasPrefix(told[0], e.Ana.ID) || !strings.Contains(told[0], "docs") {
				t.Errorf("%q", told)
			}
			if got := e.audits(t, "mcp.login_failed"); len(got) != 1 {
				t.Errorf("%+v", got)
			}
			if got, _ := use(t, e.open(t, sb.ID, srv.ID), "docs"); !strings.Contains(got, "autorizar de novo") {
				t.Errorf("%q", got)
			}
			e.connect(t, e.Ana, srv.ID)
			if got, failed := use(t, e.open(t, sb.ID, srv.ID), "docs"); failed {
				t.Errorf("autorizado de novo: %q", got)
			}
			e.noSecrets(t)
		})
	}
}

// O servidor diz que falta uma permissão: a próxima autorização a pede.
func TestPermissaoQueFalta(t *testing.T) {
	e := setupLogin(t)
	srv := e.approved(t)
	e.connect(t, e.Ana, srv.ID)
	sb := e.sandbox(t, "")
	s := e.open(t, sb.ID, srv.ID)
	e.remote.set(func() {
		e.remote.wrap = func(w http.ResponseWriter, r *http.Request, next http.Handler) {
			if r.Host == host && r.URL.Path == "/mcp" && r.Header.Get("Authorization") != "" {
				w.Header().Set("WWW-Authenticate", `Bearer error="insufficient_scope", scope="docs:escrever"`)
				w.WriteHeader(http.StatusForbidden)
				return
			}
			e.login.Wrap(next).ServeHTTP(w, r)
		}
	})
	for range 2 {
		if got, failed := use(t, s, "docs"); !failed || !strings.Contains(got, "falta uma permissão") {
			t.Errorf("%q", got)
		}
	}
	if v := e.view(t, e.Ana); v.State != mcpservers.LoginConnected || !slices.Contains(v.Wanted, "docs:escrever") {
		t.Errorf("%+v", v)
	}
	if started, err := e.Service.Connect(ctx, e.Ana, web, srv.ID); err != nil || !slices.Contains(started.Scopes, "docs:escrever") || !slices.Contains(started.Scopes, "docs:ler") {
		t.Errorf("%+v %v", started, err)
	}
}

// As conexões da pessoa, também as que ela não usa mais, e o que cada papel pode.
func TestAsConexoesDaPessoa(t *testing.T) {
	e := setupLogin(t)
	srv := e.approved(t)
	e.connect(t, e.Ana, srv.ID)
	mine, err := e.OwnLogins(ctx, e.Ana)
	if err != nil || len(mine) != 1 || mine[0].Server != "docs" || mine[0].Idle || mine[0].Issuer != issuer {
		t.Fatalf("%+v %v", mine, err)
	}
	if list, err := e.OwnLogins(ctx, e.Bia); err != nil || len(list) != 0 {
		t.Errorf("as de outra pessoa: %+v %v", list, err)
	}
	e.rules(t, func(p *cp.ProfilePolicy) { p.MCPLogins = false })
	if mine, _ := e.OwnLogins(ctx, e.Ana); len(mine) != 1 || !mine[0].Idle {
		t.Errorf("com a regra desligada, ela aparece parada: %+v", mine)
	}
	if list, _ := e.List(ctx, e.Ana, org); list.Items[0].Blocked != mcpservers.BlockedLogins {
		t.Errorf("e a tela diz por quê: %+v", list.Items[0])
	}
	for name, try := range map[string]func() error{
		"cadastrar": func() error { _, err := e.Create(ctx, e.Admin, org, oauthRequest("x")); return err },
		"mudar":     func() error { _, err := e.change(e.Admin, srv.ID, oauthRequest("docs")); return err },
		"aprovar":   func() error { _, err := e.Approve(ctx, e.Admin, srv.ID, issuer); return err },
		"conectar":  func() error { _, err := e.Service.Connect(ctx, e.Bia, web, srv.ID); return err },
	} {
		if err := try(); !errors.Is(err, cp.ErrConflict) {
			t.Errorf("%s com a regra desligada: %v", name, err)
		}
	}
	// Quem virou auditor não conecta, mas ainda desfaz o que deixou.
	auditor := e.Ana
	auditor.Role = cp.RoleAuditor
	if _, err := e.SetLoginTasks(ctx, auditor, srv.ID, true); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("%v", err)
	}
	if _, err := e.SetLoginTasks(ctx, auditor, srv.ID, false); err != nil {
		t.Errorf("fechar pode: %v", err)
	}
	if out, err := e.Disconnect(ctx, auditor, srv.ID); err != nil || out.Revocation != mcpservers.RevocationDone {
		t.Errorf("%+v %v", out, err)
	}
	if _, err := e.SetLoginTasks(ctx, e.Ana, srv.ID, false); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("sem conexão: %v", err)
	}
}

// Desfazer funciona também quando o servidor de login não ajuda, e diz o que falta.
func TestRevogacaoQueNaoSai(t *testing.T) {
	for name, c := range map[string]struct {
		change func(*cptest.MCPLoginState)
		later  func(*cptest.MCPLoginState)
		want   string
	}{
		"não oferece": {func(s *cptest.MCPLoginState) { s.Issuer = map[string]any{"revocation_endpoint": nil} }, nil, mcpservers.RevocationManual},
		"fora do ar":  {nil, func(s *cptest.MCPLoginState) { s.Status = 503 }, mcpservers.RevocationFailed},
	} {
		e := setupLogin(t)
		if c.change != nil {
			e.login.Set(c.change)
		}
		srv := e.approved(t)
		e.connect(t, e.Ana, srv.ID)
		if c.later != nil {
			e.login.Set(c.later)
		}
		if out, err := e.Disconnect(ctx, e.Ana, srv.ID); err != nil || out.Revocation != c.want || out.Issuer != issuer {
			t.Errorf("%s: %+v %v", name, out, err)
		}
		if v := e.view(t, e.Ana); v.State != mcpservers.LoginNone {
			t.Errorf("%s: %+v", name, v)
		}
	}
}

// Com o banco ou o cofre fora, nada finge que deu certo.
func TestLoginComOBancoOuOCofreFora(t *testing.T) {
	e := setupLogin(t)
	srv := e.approved(t)
	e.connect(t, e.Ana, srv.ID)
	sb := e.sandbox(t, "")
	for op, tries := range map[string]map[string]func() error{
		"GetMCPLogin": {
			"listar":   func() error { _, err := e.List(ctx, e.Ana, org); return err },
			"conectar": func() error { _, err := e.Service.Connect(ctx, e.Ana, web, srv.ID); return err },
			"desfazer": func() error { _, err := e.Disconnect(ctx, e.Ana, srv.ID); return err },
			"tarefas":  func() error { _, err := e.SetLoginTasks(ctx, e.Ana, srv.ID, true); return err },
			"abrir":    func() error { _, err := e.Open(ctx, sb.ID, "s1", srv.ID); return err },
			"testar":   func() error { _, err := e.Test(ctx, e.Admin, srv.ID); return err },
		},
		"PutMCPLogin": {"tarefas": func() error { _, err := e.SetLoginTasks(ctx, e.Ana, srv.ID, true); return err }},
		"DeleteMCPLogin": {"desfazer": func() error {
			_, err := e.Disconnect(ctx, e.Bia, srv.ID)
			return errors.Join(err, storetest.ErrInjected)
		}},
		"MCPLogins": {"as minhas": func() error { _, err := e.OwnLogins(ctx, e.Ana); return err }},
		"GetMCPServer": {
			"conectar":  func() error { _, err := e.Service.Connect(ctx, e.Ana, web, srv.ID); return err },
			"desfazer":  func() error { _, err := e.Disconnect(ctx, e.Ana, srv.ID); return err },
			"tarefas":   func() error { _, err := e.SetLoginTasks(ctx, e.Ana, srv.ID, true); return err },
			"as minhas": func() error { _, err := e.OwnLogins(ctx, e.Ana); return err },
			"aprovar":   func() error { _, err := e.Approve(ctx, e.Admin, srv.ID, issuer); return err },
		},
		"ProfilePolicy":   {"conectar": func() error { _, err := e.Service.Connect(ctx, e.Ana, web, srv.ID); return err }},
		"UpdateMCPServer": {"aprovar": func() error { _, err := e.Approve(ctx, e.Admin, srv.ID, issuer); return err }},
	} {
		for what, try := range tries {
			e.db.Fail(op)
			if err := try(); !errors.Is(err, storetest.ErrInjected) {
				t.Errorf("%s sem %s: %v", what, op, err)
			}
			e.db.Fail()
		}
	}
	e.vault.remove = errors.New("fora")
	if _, err := e.Disconnect(ctx, e.Ana, srv.ID); !errors.Is(err, cp.ErrSecretsUnavailable) {
		t.Errorf("sem apagar o token, a conexão não some: %v", err)
	}
	if v := e.view(t, e.Ana); v.State != mcpservers.LoginConnected {
		t.Errorf("%+v", v)
	}
	e.vault.remove = nil
	e.vault.read = errors.New("fora")
	if _, err := e.Service.Connect(ctx, e.Bia, web, srv.ID); !errors.Is(err, cp.ErrSecretsUnavailable) {
		t.Errorf("conectar com o cofre fora: %v", err)
	}
	if got, failed := use(t, e.open(t, sb.ID, srv.ID), "docs"); !failed {
		t.Errorf("%q", got)
	}
	if out, err := e.Disconnect(ctx, e.Ana, srv.ID); err != nil || out.Revocation != mcpservers.RevocationManual {
		t.Errorf("sem ler o token, ainda desfaz: %+v %v", out, err)
	}
	e.vault.read = nil
	e.db.Fail("ReadyMCPServer")
	if _, err := e.Approve(ctx, e.Admin, srv.ID, issuer); !errors.Is(err, storetest.ErrInjected) {
		t.Errorf("aprovação pela metade: %v", err)
	}
	e.db.Fail()
	if _, err := e.Approve(ctx, e.Admin, srv.ID, issuer); err != nil {
		t.Errorf("aprovar de novo resolve: %v", err)
	}
	e.connect(t, e.Ana, srv.ID)
	e.db.Fail("MCPServerLogins")
	if err := e.Delete(ctx, e.Admin, srv.ID); !errors.Is(err, storetest.ErrInjected) {
		t.Errorf("apagar sem saber das conexões: %v", err)
	}
}

// O motivo chega à tela de quem cuida do servidor, sem a resposta crua.
func TestLoginQueNaoServe(t *testing.T) {
	e := setupLogin(t)
	srv := e.create(t, e.Admin, org, oauthRequest("docs"))
	json := func(body string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(body))
		}
	}
	const resource, login = "mcp.example.com/.well-known/oauth-protected-resource/mcp", "login.example.com/.well-known/oauth-authorization-server"
	for want, c := range map[mcpservers.Reason]struct {
		at   string
		page http.HandlerFunc
	}{
		mcpservers.ReasonNoLogin:       {resource, http.NotFound},
		mcpservers.ReasonLoginResource: {resource, json(`{"resource":"https://leia-me.example.com"}`)},
		mcpservers.ReasonLoginMetadata: {login, json(`{"issuer":"leia-me"}`)},
		mcpservers.ReasonLoginPKCE:     {login, json(`{"issuer":"https://login.example.com","authorization_endpoint":"https://login.example.com/a","token_endpoint":"https://login.example.com/t"}`)},
		mcpservers.ReasonLoginDown:     {login, func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }},
	} {
		e.login.Set(func(s *cptest.MCPLoginState) { s.Pages = map[string]http.HandlerFunc{c.at: c.page} })
		report, err := e.Test(ctx, e.Admin, srv.ID)
		if err != nil || report.Reason != want || report.Login != nil {
			t.Errorf("%s: %+v %v", want, report, err)
		}
		if _, err := e.Approve(ctx, e.Admin, srv.ID, issuer); reason(err) != want || err.Error() == "" || strings.Contains(err.Error(), "leia-me") {
			t.Errorf("%s: %v", want, err)
		}
	}
	e.login.Set(func(s *cptest.MCPLoginState) {
		s.Pages = map[string]http.HandlerFunc{"login.example.com/register": json(`{}`)}
	})
	if _, err := e.Approve(ctx, e.Admin, srv.ID, issuer); reason(err) != mcpservers.ReasonLoginClient {
		t.Errorf("cadastro recusado: %v", err)
	}
}

// O que o cofre não aceitou é gravado assim que ele volta, sem esperar o próximo uso.
func TestGravaQuandoOCofreVolta(t *testing.T) {
	e := setupLogin(t)
	srv := e.approved(t)
	e.connect(t, e.Ana, srv.ID)
	sb := e.sandbox(t, "")
	e.pass(2 * time.Hour)
	e.login.Set(func(s *cptest.MCPLoginState) { s.BeforeRenew = func() { e.vault.setWrite(errors.New("fora")) } })
	if got, failed := use(t, e.open(t, sb.ID, srv.ID), "docs"); failed {
		t.Fatal(got)
	}
	l, err := e.Store.GetMCPLogin(ctx, srv.ID, e.Ana.ID)
	if err != nil {
		t.Fatal(err)
	}
	saved := func() bool {
		g, err := e.vault.MCPGrant(ctx, l)
		return err == nil && e.login.User(g.Access) != ""
	}
	e.SaveLogins(ctx)
	if saved() {
		t.Error("o cofre ainda está fora")
	}
	e.vault.setWrite(nil)
	watching, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); e.WatchLogins(watching, time.Millisecond) }()
	for deadline := time.Now().Add(10 * time.Second); !saved() && time.Now().Before(deadline); {
		time.Sleep(time.Millisecond)
	}
	stop()
	<-done
	if !saved() {
		t.Error("o token novo não chegou ao cofre")
	}
}

// A lista diz se a regra aceita o login de cada pessoa, e o endereço de retorno só a quem cuida.
func TestListaDizSeAceitaLogins(t *testing.T) {
	e := setupLogin(t)
	for _, on := range []bool{true, false} {
		e.rules(t, func(p *cp.ProfilePolicy) { p.MCPLogins = on })
		if list, err := e.List(ctx, e.Admin, org); err != nil || list.Logins != on {
			t.Errorf("quem cuida, com a regra em %v: %+v %v", on, list, err)
		}
		if list, err := e.List(ctx, e.Ana, org); err != nil || list.Logins != on {
			t.Errorf("quem recebe, com a regra em %v: %+v %v", on, list, err)
		}
	}
}

// Um acesso sem renovação vale até o último minuto, e só então a pessoa é chamada.
func TestAcessoSemRenovacao(t *testing.T) {
	e := setupLogin(t)
	e.login.Set(func(s *cptest.MCPLoginState) { s.NoRefresh, s.Life = true, time.Hour })
	srv := e.approved(t)
	e.connect(t, e.Ana, srv.ID)
	sb := e.sandbox(t, "")
	e.pass(58 * time.Minute)
	if got, failed := use(t, e.open(t, sb.ID, srv.ID), "docs"); failed || len(e.told()) != 0 {
		t.Errorf("perto do fim: %q %v", got, e.told())
	}
	e.pass(3 * time.Minute)
	if got, failed := use(t, e.open(t, sb.ID, srv.ID), "docs"); !failed {
		t.Errorf("vencido: %q", got)
	}
	if v := e.view(t, e.Ana); v.State != mcpservers.LoginExpired || len(e.told()) != 1 || len(e.audits(t, "mcp.login_failed")) != 1 {
		t.Errorf("%+v %v", v, e.told())
	}
}

// O cadastro da plataforma no servidor de login sumiu do cofre: um token de outro client não é
// renovado, e o client informado precisa ser informado de novo.
func TestCadastroDaPlataformaSumiu(t *testing.T) {
	e := setupLogin(t)
	srv := e.approved(t)
	e.connect(t, e.Ana, srv.ID)
	sb := e.sandbox(t, "")
	if err := e.vault.DeleteMCPApp(ctx, srv.ID); err != nil {
		t.Fatal(err)
	}
	e.pass(2 * time.Hour)
	before := e.login.Asked("/token")
	if got, failed := use(t, e.open(t, sb.ID, srv.ID), "docs"); !failed || e.login.Asked("/token") != before {
		t.Errorf("%q", got)
	}
	if v := e.view(t, e.Ana); v.State != mcpservers.LoginAgain {
		t.Errorf("%+v", v)
	}
	e.connect(t, e.Ana, srv.ID)
	if got, failed := use(t, e.open(t, sb.ID, srv.ID), "docs"); failed {
		t.Errorf("conectar de novo resolve: %q", got)
	}

	e = setupLogin(t)
	e.login.AddClient("acme", "segredo-1")
	srv = e.approved(t, func(r *mcpservers.Request) { r.ClientID, r.ClientSecret = new("acme"), "segredo-1" })
	if err := e.vault.DeleteMCPApp(ctx, srv.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Service.Connect(ctx, e.Ana, web, srv.ID); !errors.Is(err, cp.ErrConflict) || !strings.Contains(err.Error(), "informe-os de novo") {
		t.Errorf("%v", err)
	}
}

// O client informado é de um servidor de login: o segredo dele não vai a outro.
func TestClientInformadoNaoSegueParaOutroLogin(t *testing.T) {
	e := setupLogin(t)
	e.login.AddClient("acme", "segredo-1")
	srv := e.approved(t, func(r *mcpservers.Request) { r.ClientID, r.ClientSecret = new("acme"), "segredo-1" })
	e.connect(t, e.Ana, srv.ID)
	const other = "https://outro.example.com"
	e.login.Set(func(s *cptest.MCPLoginState) {
		s.Resource = map[string]any{"authorization_servers": []string{other}}
		s.Pages = map[string]http.HandlerFunc{"outro.example.com/.well-known/oauth-authorization-server": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"issuer":"` + other + `","authorization_endpoint":"` + other + `/a","token_endpoint":"` + other + `/t","code_challenge_methods_supported":["S256"]}`))
		}}
	})
	if _, err := e.Approve(ctx, e.Admin, srv.ID, other); !errors.Is(err, cp.ErrConflict) || !strings.Contains(err.Error(), "informe o deste") {
		t.Errorf("%v", err)
	}
	if report, err := e.Test(ctx, e.Admin, srv.ID); err != nil || report.Login.Client != mcpservers.ClientOther {
		t.Errorf("a tela não oferece o que vai falhar: %+v %v", report.Login, err)
	}
	e.connected(t, srv.ID, issuer)
}

// O servidor de login esquece a plataforma no meio da autorização: a pessoa lê o motivo, e a
// próxima tentativa faz outro cadastro.
func TestCadastroRecusadoNaVolta(t *testing.T) {
	e := setupLogin(t)
	srv := e.approved(t)
	started, err := e.Service.Connect(ctx, e.Ana, web, srv.ID)
	if err != nil {
		t.Fatal(err)
	}
	back := e.login.Approve(t, started.URL, e.Ana.Name)
	e.login.DropClients()
	id, err := e.back(e.Ana, web, back)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := e.Authorization(e.Ana, web, id); err != nil || got.State != mcpservers.AuthorizationFailed || !strings.Contains(got.Message, "não reconheceu o cadastro") {
		t.Errorf("%+v %v", got, err)
	}
	before := e.login.Asked("/register")
	e.connect(t, e.Ana, srv.ID)
	if e.login.Asked("/register") != before+1 {
		t.Error("faltou o cadastro novo")
	}
	e.noSecrets(t)
}

// Uma réplica que perdeu a vez não fala com o servidor de login: a outra já pode ter gasto o
// mesmo token de renovação (ADR 0058).
func TestSemAVezNaoRenova(t *testing.T) {
	e := setupLogin(t)
	srv := e.approved(t)
	e.connect(t, e.Ana, srv.ID)
	sb := e.sandbox(t, "")
	e.pass(2 * time.Hour)
	before := e.login.Asked("/token")
	e.remote.CloseClientConnections()
	e.client.WrapDial(func(standby.Dial) standby.Dial {
		return func(context.Context, string, string) (net.Conn, error) { return nil, errors.New("sem a vez") }
	})
	if got, failed := use(t, e.open(t, sb.ID, srv.ID), "docs"); !failed || e.login.Asked("/token") != before {
		t.Errorf("%q", got)
	}
	if v := e.view(t, e.Ana); v.State != mcpservers.LoginConnected {
		t.Errorf("a conexão continua boa para a outra réplica: %+v", v)
	}
}

// Uma aprovação que falha, por qualquer motivo, não desfaz a conexão de ninguém.
func TestAprovacaoQueFalhaNaoDesfazNada(t *testing.T) {
	const other = "https://outro.example.com"
	for name, spoil := range map[string]func(*loginEnv, *cptest.MCPLoginState){
		"cadastro recusado": func(_ *loginEnv, s *cptest.MCPLoginState) { s.Pages["outro.example.com/register"] = http.NotFound },
		"cadastro fora do ar": func(_ *loginEnv, s *cptest.MCPLoginState) {
			s.Pages["outro.example.com/register"] = func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }
		},
		"cofre que não lê":    func(e *loginEnv, _ *cptest.MCPLoginState) { e.vault.read = errors.New("fora") },
		"cofre que não grava": func(e *loginEnv, _ *cptest.MCPLoginState) { e.vault.setWrite(errors.New("fora")) },
	} {
		t.Run(name, func(t *testing.T) {
			e := setupLogin(t)
			srv := e.approved(t)
			e.connect(t, e.Ana, srv.ID)
			e.login.Set(func(s *cptest.MCPLoginState) { e.moveTo(s, other); spoil(e, s) })
			if _, err := e.Approve(ctx, e.Admin, srv.ID, other); err == nil {
				t.Error("deveria falhar")
			}
			e.vault.read = nil
			e.vault.setWrite(nil)
			e.connected(t, srv.ID, issuer)
		})
	}

	e := setupLogin(t)
	srv := e.approved(t)
	e.connect(t, e.Ana, srv.ID)
	e.login.Set(func(s *cptest.MCPLoginState) { e.moveTo(s, other) })
	if now, err := e.Approve(ctx, e.Admin, srv.ID, other); err != nil || now.Issuer != other || now.LoginHost != "outro.example.com" {
		t.Fatalf("%+v %v", now, err)
	}
	e.WaitRevocations()
	if _, err := e.Store.GetMCPLogin(ctx, srv.ID, e.Ana.ID); !errors.Is(err, cp.ErrNotFound) || e.login.Users() != "" {
		t.Errorf("a que dá certo desfaz e revoga, com o cadastro antigo: %v %q", err, e.login.Users())
	}
}

// moveTo faz o servidor MCP indicar outro login, que cadastra a plataforma sozinho.
func (e *loginEnv) moveTo(s *cptest.MCPLoginState, other string) {
	host := strings.TrimPrefix(other, "https://")
	reply := func(status int, body string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		}
	}
	s.Resource = map[string]any{"authorization_servers": []string{other}}
	s.Pages = map[string]http.HandlerFunc{
		host + "/.well-known/oauth-authorization-server": reply(200, `{"issuer":"`+other+`","authorization_endpoint":"`+other+`/a","token_endpoint":"`+other+`/t","registration_endpoint":"`+other+`/register","code_challenge_methods_supported":["S256"]}`),
		host + "/register": reply(201, `{"client_id":"novo"}`),
	}
}

// A volta que chega pelo endereço de outro servidor MCP não vale: é a de quem mistura dois
// servidores de login para receber o código de um no outro.
func TestVoltaPeloEnderecoDeOutroServidor(t *testing.T) {
	e := setupLogin(t)
	e.login.Set(func(s *cptest.MCPLoginState) {
		s.Issuer = map[string]any{"authorization_response_iss_parameter_supported": nil}
	})
	srv := e.approved(t)
	started, err := e.Service.Connect(ctx, e.Ana, web, srv.ID)
	if err != nil {
		t.Fatal(err)
	}
	q := e.login.Approve(t, started.URL, e.Ana.Name)
	id, err := e.Return(ctx, e.Ana, web, mcpservers.Answer{Server: "mcp-outro", State: q.Get("state"), Code: q.Get("code")})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := e.Authorization(e.Ana, web, id); got.State != mcpservers.AuthorizationFailed || e.login.Asked("/token") != 0 {
		t.Errorf("o código não vai a lugar nenhum: %+v, %d pedidos", got, e.login.Asked("/token"))
	}
}

// A página de login e o alcance do acesso também são aprovados: se mudam, ninguém se conecta até
// alguém conferir, e quem já estava conectado continua.
func TestAPaginaEOAlcanceSaoAprovados(t *testing.T) {
	for name, c := range map[string]struct {
		change         func(*cptest.MCPLoginState)
		host, resource string
	}{
		"página": {func(s *cptest.MCPLoginState) {
			s.Issuer = map[string]any{"authorization_endpoint": "https://entrar.example.com/authorize"}
		}, "entrar.example.com", ""},
		"alcance": {func(s *cptest.MCPLoginState) { s.Resource = map[string]any{"resource": "https://mcp.example.com"} }, "login.example.com", "https://mcp.example.com"},
	} {
		t.Run(name, func(t *testing.T) {
			e := setupLogin(t)
			srv := e.approved(t)
			e.connect(t, e.Ana, srv.ID)
			e.login.Set(c.change)
			if _, err := e.Service.Connect(ctx, e.Bia, web, srv.ID); reason(err) != mcpservers.ReasonLoginChanged {
				t.Errorf("%v", err)
			}
			report, err := e.Test(ctx, e.Admin, srv.ID)
			if err != nil || report.Login.Approved || report.Login.Host != c.host || report.Login.Resource != c.resource {
				t.Errorf("%+v %v", report.Login, err)
			}
			if _, err := e.Approve(ctx, e.Admin, srv.ID, issuer); reason(err) != mcpservers.ReasonLoginChanged {
				t.Errorf("aprovar sem ter lido o novo: %v", err)
			}
			now, err := e.Service.Approve(ctx, e.Admin, srv.ID, mcpservers.Approval{Issuer: issuer, Host: c.host, Resource: c.resource})
			if err != nil || now.LoginHost != c.host || now.LoginResource != c.resource {
				t.Fatalf("%+v %v", now, err)
			}
			if _, err := e.Service.Connect(ctx, e.Bia, web, srv.ID); err != nil {
				t.Error(err)
			}
			e.connected(t, srv.ID, issuer)
		})
	}
}

// Quem muda o servidor pela API sem falar do login não o perde. O segredo que o cofre não tem
// mais, ou que era de outro endereço, é pedido de novo.
func TestMudarSemFalarDoClient(t *testing.T) {
	e := setupLogin(t)
	e.login.AddClient("acme", "segredo-1")
	srv := e.approved(t, func(r *mcpservers.Request) {
		r.ClientID, r.ClientSecret, r.Scopes = new("acme"), "segredo-1", []string{"docs:ler"}
	})
	e.connect(t, e.Ana, srv.ID)
	req := mcpservers.Request{Name: "docs", Description: "Outra.", URL: cptest.MCPLoginServer}
	now, err := e.change(e.Admin, srv.ID, req)
	if err != nil || now.ClientID != "acme" || !now.HasSecret || now.Enabled || !slices.Equal(now.Scopes, []string{"docs:ler"}) {
		t.Fatalf("%+v %v", now, err)
	}
	e.connected(t, srv.ID, issuer)

	moved := req
	moved.URL += "/v2"
	if _, err := e.change(e.Admin, srv.ID, moved); !errors.Is(err, cp.ErrInvalidInput) || !strings.Contains(err.Error(), "segredo do client") {
		t.Errorf("para outro endereço, o segredo não segue: %v", err)
	}
	e.connected(t, srv.ID, issuer)
	if err := e.vault.DeleteMCPApp(ctx, srv.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.change(e.Admin, srv.ID, req); !errors.Is(err, cp.ErrInvalidInput) || !strings.Contains(err.Error(), "segredo do client") {
		t.Errorf("o client não vira público em silêncio: %v", err)
	}
	e.vault.read = errors.New("fora")
	if _, err := e.change(e.Admin, srv.ID, req); !errors.Is(err, cp.ErrSecretsUnavailable) {
		t.Errorf("%v", err)
	}
	e.vault.read = nil
	req.ClientSecret = "segredo-1"
	if _, err := e.change(e.Admin, srv.ID, req); err != nil {
		t.Error(err)
	}
	req.ClientSecret, req.ClientID, req.Scopes = "", new(""), []string{}
	if now, err := e.change(e.Admin, srv.ID, req); err != nil || now.ClientID != "" || now.HasSecret || now.Issuer != "" || len(now.Scopes) != 0 {
		t.Errorf("client vazio o tira: %+v %v", now, err)
	}
}

// Parar espera as revogações por um prazo, e diz quantas ficaram.
func TestPararEsperaAsRevogacoes(t *testing.T) {
	e := setupLogin(t)
	srv := e.approved(t)
	e.connect(t, e.Ana, srv.ID)
	e.connect(t, e.Bia, srv.ID)
	arrived, release := make(chan struct{}, 9), make(chan struct{})
	e.login.Set(func(s *cptest.MCPLoginState) {
		s.Pages = map[string]http.HandlerFunc{"login.example.com/revoke": func(w http.ResponseWriter, _ *http.Request) {
			arrived <- struct{}{}
			<-release
		}}
	})
	if err := e.Delete(ctx, e.Admin, srv.ID); err != nil {
		t.Fatal(err)
	}
	<-arrived
	e.SetRevokeWait(50 * time.Millisecond)
	e.Close()
	if got := e.log.String(); !strings.Contains(got, "sem confirmar todas as revogações") || !strings.Contains(got, "faltam=2") {
		t.Errorf("%s", got)
	}
	e.SetRevokeWait(time.Minute)
	time.AfterFunc(50*time.Millisecond, func() { close(release) })
	e.Close()
	if n := len(arrived); n != 3 {
		t.Errorf("com prazo, termina as quatro: faltaram %d", 3-n)
	}
	if told := e.told(); len(told) != 2 || !strings.Contains(told[0], "saiu do cadastro") {
		t.Errorf("%q", told)
	}
}

// O client que volta a ser aceito, sem ninguém mexer na plataforma, tira o aviso da tela. Se
// cair de novo, quem cuida é avisado de novo.
func TestClientQueVoltaASerAceito(t *testing.T) {
	e := setupLogin(t)
	e.login.AddClient("acme", "segredo-1")
	srv := e.approved(t, func(r *mcpservers.Request) { r.ClientID, r.ClientSecret = new("acme"), "segredo-1" })
	e.connect(t, e.Ana, srv.ID)
	sb := e.sandbox(t, "")
	for i, secret := range []string{"outro", "segredo-1", "outro"} {
		e.login.AddClient("acme", secret)
		e.pass(2 * time.Hour)
		if _, failed := use(t, e.open(t, sb.ID, srv.ID), "docs"); failed != (secret == "outro") {
			t.Errorf("%d: %t", i, failed)
		}
		if now, _ := e.Store.GetMCPServer(ctx, srv.ID); (now.LoginProblem != "") != (secret == "outro") {
			t.Errorf("%d: %q", i, now.LoginProblem)
		}
	}
	if told := e.told(); len(told) != 2 {
		t.Errorf("%q", told)
	}

	// Na volta da autorização também.
	started, err := e.Service.Connect(ctx, e.Bia, web, srv.ID)
	if err != nil {
		t.Fatal(err)
	}
	e.login.AddClient("acme", "segredo-1")
	if _, err := e.back(e.Bia, web, e.login.Approve(t, started.URL, e.Bia.Name)); err != nil {
		t.Fatal(err)
	}
	if now, _ := e.Store.GetMCPServer(ctx, srv.ID); now.LoginProblem != "" {
		t.Errorf("%q", now.LoginProblem)
	}
	e.login.AddClient("acme", "outro")
	if started, err = e.Service.Connect(ctx, e.Bia, web, srv.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.back(e.Bia, web, e.login.Approve(t, started.URL, e.Bia.Name)); err != nil {
		t.Fatal(err)
	}
	if now, _ := e.Store.GetMCPServer(ctx, srv.ID); now.LoginProblem != cp.MCPProblemClient {
		t.Error("a troca recusada também conta")
	}
}

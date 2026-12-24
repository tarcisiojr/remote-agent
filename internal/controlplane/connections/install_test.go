package connections_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/connections"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/scm"
)

// installEnv é a plataforma com o GitHub App instalado na organização acme. A Ana mantém
// o time web e tem a própria conta conectada pelo App; ela administra api e site, e só
// escreve em infra. O cofre é da Zoe, que não é da plataforma.
type installEnv struct {
	*oauthEnv
	web *connections.Service
}

const installID = 77

func fullInstall() cptest.AppInstall {
	return cptest.AppInstall{
		Account: "acme",
		Permissions: scm.Permissions{
			"metadata": "read", "contents": "write", "issues": "write", "pull_requests": "write", "actions": "read",
			"workflows": "write", "organization_projects": "write",
		},
		Repos: map[string]map[string]string{
			"acme/api": {"ana": "admin"}, "acme/site": {"ana": "admin"}, "acme/infra": {"ana": "write"}, "acme/cofre": {"zoe": "admin"},
		},
	}
}

func setupInstall(t *testing.T) *installEnv {
	t.Helper()
	e := &installEnv{oauthEnv: setupOAuth(t, true)}
	ctx := context.Background()
	if err := e.Store.SetOrganization(ctx, cp.Organization{Name: "Acme", Policy: cp.TeamPolicy{TeamAccounts: true}}); err != nil {
		t.Fatal(err)
	}
	e.Team(t, "web", map[*cp.User]cp.TeamRole{&e.Ana: cp.TeamMaintainer, &e.Bia: cp.TeamMember})
	e.server.InstallApp(installID, fullInstall())
	e.connected(t, "ana")
	if _, err := e.conns.UpdateApp(ctx, e.Admin, e.app.ID, connections.AppPatch{PrivateKey: new(cptest.AppPEM())}); err != nil {
		t.Fatal(err)
	}
	e.web = e.conns.Team("web")
	return e
}

func (e *installEnv) request(repos ...string) connections.InstallRequest {
	return connections.InstallRequest{AppID: e.app.ID, InstallationID: installID, Name: "Robô", Repositories: &cp.RepoRule{Only: repos}}
}

func (e *installEnv) install(t *testing.T, repos ...string) cp.Connection {
	t.Helper()
	c, err := e.web.Install(context.Background(), e.Ana, e.request(repos...))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func (e *installEnv) conn(t *testing.T, id string) cp.Connection {
	t.Helper()
	c, err := e.Store.GetConnection(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// branch usa a conta como a plataforma: pede o token e chama o servidor.
func (e *installEnv) branch(t *testing.T, id, repo string) error {
	t.Helper()
	ref, err := e.use(t, id)
	if err != nil {
		return err
	}
	_, err = e.client.DefaultBranch(context.Background(), e.server.URL, ref, repo)
	return err
}

func (e *installEnv) issued() int {
	list, _ := e.server.AppTokens()
	return len(list)
}

func reasonOf(err error) string {
	missing, ok := errors.AsType[*cp.AccountMissingError](err)
	if !ok {
		return ""
	}
	return missing.Reason
}

func TestContaDoTimePorInstalacao(t *testing.T) {
	e := setupInstall(t)
	ctx := context.Background()
	c := e.install(t, "acme/api", "acme/site")
	if c.TeamID != "web" || c.OwnerID != "" || c.Auth != cp.AuthInstallation || c.Username != "acme-agentes[bot]" || c.InstallationID != installID || c.CreatedBy != e.Ana.ID {
		t.Fatalf("%+v", c)
	}
	ref, err := e.use(t, c.ID)
	if err != nil || !scm.IsRef(ref) {
		t.Fatalf("quem usa a conta recebe só uma referência: %q %v", ref, err)
	}
	if e.issued() != 0 {
		t.Error("nenhum token antes de alguém precisar dele")
	}
	read, err := e.provider.ResolveGit(ctx, ref, "acme/api", false)
	if err != nil || !e.server.ValidAppToken(read, "acme/api") || e.server.ValidAppToken(read, "acme/site") {
		t.Fatalf("token de um repositório só: %q %v", read, err)
	}
	push, err := e.provider.ResolveGit(ctx, ref, "acme/api", true)
	if err != nil || push == read {
		t.Fatalf("publicar usa outro token: %v", err)
	}
	issued, _ := e.server.AppTokens()
	if fmt.Sprint(issued[0].Permissions) != "map[contents:read]" || fmt.Sprint(issued[1].Permissions) != "map[contents:write workflows:write]" {
		t.Errorf("permissões: %+v", issued)
	}
	if again, err := e.provider.ResolveGit(ctx, ref, "acme/api", false); err != nil || again != read || e.issued() != 2 {
		t.Errorf("enquanto vale, é o mesmo: %v", err)
	}
	e.pass(55 * time.Minute)
	if next, err := e.provider.ResolveGit(ctx, ref, "acme/api", false); err != nil || next == read {
		t.Errorf("perto de vencer, sai outro: %v", err)
	}
	if _, err := e.provider.ResolveGit(ctx, ref, "acme/infra", false); !cp.RepoDenied(err) {
		t.Errorf("fora da lista da conta: %v", err)
	}
	if _, err := e.client.CurrentUser(ctx, e.server.URL, ref); err == nil {
		t.Error("a referência não é um token")
	}
	if _, err := e.client.SearchRepositories(ctx, e.server.URL, ref, scm.RepoQuery{}); err == nil {
		t.Error("a referência não procura repositórios")
	}
	report, err := e.web.Permissions(ctx, e.Ana, c.ID)
	if err != nil || len(report.Permissions) == 0 || report.Permissions[0].State != scm.PermissionGranted {
		t.Errorf("permissões da instalação: %+v %v", report, err)
	}
	// O segredo não aparece em lugar nenhum: nem no registro, nem na auditoria, nem no cofre da conta.
	audit, _ := e.Store.PageAudit(ctx, cp.PageQuery{Limit: 100})
	for _, secret := range []string{read, push, ref, "PRIVATE KEY"} {
		if strings.Contains(e.logs.String()+fmt.Sprint(audit), secret) {
			t.Errorf("vazou %q", secret)
		}
	}
	if _, err := e.web.Delete(ctx, e.Ana, c.ID); err != nil {
		t.Fatal(err)
	}
	eventually(t, "apagar a conta encerra os tokens dela", func() bool { return !e.server.ValidAppToken(push, "acme/api") })
	if _, err := e.provider.ResolveGit(ctx, ref, "acme/api", false); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("a referência da conta apagada: %v", err)
	}
}

// O número da instalação não é segredo: só entra repositório que a pessoa administra.
func TestInstalacaoExigeProva(t *testing.T) {
	e := setupInstall(t)
	ctx := context.Background()
	for name, c := range map[string]struct {
		change func(*connections.InstallRequest)
		want   string
	}{
		"sem administrar":        {func(r *connections.InstallRequest) { r.Repositories.Only = []string{"acme/api", "acme/infra"} }, "acme/infra"},
		"de outra pessoa":        {func(r *connections.InstallRequest) { r.Repositories.Only = []string{"acme/cofre"} }, "acme/cofre"},
		"que não existe":         {func(r *connections.InstallRequest) { r.Repositories.Only = []string{"acme/nada"} }, "acme/nada"},
		"outra instalação":       {func(r *connections.InstallRequest) { r.InstallationID = 78 }, "não administra"},
		"todos":                  {func(r *connections.InstallRequest) { r.Repositories = &cp.AllRepos }, "repositórios"},
		"grupo":                  {func(r *connections.InstallRequest) { r.Repositories.Only = []string{"acme"} }, "um a um"},
		"nenhum":                 {func(r *connections.InstallRequest) { r.Repositories.Only = nil }, "pelo menos um"},
		"lista que não foi dita": {func(r *connections.InstallRequest) { r.Repositories = nil }, "repositórios"},
	} {
		req := e.request("acme/api")
		c.change(&req)
		if _, err := e.web.Install(ctx, e.Ana, req); !errors.Is(err, cp.ErrInvalidInput) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := e.web.Install(ctx, e.Bia, e.request("acme/api")); !errors.Is(err, cp.ErrForbidden) && !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("membro do time: %v", err)
	}
	// Quem administra a plataforma, mas não provou nada no servidor, também não passa.
	if _, err := e.web.Install(ctx, e.Admin, e.request("acme/api")); !errors.Is(err, connections.ErrNotProved) || !strings.Contains(err.Error(), "conecte antes a sua conta") {
		t.Errorf("sem a própria conta: %v", err)
	}
	req := e.request("acme/api")
	req.AppID = "nada"
	if _, err := e.web.Install(ctx, e.Ana, req); !errors.Is(err, cp.ErrInvalidInput) || !strings.Contains(err.Error(), "não existe mais") {
		t.Errorf("aplicação que não existe: %v", err)
	}
	in := fullInstall()
	in.Suspended = true
	e.server.InstallApp(installID, in)
	if _, err := e.web.Install(ctx, e.Ana, e.request("acme/api")); !errors.Is(err, cp.ErrConflict) || !strings.Contains(err.Error(), "suspensa") {
		t.Errorf("suspensa: %v", err)
	}
	if e.issued() != 0 {
		t.Error("um pedido recusado não emite token")
	}
}

func TestEscolherAInstalacao(t *testing.T) {
	e := setupInstall(t)
	ctx := context.Background()
	list, err := e.web.Installations(ctx, e.Ana)
	if err != nil || len(list) != 1 || !list[0].Connected || fmt.Sprint(list[0].Installations) != "[{77 acme false}]" {
		t.Fatalf("%+v %v", list, err)
	}
	if list, err := e.web.Installations(ctx, e.Admin); err != nil || len(list) != 1 || list[0].Connected || len(list[0].Installations) != 0 {
		t.Errorf("sem conta conectada: %+v %v", list, err)
	}
	if _, err := e.web.Installations(ctx, e.Bia); err == nil {
		t.Error("membro não escolhe a instalação")
	}
	repos, err := e.web.InstallationRepositories(ctx, e.Ana, e.app.ID, installID)
	if err != nil || !slices.Equal(repos.Items, []string{"acme/api", "acme/site"}) || repos.More {
		t.Errorf("%+v %v", repos, err)
	}
	if _, err := e.web.InstallationRepositories(ctx, e.Bia, e.app.ID, installID); err == nil {
		t.Error("membro não lista os repositórios")
	}
	// A prova percorre todas as páginas.
	in := fullInstall()
	for i := range 250 {
		in.Repos[fmt.Sprintf("acme/r%03d", i)] = map[string]string{"ana": "admin"}
	}
	e.server.InstallApp(installID, in)
	e.install(t, "acme/r249")
	// Uma conta parada não prova nada.
	personal, _ := e.Store.ListConnections(ctx, e.Ana.ID)
	if _, err := e.Store.SetReconnect(ctx, personal[0].ID, e.app.ID, cp.ReconnectRefused); err != nil {
		t.Fatal(err)
	}
	if _, err := e.web.Install(ctx, e.Ana, e.request("acme/api")); !errors.Is(err, connections.ErrNotProved) {
		t.Errorf("conta pessoal parada: %v", err)
	}
}

func TestChavePrivadaDoApp(t *testing.T) {
	e := setupInstall(t)
	ctx := context.Background()
	for name, key := range map[string]string{"texto": "nada", "de outro App": cptest.OtherPEM(), "grande demais": strings.Repeat("x", 20<<10), "vazia": ""} {
		if _, err := e.conns.UpdateApp(ctx, e.Admin, e.app.ID, connections.AppPatch{PrivateKey: &key}); !errors.Is(err, cp.ErrInvalidInput) || strings.Contains(err.Error(), "xxxx") {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := e.conns.UpdateApp(ctx, e.Admin, e.app.ID, connections.AppPatch{Slug: new("outro")}); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("com a chave, o nome vem do servidor: %v", err)
	}
	if _, err := e.conns.UpdateApp(ctx, e.Ana, e.app.ID, connections.AppPatch{PrivateKey: new(cptest.AppPEM())}); !errors.Is(err, cp.ErrForbidden) {
		t.Errorf("quem não administra: %v", err)
	}
	if err := e.conns.DeleteApp(ctx, e.Admin, e.app.ID); err != nil {
		t.Fatal(err)
	}
	if key, err := e.sec.CodeAppKey(ctx, e.app.ID); err != nil || key != "" {
		t.Errorf("a chave sai do cofre com a aplicação: %v", err)
	}
	req := connections.AppRequest{Provider: "github", ClientID: cptest.OAuthClientID, ClientSecret: cptest.OAuthClientSecret, PrivateKey: cptest.AppPEM()}
	app, err := e.conns.CreateApp(ctx, e.Admin, req)
	if err != nil || !app.HasKey || app.Slug != "acme-agentes" {
		t.Errorf("cadastrar já com a chave: %+v %v", app, err)
	}
	gitlab := setupOAuth(t, false)
	if _, err := gitlab.conns.UpdateApp(ctx, gitlab.Admin, gitlab.app.ID, connections.AppPatch{PrivateKey: &req.PrivateKey}); !errors.Is(err, cp.ErrInvalidInput) || !strings.Contains(err.Error(), "token de acesso de projeto") {
		t.Errorf("no GitLab: %v", err)
	}
}

// A conta que a instalação deixou de sustentar para, diz por quê e avisa quem mantém o time.
func TestInstalacaoQueDeixaDeValer(t *testing.T) {
	for name, c := range map[string]struct {
		breakIt      func(*installEnv)
		reason, says string
	}{
		"suspensa":            {func(e *installEnv) { in := fullInstall(); in.Suspended = true; e.server.InstallApp(installID, in) }, cp.ReconnectSuspended, "suspensa"},
		"removida":            {func(e *installEnv) { e.server.UninstallApp(installID) }, cp.ReconnectRemoved, "desinstalado"},
		"App com outro nome":  {func(e *installEnv) { e.server.RenameApp("outro") }, cp.ReconnectRenamed, "mudou de nome"},
		"aplicação apagada":   {func(e *installEnv) { _ = e.conns.DeleteApp(context.Background(), e.Admin, e.app.ID) }, cp.ReconnectAppGone, "apagada"},
		"apagada só no banco": {func(e *installEnv) { _, _ = e.Store.DeleteCodeApp(context.Background(), e.app.ID) }, cp.ReconnectAppGone, "apagada"},
	} {
		t.Run(name, func(t *testing.T) {
			e := setupInstall(t)
			id := e.install(t, "acme/api").ID
			if err := e.branch(t, id, "acme/api"); err != nil {
				t.Fatal(err)
			}
			before := len(e.told())
			c.breakIt(e)
			e.pass(2 * time.Hour)
			err := e.branch(t, id, "acme/api")
			if reasonOf(err) != cp.AccountReconnect || !strings.Contains(err.Error(), c.says) || !strings.Contains(err.Error(), "Times") {
				t.Fatalf("%v", err)
			}
			if got := e.conn(t, id); got.Reconnect != c.reason {
				t.Errorf("marca: %+v", got)
			}
			_ = e.branch(t, id, "acme/api")
			told := slices.DeleteFunc(e.told()[before:], func(n string) bool { return !strings.Contains(n, "conta do time") })
			if name != "apagada só no banco" && (len(told) != 1 || !strings.HasPrefix(told[0], e.Ana.ID+": ") || !strings.Contains(told[0], c.says)) {
				t.Errorf("um aviso só, para quem mantém o time: %q", told)
			}
		})
	}
}

// Tirado da instalação, o repositório para sozinho; os outros continuam.
func TestRepositorioTiradoDaInstalacao(t *testing.T) {
	e := setupInstall(t)
	id := e.install(t, "acme/api", "acme/site").ID
	if err := e.branch(t, id, "acme/api"); err != nil {
		t.Fatal(err)
	}
	in := fullInstall()
	delete(in.Repos, "acme/api")
	e.server.InstallApp(installID, in)
	// O token ainda não venceu: é a recusa do servidor que faz conferir.
	if err := e.branch(t, id, "acme/api"); reasonOf(err) != cp.AccountOutside || !strings.Contains(err.Error(), "acme/api") || !cp.AccountLost(err) {
		t.Fatalf("%v", err)
	}
	if err := e.branch(t, id, "acme/site"); err != nil || e.conn(t, id).Reconnect != "" {
		t.Errorf("os outros continuam: %v", err)
	}
	report, err := e.web.Permissions(context.Background(), e.Ana, id)
	if err != nil || !strings.Contains(fmt.Sprint(report), "acme/api") {
		t.Errorf("o relatório diz o que ficou de fora: %+v %v", report, err)
	}
	e.server.InstallApp(installID, fullInstall())
	e.pass(2 * time.Minute)
	if err := e.branch(t, id, "acme/api"); err != nil {
		t.Errorf("de volta à instalação: %v", err)
	}
}

func TestTokenDeInstalacaoRecusado(t *testing.T) {
	e := setupInstall(t)
	id := e.install(t, "acme/api").ID
	if err := e.branch(t, id, "acme/api"); err != nil {
		t.Fatal(err)
	}
	e.server.DropAppTokens()
	if err := e.branch(t, id, "acme/api"); err != nil || e.issued() != 2 {
		t.Fatalf("um 401 faz pedir outro token: %d %v", e.issued(), err)
	}
	// O servidor recusando sempre não vira uma repetição sem fim.
	for range 3 {
		e.server.DropAppTokens()
		_ = e.branch(t, id, "acme/api")
	}
	if e.issued() > 3 {
		t.Errorf("%d tokens pedidos", e.issued())
	}
}

// Uma falha do servidor ou da chave não para a conta, e não vira uma rajada de pedidos.
func TestFalhaDaChaveNaoParaAConta(t *testing.T) {
	for name, status := range map[string]int{"fora do ar": http.StatusBadGateway, "chave recusada": http.StatusUnauthorized} {
		t.Run(name, func(t *testing.T) {
			e := setupInstall(t)
			id := e.install(t, "acme/api").ID
			e.server.BreakApp(status)
			err := e.branch(t, id, "acme/api")
			if _, ok := errors.AsType[*cp.RenewError](err); !ok || errors.Is(err, scm.ErrUnauthorized) {
				t.Fatalf("%v", err)
			}
			if status == http.StatusUnauthorized && !strings.Contains(err.Error(), "chave privada") {
				t.Errorf("%v", err)
			}
			e.server.BreakApp(0)
			if err := e.branch(t, id, "acme/api"); err == nil {
				t.Error("a próxima tentativa espera um pouco")
			}
			e.pass(time.Minute)
			if err := e.branch(t, id, "acme/api"); err != nil || e.conn(t, id).Reconnect != "" {
				t.Errorf("volta sozinha: %v", err)
			}
		})
	}
	e := setupInstall(t)
	id := e.install(t, "acme/api").ID
	if err := e.sec.DeleteCodeAppKey(context.Background(), e.app.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.branch(t, id, "acme/api"); !errors.Is(err, cp.ErrSecretsUnavailable) || e.conn(t, id).Reconnect != "" {
		t.Errorf("chave fora do cofre: %v", err)
	}
}

func TestPermissaoQueFaltaNoApp(t *testing.T) {
	e := setupInstall(t)
	ctx := context.Background()
	id := e.install(t, "acme/api").ID
	in := fullInstall()
	in.Permissions = scm.Permissions{"metadata": "read", "contents": "write"}
	e.server.InstallApp(installID, in)
	ref, _ := e.use(t, id)
	err := e.client.CommentIssue(ctx, e.server.URL, ref, "acme/api", 1, "oi")
	if scm.StatusOf(err) != http.StatusForbidden || !strings.Contains(err.Error(), "issues") {
		t.Errorf("%v", err)
	}
	// Sem Workflows, o push sai sem ela.
	if _, err := e.provider.ResolveGit(ctx, ref, "acme/api", true); err != nil {
		t.Error(err)
	}
	if issued, _ := e.server.AppTokens(); len(issued) != 1 || fmt.Sprint(issued[0].Permissions) != "map[contents:write]" {
		t.Errorf("%+v", issued)
	}
}

func (e *installEnv) reinstall(repos ...string) connections.ReinstallRequest {
	return connections.ReinstallRequest{AppID: e.app.ID, InstallationID: installID, Repositories: &cp.RepoRuleChange{Only: repos}}
}

// A conta com token passa para o App sem mudar para quem a usa.
func TestPassarDeTokenParaOApp(t *testing.T) {
	e := setupInstall(t)
	ctx := context.Background()
	old := cp.Connection{
		ID: "con-robo", TeamID: "web", Provider: scm.GitHub, Name: "Robô", BaseURL: e.server.URL, Username: "acme-robo", Default: true,
		Repositories: cp.RepoRule{Only: []string{scm.Host(e.server.URL) + "/acme/api"}}, Auth: cp.AuthToken,
	}
	if err := e.Store.CreateConnection(ctx, old, 0); err != nil {
		t.Fatal(err)
	}
	if err := e.sec.SetConnectionToken(ctx, old, "ghp_antigo"); err != nil {
		t.Fatal(err)
	}
	req := e.reinstall("acme/api")
	req.Repositories.Previous = old.Repositories
	if _, err := e.web.Reinstall(ctx, e.Bia, old.ID, req); err == nil {
		t.Error("membro não troca")
	}
	if _, err := e.web.Reinstall(ctx, e.Ana, old.ID, req); !errors.Is(err, connections.ErrIdentityChange) {
		t.Fatalf("o robô passa a ser outro usuário, e isso se confirma: %v", err)
	}
	if token, _ := e.sec.ConnectionToken(ctx, old); token != "ghp_antigo" {
		t.Error("sem confirmar, nada muda")
	}
	req.Confirm = true
	wrong := req
	wrong.Repositories = &cp.RepoRuleChange{Only: []string{"acme/infra"}, Previous: old.Repositories}
	if _, err := e.web.Reinstall(ctx, e.Ana, old.ID, wrong); !errors.Is(err, connections.ErrNotProved) {
		t.Errorf("a lista inteira se prova: %v", err)
	}
	wrong.Repositories = nil
	if _, err := e.web.Reinstall(ctx, e.Ana, old.ID, wrong); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("sem lista: %v", err)
	}
	c, err := e.web.Reinstall(ctx, e.Ana, old.ID, req)
	if err != nil || c.ID != old.ID || c.Auth != cp.AuthInstallation || c.InstallationID != installID || c.Username != "acme-agentes[bot]" || !c.Default {
		t.Fatalf("%+v %v", c, err)
	}
	if token, _ := e.sec.ConnectionToken(ctx, old); token != "" {
		t.Error("o token antigo sai do cofre")
	}
	if err := e.branch(t, c.ID, "acme/api"); err != nil {
		t.Error(err)
	}

	// Parada, ela volta quando alguém confirma a instalação de novo, sem mudar de usuário.
	if _, err := e.Store.SetReconnect(ctx, c.ID, e.app.ID, cp.ReconnectRestored); err != nil {
		t.Fatal(err)
	}
	if err := e.branch(t, c.ID, "acme/api"); reasonOf(err) != cp.AccountReconnect || !strings.Contains(err.Error(), "backup") {
		t.Errorf("restaurada: %v", err)
	}
	req.Confirm = false
	if _, err := e.web.Reinstall(ctx, e.Ana, c.ID, req); err != nil {
		t.Fatal(err)
	}
	if err := e.branch(t, c.ID, "acme/api"); err != nil {
		t.Errorf("depois de confirmar: %v", err)
	}
}

func TestListaDaContaPorInstalacao(t *testing.T) {
	e := setupInstall(t)
	ctx := context.Background()
	id := e.install(t, "acme/api").ID
	change := func(who cp.User, repos ...string) error {
		_, err := e.web.Update(ctx, who, id, connections.Patch{Repositories: &cp.RepoRuleChange{Only: repos, Previous: e.conn(t, id).Repositories}})
		return err
	}
	if err := change(e.Ana, "acme/api", "acme/infra"); !errors.Is(err, connections.ErrNotProved) {
		t.Errorf("acrescentar sem administrar: %v", err)
	}
	if err := change(e.Ana, "acme/api", "acme/site"); err != nil {
		t.Errorf("acrescentar o que administra: %v", err)
	}
	if err := change(e.Admin, "acme/site"); err != nil {
		t.Errorf("tirar não pede prova: %v", err)
	}
	if err := change(e.Admin, "acme/site", "acme/api"); !errors.Is(err, connections.ErrNotProved) {
		t.Errorf("pôr de volta pede: %v", err)
	}
	if _, err := e.web.Update(ctx, e.Ana, id, connections.Patch{Repositories: &cp.RepoRuleChange{All: true, Previous: e.conn(t, id).Repositories}}); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("todos: %v", err)
	}
	if err := e.branch(t, id, "acme/api"); err == nil {
		t.Error("o que saiu da lista não funciona mais")
	}
	paths := func(who cp.User, q connections.RepoSearch) string {
		t.Helper()
		found, err := e.web.Repositories(ctx, who, id, q)
		if err != nil {
			t.Fatal(err)
		}
		out := []string{}
		for _, r := range found.Items {
			out = append(out, scm.RepoPath(r.URL))
		}
		return strings.Join(out, " ")
	}
	if got := paths(e.Bia, connections.RepoSearch{Page: 1}); got != "acme/site" {
		t.Errorf("o membro vê a lista: %q", got)
	}
	if got := paths(e.Ana, connections.RepoSearch{Page: 1}); got != "acme/site acme/api" {
		t.Errorf("quem cuida vê também o que administra: %q", got)
	}
	if got := paths(e.Ana, connections.RepoSearch{Term: "SITE", Page: 1}); got != "acme/site" {
		t.Errorf("busca: %q", got)
	}
	e.server.UninstallApp(installID)
	e.pass(time.Minute) // a leitura de há pouco ainda valeria
	if got := paths(e.Ana, connections.RepoSearch{Page: 1}); got != "acme/site" {
		t.Errorf("sem ler a instalação, fica a lista: %q", got)
	}
}

// Trocar o App por um token volta ao que era, sem sobrar instalação.
func TestVoltarDoAppParaToken(t *testing.T) {
	e := setupInstall(t)
	ctx := context.Background()
	c := e.install(t, "acme/api")
	if err := e.branch(t, c.ID, "acme/api"); err != nil {
		t.Fatal(err)
	}
	token := e.mustUse(t, e.connectedPersonal(t))
	got, err := e.web.Update(ctx, e.Ana, c.ID, connections.Patch{Token: &token, Confirm: true})
	if err != nil || got.Auth != cp.AuthToken || got.InstallationID != 0 || got.AppID != "" || got.Username != "ana" {
		t.Fatalf("%+v %v", got, err)
	}
	eventually(t, "os tokens da instalação são encerrados", func() bool { _, revoked := e.server.AppTokens(); return revoked == 1 })
}

func (e *installEnv) connectedPersonal(t *testing.T) string {
	t.Helper()
	list, err := e.Store.ListConnections(context.Background(), e.Ana.ID)
	if err != nil || len(list) != 1 {
		t.Fatalf("%+v %v", list, err)
	}
	return list[0].ID
}

// Sem conseguir ler o que decide, nada sai.
func TestInstalacaoComOBancoFalhando(t *testing.T) {
	e := setupInstall(t)
	ctx := context.Background()
	id := e.install(t, "acme/api").ID
	ref, _ := e.use(t, id)
	for _, method := range []string{"GetConnection", "CodeApps"} {
		e.db.Fail(method)
		if _, err := e.provider.ResolveGit(ctx, ref, "acme/api", false); err == nil {
			t.Errorf("%s: saiu um token", method)
		}
	}
	for _, method := range []string{"CodeApps", "ListConnections"} {
		e.db.Fail(method)
		if _, err := e.web.Install(ctx, e.Ana, e.request("acme/api")); err == nil {
			t.Errorf("%s: cadastrou", method)
		}
		if _, err := e.web.Installations(ctx, e.Ana); err == nil {
			t.Errorf("%s: listou", method)
		}
	}
	e.db.Fail()
	if e.issued() != 0 {
		t.Error("nenhum token")
	}
}

func TestApagarOTimeEncerraOsTokens(t *testing.T) {
	e := setupInstall(t)
	ctx := context.Background()
	c := e.install(t, "acme/api")
	if err := e.branch(t, c.ID, "acme/api"); err != nil {
		t.Fatal(err)
	}
	if err := e.conns.DropTeam(ctx, "web", func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	eventually(t, "o token é encerrado", func() bool { _, revoked := e.server.AppTokens(); return revoked == 1 })
}

// A instalação é conferida com a chave do App antes de a conta nascer.
func TestInstalarComOAppFalhando(t *testing.T) {
	e := setupInstall(t)
	ctx := context.Background()
	for status, want := range map[int]string{http.StatusUnauthorized: "chave privada", http.StatusNotFound: "não está mais instalado", http.StatusBadGateway: "não respondeu"} {
		e.server.BreakApp(status)
		if _, err := e.web.Install(ctx, e.Ana, e.request("acme/api")); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%d: %v", status, err)
		}
	}
	e.server.BreakApp(0)
	e.server.RenameApp("")
	if _, err := e.web.Install(ctx, e.Ana, e.request("acme/api")); err == nil {
		t.Error("App sem nome")
	}
	// Renomeado, o App entra com o nome de agora, e a aplicação passa a tê-lo.
	e.server.RenameApp("agentes-novos")
	e.db.Fail("SetCodeAppKey")
	if _, err := e.web.Install(ctx, e.Ana, e.request("acme/api")); err == nil {
		t.Error("sem gravar o nome")
	}
	e.db.Fail()
	if c := e.install(t, "acme/api"); c.Username != "agentes-novos[bot]" {
		t.Errorf("%+v", c)
	}
	if apps, _ := e.Store.CodeApps(ctx); apps[0].Slug != "agentes-novos" {
		t.Errorf("%+v", apps)
	}
}

// O servidor de outra aplicação, ou sem chave, não serve à conta.
func TestAplicacaoQueNaoServe(t *testing.T) {
	e := setupInstall(t)
	ctx := context.Background()
	lab := cp.Connection{
		ID: "con-lab", TeamID: "web", Provider: scm.GitHub, Name: "Outro", BaseURL: "https://github.example.com", Username: "robo",
		Repositories: cp.RepoRule{Only: []string{"github.example.com/acme/api"}}, Auth: cp.AuthToken,
	}
	if err := e.Store.CreateConnection(ctx, lab, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := e.web.Reinstall(ctx, e.Ana, lab.ID, e.reinstall("acme/api")); !errors.Is(err, cp.ErrInvalidInput) || !strings.Contains(err.Error(), "outro servidor") {
		t.Errorf("de outro servidor: %v", err)
	}
	if _, err := e.web.Reinstall(ctx, e.Ana, "nada", e.reinstall("acme/api")); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("conta que não existe: %v", err)
	}
	if err := e.Store.SetOrganization(ctx, cp.Organization{Name: "Acme"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.web.Install(ctx, e.Ana, e.request("acme/api")); err == nil {
		t.Error("com as contas de time desligadas")
	}
	plain := setupOAuth(t, true)
	req := connections.InstallRequest{AppID: plain.app.ID, InstallationID: 1, Repositories: &cp.RepoRule{Only: []string{"acme/api"}}}
	if err := plain.Store.SetOrganization(ctx, cp.Organization{Name: "Acme", Policy: cp.TeamPolicy{TeamAccounts: true}}); err != nil {
		t.Fatal(err)
	}
	plain.Team(t, "web", map[*cp.User]cp.TeamRole{&plain.Ana: cp.TeamMaintainer})
	web := plain.conns.Team("web")
	if _, err := web.Install(ctx, plain.Ana, req); !errors.Is(err, cp.ErrConflict) || !strings.Contains(err.Error(), "chave privada") {
		t.Errorf("sem chave: %v", err)
	}
	if list, err := web.Installations(ctx, plain.Ana); err != nil || len(list) != 0 {
		t.Errorf("sem chave não há o que escolher: %+v %v", list, err)
	}
}

// Quem pediu desistir não é uma falha da conta: o token sai para os outros do time, e nada pausa.
func TestDesistirNaoPausaAConta(t *testing.T) {
	e := setupInstall(t)
	id := e.install(t, "acme/api", "acme/site").ID
	ref, _ := e.use(t, id)
	for name, ask := range map[string]func(context.Context) error{
		"token": func(ctx context.Context) error {
			_, err := e.provider.ResolveGit(ctx, ref, "acme/api", false)
			return err
		},
		"relatório": func(ctx context.Context) error { _, err := e.web.Permissions(ctx, e.Ana, id); return err },
	} {
		ctx, cancel := context.WithCancel(context.Background())
		proceed := make(chan struct{})
		var once sync.Once
		e.server.BeforeApp = func() { once.Do(func() { cancel(); <-proceed }) }
		if err := ask(ctx); !errors.Is(err, context.Canceled) {
			t.Fatalf("%s: %v", name, err)
		}
		close(proceed)
		if err := e.branch(t, id, "acme/site"); err != nil {
			t.Errorf("%s: a desistência de um parou o time: %v", name, err)
		}
	}
	// O pedido continua sem quem desistiu dele, e pode terminar depois daqui.
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
		if issued, _ := e.server.AppTokens(); strings.Contains(fmt.Sprint(issued), "acme/api") {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("o token pedido não saiu, e o próximo teria de pedir outro")
		}
	}
}

// A lista muda entre alguém pegar a conta e chegar a vez dele: vale a de agora.
func TestForaDaListaEnquantoEspera(t *testing.T) {
	e := setupInstall(t)
	ctx := context.Background()
	id := e.install(t, "acme/api", "acme/site").ID
	ref, _ := e.use(t, id)
	reads := 0
	e.db.Before = func(method string) {
		if method != "GetConnection" {
			return
		}
		if reads++; reads == 2 {
			old := e.conn(t, id)
			c := old
			c.Repositories = cp.RepoRule{Only: slices.DeleteFunc(slices.Clone(old.Repositories.Only), func(r string) bool { return strings.HasSuffix(r, "/api") })}
			if err := e.Store.UpdateConnection(ctx, old, c); err != nil {
				t.Error(err)
			}
		}
	}
	_, err := e.provider.ResolveGit(ctx, ref, "acme/api", false)
	e.db.Before = nil
	if !cp.RepoDenied(err) || e.issued() != 0 {
		t.Errorf("saiu um token para o que deixou a lista: %d %v", e.issued(), err)
	}
}

// A prova é do repositório, e não do nome: outro no mesmo endereço pede outra prova.
func TestAProvaValeParaORepositorio(t *testing.T) {
	for name, change := range map[string]func(*installEnv){
		"recriado": func(e *installEnv) { e.server.RecreateRepo("acme/api") },
		"trocado": func(e *installEnv) {
			e.server.RenameRepo("acme/api", "acme/antigo")
			e.server.RenameRepo("acme/cofre", "acme/api")
		},
		"renomeado": func(e *installEnv) { e.server.RenameRepo("acme/api", "acme/antigo") },
	} {
		t.Run(name, func(t *testing.T) {
			e := setupInstall(t)
			ctx := context.Background()
			id := e.install(t, "acme/api", "acme/site").ID
			if err := e.branch(t, id, "acme/api"); err != nil {
				t.Fatal(err)
			}
			change(e)
			e.pass(2 * time.Hour)
			if err := e.branch(t, id, "acme/api"); reasonOf(err) != cp.AccountOutside || !strings.Contains(err.Error(), "confirmar a instalação em Times") {
				t.Fatalf("%v", err)
			}
			if err := e.branch(t, id, "acme/site"); err != nil || e.conn(t, id).Reconnect != "" {
				t.Errorf("os outros continuam: %v", err)
			}
			// Quem administra o novo prova outra vez; quem não administra, não.
			req := e.reinstall("acme/api", "acme/site")
			req.Repositories.Previous = e.conn(t, id).Repositories
			_, err := e.web.Reinstall(ctx, e.Ana, id, req)
			if name != "recriado" {
				if !errors.Is(err, connections.ErrNotProved) {
					t.Errorf("sem administrar o que está lá: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := e.branch(t, id, "acme/api"); err != nil {
				t.Errorf("provado de novo: %v", err)
			}
		})
	}
}

// Sem o número, como numa conta gravada por fora, não há prova.
func TestRepositorioSemNumero(t *testing.T) {
	e := setupInstall(t)
	id := e.install(t, "acme/api").ID
	old := e.conn(t, id)
	c := old
	c.RepoIDs = nil
	if err := e.Store.UpdateConnection(context.Background(), old, c); err != nil {
		t.Fatal(err)
	}
	if err := e.branch(t, id, "acme/api"); reasonOf(err) != cp.AccountOutside || !strings.Contains(err.Error(), "provando de novo") || e.issued() != 0 {
		t.Errorf("%v", err)
	}
}

// A falha de uma aplicação é dita nela, e as outras continuam na resposta.
func TestInstalacoesQueNaoForamLidas(t *testing.T) {
	e := setupInstall(t)
	ctx := context.Background()
	if err := e.Store.CreateCodeApp(ctx, cp.CodeApp{ID: "app-lab", Provider: scm.GitHub, BaseURL: "https://github.example.com", ClientID: "lab", HasKey: true}); err != nil {
		t.Fatal(err)
	}
	e.server.BreakPerson(http.StatusBadGateway)
	list, err := e.web.Installations(ctx, e.Ana)
	if err != nil || len(list) != 2 {
		t.Fatalf("%+v %v", list, err)
	}
	for _, a := range list {
		if broken := a.ID == e.app.ID; broken != (a.Problem != "") || broken != a.Connected || a.Installations == nil {
			t.Errorf("%+v", a)
		}
	}
	e.server.BreakPerson(0)
	if list, err := e.web.Installations(ctx, e.Ana); err != nil || list[0].Problem != "" || list[1].Problem != "" {
		t.Errorf("de volta: %+v %v", list, err)
	}
}

// Quem digita na busca não relê a instalação a cada letra, e sabe quando ela é cortada.
func TestBuscaNaoReleAInstalacao(t *testing.T) {
	e := setupInstall(t)
	ctx := context.Background()
	id := e.install(t, "acme/api").ID
	search := func(who cp.User, term string) connections.RepoResults {
		t.Helper()
		found, err := e.web.Repositories(ctx, who, id, connections.RepoSearch{Term: term, Page: 1})
		if err != nil {
			t.Fatal(err)
		}
		return found
	}
	before := e.server.PersonReads()
	for _, term := range []string{"s", "si", "sit"} {
		if got := search(e.Ana, term); len(got.Items) != 1 || got.More {
			t.Errorf("%s: %+v", term, got)
		}
	}
	if n := e.server.PersonReads() - before; n != 1 {
		t.Errorf("%d leituras", n)
	}
	// O que a Ana leu não serve ao administrador, que não tem conta no servidor.
	if got := search(e.Admin, "site"); len(got.Items) != 0 {
		t.Errorf("de outra pessoa: %+v", got)
	}
	in := fullInstall()
	for i := range 1100 {
		in.Repos[fmt.Sprintf("acme/r%04d", i)] = map[string]string{"ana": "admin"}
	}
	e.server.InstallApp(installID, in)
	e.pass(time.Minute)
	if got := search(e.Ana, "r00"); !got.More || len(got.Items) == 0 {
		t.Errorf("a lista cortada diz que faltam: %d %v", len(got.Items), got.More)
	}
	// A prova não usa o que a busca guardou.
	delete(in.Repos["acme/site"], "ana")
	c := e.conn(t, id)
	_, err := e.web.Update(ctx, e.Ana, id, connections.Patch{Repositories: &cp.RepoRuleChange{Only: []string{"acme/api", "acme/site"}, Previous: c.Repositories}})
	if !errors.Is(err, connections.ErrNotProved) {
		t.Errorf("%v", err)
	}
}

func TestRelatorioDizOQueNaoConferiu(t *testing.T) {
	e := setupInstall(t)
	in, repos := fullInstall(), []string{}
	for i := range 13 {
		repos = append(repos, fmt.Sprintf("acme/r%02d", i))
		in.Repos[repos[i]] = map[string]string{"ana": "admin"}
	}
	e.server.InstallApp(installID, in)
	report, err := e.web.Permissions(context.Background(), e.Ana, e.install(t, repos...).ID)
	if err != nil || report.Unchecked != 3 {
		t.Errorf("%+v %v", report, err)
	}
}

// O que falha no meio não deixa segredo sem dono, e a auditoria diz o que chegou a mudar.
func TestGravarAAplicacaoPelaMetade(t *testing.T) {
	e := setupInstall(t)
	ctx := context.Background()
	audited := func() string {
		page, err := e.Store.PageAudit(ctx, cp.PageQuery{Limit: 1})
		if err != nil || len(page) != 1 {
			t.Fatal(err)
		}
		return page[0].ID + " " + page[0].Detail
	}
	before := audited()
	key, wrong, good := cptest.AppPEM(), "com espaço", "segredo-novo"
	if _, err := e.conns.UpdateApp(ctx, e.Admin, e.app.ID, connections.AppPatch{PrivateKey: &key, ClientSecret: &wrong}); !errors.Is(err, cp.ErrInvalidInput) || audited() != before {
		t.Errorf("um campo inválido não grava nenhum: %v", err)
	}
	e.vault.fail, e.vault.at = "write", 1 // a chave passa, e o segredo não
	if _, err := e.conns.UpdateApp(ctx, e.Admin, e.app.ID, connections.AppPatch{PrivateKey: &key, ClientSecret: &good}); !errors.Is(err, cp.ErrSecretsUnavailable) {
		t.Fatalf("%v", err)
	}
	if got := audited(); got == before || !strings.Contains(got, "chave privada gravada") || strings.Contains(got, "segredo trocado") {
		t.Errorf("auditoria: %q", got)
	}
	e.vault.recover()
	if err := e.conns.DeleteApp(ctx, e.Admin, e.app.ID); err != nil {
		t.Fatal(err)
	}
	e.vault.fail, e.vault.at = "write", 1 // o segredo passa, e a chave não
	req := connections.AppRequest{Provider: "github", ClientID: cptest.OAuthClientID, ClientSecret: cptest.OAuthClientSecret, PrivateKey: key}
	if _, err := e.conns.CreateApp(ctx, e.Admin, req); !errors.Is(err, cp.ErrSecretsUnavailable) {
		t.Fatalf("%v", err)
	}
	for _, path := range e.vault.paths() {
		if strings.HasPrefix(path, "code-app") {
			t.Errorf("sobrou no cofre, sem aplicação: %s", path)
		}
	}
}

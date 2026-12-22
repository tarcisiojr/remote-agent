package controlplane_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/memstore"
	"remote-agents/internal/controlplane/storetest"
)

func TestEscolhaDaConta(t *testing.T) {
	account := func(id, base string, isDefault bool, scopes ...string) cp.Connection {
		return cp.Connection{ID: id, BaseURL: base, Default: isDefault, Scopes: scopes, Repositories: cp.AllRepos}
	}
	const lab = "https://gitlab.com"
	work, personal := account("trabalho", lab, true), account("pessoal", lab, false)
	acme, web := account("acme", lab, false, "acme"), account("web", lab, false, "outro", "acme/web")
	intranet, port := account("intranet", "https://git.example.com", true), account("porta", "https://git.example.com:8443", true)
	for name, c := range map[string]struct {
		conns       []cp.Connection
		bound, repo string
		want        string // o id, ou o motivo de não haver escolha
	}{
		"nenhuma conta":              {nil, "", lab + "/a/b", cp.AccountNone},
		"nenhuma do servidor":        {[]cp.Connection{work}, "", "https://github.com/a/b", cp.AccountNone},
		"host parecido":              {[]cp.Connection{work}, "", "https://gitlab.com.example.com/a/b", cp.AccountNone},
		"a única":                    {[]cp.Connection{personal}, "", lab + "/a/b.git", "pessoal"},
		"a padrão":                   {[]cp.Connection{personal, work}, "", lab + "/a/b", "trabalho"},
		"maiúsculas e porta padrão":  {[]cp.Connection{personal, work}, "", "https://GitLab.com:443/a/b", "trabalho"},
		"sem porta":                  {[]cp.Connection{intranet, port}, "", "https://git.example.com/a/b", "intranet"},
		"com porta":                  {[]cp.Connection{intranet, port}, "", "https://git.example.com:8443/a/b", "porta"},
		"outra porta":                {[]cp.Connection{intranet, port}, "", "https://git.example.com:9443/a/b", cp.AccountNone},
		"várias sem padrão":          {[]cp.Connection{personal, acme}, "", lab + "/a/b", cp.AccountAmbiguous},
		"duas padrões":               {[]cp.Connection{work, account("x", lab, true)}, "", lab + "/a/b", cp.AccountAmbiguous},
		"alcance vence a padrão":     {[]cp.Connection{work, acme}, "", lab + "/acme/api", "acme"},
		"alcance sem maiúsculas":     {[]cp.Connection{work, acme}, "", lab + "/ACME/api", "acme"},
		"alcance por segmento":       {[]cp.Connection{work, acme}, "", lab + "/acme-interno/api", "trabalho"},
		"alcance mais específico":    {[]cp.Connection{work, acme, web}, "", lab + "/acme/web/site", "web"},
		"alcance do repositório":     {[]cp.Connection{acme, account("um", lab, false, "acme/api")}, "", lab + "/acme/api.git", "um"},
		"alcance maior que o repo":   {[]cp.Connection{work, account("x", lab, false, "acme/api/sub")}, "", lab + "/acme/api", "trabalho"},
		"empate de alcance":          {[]cp.Connection{work, acme, account("x", lab, false, "acme")}, "", lab + "/acme/api", cp.AccountAmbiguous},
		"empate decidido pelo grupo": {[]cp.Connection{acme, account("x", lab, true, "acme")}, "", lab + "/acme/api", "x"},
		"alcance de outro servidor":  {[]cp.Connection{work, account("x", "https://github.com", true, "acme")}, "", lab + "/acme/api", "trabalho"},
		"vinculada vence tudo":       {[]cp.Connection{work, personal, acme}, "pessoal", lab + "/acme/api", "pessoal"},
		"vinculada apagada":          {[]cp.Connection{work}, "sumiu", lab + "/a/b", cp.AccountGone},
		"vinculada sem outra":        {nil, "sumiu", lab + "/a/b", cp.AccountGone},
		"vinculada de outro lugar":   {[]cp.Connection{work, intranet}, "intranet", lab + "/a/b", cp.AccountGone},
		"registro antigo":            {[]cp.Connection{work, personal}, "", lab + "/a/b", "trabalho"},
	} {
		t.Run(name, func(t *testing.T) {
			// A ordem em que o banco devolve as contas não muda a escolha.
			for i := range max(1, len(c.conns)) {
				conns := append(append([]cp.Connection{}, c.conns[i:]...), c.conns[:i]...)
				got, reason := cp.PickConnection(conns, c.bound, c.repo)
				if got.ID+reason != c.want {
					t.Errorf("ordem %d: %q %q, esperado %q", i, got.ID, reason, c.want)
				}
			}
		})
	}
}

// addAccount conecta mais uma conta da Ana no gitlab.com.
func addAccount(t *testing.T, e cptest.Env, id string, isDefault bool) {
	t.Helper()
	c := cp.Connection{ID: id, OwnerID: e.Ana.ID, Provider: cp.ProviderGitLab, Name: id, BaseURL: "https://gitlab.com", Username: id, Default: isDefault, Repositories: cp.AllRepos}
	if err := e.Store.CreateConnection(context.Background(), c, 0); err != nil {
		t.Fatal(err)
	}
}

func missing(err error) string {
	var m *cp.AccountMissingError
	if errors.As(err, &m) {
		return m.Reason
	}
	return ""
}

// A sandbox guarda a conta com que nasceu: trocar a padrão não muda a
// identidade dela, e apagar a conta não a leva para outra.
func TestSandboxFicaComAContaDela(t *testing.T) {
	ctx := context.Background()
	secrets := cptest.Secrets{GitLab: &cptest.Credential{Token: "tok"}}
	e := cptest.Setup(t, nil, secrets)
	e.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}, MaxPerUser: 9}, e.Store, e.Prov, nil, secrets)
	req := cp.CreateSandboxRequest{Blueprint: "linux-claude", RepoURL: "https://gitlab.com/acme/api"}
	if err := e.Store.DeleteConnection(ctx, "con-gitlab-"+e.Ana.ID); err != nil {
		t.Fatal(err)
	}
	public, err := e.Svc.CreateSandbox(ctx, e.Ana, req)
	if err != nil || public.ConnectionID != "" {
		t.Fatalf("um repositório público dispensa conta: %+v %v", public, err)
	}
	addAccount(t, e, "con-1", true)
	addAccount(t, e, "con-2", false)
	first, err := e.Svc.CreateSandbox(ctx, e.Ana, req)
	req.ConnectionID = "con-2"
	second, err2 := e.Svc.CreateSandbox(ctx, e.Ana, req)
	if err := errors.Join(err, err2); err != nil || first.ConnectionID != "con-1" || second.ConnectionID != "con-2" {
		t.Fatalf("%q %q %v", first.ConnectionID, second.ConnectionID, err)
	}
	e.Svc.Wait()
	accounts := cp.NewAccounts(e.Store, secrets, cptest.SCM(nil))
	account := func(id string) string {
		sb, err := e.Store.GetSandbox(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		got, err := accounts.SandboxAccount(ctx, sb)
		return got.ID + missing(err)
	}
	// A que nasceu sem conta fica com a do primeiro uso.
	if got := account(public.ID); got != "con-1" {
		t.Fatalf("primeiro uso: %s", got)
	}
	old, _ := e.Store.GetConnection(ctx, "con-2")
	next := old
	next.Default = true
	if err := e.Store.UpdateConnection(ctx, old, next); err != nil {
		t.Fatal(err)
	}
	if account(first.ID) != "con-1" || account(second.ID) != "con-2" || account(public.ID) != "con-1" {
		t.Errorf("depois de trocar a padrão: %s %s %s", account(first.ID), account(second.ID), account(public.ID))
	}

	if err := e.Store.DeleteConnection(ctx, "con-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Svc.AgentGit(ctx, first.ID); missing(err) != cp.AccountGone || !strings.Contains(err.Error(), "escolha outra conta") {
		t.Errorf("com a conta apagada: %v", err)
	}
	if got := account(public.ID); got != cp.AccountGone {
		t.Errorf("a do primeiro uso também não passa a outra: %s", got)
	}
	// Só o dono escolhe outra, e entre as dele.
	bia := cp.Connection{ID: "con-bia", OwnerID: e.Bia.ID, Provider: cp.ProviderGitLab, Name: "Da Bia", BaseURL: "https://gitlab.com", Username: "bia", Repositories: cp.AllRepos}
	if err := e.Store.CreateConnection(ctx, bia, 0); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		user     cp.User
		id, conn string
		ok       func(error) bool
	}{
		"admin":              {e.Admin, first.ID, "con-2", func(err error) bool { return errors.Is(err, cp.ErrNotFound) }},
		"colega":             {e.Bia, first.ID, "con-bia", func(err error) bool { return errors.Is(err, cp.ErrNotFound) }},
		"conta de outro":     {e.Ana, first.ID, "con-bia", func(err error) bool { return missing(err) == cp.AccountGone }},
		"sem dizer qual":     {e.Ana, first.ID, "", func(err error) bool { return errors.Is(err, cp.ErrInvalidInput) }},
		"a mesma, sem mudar": {e.Ana, second.ID, "con-2", func(err error) bool { return err == nil }},
		"outra":              {e.Ana, first.ID, "con-2", func(err error) bool { return err == nil }},
	} {
		if err := e.Svc.SetSandboxConnection(ctx, c.user, c.id, c.conn); !c.ok(err) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if account(first.ID) != "con-2" {
		t.Errorf("depois de escolher outra: %s", account(first.ID))
	}
	req.ConnectionID = "con-bia"
	if _, err := e.Svc.CreateSandbox(ctx, e.Ana, req); missing(err) != cp.AccountGone {
		t.Errorf("criar com a conta de outra pessoa: %v", err)
	}
	if _, err := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude", ConnectionID: "con-2"}); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("conta sem repositório: %v", err)
	}
	// Só o dono vê qual é a conta.
	mine, err1 := e.Svc.View(ctx, e.Ana, first.ID)
	seen, err2 := e.Svc.View(ctx, e.Admin, first.ID)
	if err := errors.Join(err1, err2); err != nil || mine.ConnectionID != "con-2" || seen.ConnectionID != "" {
		t.Errorf("%q %q %v", mine.ConnectionID, seen.ConnectionID, err)
	}
	// Sem a conta escolhida, o git passa pela plataforma, que explica o motivo.
	if err := e.Store.DeleteConnection(ctx, "con-2"); err != nil {
		t.Fatal(err)
	}
	req.ConnectionID = ""
	if err := e.Store.CreateSandbox(ctx, cp.Sandbox{ID: "sbx-orfa", OwnerID: e.Ana.ID, Blueprint: "linux-claude", RepoURL: req.RepoURL, ConnectionID: "con-2", State: cp.StateFailed}, cp.Quota{}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Svc.Resume(ctx, e.Ana, "sbx-orfa"); err != nil {
		t.Fatal(err)
	}
	e.Svc.Wait()
	if env := e.Prov.Specs[len(e.Prov.Specs)-1].Env; env["AGENTD_SANDBOX_ID"] != "sbx-orfa" || env["AGENTD_GIT_HOST"] != "gitlab.com" {
		t.Errorf("ambiente sem a conta: %q %q", env["AGENTD_SANDBOX_ID"], env["AGENTD_GIT_HOST"])
	}
}

// Com mais de uma conta e nenhuma regra que decida, a pessoa escolhe.
func TestSandboxComContaAmbigua(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	addAccount(t, e, "con-1", true)
	addAccount(t, e, "con-2", false)
	old, _ := e.Store.GetConnection(ctx, "con-1")
	next := old
	next.Default = false
	if err := e.Store.UpdateConnection(ctx, old, next); err != nil {
		t.Fatal(err)
	}
	req := cp.CreateSandboxRequest{Blueprint: "linux-claude", RepoURL: "https://gitlab.com/acme/api"}
	if _, err := e.Svc.CreateSandbox(ctx, e.Ana, req); missing(err) != cp.AccountAmbiguous {
		t.Fatalf("ambígua: %v", err)
	}
	req.ConnectionID = "con-2"
	sb, err := e.Svc.CreateSandbox(ctx, e.Ana, req)
	if err != nil {
		t.Fatal(err)
	}
	e.Svc.Wait()
	// Sem cofre, a conta existe mas não tem token.
	if _, err := e.Svc.AgentGit(ctx, sb.ID); missing(err) != cp.AccountTokenMissing {
		t.Errorf("sem token: %v", err)
	}
}

// raced é um banco em que outro pedido vincula a conta entre a leitura e a troca.
type raced struct {
	cp.Store
	to string
}

func (r *raced) SetSandboxConnection(ctx context.Context, id, from, to string) error {
	if r.to != "" {
		_ = r.Store.SetSandboxConnection(ctx, id, from, r.to)
		r.to = ""
	}
	return r.Store.SetSandboxConnection(ctx, id, from, to)
}

func (r *raced) SetTriggerConnection(ctx context.Context, id, from, to string) error {
	if r.to != "" {
		_ = r.Store.SetTriggerConnection(ctx, id, from, r.to)
		r.to = ""
	}
	return r.Store.SetTriggerConnection(ctx, id, from, to)
}

// Sem repositório não há conta a escolher, nem motivo para esperar a importação.
func TestSemRepositorioNaoEsperaAImportacao(t *testing.T) {
	db := memstore.New()
	ana, err := db.UpsertUser(context.Background(), cp.User{Subject: "ana", Email: "ana@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	db.NeedImport(ana.ID)
	accounts := cp.NewAccounts(db, nil, cptest.SCM(nil))
	_, err1 := accounts.SandboxConnection(context.Background(), cp.Sandbox{ID: "vazia", OwnerID: ana.ID})
	_, err2 := accounts.TriggerConnection(context.Background(), cp.Trigger{ID: "alerta", Provider: "grafana", OwnerID: ana.ID})
	if !cp.NoAccount(err1) || !cp.NoAccount(err2) {
		t.Errorf("sandbox: %v; gatilho: %v", err1, err2)
	}
}

func TestPrimeiroUsoVinculaAConta(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	addAccount(t, e, "con-1", true)
	addAccount(t, e, "con-2", false)
	const repo = "https://gitlab.com/acme/api"
	sb := cp.Sandbox{ID: "sbx", OwnerID: e.Ana.ID, Blueprint: "linux", RepoURL: repo, State: cp.StateRunning}
	tr := cp.Trigger{ID: "trg", Provider: cp.ProviderGitLab, OwnerID: e.Ana.ID, RepoURL: repo}
	wrong := cp.Trigger{ID: "errado", Provider: cp.ProviderGitHub, OwnerID: e.Ana.ID, RepoURL: repo}
	if err := errors.Join(e.Store.CreateSandbox(ctx, sb, cp.Quota{}), e.Store.CreateTrigger(ctx, tr), e.Store.CreateTrigger(ctx, wrong)); err != nil {
		t.Fatal(err)
	}
	db := storetest.NewFaulty(e.Store)
	accounts := cp.NewAccounts(db, nil, cptest.SCM(nil))
	for _, method := range []string{"SetSandboxConnection", "SetTriggerConnection", "PendingImports", "ListConnections"} {
		db.Fail(method)
		_, err1 := accounts.SandboxConnection(ctx, sb)
		_, err2 := accounts.TriggerConnection(ctx, tr)
		if !errors.Is(errors.Join(err1, err2), storetest.ErrInjected) {
			t.Errorf("%s: %v %v", method, err1, err2)
		}
		db.Fail()
		// Desfaz o que o outro recurso vinculou.
		_ = e.Store.SetSandboxConnection(ctx, "sbx", "con-1", "")
		_ = e.Store.SetTriggerConnection(ctx, "trg", "con-1", "")
	}
	// Dois pedidos ao mesmo tempo ficam com a mesma conta: a de quem gravou.
	a, err1 := cp.NewAccounts(&raced{e.Store, "con-2"}, nil, cptest.SCM(nil)).SandboxConnection(ctx, sb)
	b, err2 := cp.NewAccounts(&raced{e.Store, "con-2"}, nil, cptest.SCM(nil)).TriggerConnection(ctx, tr)
	if err := errors.Join(err1, err2); err != nil || a.ID != "con-2" || b.ID != "con-2" {
		t.Errorf("corrida: %q %q %v", a.ID, b.ID, err)
	}
	// Uma conta que não serve ao gatilho não fica nele.
	if _, err := accounts.TriggerConnection(ctx, wrong); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("conta de outro tipo de servidor: %v", err)
	}
	if got, _ := e.Store.GetTrigger(ctx, "errado"); got.ConnectionID != "" {
		t.Errorf("vinculou %q", got.ConnectionID)
	}
}

// Enquanto a conta antiga da pessoa não é importada, dizer "conecte uma conta"
// seria falso.
func TestContaAindaNaoImportada(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	e.Store.NeedImport(e.Ana.ID)
	req := cp.CreateSandboxRequest{Blueprint: "linux-claude", RepoURL: "https://gitlab.com/acme/api"}
	if _, err := e.Svc.CreateSandbox(ctx, e.Ana, req); !errors.Is(err, cp.ErrSecretsUnavailable) {
		t.Errorf("com importação pendente: %v", err)
	}
	if _, err := e.Svc.CreateSandbox(ctx, e.Bia, req); err != nil {
		t.Errorf("a pendência é de outra pessoa: %v", err)
	}
	e.Svc.Wait()
}

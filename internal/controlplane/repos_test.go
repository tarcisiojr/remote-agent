package controlplane_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/blueprints"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/scm"
	"remote-agents/internal/controlplane/storetest"
)

func only(entries ...string) cp.RepoRule { return cp.RepoRule{Only: entries} }

// level é o nível que recusou o repositório, ou vazio.
func level(err error) string {
	var denied *cp.RepoDeniedError
	if errors.As(err, &denied) {
		return denied.Level
	}
	return ""
}

func TestRegraDeRepositorios(t *testing.T) {
	const api = "https://gitlab.com/acme/api"
	for name, c := range map[string]struct {
		rule cp.RepoRule
		repo string
		want bool
	}{
		"todos":                         {cp.AllRepos, api, true},
		"valor zero":                    {cp.RepoRule{}, api, false},
		"só estes, vazia":               {only(), api, false},
		"o repositório":                 {only("gitlab.com/acme/api"), api, true},
		"o grupo":                       {only("gitlab.com/acme"), api, true},
		"grupo parecido":                {only("gitlab.com/acme"), "https://gitlab.com/acme-interno/api", false},
		"repositório parecido":          {only("gitlab.com/acme/api"), "https://gitlab.com/acme/api-novo", false},
		"o grupo não sai do repo":       {only("gitlab.com/acme/api"), "https://gitlab.com/acme", false},
		"subgrupo dentro do grupo":      {only("gitlab.com/acme"), "https://gitlab.com/acme/web/site", true},
		"subgrupo":                      {only("gitlab.com/acme/web"), "https://gitlab.com/acme/web/site", true},
		"irmão do subgrupo":             {only("gitlab.com/acme/web"), api, false},
		"maiúsculas no repositório":     {only("gitlab.com/acme"), "https://GitLab.com/ACME/Api", true},
		"maiúsculas na lista":           {only("gitlab.com/Acme"), api, true},
		"com .git":                      {only("gitlab.com/acme/api"), api + ".git", true},
		"com barra final":               {only("gitlab.com/acme/api"), api + "/", true},
		"com .git e barra":              {only("gitlab.com/acme/api"), api + ".git/", true},
		"outro servidor":                {only("gitlab.com/acme"), "https://github.com/acme/api", false},
		"servidor como sufixo":          {only("gitlab.com/acme"), "https://gitlab.com.example.com/acme/api", false},
		"porta padrão":                  {only("gitlab.com/acme"), "https://gitlab.com:443/acme/api", true},
		"porta que a lista não tem":     {only("git.example.com/acme"), "https://git.example.com:8443/acme/api", false},
		"porta da lista":                {only("git.example.com:8443/acme"), "https://git.example.com:8443/acme/api", true},
		"lista com porta, sem ela":      {only("git.example.com:8443/acme"), "https://git.example.com/acme/api", false},
		"volta com ..":                  {only("gitlab.com/acme"), "https://gitlab.com/acme/../outro/api", false},
		"ponto":                         {only("gitlab.com/acme"), "https://gitlab.com/acme/./api", false},
		".. codificado":                 {only("gitlab.com/acme"), "https://gitlab.com/acme/%2e%2e/outro/api", false},
		"barra codificada":              {only("gitlab.com/acme"), "https://gitlab.com/acme%2Fapi", false},
		"letra codificada":              {only("gitlab.com/acme"), "https://gitlab.com/%61cme/api", false},
		"barra dupla":                   {only("gitlab.com/acme"), "https://gitlab.com/acme//api", false},
		"endereço inválido":             {only("gitlab.com/acme"), "https://gitlab.com/%zz", false},
		"usuário no lugar do servidor":  {only("gitlab.com/acme"), "https://gitlab.com@example.com/acme/api", false},
		"todos aceita qualquer escrita": {cp.AllRepos, "https://gitlab.com/%61cme/api", true},
	} {
		if got := c.rule.Allows(c.repo); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func TestLimparARegra(t *testing.T) {
	many := []string{}
	for i := range 201 {
		many = append(many, "gitlab.com/acme/r"+strings.Repeat("x", i))
	}
	const lab, port = "https://gitlab.com", "https://git.example.com:8443"
	for name, c := range map[string]struct {
		rule   cp.RepoRule
		server string
		want   string // as entradas limpas; "erro" se deve recusar
	}{
		"todos":                   {cp.RepoRule{All: true}, "", "todos"},
		"todos com lista":         {cp.RepoRule{All: true, Only: []string{"gitlab.com/acme"}}, "", "erro"},
		"vazia":                   {cp.RepoRule{}, "", ""},
		"grupo e repositório":     {only("gitlab.com/acme", " github.com/acme/api "), "", "gitlab.com/acme github.com/acme/api"},
		"URL":                     {only("https://GitLab.com:443/Acme/api.git/"), "", "gitlab.com/Acme/api"},
		"repetida":                {only("gitlab.com/acme", "gitlab.com/ACME/"), "", "gitlab.com/acme"},
		"porta":                   {only("git.example.com:8443/acme"), "", "git.example.com:8443/acme"},
		"na conta, sem servidor":  {only("acme/api", "acme"), lab, "gitlab.com/acme/api gitlab.com/acme"},
		"na conta, com servidor":  {only("gitlab.com/acme"), lab, "gitlab.com/acme"},
		"na conta com porta":      {only("acme"), port, "git.example.com:8443/acme"},
		"grupo com ponto":         {only("acme.io/api"), lab, "gitlab.com/acme.io/api"},
		"conta sem ponto":         {only("gitlab/acme", "acme/api"), "https://gitlab", "gitlab/acme gitlab/acme/api"},
		"servidor sem ponto":      {only("https://GitLab/acme"), "", "https://gitlab/acme"},
		"na conta, URL de outro":  {only("https://github.com/acme"), lab, "erro"},
		"na conta, outra porta":   {only("git.example.com/acme"), port, "erro"},
		"sem servidor":            {only("acme/api"), "", "erro"},
		"só o servidor":           {only("gitlab.com"), "", "erro"},
		"em branco":               {only(" "), "", "erro"},
		"em branco, na conta":     {only(" "), lab, "erro"},
		"http":                    {only("http://gitlab.com/acme"), "", "erro"},
		"curinga":                 {only("gitlab.com/*"), "", "erro"},
		"..":                      {only("gitlab.com/acme/../x"), "", "erro"},
		"codificada":              {only("gitlab.com/%61cme"), "", "erro"},
		"com senha":               {only("https://a:b@gitlab.com/acme"), "", "erro"},
		"com consulta":            {only("gitlab.com/acme?x=1"), "", "erro"},
		"página do GitLab":        {only("https://gitlab.com/acme/api/-/issues"), "", "erro"},
		"HTML":                    {only("gitlab.com/<b>acme</b>"), "", "erro"},
		"longa":                   {only("gitlab.com/" + strings.Repeat("a", 255)), "", "erro"},
		"entradas demais":         {only(many...), "", "erro"},
		"uma ruim invalida todas": {only("gitlab.com/acme", "x"), "", "erro"},
	} {
		got, err := c.rule.Clean(c.server)
		text := strings.Join(got.Only, " ")
		switch {
		case err != nil && !errors.Is(err, cp.ErrInvalidInput):
			t.Errorf("%s: %v", name, err)
		case err != nil:
			text = "erro"
		case got.Only == nil:
			t.Errorf("%s: a lista nunca é nula na API", name)
		case got.All:
			text = "todos"
		}
		if text != c.want {
			t.Errorf("%s: %q %v", name, text, err)
		}
		// Gravar de novo o que se leu não muda nada.
		if err == nil {
			if again, err := got.Clean(c.server); err != nil || !again.Equal(got) {
				t.Errorf("%s, de novo: %+v %v", name, again, err)
			}
		}
	}
}

// A conta automática é uma das liberadas para o repositório.
func TestEscolhaPulaContaNaoLiberada(t *testing.T) {
	const api = "https://gitlab.com/acme/api"
	closed := cp.Connection{ID: "fechada", BaseURL: "https://gitlab.com", Default: true, Scopes: []string{"acme"}, Repositories: only("gitlab.com/outro")}
	open := cp.Connection{ID: "aberta", BaseURL: "https://gitlab.com", Repositories: only("gitlab.com/acme")}
	if c, reason := cp.PickConnection([]cp.Connection{closed, open}, "", api); c.ID != "aberta" || reason != "" {
		t.Errorf("%q %q", c.ID, reason)
	}
	if c, reason := cp.PickConnection([]cp.Connection{closed}, "", api); c.ID != "" || reason != cp.AccountRefused {
		t.Errorf("sem nenhuma liberada: %q %q", c.ID, reason)
	}
}

// repoEnv tem a Ana em dois times e com uma conta no gitlab.com.
func repoEnv(t *testing.T, db func(cp.Store) cp.Store) (cptest.Env, *cp.Accounts) {
	t.Helper()
	secrets := cptest.Secrets{GitLab: &cptest.Credential{BaseURL: "https://gitlab.com", Token: "tok"}}
	e := cptest.Setup(t, nil, secrets)
	store := cp.Store(e.Store)
	if db != nil {
		store = db(store)
	}
	e.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}, MaxPerUser: 20}, store, e.Prov, nil, secrets)
	e.Team(t, "web", map[*cp.User]cp.TeamRole{&e.Ana: cp.TeamMember})
	e.Team(t, "dados", map[*cp.User]cp.TeamRole{&e.Ana: cp.TeamMember})
	return e, cp.NewAccounts(store, secrets, cptest.SCM(nil))
}

func setAccountRepos(t *testing.T, e cptest.Env, rule cp.RepoRule) {
	t.Helper()
	old, err := e.Store.GetConnection(context.Background(), "con-gitlab-"+e.Ana.ID)
	next := old
	next.Repositories = rule
	if err := errors.Join(err, e.Store.UpdateConnection(context.Background(), old, next)); err != nil {
		t.Fatal(err)
	}
}

func must(t *testing.T, errs ...error) {
	t.Helper()
	if err := errors.Join(errs...); err != nil {
		t.Fatal(err)
	}
}

// Os três níveis valem juntos: nenhum amplia o outro.
func TestOsTresNiveisValemJuntos(t *testing.T) {
	const api = "https://gitlab.com/acme/api"
	yes, no := only("gitlab.com/acme"), only("gitlab.com/outro")
	for name, c := range map[string]struct {
		org, team, account cp.RepoRule
		teamID, want       string
	}{
		"tudo aberto":                {cp.AllRepos, cp.AllRepos, cp.AllRepos, "web", ""},
		"os três liberam":            {yes, yes, yes, "web", ""},
		"a organização recusa":       {no, yes, yes, "web", cp.RepoLevelOrganization},
		"o time recusa":              {yes, no, yes, "web", cp.RepoLevelTeam},
		"a conta recusa":             {yes, yes, no, "web", cp.RepoLevelConnection},
		"organização vazia":          {only(), cp.AllRepos, cp.AllRepos, "web", cp.RepoLevelOrganization},
		"time vazio":                 {cp.AllRepos, only(), cp.AllRepos, "web", cp.RepoLevelTeam},
		"conta vazia":                {cp.AllRepos, cp.AllRepos, only(), "web", cp.RepoLevelConnection},
		"pessoal não olha o time":    {yes, no, yes, "", ""},
		"o outro time tem a própria": {yes, no, yes, "dados", ""},
	} {
		t.Run(name, func(t *testing.T) {
			e, accounts := repoEnv(t, nil)
			ctx := context.Background()
			must(t, cptest.SetOrganizationRepos(ctx, e.Store, c.org), cptest.SetTeamRepos(ctx, e.Store, "web", c.team))
			setAccountRepos(t, e, c.account)
			use := cp.RepoUse{OwnerID: e.Ana.ID, TeamID: c.teamID, RepoURL: api}
			err := accounts.CheckRepo(ctx, use)
			if level(err) != c.want || (err != nil) != (c.want != "") {
				t.Fatalf("%v", err)
			}
			use.ConnectionID = "con-gitlab-" + e.Ana.ID
			if got := level(accounts.CheckRepo(ctx, use)); got != c.want {
				t.Errorf("com a conta escolhida: %q", got)
			}
			if got, err := accounts.Refusals(ctx, []cp.RepoUse{use, {OwnerID: e.Ana.ID}, use}); err != nil || (got[0] != "") != (c.want != "") || got[1] != "" || got[2] != got[0] {
				t.Errorf("em lista: %q %v", got, err)
			}
			_, err = e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude", RepoURL: api, TeamID: c.teamID})
			if level(err) != c.want {
				t.Errorf("criar: %v", err)
			}
			e.Svc.Wait()
		})
	}
	for lvl, who := range map[string]string{cp.RepoLevelOrganization: "administra a plataforma", cp.RepoLevelTeam: "administra a plataforma", cp.RepoLevelConnection: "dono dela"} {
		err := &cp.RepoDeniedError{Level: lvl, Repo: "gitlab.com/acme/api"}
		if !strings.Contains(err.Error(), who) || !strings.Contains(err.Error(), "gitlab.com/acme/api") {
			t.Errorf("%s: %s", lvl, err)
		}
	}
}

// Um repositório público, que dispensa conta, também precisa estar liberado.
func TestRepositorioPublicoPassaPelaLista(t *testing.T) {
	e, _ := repoEnv(t, nil)
	ctx := context.Background()
	must(t, cptest.SetOrganizationRepos(ctx, e.Store, only("gitlab.com/acme")))
	req := cp.CreateSandboxRequest{Blueprint: "linux-claude", RepoURL: "https://github.com/acme/api"}
	if _, err := e.Svc.CreateSandbox(ctx, e.Ana, req); level(err) != cp.RepoLevelOrganization {
		t.Errorf("sem conta: %v", err)
	}
	if _, err := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude"}); err != nil {
		t.Errorf("sem repositório: %v", err)
	}
	e.Svc.Wait()
}

// Retirar o repositório tira a credencial na hora e não apaga nada; recolocar
// devolve, sem recriar.
func TestRetirarERecolocarORepositorio(t *testing.T) {
	e, _ := repoEnv(t, nil)
	ctx := context.Background()
	sb, err := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude", RepoURL: "https://gitlab.com/acme/api"})
	must(t, err)
	sb = cptest.WaitState(t, e, sb.ID, cp.StateRunning)
	access := func() error {
		_, err := e.Svc.AgentGit(ctx, sb.ID)
		return err
	}
	must(t, access())
	for name, set := range map[string]func(cp.RepoRule){
		"organização": func(r cp.RepoRule) { must(t, cptest.SetOrganizationRepos(ctx, e.Store, r)) },
		"conta":       func(r cp.RepoRule) { setAccountRepos(t, e, r) },
	} {
		set(only("gitlab.com/outro"))
		if err := access(); !cp.RepoDenied(err) {
			t.Errorf("%s: fetch e push: %v", name, err)
		}
		if _, err := e.Svc.OpenMergeRequest(ctx, e.Ana, sb, scm.MergeRequest{SourceBranch: "agent/x", TargetBranch: "main", Title: "t"}); !cp.RepoDenied(err) {
			t.Errorf("%s: MR: %v", name, err)
		}
		// Ela continua abrindo, e suspender e retomar seguem funcionando.
		_, err := e.Svc.Suspend(ctx, e.Ana, sb.ID)
		must(t, err)
		cptest.WaitState(t, e, sb.ID, cp.StateSuspended)
		_, err = e.Svc.Resume(ctx, e.Ana, sb.ID)
		must(t, err)
		if now := cptest.WaitState(t, e, sb.ID, cp.StateRunning); now.ProviderRef != sb.ProviderRef || now.ConnectionID != sb.ConnectionID {
			t.Errorf("%s: a sandbox mudou: %+v", name, now)
		}
		set(cp.AllRepos)
		if err := access(); err != nil {
			t.Errorf("%s: recolocado: %v", name, err)
		}
	}
}

// Quem troca a conta, move a sandbox ou põe o workspace num time passa pela
// lista do destino.
func TestMudarASandboxPassaPelaLista(t *testing.T) {
	e, _ := repoEnv(t, nil)
	ctx := context.Background()
	const api = "https://gitlab.com/acme/api"
	sb, err := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude", RepoURL: api})
	must(t, err)
	cptest.WaitState(t, e, sb.ID, cp.StateRunning)
	closed := cp.Connection{ID: "fechada", OwnerID: e.Ana.ID, Provider: cp.ProviderGitLab, Name: "Fechada", BaseURL: "https://gitlab.com", Username: "ana", Repositories: only()}
	must(t, e.Store.CreateConnection(ctx, closed, 0), cptest.SetTeamRepos(ctx, e.Store, "web", only()))
	if err := e.Svc.SetSandboxConnection(ctx, e.Ana, sb.ID, "fechada"); level(err) != cp.RepoLevelConnection {
		t.Errorf("conta: %v", err)
	}
	if _, err := e.Blueprints.Save(ctx, e.Ana, sb.ID, blueprints.SaveRequest{Name: "Do time", TeamID: "web"}); level(err) != cp.RepoLevelTeam {
		t.Errorf("salvar no time: %v", err)
	}
	if _, err := e.Blueprints.Save(ctx, e.Ana, sb.ID, blueprints.SaveRequest{Name: "Do outro", TeamID: "dados"}); err != nil {
		t.Errorf("salvar no time que libera: %v", err)
	}
	must(t, cptest.SetOrganizationRepos(ctx, e.Store, only()))
	for name, team := range map[string]string{"para todos": "", "no time que libera": "dados"} {
		if _, err := e.Blueprints.Save(ctx, e.Ana, sb.ID, blueprints.SaveRequest{Name: "Retirado", TeamID: team}); level(err) != cp.RepoLevelOrganization {
			t.Errorf("salvar %s: %v", name, err)
		}
	}
	if _, err := e.Blueprints.AgentCreate(ctx, sb.ID, blueprints.SaveRequest{Name: "Do agente"}); level(err) != cp.RepoLevelOrganization {
		t.Errorf("salvar pelo agente: %v", err)
	}
	if _, err := e.Svc.MoveSandbox(ctx, e.Ana, sb.ID, "linux-claude", false, nil); level(err) != cp.RepoLevelOrganization {
		t.Errorf("mover: %v", err)
	}
	if now, _ := e.Store.GetSandbox(ctx, sb.ID); now.ConnectionID != sb.ConnectionID || now.State != cp.StateRunning {
		t.Errorf("a recusa não muda a sandbox: %+v", now)
	}
}

// Sem o cofre, a provisão não lê a credencial: é buildSpec que barra a retirada
// que chegou no meio.
func TestRetiradaDuranteACriacaoSemCofre(t *testing.T) {
	e := cptest.Setup(t, nil, nil)
	e.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}, MaxPerUser: 20, LivePoll: time.Millisecond}, withdrawing{e.Store}, e.Prov, nil, nil)
	sb, err := e.Svc.CreateSandbox(context.Background(), e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude", RepoURL: "https://gitlab.com/acme/api"})
	must(t, err)
	if got := cptest.WaitState(t, e, sb.ID, cp.StateFailed); got.ProviderRef != "" || !strings.Contains(got.LastError, "a organização não deixa") {
		t.Errorf("nada deveria subir: %+v", got)
	}
}

// Durante a importação das contas antigas, a listagem não falha: a recusa que
// não depende delas aparece, e as outras ainda não são conhecidas.
func TestImportacaoPendenteNaoDerrubaAsListas(t *testing.T) {
	e, accounts := repoEnv(t, func(s cp.Store) cp.Store { return importing{s, "p-antiga"} })
	ctx := context.Background()
	const api = "https://gitlab.com/acme/api"
	uses := []cp.RepoUse{{OwnerID: "p-antiga", RepoURL: api}, {OwnerID: e.Ana.ID, RepoURL: api}}
	if err := accounts.CheckRepo(ctx, uses[0]); !errors.Is(err, cp.ErrSecretsUnavailable) {
		t.Fatalf("a importação deveria estar pendente: %v", err)
	}
	if got, err := accounts.Refusals(ctx, uses); err != nil || got[0] != "" || got[1] != "" {
		t.Errorf("sem recusa conhecida: %q %v", got, err)
	}
	must(t, cptest.SetOrganizationRepos(ctx, e.Store, only()))
	if got, err := accounts.Refusals(ctx, uses); err != nil || got[0] == "" || got[1] == "" {
		t.Errorf("a organização recusa de todo modo: %q %v", got, err)
	}
}

// importing deixa as contas de uma pessoa pendentes de importação.
type importing struct {
	cp.Store
	owner string
}

func (i importing) PendingImports(context.Context) ([]string, error) { return []string{i.owner}, nil }

// withdrawing retira o repositório no momento em que a sandbox é gravada: a
// criação já passou pela conferência, e a provisão ainda não começou.
type withdrawing struct{ cp.Store }

func (w withdrawing) CreateSandbox(ctx context.Context, sb cp.Sandbox, quota cp.Quota) error {
	return errors.Join(cptest.SetOrganizationRepos(ctx, w.Store, only()), w.Store.CreateSandbox(ctx, sb, quota))
}

func TestRetiradaDuranteACriacao(t *testing.T) {
	e, _ := repoEnv(t, func(s cp.Store) cp.Store { return withdrawing{s} })
	ctx := context.Background()
	sb, err := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude", RepoURL: "https://gitlab.com/acme/api"})
	must(t, err)
	if got := cptest.WaitState(t, e, sb.ID, cp.StateFailed); got.ProviderRef != "" || !strings.Contains(got.LastError, "a organização não deixa") {
		t.Errorf("nada deveria subir: %+v", got)
	}
	if _, err := e.Svc.AgentGit(ctx, sb.ID); err == nil {
		t.Error("a credencial saiu depois da retirada")
	}
	if _, err := e.Svc.Resume(ctx, e.Ana, sb.ID); err != nil {
		t.Fatal(err)
	}
	cptest.WaitState(t, e, sb.ID, cp.StateFailed)
}

// Sem conseguir ler uma lista, a plataforma não supõe que ela está aberta.
func TestListaIlegivelNaoLibera(t *testing.T) {
	var db *storetest.Faulty
	e, accounts := repoEnv(t, func(s cp.Store) cp.Store {
		db = storetest.NewFaulty(s)
		return db
	})
	ctx := context.Background()
	use := cp.RepoUse{OwnerID: e.Ana.ID, TeamID: "web", RepoURL: "https://gitlab.com/acme/api"}
	for _, method := range []string{"OrganizationRepos", "TeamRepos", "ListConnections", "PendingImports"} {
		db.Fail(method)
		if err := accounts.CheckRepo(ctx, use); !errors.Is(err, storetest.ErrInjected) {
			t.Errorf("%s: %v", method, err)
		}
		if _, err := accounts.Refusals(ctx, []cp.RepoUse{use}); !errors.Is(err, storetest.ErrInjected) {
			t.Errorf("%s, em lista: %v", method, err)
		}
	}
	db.Fail()
	use.TeamID = "sumiu"
	if err := accounts.CheckRepo(ctx, use); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("time que não existe: %v", err)
	}
}

// Só estes trechos leem o token de uma conta. Accounts confere as listas antes;
// os do pacote connections servem ao dono, nas telas da própria conta, ou renovam o
// acesso para quem já passou por Accounts (renew.go), ou leem, com a conta da própria
// pessoa, o que ela administra na instalação de um App (install.go). Um caminho novo até a credencial precisa passar por Accounts, ou este teste falha.
func TestTodaCredencialPassaPelaDecisao(t *testing.T) {
	read := regexp.MustCompile(`(?:\.(?:ConnectionToken|ConnectionGrant|withToken)|\bs\.token)\(`)
	function := regexp.MustCompile(`(?m)^func (?:\([^)]*\) )?(\w+)`)
	found := []string{}
	walk := func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, at := range read.FindAllIndex(src, -1) {
			names := function.FindAllSubmatch(src[:at[0]], -1)
			found = append(found, filepath.Base(path)+" "+string(names[len(names)-1][1]))
		}
		return nil
	}
	must(t, filepath.WalkDir("..", walk), filepath.WalkDir("../../cmd", walk)) // internal e cmd
	slices.Sort(found)
	want := []string{"connections.go Permissions", "connections.go SandboxAccount", "connections.go TriggerAccount", "connections.go withToken", "import.go importAccount", "install.go personTokens", "renew.go ConnectionToken", "renew.go grant", "renew.go renew", "repositories.go Repositories", "repositories.go token"}
	if found = slices.Compact(found); !slices.Equal(found, want) {
		t.Errorf("leem tokens: %q, esperado %q", found, want)
	}
}

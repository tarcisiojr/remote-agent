package controlplane_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"remote-agents/internal/adapter"
	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/secrets"
	"remote-agents/internal/controlplane/storetest"
)

const (
	apiRepo  = "gitlab.example.com/acme/api"
	siteRepo = "gitlab.example.com/acme/site"
)

// varsEnv tem o time web, com a Ana de membro e a Bia de maintainer, e um cofre de verdade.
type varsEnv struct {
	cptest.Env
	vault *secrets.Store
	relay *envRelay
	db    *storetest.Faulty
	n     int
}

func setupVars(t *testing.T) *varsEnv {
	t.Helper()
	vault := secrets.NewStore(secrets.NewMemory())
	e := &varsEnv{Env: cptest.Setup(t, nil, vault), vault: vault, relay: &envRelay{fetches: true}}
	e.db = storetest.NewFaulty(e.Store)
	e.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}, MaxPerUser: 9, SandboxImage: "img:dev"}, e.db, e.Prov, cptest.LiveAll{Store: e.Store}, vault)
	e.Svc.UseEnv(e.relay)
	e.Team(t, "web", map[*cp.User]cp.TeamRole{&e.Ana: cp.TeamMember, &e.Bia: cp.TeamMaintainer})
	return e
}

// put guarda uma variável; holder "web" é o time, e qualquer outro, uma pessoa.
func (e *varsEnv) put(t *testing.T, holder, repo, name, value string) cp.Variable {
	t.Helper()
	ctx := context.Background()
	e.n++
	v := cp.Variable{ID: fmt.Sprintf("var-%d", e.n), Repo: repo, Name: name}
	if v.OwnerID = holder; holder == "web" {
		v.OwnerID, v.TeamID = "", holder
	}
	v, _, err := e.Store.PutVariable(ctx, v, 50)
	if err == nil {
		err = e.vault.SetVariableValue(ctx, v, value)
	}
	if err == nil {
		v, err = e.Store.ConfirmVariable(ctx, v.ID, e.Bia.ID)
	}
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func (e *varsEnv) sandbox(t *testing.T, req cp.CreateSandboxRequest) cp.Sandbox {
	t.Helper()
	req.Blueprint = "linux-claude"
	sb, err := e.Svc.CreateSandbox(context.Background(), e.Ana, req)
	if err != nil {
		t.Fatal(err)
	}
	e.Svc.Wait()
	return sb
}

// gets escreve o que a sandbox recebe, em ordem: "NOME=valor".
func (e *varsEnv) gets(t *testing.T, id string) string {
	t.Helper()
	vars, err := e.Svc.StartingVariables(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for name, value := range vars.Values {
		out = append(out, name+"="+value)
	}
	slices.Sort(out)
	return strings.Join(out, " ")
}

// O container leva só as da pessoa que valem em todos os repositórios, e diz ao agentd os
// nomes delas, para ele tirar as que forem apagadas depois.
func TestAmbienteDoContainer(t *testing.T) {
	e := setupVars(t)
	ctx := context.Background()
	if err := errors.Join(e.vault.SetEnv(ctx, e.Ana.ID, "MINHA", "1"), e.vault.SetEnv(ctx, e.Ana.ID, "A_OUTRA", "2")); err != nil {
		t.Fatal(err)
	}
	e.put(t, e.Ana.ID, apiRepo, "DO_REPO", "3")
	e.put(t, "web", "", "DO_TIME", "4")
	e.sandbox(t, cp.CreateSandboxRequest{TeamID: "web", RepoURL: "https://" + apiRepo})
	env := e.Prov.Specs[len(e.Prov.Specs)-1].Env
	if env["MINHA"] != "1" || env["AGENTD_USER_ENV"] != "A_OUTRA,MINHA" || env["DO_REPO"]+env["DO_TIME"] != "" {
		t.Errorf("%v", env)
	}
}

// A tabela do ADR 0039: a da pessoa vence a do time, e a do repositório, a geral.
func TestPrecedenciaDasVariaveis(t *testing.T) {
	const own, ownRepo, team, teamRepo = "own", "own_repo", "team", "team_repo"
	for _, c := range []struct {
		saved []string
		want  string
		over  string
	}{
		{[]string{team}, team, ""},
		{[]string{team, teamRepo}, teamRepo, team},
		{[]string{team, own}, own, team},
		{[]string{teamRepo, own}, own, teamRepo},
		{[]string{own, ownRepo}, ownRepo, own},
		{[]string{own, ownRepo, team, teamRepo}, ownRepo, "own team_repo team"},
	} {
		t.Run(strings.Join(c.saved, "+"), func(t *testing.T) {
			e := setupVars(t)
			ctx := context.Background()
			for _, scope := range c.saved {
				switch scope {
				case own:
					if err := e.vault.SetEnv(ctx, e.Ana.ID, "TOKEN", own); err != nil {
						t.Fatal(err)
					}
				case ownRepo:
					e.put(t, e.Ana.ID, apiRepo, "TOKEN", ownRepo)
				case team:
					e.put(t, "web", "", "TOKEN", team)
				case teamRepo:
					e.put(t, "web", apiRepo, "TOKEN", teamRepo)
				}
			}
			sb := e.sandbox(t, cp.CreateSandboxRequest{TeamID: "web", RepoURL: "https://GitLab.example.com/Acme/API.git"})
			if got := e.gets(t, sb.ID); got != "TOKEN="+c.want {
				t.Errorf("recebe %q", got)
			}
			list, err := e.Svc.SandboxVariables(ctx, e.Ana, sb.ID)
			if err != nil || len(list.Items) != 1 {
				t.Fatalf("%+v %v", list, err)
			}
			over := []string{}
			for _, o := range list.Items[0].Over {
				over = append(over, string(o.Scope))
			}
			if string(list.Items[0].From.Scope) != c.want || strings.Join(over, " ") != c.over {
				t.Errorf("origem: %+v", list.Items[0])
			}
			if out, _ := json.Marshal(list); strings.Contains(string(out), "value") {
				t.Errorf("a origem não traz o valor: %s", out)
			}
		})
	}
}

func TestVariavelSoNoRepositorioDela(t *testing.T) {
	e := setupVars(t)
	e.put(t, e.Ana.ID, apiRepo, "A", "1")
	e.put(t, "web", apiRepo, "B", "2")
	for repo, want := range map[string]string{
		"https://gitlab.example.com/acme/api":          "A=1 B=2",
		"https://gitlab.example.com/acme/api.git":      "A=1 B=2",
		"https://gitlab.example.com/acme/api-interna":  "",
		"https://gitlab.example.com/acme/api/interna":  "",
		"https://gitlab.example.com/outra/acme/api":    "",
		"https://gitlab.example.com:8443/acme/api":     "",
		"https://gitlab.example.com.outro.io/acme/api": "",
		"https://github.com/acme/api":                  "",
		"":                                             "",
	} {
		sb := e.sandbox(t, cp.CreateSandboxRequest{TeamID: "web", RepoURL: repo})
		if got := e.gets(t, sb.ID); got != want {
			t.Errorf("%q recebe %q", repo, got)
		}
		if err := e.Svc.Delete(context.Background(), e.Ana, sb.ID); err != nil {
			t.Fatal(err)
		}
		e.Svc.Wait()
	}
}

func TestVariavelDeTimeSoEmSandboxDoTime(t *testing.T) {
	e := setupVars(t)
	ctx := context.Background()
	e.put(t, "web", "", "TOKEN", "do-time")
	mine := e.sandbox(t, cp.CreateSandboxRequest{})
	shared := e.sandbox(t, cp.CreateSandboxRequest{TeamID: "web"})
	warm := e.sandbox(t, cp.CreateSandboxRequest{TeamID: "web", Pool: "trg-1"})
	if e.gets(t, mine.ID) != "" || e.gets(t, shared.ID) != "TOKEN=do-time" || e.gets(t, warm.ID) != "" {
		t.Fatalf("pessoal %q, do time %q, de reserva %q", e.gets(t, mine.ID), e.gets(t, shared.ID), e.gets(t, warm.ID))
	}
	for _, spec := range e.Prov.Specs {
		if _, ok := spec.Env["TOKEN"]; ok {
			t.Error("a do time não pode ficar no ambiente do container")
		}
	}
	claimed, err := e.Svc.ClaimWarm(ctx, e.Ana, "trg-1", warm.Blueprint, warm.ConnectionID, "", cp.VariableChoice{})
	if err != nil || e.gets(t, claimed.ID) != "TOKEN=do-time" || !slices.Contains(e.relay.got, warm.ID+" refresh") {
		t.Errorf("a reserva recebe ao ser pega: %v %q %v", err, e.gets(t, claimed.ID), e.relay.got)
	}

	// Nem o maintainer nem a administração veem a origem: só a dona.
	for _, u := range []cp.User{e.Bia, e.Admin} {
		if _, err := e.Svc.SandboxVariables(ctx, u, shared.ID); err == nil {
			t.Errorf("%s viu os nomes das variáveis de outra pessoa", u.Name)
		}
	}
	if err := e.Store.RemoveMember(ctx, "web", e.Ana.ID); err != nil {
		t.Fatal(err)
	}
	if got := e.gets(t, shared.ID); got != "" {
		t.Errorf("fora do time: %q", got)
	}
}

// O que um teste de blueprint e um revisor leem pode tentar comandá-los: nada chega ali,
// nem na criação nem quando o agentd busca, mesmo na do time de quem a abriu.
func TestSandboxDaPlataformaNaoRecebeVariaveis(t *testing.T) {
	e := setupVars(t)
	repo := "https://" + apiRepo
	if err := e.vault.SetEnv(context.Background(), e.Ana.ID, "GERAL", "1"); err != nil {
		t.Fatal(err)
	}
	e.put(t, e.Ana.ID, apiRepo, "DO_REPO", "2")
	e.put(t, "web", "", "DO_TIME", "3")
	e.put(t, "web", apiRepo, "DO_TIME_NO_REPO", "4")
	common := e.sandbox(t, cp.CreateSandboxRequest{TeamID: "web", RepoURL: repo})
	if got := e.gets(t, common.ID); got != "DO_REPO=2 DO_TIME=3 DO_TIME_NO_REPO=4 GERAL=1" {
		t.Fatalf("a comum recebe tudo: %q", got)
	}
	for _, pool := range []string{"test:run-1", "review:rev-1", "review:fork:rev-2"} {
		sb := e.sandbox(t, cp.CreateSandboxRequest{TeamID: "web", RepoURL: repo, Pool: pool})
		if got := e.gets(t, sb.ID); got != "" {
			t.Errorf("%s recebeu %q", pool, got)
		}
		env := e.Prov.Specs[len(e.Prov.Specs)-1].Env
		for _, name := range []string{"GERAL", "DO_REPO", "DO_TIME", "DO_TIME_NO_REPO", "AGENTD_USER_ENV"} {
			if _, ok := env[name]; ok {
				t.Errorf("%s tem %s no ambiente do container", pool, name)
			}
		}
	}
}

func TestRegraDesligaAsVariaveisDeTime(t *testing.T) {
	for who, off := range map[string]func(*varsEnv) error{
		"organização": func(e *varsEnv) error {
			return e.Store.SetOrganization(context.Background(), cp.Organization{Name: "Acme", Policy: cp.TeamPolicy{Sandbox: cp.SandboxRules{TeamVariables: new(false)}}})
		},
		"time": func(e *varsEnv) error {
			return e.Store.UpdateTeam(context.Background(), cp.Team{ID: "web", Name: "web", Policy: cp.TeamPolicy{Sandbox: cp.SandboxRules{TeamVariables: new(false)}}})
		},
	} {
		t.Run(who, func(t *testing.T) {
			e := setupVars(t)
			ctx := context.Background()
			e.put(t, "web", "", "TOKEN", "do-time")
			if err := e.vault.SetEnv(ctx, e.Ana.ID, "MINHA", "1"); err != nil {
				t.Fatal(err)
			}
			sb := e.sandbox(t, cp.CreateSandboxRequest{TeamID: "web"})
			if err := off(e); err != nil {
				t.Fatal(err)
			}
			list, err := e.Svc.SandboxVariables(ctx, e.Ana, sb.ID)
			if err != nil || !list.TeamOff || len(list.Items) != 1 || e.gets(t, sb.ID) != "MINHA=1" {
				t.Errorf("%+v %v", list, err)
			}
		})
	}
	org := cp.SandboxRules{TeamVariables: new(false)}
	if cp.EffectiveSandbox(org, &cp.SandboxRules{TeamVariables: new(true)}).TeamVariables.Value {
		t.Error("o time não religa o que a organização desligou")
	}
}

func TestVariavelNaoTomaONomeDaPlataforma(t *testing.T) {
	e := setupVars(t)
	// Um registro de antes de um nome ficar reservado.
	e.put(t, "web", "", "AGENTD_TOKEN", "x")
	e.put(t, "web", "", "LD_PRELOAD", "x")
	e.put(t, e.Ana.ID, apiRepo, "PATH", "x")
	e.put(t, e.Ana.ID, apiRepo, "LD_PRELOAD", "minha")
	sb := e.sandbox(t, cp.CreateSandboxRequest{TeamID: "web", RepoURL: "https://" + apiRepo})
	if got := e.gets(t, sb.ID); got != "LD_PRELOAD=minha" {
		t.Errorf("%q", got)
	}
}

func TestNomesDeVariavelDeTime(t *testing.T) {
	// Famílias inteiras, com o que há de comum em cada uma.
	for _, name := range strings.Fields(`RUSTC_WRAPPER CARGO_BUILD_RUSTC_WRAPPER CARGO_HOME PIP_INDEX_URL UV_DEFAULT_INDEX UV_INDEX_URL
		DOTNET_STARTUP_HOOKS CORECLR_PROFILER CORECLR_ENABLE_PROFILING YARN_NPM_REGISTRY_SERVER YARN_RC_FILENAME NPM_CONFIG_REGISTRY COREPACK_NPM_REGISTRY
		ZDOTDIR OPENSSL_CONF SSL_CERT_FILE CURL_CA_BUNDLE BUNDLE_GEMFILE GH_HOST GLAB_HOST AWS_ENDPOINT_URL AWS_CONFIG_FILE AWS_PROFILE KUBECONFIG
		HELM_PLUGINS DOCKER_HOST GOAUTH GOCACHEPROG PLAYWRIGHT_DOWNLOAD_HOST PERL5OPT RUBYOPT PYTHONSTARTUP NODE_EXTRA_CA_CERTS
		CLOUDSDK_CONFIG GRADLE_USER_HOME MAVEN_OPTS CMAKE_TOOLCHAIN_FILE TF_CLI_CONFIG_FILE`) {
		if cp.ValidTeamEnvName(name) {
			t.Errorf("%s mandaria na sandbox de cada membro", name)
		}
		if !cp.ValidEnvName(name) {
			t.Errorf("%s: na própria sandbox, a pessoa pode", name)
		}
	}
	for _, name := range strings.Fields(`GH_TOKEN CARGO_REGISTRY_TOKEN UV_PUBLISH_TOKEN YARN_NPM_AUTH_TOKEN NODE_AUTH_TOKEN NODE_ENV
		AWS_ACCESS_KEY_ID AWS_SECRET_ACCESS_KEY AWS_SESSION_TOKEN AWS_REGION DOCKER_PASSWORD GEM_HOST_API_KEY JAVA_HOME GOOGLE_API_KEY SENTRY_DSN`) {
		if !cp.ValidTeamEnvName(name) {
			t.Errorf("%s é só um dado ou uma credencial", name)
		}
	}
	for _, a := range adapter.All() {
		for _, name := range a.LoginEnv() {
			if cp.ValidTeamEnvName(name) {
				t.Errorf("%s: %s trocaria o login de cada membro", a.ID(), name)
			}
		}
	}
	for name, want := range map[string]bool{
		"NPM_TOKEN": true, "ANTHROPIC_API_KEY": false, "ANTHROPIC_AUTH_TOKEN": false, "OPENAI_API_KEY": true, "DATABASE_URL": true, "GITHUB_TOKEN": cp.ValidEnvName("GITHUB_TOKEN"),
		"AGENTD_TOKEN": false, "PATH": false, "minuscula": false, "NODE_OPTIONS": false, "GIT_SSH_COMMAND": false, "LD_PRELOAD": false, "BASH_ENV": false,
		"ANTHROPIC_BASE_URL": false, "CLAUDE_CODE_USE_BEDROCK": false, "OPENCODE_CONFIG": false, "OPENAI_BASE_URL": false,
	} {
		if cp.ValidTeamEnvName(name) != want {
			t.Errorf("%s: esperava %v", name, want)
		}
	}
}

func TestRepositorioDeUmaVariavel(t *testing.T) {
	for raw, want := range map[string]string{
		"https://GitLab.example.com/Acme/API.git": apiRepo,
		"gitlab.example.com/acme/api":             apiRepo,
		"gitlab.example.com:8443/acme/api":        "gitlab.example.com:8443/acme/api",
		"gitlab.example.com/acme":                 "",
		"gitlab.example.com":                      "",
		"gitlab.example.com/acme/../x/y":          "",
		"https://u:p@gitlab.example.com/acme/api": "",
		"gitlab.example.com/acme/*":               "",
	} {
		got, err := cp.VariableRepo(raw)
		if got != want || (err == nil) != (want != "") || err != nil && !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%q: %q %v", raw, got, err)
		}
	}
}

// O banco diz que ela está sem valor: mesmo que o cofre ainda tenha um, ele não sai.
func TestVariavelSemValorConfirmadoNaoChega(t *testing.T) {
	e := setupVars(t)
	ctx := context.Background()
	e.put(t, "web", "", "TOKEN", "geral")
	stopped := e.put(t, "web", apiRepo, "TOKEN", "x")
	own := e.put(t, e.Ana.ID, apiRepo, "MINHA", "y")
	sb := e.sandbox(t, cp.CreateSandboxRequest{TeamID: "web", RepoURL: "https://" + apiRepo})
	if got := e.gets(t, sb.ID); got != "MINHA=y TOKEN=x" {
		t.Fatalf("%q", got)
	}
	if err := errors.Join(e.Store.EmptyVariable(ctx, stopped.ID), e.Store.EmptyVariable(ctx, own.ID)); err != nil {
		t.Fatal(err)
	}
	if got := e.gets(t, sb.ID); got != "TOKEN=geral" {
		t.Errorf("%q", got)
	}
}

// Sem conseguir conferir, a sandbox tira só as do time: por isso ela sabe quais são.
func TestSandboxSabeQuaisSaoDoTime(t *testing.T) {
	e := setupVars(t)
	e.put(t, "web", "", "DO_TIME", "1")
	e.put(t, "web", apiRepo, "DO_TIME_NO_REPO", "2")
	e.put(t, "web", "", "DOS_DOIS", "3")
	e.put(t, e.Ana.ID, apiRepo, "DOS_DOIS", "4")
	sb := e.sandbox(t, cp.CreateSandboxRequest{TeamID: "web", RepoURL: "https://" + apiRepo})
	vars, err := e.Svc.StartingVariables(context.Background(), sb.ID)
	if err != nil || !slices.Equal(vars.Team, []string{"DO_TIME", "DO_TIME_NO_REPO"}) || len(vars.Values) != 3 {
		t.Errorf("%+v %v", vars, err)
	}
}

// Uma gravação interrompida deixa um registro sem valor: ele não apaga o que valeria.
func TestVariavelSemValorNoCofreNaoConta(t *testing.T) {
	e := setupVars(t)
	ctx := context.Background()
	e.put(t, "web", "", "TOKEN", "geral")
	broken := e.put(t, "web", apiRepo, "TOKEN", "x")
	if err := e.vault.DeleteVariableValue(ctx, broken.ID); err != nil {
		t.Fatal(err)
	}
	sb := e.sandbox(t, cp.CreateSandboxRequest{TeamID: "web", RepoURL: "https://" + apiRepo})
	if got := e.gets(t, sb.ID); got != "TOKEN=geral" {
		t.Errorf("%q", got)
	}
	// O valor de outra variável, num caminho trocado, também não.
	swapped := broken
	swapped.Name = "OUTRO"
	if err := e.vault.SetVariableValue(ctx, swapped, "de outra"); err != nil {
		t.Fatal(err)
	}
	if got := e.gets(t, sb.ID); got != "TOKEN=geral" {
		t.Errorf("trocado: %q", got)
	}
}

func TestFalhaAoLerAsVariaveisNaoEntregaPelaMetade(t *testing.T) {
	e := setupVars(t)
	ctx := context.Background()
	e.put(t, "web", "", "TOKEN", "x")
	sb := e.sandbox(t, cp.CreateSandboxRequest{TeamID: "web"})
	for _, method := range []string{"OwnVariables", "TeamVariables"} {
		e.db.Fail(method)
		if _, err := e.Svc.StartingVariables(ctx, sb.ID); !errors.Is(err, storetest.ErrInjected) {
			t.Errorf("%s: %v", method, err)
		}
		if _, err := e.Svc.SavedValueIn(ctx, e.Ana.ID, "texto"); !errors.Is(err, storetest.ErrInjected) {
			t.Errorf("%s: %v", method, err)
		}
	}
	e.db.Fail()
	if _, err := e.Svc.StartingVariables(ctx, "sbx-nenhuma"); err == nil {
		t.Error("sandbox que não existe")
	}
}

func TestValorDeVariavelNumTexto(t *testing.T) {
	e := setupVars(t)
	ctx := context.Background()
	if err := e.vault.SetEnv(ctx, e.Ana.ID, "GERAL", "valor-geral-longo"); err != nil {
		t.Fatal(err)
	}
	e.put(t, e.Ana.ID, siteRepo, "DO_REPO", "valor-do-repo-longo")
	e.put(t, "web", apiRepo, "SENHA_API_TOKEN", "valor-do-time-longo")
	for name, value := range map[string]string{
		"NODE_ENV": "production", "AWS_REGION": "us-east-1", "IMAGEM": "postgres15", "API_URL": "https://api.example.com/v1",
		"GERADO": "q7Rk2mZp9sX4", "BANCO": "postgres://app:letras@db.example.com/app", "CONHECIDO": "glpat-abcdefghijkl",
	} {
		e.put(t, "web", "", name, value)
	}
	for text, want := range map[string]string{
		"use valor-geral-longo": "GERAL", "use valor-do-repo-longo": "DO_REPO", "use valor-do-time-longo": "SENHA_API_TOKEN", "nada aqui": "",
		// Um valor comum do time não barra o texto de ninguém.
		"publique em production, na us-east-1, com postgres15 e https://api.example.com/v1": "",
		"use q7Rk2mZp9sX4": "GERADO", "postgres://app:letras@db.example.com/app": "BANCO", "glpat-abcdefghijkl": "CONHECIDO",
	} {
		if got, err := e.Svc.SavedValueIn(ctx, e.Ana.ID, text); err != nil || got != want {
			t.Errorf("%q: %q %v", text, got, err)
		}
	}
	if got, _ := e.Svc.SavedValueIn(ctx, e.Admin.ID, "use valor-do-time-longo"); got != "" {
		t.Error("de um time em que a pessoa não está, não se conta nem o nome")
	}
}

func TestAgentePedeUmaVariavelDoTime(t *testing.T) {
	e := setupVars(t)
	ctx := context.Background()
	e.put(t, "web", "", "TOKEN", "do-time")
	sb := e.sandbox(t, cp.CreateSandboxRequest{TeamID: "web"})
	req, err := e.Svc.AgentRequestSecret(ctx, sb.ID, "TOKEN", "publicar")
	if err != nil || !req.Delivered || !slices.Equal(e.relay.got, []string{sb.ID + " refresh", sb.ID + " set TOKEN=do-time"}) {
		t.Fatalf("%+v %v %v", req, err, e.relay.got)
	}
	names, err := e.Svc.AgentVariables(ctx, sb, e.Ana)
	if err != nil || !slices.Equal(names, []string{"TOKEN"}) {
		t.Errorf("%v %v", names, err)
	}

	// Uma sandbox antiga não saberia tirar a do time depois.
	e.relay.fetches, e.relay.got = false, nil
	if _, err := e.Svc.AgentRequestSecret(ctx, sb.ID, "TOKEN", "publicar"); !errors.Is(err, cp.ErrConflict) || len(e.relay.got) != 0 {
		t.Errorf("antiga: %v %v", err, e.relay.got)
	}
	if err := e.vault.SetEnv(ctx, e.Ana.ID, "TOKEN", "minha"); err != nil {
		t.Fatal(err)
	}
	if req, err := e.Svc.AgentRequestSecret(ctx, sb.ID, "TOKEN", "publicar"); err != nil || !req.Delivered || !slices.Equal(e.relay.got, []string{sb.ID + " set TOKEN=minha"}) {
		t.Errorf("a pessoal chega às antigas: %+v %v %v", req, err, e.relay.got)
	}
	if list, err := e.Svc.SandboxVariables(ctx, e.Ana, sb.ID); err != nil || !list.Outdated {
		t.Errorf("a tela precisa dizer que ela é antiga: %+v %v", list, err)
	}
}

func TestMudancaAvisaAsSandboxesCertas(t *testing.T) {
	e := setupVars(t)
	ctx := context.Background()
	mine := e.sandbox(t, cp.CreateSandboxRequest{})
	shared := e.sandbox(t, cp.CreateSandboxRequest{TeamID: "web"})
	asleep := e.sandbox(t, cp.CreateSandboxRequest{TeamID: "web"})
	if _, err := e.Svc.Suspend(ctx, e.Ana, asleep.ID); err != nil {
		t.Fatal(err)
	}
	told := func(do func()) string {
		t.Helper()
		e.Svc.Wait()
		e.relay.got = nil
		do()
		e.Svc.Wait()
		out := []string{}
		for _, line := range e.relay.got {
			id, _, _ := strings.Cut(line, " ")
			out = append(out, map[string]string{mine.ID: "pessoal", shared.ID: "do time", asleep.ID: "suspensa"}[id])
		}
		slices.Sort(out)
		return strings.Join(out, ", ")
	}
	if got := told(func() { e.Svc.RefreshOwnVariables(e.Ana.ID) }); got != "do time, pessoal" {
		t.Errorf("variável da pessoa: %q", got)
	}
	if got := told(func() { e.Svc.RefreshTeamVariables("web") }); got != "do time" {
		t.Errorf("variável do time: %q", got)
	}
	if got := told(func() { e.Svc.TeamVariablesHeld(ctx, "web", "")() }); got != "" {
		t.Errorf("time sem variáveis: %q", got)
	}
	e.put(t, "web", "", "TOKEN", "x")
	for name, held := range map[string][2]string{"o time": {"web", ""}, "a pessoa": {"web", e.Ana.ID}, "todos": {"", ""}} {
		if got := told(func() {
			changed := e.Svc.TeamVariablesHeld(ctx, held[0], held[1])
			if len(e.relay.got) > 0 {
				t.Error("o aviso é só depois da mudança")
			}
			changed()
		}); got != "do time" {
			t.Errorf("%s: %q", name, got)
		}
	}
	if got := told(func() { e.Svc.TeamVariablesHeld(ctx, "web", e.Bia.ID)() }); got != "" {
		t.Errorf("a saída de outra pessoa: %q", got)
	}
	e.db.Fail("ListSandboxes")
	if got := told(func() { e.Svc.TeamVariablesHeld(ctx, "web", "")(); e.Svc.RefreshTeamVariables("web") }); got != "" {
		t.Errorf("sem o banco: %q", got)
	}
}

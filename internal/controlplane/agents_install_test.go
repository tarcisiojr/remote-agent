package controlplane_test

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/provider"
	"remote-agents/internal/controlplane/storetest"
)

func acmeLauncher(install string) cp.Agent {
	return cp.Agent{
		ID: "acme", Name: "Acme", Args: []string{"acme", "launch", "claude"}, Base: "claude",
		Prompt: cp.PromptArgument, Install: install,
	}
}

func customAgent(t *testing.T, e cptest.Env, id string) cp.Agent {
	t.Helper()
	e.Svc.Wait()
	agents, err := e.Store.CustomAgents(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(agents, func(a cp.Agent) bool { return a.ID == id })
	if i < 0 {
		t.Fatalf("o agente %s não está cadastrado", id)
	}
	return agents[i]
}

func removed(e cptest.Env, image string) bool {
	return slices.Contains(e.Prov.Calls, "rmi "+image)
}

// builds programa o resultado de cada build e guarda os pedidos.
type builds struct {
	reqs    []provider.BuildRequest
	results []error
	gate    chan struct{} // se definido, o build espera por ele
}

func (b *builds) run(req provider.BuildRequest, log io.Writer) error {
	if b.gate != nil {
		<-b.gate
	}
	b.reqs = append(b.reqs, req)
	_, _ = io.WriteString(log, "\x1b[1mStep 1/4\x1b[0m: RUN npm i -g @acme/cli\n"+strings.Repeat("x", 20<<10)+"\nfim\n")
	err := b.results[0]
	b.results = b.results[1:]
	return err
}

func TestAgenteCadastradoGanhaImagemPropria(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	install := "RUN npm i -g @acme/cli@1.2"
	if _, err := e.Svc.SaveAgent(ctx, e.Admin, acmeLauncher(install), true); !errors.Is(err, cp.ErrInvalidInput) {
		t.Fatalf("sem quem construa imagens, a instalação é recusada: %v", err)
	}

	b := &builds{results: []error{errors.New("npm: 404"), nil, nil}}
	e.WithBuilder(e.Store, b.run)
	saved, err := e.Svc.SaveAgent(ctx, e.Admin, acmeLauncher(install), true)
	if err != nil || saved.Build != cp.AgentBuilding || saved.Image != "" {
		t.Fatalf("cadastrar dispara a instalação: %+v %v", saved, err)
	}
	failed := customAgent(t, e, "acme")
	if failed.Build != cp.AgentFailed || failed.Image != "" || !strings.HasSuffix(failed.BuildLog, "Erro: npm: 404") {
		t.Fatalf("instalação que falhou: %+v", failed)
	}
	req := b.reqs[0]
	for _, want := range []string{"FROM img:dev AS install\nARG RA_INSTALL_STAGE=true\nLABEL remote-agents.install-stage=$RA_INSTALL_STAGE\n", "NPM_CONFIG_PREFIX=/opt/agents/acme", install + "\n",
		"test -x /opt/agents/acme/bin/acme", "FROM scratch\nCOPY --from=install /opt/agents/acme /\n"} {
		if !strings.Contains(req.Dockerfile, want) {
			t.Errorf("o Dockerfile não tem %q:\n%s", want, req.Dockerfile)
		}
	}
	_, left := e.Builder.ResolveImage(ctx, req.Tag)
	if !req.Volume || req.Network != "sbx-net" || req.Proxy != "http://egress:3128" || !errors.Is(left, provider.ErrNotFound) {
		t.Fatalf("o build é de imagem montada, pela rede das sandboxes, e a falha não deixa imagem: %+v", req)
	}
	enable := &cp.AgentSettings{Enabled: []string{"claude", "acme"}, Default: "claude"}
	if err := e.Svc.SetAgents(ctx, e.Admin, enable); !errors.Is(err, cp.ErrInvalidInput) {
		t.Fatalf("não instalado não é homologado: %v", err)
	}

	// Salvar de novo tenta outra vez, mesmo sem mudar os passos.
	if _, err := e.Svc.SaveAgent(ctx, e.Admin, acmeLauncher(install), false); err != nil {
		t.Fatal(err)
	}
	ready := customAgent(t, e, "acme")
	if ready.Build != cp.AgentReady || ready.Image != b.reqs[1].Tag || !strings.HasPrefix(ready.Image, "remote-agents/agent-acme:") {
		t.Fatalf("instalado: %+v", ready)
	}
	if strings.Contains(ready.BuildLog, "\x1b") || len(ready.BuildLog) > 16<<10 || !strings.HasSuffix(ready.BuildLog, "fim") {
		t.Fatalf("o log guarda o fim, sem cores: %d %q", len(ready.BuildLog), ready.BuildLog[:40])
	}
	if _, err := e.Svc.SaveAgent(ctx, e.Admin, acmeLauncher(install), false); err != nil || len(b.reqs) != 2 {
		t.Fatalf("sem mudança, não reinstala: %d %v", len(b.reqs), err)
	}

	if err := e.Svc.SetAgents(ctx, e.Admin, enable); err != nil {
		t.Fatal(err)
	}
	cptest.RunningSandbox(t, e)
	spec := e.Prov.Specs[len(e.Prov.Specs)-1]
	if len(spec.Agents) != 1 || spec.Agents[0] != (provider.AgentImage{ID: "acme", Image: ready.Image + "@" + ready.Proof.Digest}) {
		t.Fatalf("a sandbox nova monta o agente homologado: %+v", spec.Agents)
	}

	// Passos novos: até a imagem nova ficar pronta, vale a anterior.
	if _, err := e.Svc.SaveAgent(ctx, e.Admin, acmeLauncher(install+"\nRUN acme --version"), false); err != nil {
		t.Fatal(err)
	}
	updated := customAgent(t, e, "acme")
	if updated.Image == ready.Image || !removed(e, ready.Image) {
		t.Fatalf("a imagem antiga sai: %+v", updated)
	}

	// Sem passos, o agente volta a depender do blueprint.
	if _, err := e.Svc.SaveAgent(ctx, e.Admin, acmeLauncher(""), false); err != nil {
		t.Fatal(err)
	}
	if plain := customAgent(t, e, "acme"); plain.Image != "" || plain.Build != "" || !removed(e, updated.Image) {
		t.Fatalf("sem instalação: %+v", plain)
	}
}

func TestInstalacaoEmAndamento(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	b := &builds{results: []error{nil}, gate: make(chan struct{})}
	e.WithBuilder(e.Store, b.run)
	if _, err := e.Svc.SaveAgent(ctx, e.Admin, acmeLauncher("RUN true"), true); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Svc.SaveAgent(ctx, e.Admin, acmeLauncher("RUN false"), false); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("uma instalação por vez: %v", err)
	}
	if err := e.Svc.DeleteAgent(ctx, e.Admin, "acme"); err != nil {
		t.Fatal(err)
	}
	close(b.gate)
	e.Svc.Wait()
	if !removed(e, b.reqs[0].Tag) {
		t.Fatalf("apagado durante o build, a imagem nova também sai: %v", e.Prov.Calls)
	}
}

func TestInstalacaoComOBancoFora(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	db := storetest.NewFaulty(e.Store)
	gate := make(chan struct{})
	b := &builds{results: []error{nil, nil}, gate: gate}
	e.WithBuilder(db, b.run)
	for _, method := range []string{"CustomAgents", "SaveCustomAgent"} {
		if _, err := e.Svc.SaveAgent(ctx, e.Admin, acmeLauncher("RUN "+method), method == "CustomAgents"); err != nil {
			t.Fatal(err)
		}
		db.Fail(method)
		gate <- struct{}{}
		e.Svc.Wait()
		db.Fail()
		// O resultado não foi gravado: a instalação fica como estava.
		stuck := customAgent(t, e, "acme")
		if stuck.Build != cp.AgentBuilding {
			t.Fatalf("%s: %+v", method, stuck)
		}
		stuck.Build = cp.AgentFailed
		if err := e.Store.SaveCustomAgent(ctx, stuck); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPassosDeInstalacaoInvalidos(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	e.WithBuilder(e.Store, (&builds{results: []error{nil}}).run)
	for name, install := range map[string]string{
		"outra imagem":       "RUN true\nfrom alpine\nRUN acme",
		"caractere de fundo": "RUN echo \u202eoi",
	} {
		if _, err := e.Svc.SaveAgent(ctx, e.Admin, acmeLauncher(install), true); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestImagemDeAgenteQueNaoSai(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	e.WithBuilder(e.Store, (&builds{results: []error{nil}}).run)
	if _, err := e.Svc.SaveAgent(ctx, e.Admin, acmeLauncher("RUN true"), true); err != nil {
		t.Fatal(err)
	}
	image := customAgent(t, e, "acme").Image
	e.Prov.Fail["rmi"] = errors.New("registry fora")
	if err := e.Svc.DeleteAgent(ctx, e.Admin, "acme"); err != nil || !removed(e, image) {
		t.Fatalf("a falha ao remover a imagem não impede apagar o agente: %v", err)
	}
	if left, err := e.Store.AgentLeftovers(ctx); err != nil || !slices.Equal(left, []string{image}) {
		t.Fatalf("ela precisa ser tentada de novo: %v %v", left, err)
	}
	delete(e.Prov.Fail, "rmi")
	if err := e.Svc.PruneAgentImages(ctx); err != nil {
		t.Fatal(err)
	}
	if left, _ := e.Store.AgentLeftovers(ctx); len(left) != 0 {
		t.Fatalf("sobrou na lista: %v", left)
	}
}

// Uma sobra presa não faz a rotina reler o uso de tudo a cada minuto.
func TestSobraPresaETentadaDeHoraEmHora(t *testing.T) {
	e := cptest.Setup(t, nil, nil)
	e.WithBuilder(e.Store, (&builds{}).run)
	const image = "remote-agents/agent-acme:presa"
	e.Builder.Push(image, cptest.DigestOf(image))
	if err := e.Store.AddAgentLeftover(context.Background(), image); err != nil {
		t.Fatal(err)
	}
	e.Prov.Fail["rmi"] = provider.ErrInUse
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	e.Svc.WatchIdle(ctx, time.Millisecond)
	tries := slices.DeleteFunc(slices.Clone(e.Prov.Calls), func(c string) bool { return c != "rmi "+image })
	if len(tries) != 1 {
		t.Fatalf("tentativas em cem rodadas: %d", len(tries))
	}
}

func TestInstalacaoSemCacheComDestinosProprios(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	gate := make(chan struct{})
	b := &builds{results: []error{nil}, gate: gate}
	e.WithBuilder(e.Store, b.run)
	synced := make(chan struct{}, 1)
	e.Svc.UseEgressSync(func(context.Context) error {
		// O proxy só é consultado com os destinos da instalação já valendo.
		if hosts, _ := e.Svc.AgentHosts(ctx); !slices.Contains(hosts.Installing, "downloads.acme.com") {
			t.Errorf("a instalação esperou o proxy sem os destinos dela: %v", hosts)
		}
		synced <- struct{}{}
		return nil
	})

	a := acmeLauncher("RUN curl -fsSL https://downloads.acme.com/install.sh | sh")
	a.Hosts, a.InstallHosts = []string{"llm.acme.com"}, []string{"Downloads.Acme.com", "downloads.acme.com"}
	saved, err := e.Svc.SaveAgent(ctx, e.Admin, a, true)
	if err != nil || !slices.Equal(saved.InstallHosts, []string{"downloads.acme.com"}) {
		t.Fatalf("destinos de instalação normalizados: %+v %v", saved, err)
	}
	<-synced
	if hosts, _ := e.Svc.AgentHosts(ctx); slices.Contains(hosts.Running, "llm.acme.com") {
		t.Fatalf("os destinos de uso só valem com o agente homologado: %v", hosts)
	}
	close(gate)
	if ready := customAgent(t, e, "acme"); ready.Build != cp.AgentReady || !b.reqs[0].NoCache {
		t.Fatalf("a instalação roda sem cache: %+v %+v", ready, b.reqs[0])
	}
	if hosts, _ := e.Svc.AgentHosts(ctx); slices.Contains(hosts.Installing, "downloads.acme.com") {
		t.Fatalf("terminada a instalação, os destinos dela saem: %v", hosts)
	}

	a.InstallHosts = []string{"não é um destino"}
	if _, err := e.Svc.SaveAgent(ctx, e.Admin, a, false); !errors.Is(err, cp.ErrInvalidInput) {
		t.Fatalf("destino de instalação inválido: %v", err)
	}
}

func TestAgenteComLoginEPastaDeEstado(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	a := acmeLauncher("")
	a.Login, a.StateEnv = []string{"acme", "login", "--remote"}, "ACME_HOME"
	for name, change := range map[string]func(*cp.Agent){
		"outro executável":  func(a *cp.Agent) { a.Login = []string{"bash", "-c", "acme login"} },
		"igual ao comando":  func(a *cp.Agent) { a.Login = []string{"acme", "launch", "claude"} },
		"variável inválida": func(a *cp.Agent) { a.StateEnv = "acme home" },
		"variável da casa":  func(a *cp.Agent) { a.StateEnv = "AGENTD_TOKEN" },
	} {
		bad := a
		change(&bad)
		if _, err := e.Svc.SaveAgent(ctx, e.Admin, bad, true); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := e.Svc.SaveAgent(ctx, e.Admin, a, true); err != nil {
		t.Fatal(err)
	}

	find := func(id string) cp.Agent {
		t.Helper()
		agents, err := e.Svc.Agents(ctx)
		if err != nil {
			t.Fatal(err)
		}
		i := slices.IndexFunc(agents, func(a cp.Agent) bool { return a.ID == id })
		if i < 0 {
			t.Fatalf("o agente %s não está no catálogo: %+v", id, agents)
		}
		return agents[i]
	}
	login := find("acme-login")
	if login.Name != "Acme: entrar" || login.Command != "acme login --remote" || login.LoginOf != "acme" ||
		login.Prompt != cp.PromptNone || login.Enabled {
		t.Fatalf("a entrada de login nasce com o agente, fora da homologação: %+v", login)
	}
	sb := cptest.RunningSandbox(t, e)
	if _, err := e.Svc.SessionCommand(ctx, sb, "", "acme-login"); !errors.Is(err, cp.ErrInvalidInput) {
		t.Fatalf("login de agente não homologado não abre: %v", err)
	}
	if env := e.Prov.Specs[0].Env; env["ACME_HOME"] != "" {
		t.Fatalf("sem homologação, a sandbox não ganha a pasta de estado: %q", env["ACME_HOME"])
	}

	settings := &cp.AgentSettings{Enabled: []string{"claude", "acme", "acme-login"}, Default: "claude"}
	if err := e.Svc.SetAgents(ctx, e.Admin, settings); !errors.Is(err, cp.ErrInvalidInput) {
		t.Fatalf("a entrada de login não se homologa sozinha: %v", err)
	}
	settings.Enabled = []string{"claude", "acme"}
	if err := e.Svc.SetAgents(ctx, e.Admin, settings); err != nil {
		t.Fatal(err)
	}
	if !find("acme-login").Enabled {
		t.Fatal("homologado o agente, o login dele também vale")
	}
	if cmd, err := e.Svc.SessionCommand(ctx, sb, "", "acme-login"); err != nil || cmd.Command != "acme login --remote" {
		t.Fatalf("a sessão de login roda só o comando de login: %+v %v", cmd, err)
	}
	created, err := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude"})
	if err != nil {
		t.Fatal(err)
	}
	cptest.WaitState(t, e, created.ID, cp.StateRunning)
	if env := e.Prov.Specs[len(e.Prov.Specs)-1].Env; env["ACME_HOME"] != cp.DefaultLoginMount+"/acme" {
		t.Fatalf("a pasta de estado fica no volume de login da pessoa: %q", env["ACME_HOME"])
	}

	for name, try := range map[string]func() error{
		"editar": func() error {
			_, err := e.Svc.SaveAgent(ctx, e.Admin, cp.Agent{ID: "acme-login", Name: "x", Args: []string{"x"}}, false)
			return err
		},
		"apagar": func() error { return e.Svc.DeleteAgent(ctx, e.Admin, "acme-login") },
	} {
		if err := try(); !errors.Is(err, cp.ErrNotFound) {
			t.Errorf("%s a entrada de login: %v", name, err)
		}
	}
	taken := cp.Agent{ID: "acme-login", Name: "Outro", Args: []string{"outro"}, Prompt: cp.PromptNone}
	if _, err := e.Svc.SaveAgent(ctx, e.Admin, taken, true); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("o identificador do login está tomado: %v", err)
	}

	a.Login = nil
	if _, err := e.Svc.SaveAgent(ctx, e.Admin, a, false); err != nil {
		t.Fatal(err)
	}
	if agents, _ := e.Svc.Agents(ctx); slices.ContainsFunc(agents, func(a cp.Agent) bool { return a.ID == "acme-login" }) {
		t.Fatal("sem comando de login, a entrada some")
	}
}

// Reinstalar pode dar o mesmo conteúdo, e o registry apaga por digest.
func TestReinstalarOMesmoConteudoMantemAImagem(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	e.WithBuilder(e.Store, (&builds{results: []error{nil, nil}}).run)
	e.Builder.Content = func(provider.BuildRequest) string { return "o mesmo" }
	for i, install := range []string{"RUN true", "RUN true # de novo"} {
		if _, err := e.Svc.SaveAgent(ctx, e.Admin, acmeLauncher(install), i == 0); err != nil {
			t.Fatal(err)
		}
		image := customAgent(t, e, "acme").Image
		if _, err := e.Builder.ResolveImage(ctx, image); err != nil {
			t.Fatalf("a instalação em vigor perdeu a imagem %s: %v", image, err)
		}
	}
}

func TestImagemDeAgenteEmUsoSaiDepois(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	if err := e.Svc.PruneAgentImages(ctx); err != nil {
		t.Fatalf("sem builder, nada a fazer: %v", err)
	}
	db := storetest.NewFaulty(e.Store)
	e.WithBuilder(db, (&builds{results: []error{nil, nil}}).run)
	if _, err := e.Svc.SaveAgent(ctx, e.Admin, acmeLauncher("RUN true"), true); err != nil {
		t.Fatal(err)
	}
	image := customAgent(t, e, "acme").Image

	// Uma sandbox ainda monta a imagem: ela fica para depois.
	e.Prov.Fail["rmi"] = provider.ErrInUse
	if err := e.Svc.DeleteAgent(ctx, e.Admin, "acme"); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.Store.AgentLeftovers(ctx); len(got) != 1 || got[0] != image {
		t.Fatalf("guardada para remover depois: %v", got)
	}
	if err := e.Svc.PruneAgentImages(ctx); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.Store.AgentLeftovers(ctx); len(got) != 1 {
		t.Fatalf("ainda em uso, continua na lista: %v", got)
	}
	e.Prov.Fail["rmi"] = errors.New("registry fora")
	if err := e.Svc.PruneAgentImages(ctx); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.Store.AgentLeftovers(ctx); len(got) != 1 {
		t.Fatalf("falha passageira, tenta de novo depois: %v", got)
	}

	// A sandbox foi apagada: a imagem sai e deixa a lista.
	delete(e.Prov.Fail, "rmi")
	for _, method := range []string{"AgentLeftovers", "DeleteAgentLeftover"} {
		db.Fail(method)
		if err := e.Svc.PruneAgentImages(ctx); err == nil {
			t.Errorf("%s: o banco fora deveria falhar", method)
		}
		db.Fail()
	}
	if err := e.Svc.PruneAgentImages(ctx); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.Store.AgentLeftovers(ctx); len(got) != 0 {
		t.Fatalf("removida: %v", got)
	}

	// Sem conseguir guardar, a imagem só não é lembrada: apagar o agente segue.
	if _, err := e.Svc.SaveAgent(ctx, e.Admin, acmeLauncher("RUN true"), true); err != nil {
		t.Fatal(err)
	}
	customAgent(t, e, "acme")
	e.Prov.Fail["rmi"] = provider.ErrInUse
	db.Fail("AddAgentLeftover")
	if err := e.Svc.DeleteAgent(ctx, e.Admin, "acme"); err != nil {
		t.Fatal(err)
	}
	db.Fail()
	if got, _ := e.Store.AgentLeftovers(ctx); len(got) != 0 {
		t.Fatalf("não lembrada: %v", got)
	}
}

func TestAgentesDaPlataformaVemDaImagemPropria(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	images, err := cp.ParseAgentImages(" claude = r/agent-claude:v1 ,, opencode=r/agent-opencode:v1")
	if err != nil {
		t.Fatal(err)
	}
	e.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}, AgentImages: images}, e.Store, e.Prov, nil, nil)
	if err := e.Svc.SetAgents(ctx, e.Admin, &cp.AgentSettings{Enabled: []string{"claude"}, Default: "claude"}); err != nil {
		t.Fatal(err)
	}
	cptest.RunningSandbox(t, e)
	spec := e.Prov.Specs[len(e.Prov.Specs)-1]
	if !slices.Equal(spec.Agents, []provider.AgentImage{{ID: "claude", Image: "r/agent-claude:v1"}}) {
		t.Fatalf("só o agente homologado é montado: %+v", spec.Agents)
	}

	for _, bad := range []string{"codex=r/x:v1", "claude=", "claude", "claude=r/x v1"} {
		if _, err := cp.ParseAgentImages(bad); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%q deveria ser recusado: %v", bad, err)
		}
	}
	if got, err := cp.ParseAgentImages(""); err != nil || len(got) != 0 {
		t.Fatalf("sem imagens, os agentes vêm do blueprint: %v %v", got, err)
	}
}

// A data de cadastro desempata agentes de mesmo comando: mudar um não o torna o
// mais novo, e quem chama a API não a escolhe.
func TestDataDeCadastroNaoMudaComOAgente(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	forged := acmeLauncher("")
	forged.CreatedAt = time.Unix(1, 0)
	created, err := e.Svc.SaveAgent(ctx, e.Admin, forged, true)
	if err != nil || created.CreatedAt.IsZero() || created.CreatedAt.Equal(forged.CreatedAt) {
		t.Fatalf("cadastro: %v %v", created.CreatedAt, err)
	}
	forged.Name = "Outro nome"
	if changed, err := e.Svc.SaveAgent(ctx, e.Admin, forged, false); err != nil || !changed.CreatedAt.Equal(created.CreatedAt) {
		t.Fatalf("mudança: %v %v, quero %v", changed.CreatedAt, err, created.CreatedAt)
	}
}

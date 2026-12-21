package controlplane_test

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"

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
	for _, want := range []string{"FROM img:dev AS install\nLABEL remote-agents.install-stage=true\n", "NPM_CONFIG_PREFIX=/opt/agents/acme", install + "\n",
		"test -x /opt/agents/acme/bin/acme", "FROM scratch\nCOPY --from=install /opt/agents/acme /\n"} {
		if !strings.Contains(req.Dockerfile, want) {
			t.Errorf("o Dockerfile não tem %q:\n%s", want, req.Dockerfile)
		}
	}
	if !req.Volume || req.Network != "sbx-net" || req.Proxy != "http://egress:3128" || !removed(e, req.Tag) {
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
	if len(spec.Agents) != 1 || spec.Agents[0] != (provider.AgentImage{ID: "acme", Image: ready.Image}) {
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
}

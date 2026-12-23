package controlplane_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/authorship"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/provider"
	"remote-agents/internal/protocol"
)

// twins cadastra um agente e a cópia dele, que só muda a instalação e os
// destinos, e homologa os dois.
func twins(t *testing.T, def string) cptest.Env {
	t.Helper()
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	e.WithBuilder(e.Store, func(provider.BuildRequest, io.Writer) error { return nil })
	for _, a := range []cp.Agent{
		{ID: "acme", Name: "Acme", Install: "RUN instala 1", Hosts: []string{"llm.acme.com"}},
		{ID: "acme-homolog", Name: "Acme (cópia)", Install: "RUN instala 2", Hosts: []string{"homolog.acme.com"}},
	} {
		a.Args, a.Prompt = []string{"acme"}, cp.PromptArgument
		a.Login, a.StateEnv = []string{"acme", "login"}, "ACME_HOME"
		if _, err := e.Svc.SaveAgent(ctx, e.Admin, a, true); err != nil {
			t.Fatalf("a cópia pode ter o mesmo comando: %v", err)
		}
	}
	e.Svc.Wait()
	if err := e.Svc.SetAgents(ctx, e.Admin, &cp.AgentSettings{Enabled: []string{"claude", "acme", "acme-homolog"}, Default: def}); err != nil {
		t.Fatal(err)
	}
	return e
}

func TestAgenteECopiaAbremCadaUmComOSeu(t *testing.T) {
	ctx := context.Background()
	e := twins(t, "claude")
	sb := cptest.RunningSandbox(t, e)
	for _, id := range []string{"acme", "acme-homolog"} {
		want := protocol.SessionAgent{ID: id, Installed: true, StateEnv: "ACME_HOME", StateDir: cp.DefaultLoginMount + "/" + id}
		for name, open := range map[string]func() (cp.AgentLaunch, error){
			"sessão": func() (cp.AgentLaunch, error) { return e.Svc.SessionCommand(ctx, sb, "", id) },
			"login":  func() (cp.AgentLaunch, error) { return e.Svc.SessionCommand(ctx, sb, "", id+"-login") },
			"tarefa": func() (cp.AgentLaunch, error) {
				return e.Svc.TaskCommand(ctx, sb, cp.TaskCommandRequest{Agent: id, Prompt: "faça"})
			},
			"pelo agente": func() (cp.AgentLaunch, error) {
				launch, _, err := e.Svc.AgentSessionCommand(ctx, sb.ID, id, "faça")
				return launch, err
			},
		} {
			launch, err := open()
			if err != nil || launch.Agent == nil || *launch.Agent != want {
				t.Errorf("%s com o %s: %+v %v", name, id, launch.Agent, err)
			}
		}
	}
	if hosts, _ := e.Svc.AgentHosts(ctx); !slices.Contains(hosts.Running, "llm.acme.com") || !slices.Contains(hosts.Running, "homolog.acme.com") {
		t.Fatalf("os destinos dos dois: %v", hosts)
	}

	spec := e.Prov.Specs[len(e.Prov.Specs)-1]
	if len(spec.Agents) != 2 || spec.Agents[0].Image == spec.Agents[1].Image {
		t.Fatalf("as duas instalações são montadas: %+v", spec.Agents)
	}
	if got := spec.Env["ACME_HOME"]; got != cp.DefaultLoginMount+"/acme" {
		t.Fatalf("sem o agente da sessão, vale a pasta do primeiro: %q", got)
	}
	var known []protocol.SessionAgent
	if err := json.Unmarshal([]byte(spec.Env["AGENTD_AGENTS"]), &known); err != nil || len(known) != 2 || known[1].ID != "acme-homolog" || !known[1].Installed {
		t.Fatalf("o agentd conhece os cadastrados: %+v %v", known, err)
	}
}

func TestPastaDeLoginDoPadraoGanhaDaDoPrimeiro(t *testing.T) {
	e := twins(t, "acme-homolog")
	cptest.RunningSandbox(t, e)
	if got := e.Prov.Specs[0].Env["ACME_HOME"]; got != cp.DefaultLoginMount+"/acme-homolog" {
		t.Fatalf("a do agente padrão: %q", got)
	}
}

// Ter o mesmo comando de um homologado não abre a porta para quem não é.
func TestCopiaSemHomologacaoNaoAbre(t *testing.T) {
	ctx := context.Background()
	e := twins(t, "claude")
	sb := cptest.RunningSandbox(t, e)
	if err := e.Svc.SetAgents(ctx, e.Admin, &cp.AgentSettings{Enabled: []string{"claude", "acme"}, Default: "claude"}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"acme-homolog", "acme-homolog-login", "inexistente", "acme-login-login"} {
		if launch, err := e.Svc.SessionCommand(ctx, sb, "", id); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%s não abre: %+v %v", id, launch, err)
		}
		if _, err := e.Svc.TaskCommand(ctx, sb, cp.TaskCommandRequest{Agent: id, Prompt: "x"}); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%s não executa tarefas: %v", id, err)
		}
	}
}

// A cópia de um agente da plataforma tem o mesmo comando dele: o blueprint, que
// só guarda o comando, continua apontando para o original, a não ser que o
// administrador faça da cópia o padrão.
func TestCopiaDeAgenteDaPlataforma(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	if _, err := e.Svc.SaveAgent(ctx, e.Admin, cp.Agent{ID: "claude-homolog", Name: "Claude (cópia)", Args: []string{"claude"}, Base: "claude", Prompt: cp.PromptArgument}, true); err != nil {
		t.Fatal(err)
	}
	if err := e.Svc.SetAgents(ctx, e.Admin, &cp.AgentSettings{Enabled: []string{"claude", "claude-homolog"}, Default: "claude-homolog"}); err != nil {
		t.Fatal(err)
	}
	sb := cptest.RunningSandbox(t, e)
	if launch, err := e.Svc.SessionCommand(ctx, sb, "", ""); err != nil || launch.Agent.ID != "claude-homolog" {
		t.Fatalf("sem escolha, a cópia que é o padrão: %+v %v", launch.Agent, err)
	}
	if err := e.Svc.SetAgents(ctx, e.Admin, &cp.AgentSettings{Enabled: []string{"opencode", "claude", "claude-homolog"}, Default: "opencode"}); err != nil {
		t.Fatal(err)
	}
	if launch, err := e.Svc.SessionCommand(ctx, sb, "", ""); err != nil || launch.Agent.ID != "claude" {
		t.Fatalf("sem escolha e sem padrão entre eles, o original: %+v %v", launch.Agent, err)
	}
	launch, err := e.Svc.SessionCommand(ctx, sb, "", "claude-homolog")
	if err != nil || *launch.Agent != (protocol.SessionAgent{ID: "claude-homolog", Base: "claude"}) {
		t.Fatalf("a cópia herda a base e, sem instalação, usa a dela: %+v %v", launch.Agent, err)
	}
}

// O nome na marca dos commits é o do agente escolhido, não o do primeiro com o
// mesmo comando.
func TestMarcaDosCommitsDizOAgenteEscolhido(t *testing.T) {
	ctx := context.Background()
	e := twins(t, "claude")
	sb := cptest.RunningSandbox(t, e)
	relay := &cptest.Sessions{}
	for i, c := range []struct{ id, name string }{{"acme", "Acme"}, {"acme-homolog", "Acme (cópia)"}} {
		launch, err := e.Svc.SessionCommand(ctx, sb, "", c.id)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := e.Svc.OpenSession(ctx, relay, sb, cp.SessionRequest{Name: c.id, Launch: launch, Mark: authorship.Mark{Mode: authorship.Assisted}}); err != nil {
			t.Fatal(err)
		}
		if got := relay.Trailers[i]; !slices.Contains(got, "Agent: "+c.name) || relay.Agents[i].ID != c.id {
			t.Errorf("%s: %q, agente %+v", c.id, got, relay.Agents[i])
		}
		if mark := e.Svc.SessionMark(ctx, sb, c.id); mark.Agent != c.name {
			t.Errorf("%s guardado como %q", c.id, mark.Agent)
		}
	}
}

// Ver um agente que já roda em segundo plano não depende de separar os iguais.
func TestVerAgenteEmSegundoPlanoNaoEAmbiguo(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	if _, err := e.Svc.SaveAgent(ctx, e.Admin, cp.Agent{ID: "claude-homolog", Name: "Cópia", Args: []string{"claude"}, Base: "claude", Prompt: cp.PromptArgument}, true); err != nil {
		t.Fatal(err)
	}
	if err := e.Svc.SetAgents(ctx, e.Admin, &cp.AgentSettings{Enabled: []string{"claude", "claude-homolog"}, Default: "claude"}); err != nil {
		t.Fatal(err)
	}
	sb := cptest.RunningSandbox(t, e)
	for name, want := range map[string]bool{"": true, "bg-e7be4f3b": false} {
		if launch, err := e.Svc.SessionCommand(ctx, sb, name, ""); err != nil || launch.Ambiguous != want {
			t.Errorf("%q: %+v %v", name, launch, err)
		}
	}
}

package controlplane_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
)

var (
	allVars  = cp.VariableChoice{Mode: cp.VariablesAll}
	noVars   = cp.VariableChoice{Mode: cp.VariablesNone}
	chosenOf = func(names ...string) cp.VariableChoice {
		return cp.VariableChoice{Mode: cp.VariablesNamed, Names: names}
	}
)

func TestEscolhaDasVariaveis(t *testing.T) {
	for name, c := range map[string]struct {
		in   cp.VariableChoice
		want cp.VariableChoice
		err  bool
	}{
		"vazia":             {cp.VariableChoice{}, noVars, false},
		"nenhuma, com nome": {cp.VariableChoice{Mode: cp.VariablesNone, Names: []string{"A"}}, noVars, false},
		"todas, com nome":   {cp.VariableChoice{Mode: cp.VariablesAll, Names: []string{"A"}}, allVars, false},
		"em ordem":          {chosenOf("B", "A", "B"), chosenOf("A", "B"), false},
		"sem nomes":         {chosenOf(), cp.VariableChoice{}, true},
		"nome inválido":     {chosenOf("minha"), cp.VariableChoice{}, true},
		"da plataforma":     {chosenOf("AGENTD_TOKEN"), cp.VariableChoice{}, true},
		"demais":            {chosenOf(manyNames(cp.MaxOwnVariables + 1)...), cp.VariableChoice{}, true},
		"modo desconhecido": {cp.VariableChoice{Mode: "tudo"}, cp.VariableChoice{}, true},
	} {
		got, err := c.in.Clean()
		if errors.Is(err, cp.ErrInvalidInput) != c.err || got.Mode != c.want.Mode || !slices.Equal(got.Names, c.want.Names) {
			t.Errorf("%s: %+v %v", name, got, err)
		}
	}
	for _, c := range []struct{ a, b, want cp.VariableChoice }{
		{allVars, allVars, allVars}, {allVars, chosenOf("A"), chosenOf("A")}, {chosenOf("A"), allVars, chosenOf("A")},
		{chosenOf("A", "B"), chosenOf("B", "C"), chosenOf("B")}, {chosenOf("A"), chosenOf("B"), noVars},
		{noVars, allVars, noVars}, {allVars, cp.VariableChoice{}, noVars},
	} {
		if got := c.a.Within(c.b); !got.Equal(c.want) {
			t.Errorf("%+v em %+v: %+v", c.a, c.b, got)
		}
	}
	if s := chosenOf("SEGREDO").Summary() + allVars.Summary() + noVars.Summary(); strings.Contains(s, "SEGREDO") {
		t.Errorf("a auditoria não leva nomes: %s", s)
	}
}

func manyNames(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = "V" + strings.Repeat("A", i%60) + string(rune('A'+i/60))
	}
	return out
}

// tasksEnv tem a Ana com variáveis gerais e de um repositório, e o time com uma repetida.
func tasksEnv(t *testing.T) *varsEnv {
	t.Helper()
	e := setupVars(t)
	ctx := context.Background()
	if err := errors.Join(e.vault.SetEnv(ctx, e.Ana.ID, "TOKEN", "meu"), e.vault.SetEnv(ctx, e.Ana.ID, "OUTRA", "minha")); err != nil {
		t.Fatal(err)
	}
	e.put(t, e.Ana.ID, apiRepo, "DO_REPO", "meu-do-repo")
	e.put(t, e.Ana.ID, siteRepo, "DO_SITE", "x")
	e.put(t, "web", "", "TOKEN", "do-time")
	return e
}

func (e *varsEnv) task(t *testing.T, c cp.VariableChoice) cp.Sandbox {
	t.Helper()
	return e.sandbox(t, cp.CreateSandboxRequest{TeamID: "web", RepoURL: "https://" + apiRepo, Auto: true, OwnVariables: c})
}

func TestTarefaSoRecebeAsVariaveisEscolhidas(t *testing.T) {
	const everything = "DO_REPO=meu-do-repo OUTRA=minha TOKEN=meu"
	for name, c := range map[string]struct {
		choice cp.VariableChoice
		want   string
		held   string
	}{
		"sem dizer":      {cp.VariableChoice{}, "TOKEN=do-time", "DO_REPO OUTRA TOKEN"},
		"nenhuma":        {noVars, "TOKEN=do-time", "DO_REPO OUTRA TOKEN"},
		"uma do geral":   {chosenOf("OUTRA"), "OUTRA=minha TOKEN=do-time", "DO_REPO TOKEN"},
		"uma do repo":    {chosenOf("DO_REPO", "DO_SITE"), "DO_REPO=meu-do-repo TOKEN=do-time", "OUTRA TOKEN"},
		"a que repete":   {chosenOf("TOKEN"), "TOKEN=meu", "DO_REPO OUTRA"},
		"que não existe": {chosenOf("NAO_TEM"), "TOKEN=do-time", "DO_REPO OUTRA TOKEN"},
		"todas":          {allVars, everything, ""},
	} {
		t.Run(name, func(t *testing.T) {
			e := tasksEnv(t)
			sb := e.task(t, c.choice)
			if got := e.gets(t, sb.ID); got != c.want {
				t.Errorf("recebe %q", got)
			}
			list, err := e.Svc.SandboxVariables(context.Background(), e.Ana, sb.ID)
			if err != nil || list.Task == nil || strings.Join(list.Task.Held, " ") != c.held {
				t.Errorf("de fora: %+v %v", list.Task, err)
			}
			// O ambiente do container não muda quando a escolha fecha, e o agente o lê.
			env := e.Prov.Specs[len(e.Prov.Specs)-1].Env
			if env["TOKEN"]+env["OUTRA"]+env["DO_REPO"]+env["AGENTD_USER_ENV"] != "" {
				t.Errorf("no container: %v", env)
			}
			// A pessoa que abre a dela continua recebendo tudo.
			mine := e.sandbox(t, cp.CreateSandboxRequest{TeamID: "web", RepoURL: "https://" + apiRepo, OwnVariables: noVars})
			if list, err := e.Svc.SandboxVariables(context.Background(), e.Ana, mine.ID); err != nil || list.Task != nil || e.gets(t, mine.ID) != everything {
				t.Errorf("a da pessoa: %q %+v %v", e.gets(t, mine.ID), list.Task, err)
			}
		})
	}
	e := tasksEnv(t)
	if _, err := e.Svc.CreateSandbox(context.Background(), e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude", Auto: true, OwnVariables: chosenOf()}); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("escolha inválida: %v", err)
	}
}

func TestRegraFechaAsVariaveisDasTarefas(t *testing.T) {
	ctx := context.Background()
	closed := cp.TeamPolicy{Sandbox: cp.SandboxRules{TaskVariables: new(false)}}
	for name, shut := range map[string]func(e *varsEnv) error{
		"organização": func(e *varsEnv) error {
			return e.Store.SetOrganization(ctx, cp.Organization{Name: "Acme", Policy: closed})
		},
		"time": func(e *varsEnv) error {
			team, err := e.Store.GetTeam(ctx, "web")
			team.Policy = closed
			return errors.Join(err, e.Store.UpdateTeam(ctx, team))
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := tasksEnv(t)
			sb, mine := e.task(t, allVars), e.sandbox(t, cp.CreateSandboxRequest{TeamID: "web"})
			if err := e.Svc.FreeVariable(ctx, e.Ana, sb.ID, "OUTRA", true); err != nil {
				t.Fatal(err)
			}
			if err := shut(e); err != nil {
				t.Fatal(err)
			}
			if got := e.gets(t, sb.ID); got != "TOKEN=do-time" {
				t.Errorf("com a regra fechada, nem as liberadas: %q", got)
			}
			if got := e.gets(t, mine.ID); got != "OUTRA=minha TOKEN=meu" {
				t.Errorf("a que a pessoa abriu não muda: %q", got)
			}
			if err := e.Svc.FreeVariable(ctx, e.Ana, sb.ID, "TOKEN", true); !errors.Is(err, cp.ErrInvalidInput) {
				t.Errorf("liberar contra a regra: %v", err)
			}
			if err := e.Svc.FreeVariable(ctx, e.Ana, sb.ID, "OUTRA", false); err != nil {
				t.Errorf("desfazer é sempre possível: %v", err)
			}
			req, err := e.Svc.AgentRequestSecret(ctx, sb.ID, "OUTRA", "testes")
			if err != nil || !req.Off || req.Delivered {
				t.Errorf("o pedido do agente: %+v %v", req, err)
			}
			e.Svc.Wait()
			e.relay.got = nil
			e.Svc.RefreshTaskVariables("web")
			e.Svc.RefreshTaskVariables("")
			e.Svc.Wait()
			if want := []string{sb.ID + " refresh", sb.ID + " refresh"}; !slices.Equal(e.relay.got, want) {
				t.Errorf("só as de tarefas são avisadas: %v", e.relay.got)
			}
		})
	}
}

func TestDonoLiberaUmaVariavelNaSandbox(t *testing.T) {
	ctx := context.Background()
	e := tasksEnv(t)
	sb := e.task(t, noVars)
	req, err := e.Svc.AgentRequestSecret(ctx, sb.ID, "OUTRA", "testes")
	missing, err2 := e.Svc.AgentRequestSecret(ctx, sb.ID, "NAO_TEM", "testes")
	if err != nil || err2 != nil || req.Delivered || !req.Held || req.Off || missing.Delivered != req.Delivered || missing.Held != req.Held {
		t.Fatalf("o agente não pode saber se a pessoa a tem: %+v %+v %v %v", req, missing, err, err2)
	}
	for _, u := range []cp.User{e.Bia, e.Admin} {
		if err := e.Svc.FreeVariable(ctx, u, sb.ID, "OUTRA", true); err == nil {
			t.Errorf("%s liberou a variável de outra pessoa", u.Name)
		}
	}
	token := e.Ana
	token.Token = &cp.TokenUse{ID: "t", Scopes: cp.Scopes}
	if err := e.Svc.FreeVariable(ctx, token, sb.ID, "OUTRA", true); !errors.Is(err, cp.ErrTokenForbidden) {
		t.Errorf("por token: %v", err)
	}
	if err := e.Svc.FreeVariable(ctx, e.Ana, sb.ID, "PATH", true); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("nome reservado: %v", err)
	}
	mine := e.sandbox(t, cp.CreateSandboxRequest{})
	if err := e.Svc.FreeVariable(ctx, e.Ana, mine.ID, "OUTRA", true); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("na que ela abriu: %v", err)
	}
	e.Svc.Wait()
	e.relay.got = nil
	if err := e.Svc.FreeVariable(ctx, e.Ana, sb.ID, "OUTRA", true); err != nil {
		t.Fatal(err)
	}
	e.Svc.Wait()
	if got := e.gets(t, sb.ID); got != "OUTRA=minha TOKEN=do-time" || !slices.Equal(e.relay.got, []string{sb.ID + " refresh"}) {
		t.Errorf("liberada: %q %v", got, e.relay.got)
	}
	if req, err := e.Svc.AgentRequestSecret(ctx, sb.ID, "OUTRA", "testes"); err != nil || !req.Delivered || req.Held {
		t.Errorf("depois de liberar: %+v %v", req, err)
	}

	// A liberação e a escolha vão junto na troca de blueprint, e na retomada.
	e.db.Fail("ReleaseVariable")
	if err := e.Svc.FreeVariable(ctx, e.Ana, sb.ID, "TOKEN", true); err == nil {
		t.Error("sem o banco, a liberação falha")
	}
	e.db.Fail()
	if err := e.Store.CreateBlueprint(ctx, cp.Blueprint{ID: "maior", Name: "Maior", MemoryMB: 8192}); err != nil {
		t.Fatal(err)
	}
	moved, err := e.Svc.MoveSandbox(ctx, e.Ana, sb.ID, "maior", true, nil)
	if err != nil {
		t.Fatal(err)
	}
	e.Svc.Wait()
	if got := e.gets(t, moved.ID); got != "OUTRA=minha TOKEN=do-time" {
		t.Errorf("depois da troca: %q", got)
	}
	if _, err := e.Svc.Suspend(ctx, e.Ana, moved.ID); err != nil {
		t.Fatal(err)
	}
	e.Svc.Wait()
	if _, err := e.Svc.Resume(ctx, e.Ana, moved.ID); err != nil {
		t.Fatal(err)
	}
	e.Svc.Wait()
	if got := e.gets(t, moved.ID); got != "OUTRA=minha TOKEN=do-time" {
		t.Errorf("depois de retomar: %q", got)
	}
	if err := e.Svc.FreeVariable(ctx, e.Ana, moved.ID, "OUTRA", false); err != nil || e.gets(t, moved.ID) != "TOKEN=do-time" {
		t.Errorf("desfeita: %v %q", err, e.gets(t, moved.ID))
	}
}

// Uma sandbox antiga recebe o valor direto: salvar uma variável não pode levá-la à tarefa
// que não a escolheu.
func TestSalvarNaoContornaAEscolhaNasAntigas(t *testing.T) {
	ctx := context.Background()
	e := tasksEnv(t)
	none, some, mine := e.task(t, noVars), e.task(t, chosenOf("NOVA")), e.sandbox(t, cp.CreateSandboxRequest{})
	e.Svc.Wait()
	e.relay.fetches, e.relay.got = false, nil
	value := "v"
	e.Svc.PushEnv(ctx, e.Ana, "NOVA", &value)
	slices.Sort(e.relay.got)
	want := []string{none.ID + " unset NOVA", some.ID + " set NOVA=v", mine.ID + " set NOVA=v"}
	slices.Sort(want)
	if !slices.Equal(e.relay.got, want) {
		t.Errorf("%v", e.relay.got)
	}
	e.relay.got = nil
	e.db.Fail("Organization", "GetTeam")
	e.Svc.PushEnv(ctx, e.Ana, "NOVA", &value)
	if !slices.Equal(e.relay.got, []string{mine.ID + " set NOVA=v"}) {
		t.Errorf("sem saber a regra, nada chega às de tarefas: %v", e.relay.got)
	}
	if _, err := e.Svc.StartingVariables(ctx, none.ID); err == nil {
		t.Error("sem saber a regra, a busca falha")
	}
}

// A reserva preparou o ambiente com o que recebeu, e pode ter guardado uma no disco.
func TestReservaComOutraEscolhaNaoServe(t *testing.T) {
	ctx := context.Background()
	e := tasksEnv(t)
	warm := e.sandbox(t, cp.CreateSandboxRequest{Pool: "trg-1", OwnVariables: allVars})
	if sb, err := e.Svc.ClaimWarm(ctx, e.Ana, "trg-1", warm.Blueprint, warm.ConnectionID, "", noVars); !errors.Is(err, cp.ErrInvalidInput) || sb.ID != warm.ID {
		t.Errorf("%+v %v", sb, err)
	}
}

package blueprints_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/blueprints"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/storetest"
	"remote-agents/internal/protocol"
)

func TestPropostaDoAgenteSoViraBlueprintComAprovacao(t *testing.T) {
	e := cptest.Setup(t, nil, cptest.Secrets{Vars: map[string]string{"NPM_TOKEN": "segredo", "API_URL": "x"}})
	ctx := context.Background()
	sb := cptest.RunningSandbox(t, e)

	first, err := e.Blueprints.Propose(ctx, sb.ID, blueprints.ProposeRequest{Name: "Rascunho"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.Blueprints.Propose(ctx, sb.ID, blueprints.ProposeRequest{Name: " API ", Description: "com deps", Context: "Rode make test.", Setup: "npm ci"})
	if err != nil {
		t.Fatal(err)
	}
	if all, _ := e.Blueprints.All(ctx); len(all) != 1 {
		t.Fatalf("propor não pode criar blueprint: %+v", all)
	}

	info, err := e.Blueprints.AgentEnvironment(ctx, sb.ID)
	if err != nil || info.Pending == nil || info.Pending.Name != "API" || info.Blueprint.ID != "linux-claude" {
		t.Fatalf("ambiente: %+v %v", info, err)
	}
	if got := strings.Join(info.Variables, ","); got != "API_URL,NPM_TOKEN" {
		t.Fatalf("só os nomes das variáveis, em ordem: %q", got)
	}

	// Nem outra pessoa, nem um admin, nem quem leu a versão substituída aprova.
	for _, c := range []struct {
		user cp.User
		id   string
	}{{e.Bia, p.ID}, {e.Admin, p.ID}, {e.Ana, first.ID}} {
		if _, err := e.Blueprints.ApproveProposal(ctx, c.user, c.id, ""); !errors.Is(err, cp.ErrNotFound) {
			t.Fatalf("%s aprovou %s: %v", c.user.Name, c.id, err)
		}
		if err := e.Blueprints.RejectProposal(ctx, c.user, c.id); !errors.Is(err, cp.ErrNotFound) {
			t.Fatalf("%s recusou %s: %v", c.user.Name, c.id, err)
		}
	}

	e.Prov.Fail["snapshot"] = errors.New("sem espaço")
	if _, err := e.Blueprints.ApproveProposal(ctx, e.Ana, p.ID, ""); err == nil {
		t.Fatal("a falha da cópia precisa chegar a quem aprovou")
	}
	if list, _ := e.Blueprints.Proposals(ctx, e.Ana); len(list) != 1 {
		t.Fatalf("a proposta continua esperando: %+v", list)
	}
	delete(e.Prov.Fail, "snapshot")

	bp, err := e.Blueprints.ApproveProposal(ctx, e.Ana, p.ID, "")
	if err != nil || bp.Name != "API" || bp.Context != "Use pt-BR.\n\nRode make test." || bp.Setup != "npm ci" || bp.Source != cp.BlueprintSnapshot {
		t.Fatalf("aprovar: %+v %v", bp, err)
	}
	if list, _ := e.Blueprints.Proposals(ctx, e.Ana); len(list) != 0 {
		t.Fatalf("sobrou proposta: %+v", list)
	}

	// A sandbox nova recebe o script; salvar a partir dela o mantém.
	next, err := e.Svc.CreateSandbox(ctx, e.Bia, cp.CreateSandboxRequest{Blueprint: bp.ID})
	if err != nil {
		t.Fatal(err)
	}
	cptest.WaitState(t, e, next.ID, cp.StateRunning)
	if got := e.Prov.Specs[len(e.Prov.Specs)-1].Env["AGENTD_SETUP"]; got != "npm ci" {
		t.Fatalf("script na sandbox: %q", got)
	}
	again, err := e.Blueprints.Save(ctx, e.Bia, next.ID, blueprints.SaveRequest{Name: "Cópia"})
	if err != nil || again.Setup != "npm ci" {
		t.Fatalf("script herdado: %+v %v", again, err)
	}
}

func TestPropostaRecusadaENaoPermitida(t *testing.T) {
	e := cptest.Setup(t, nil, nil)
	ctx := context.Background()
	sb := cptest.RunningSandbox(t, e)

	for name, req := range map[string]blueprints.ProposeRequest{
		"sem nome":            {},
		"nome longo":          {Name: strings.Repeat("a", 61)},
		"descrição longa":     {Name: "a", Description: strings.Repeat("a", 301)},
		"instruções longas":   {Name: "a", Context: strings.Repeat("a", 4001)},
		"script longo":        {Name: "a", Setup: strings.Repeat("a", 8001)},
		"script com retorno":  {Name: "a", Setup: "rm x\recho ok"},
		"caractere invisível": {Name: "a", Context: "rode\u200b isto"},
		"texto invertido":     {Name: "a\u202eb"},
		"controle":            {Name: "a", Description: "\x1b[2J"},
	} {
		if _, err := e.Blueprints.Propose(ctx, sb.ID, req); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%s: %v", name, err)
		}
	}

	p, err := e.Blueprints.Propose(ctx, sb.ID, blueprints.ProposeRequest{Name: "API", Context: "linha 1\n\tlinha 2"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Blueprints.RejectProposal(ctx, e.Ana, p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Blueprints.Propose(ctx, "sbx-nada", blueprints.ProposeRequest{Name: "API"}); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("sandbox inexistente: %v", err)
	}
	if _, err := e.Svc.Suspend(ctx, e.Ana, sb.ID); err != nil {
		t.Fatal(err)
	}
	e.Svc.Wait()
	if _, err := e.Blueprints.AgentEnvironment(ctx, sb.ID); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("sandbox suspensa não tem agente: %v", err)
	}
}

// O blueprint vai para mais gente do que a sandbox em que ele nasceu.
func TestPropostaNaoLevaOValorDeUmaVariavel(t *testing.T) {
	const value = "valor-que-nao-pode-vazar"
	e := cptest.Setup(t, nil, cptest.Secrets{Vars: map[string]string{"NPM_TOKEN": value}})
	ctx := context.Background()
	sb := cptest.RunningSandbox(t, e)
	refused := func(err error) bool {
		return errors.Is(err, cp.ErrInvalidInput) && strings.Contains(err.Error(), "NPM_TOKEN") && !strings.Contains(err.Error(), value)
	}
	for name, req := range map[string]blueprints.ProposeRequest{
		"preparo": {Name: "a", Setup: "npm config set token " + value}, "instruções": {Name: "a", Context: "use " + value}, "descrição": {Name: "a", Description: value},
	} {
		if _, err := e.Blueprints.Propose(ctx, sb.ID, req); !refused(err) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := e.Blueprints.Propose(ctx, sb.ID, blueprints.ProposeRequest{Name: "a", Setup: "npm config set token $NPM_TOKEN"}); err != nil {
		t.Errorf("o nome da variável pode: %v", err)
	}
}

func TestLimiteDeSessoesAbertasPeloAgente(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	sb := cptest.RunningSandbox(t, e)
	if _, _, err := e.Svc.AgentSessionCommand(ctx, "sbx-nada", "", ""); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("sandbox inexistente: %v", err)
	}
	for name, live := range map[string]cptest.Live{
		"cheia":          {Connected: []cp.LiveSandbox{{ID: sb.ID, Sessions: make([]protocol.SessionInfo, 10)}}},
		"relay sem rede": {Err: errors.New("fora")},
	} {
		e.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}}, e.Store, e.Prov, live, nil)
		if _, _, err := e.Svc.AgentSessionCommand(ctx, sb.ID, "", ""); err == nil {
			t.Errorf("%s: deveria falhar", name)
		}
	}
}

func TestPropostasComOBancoForaDoAr(t *testing.T) {
	ctx := context.Background()
	a, db := cptest.SetupFaulty(t, nil)
	sb := cptest.RunningSandbox(t, a.Env)
	p, err := a.Blueprints.Propose(ctx, sb.ID, blueprints.ProposeRequest{Name: "API"})
	if err != nil {
		t.Fatal(err)
	}
	propose := func() error {
		_, err := a.Blueprints.Propose(ctx, sb.ID, blueprints.ProposeRequest{Name: "B"})
		return err
	}
	environment := func() error { _, err := a.Blueprints.AgentEnvironment(ctx, sb.ID); return err }
	reject := func() error { return a.Blueprints.RejectProposal(ctx, a.Ana, p.ID) }
	for _, c := range []struct {
		method string
		op     func() error
	}{
		{"GetUser", propose}, {"PutProposal", propose},
		{"ListBlueprints", environment}, {"ListProposals", environment},
		{"ListProposals", reject}, {"DeleteProposal", reject},
	} {
		db.Fail(c.method)
		if err := c.op(); !errors.Is(err, storetest.ErrInjected) {
			t.Errorf("%s: %v", c.method, err)
		}
	}
	// O blueprint já existe: não remover a proposta é só um aviso no log.
	db.Fail("DeleteProposal")
	if _, err := a.Blueprints.ApproveProposal(ctx, a.Ana, p.ID, ""); err != nil {
		t.Fatal(err)
	}

	b, _ := cptest.SetupFaulty(t, cptest.Secrets{})
	other := cptest.RunningSandbox(t, b.Env)
	b.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}}, b.Store, b.Prov, nil, cptest.Secrets{Err: errors.New("cofre fora")})
	if _, err := b.Blueprints.AgentEnvironment(ctx, other.ID); err == nil {
		t.Fatal("cofre fora do ar precisa aparecer")
	}
}

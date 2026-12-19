package controlplane_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/storetest"
	"remote-agents/internal/protocol"
)

func TestPropostaDoAgenteSoViraBlueprintComAprovacao(t *testing.T) {
	e := setup(t, nil, fakeSecrets{env: map[string]string{"NPM_TOKEN": "segredo", "API_URL": "x"}})
	ctx := context.Background()
	sb := sandboxRodando(t, e)

	first, err := e.svc.ProposeBlueprint(ctx, sb.ID, cp.ProposeBlueprintRequest{Name: "Rascunho"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.svc.ProposeBlueprint(ctx, sb.ID, cp.ProposeBlueprintRequest{Name: " API ", Description: "com deps", Context: "Rode make test.", Setup: "npm ci"})
	if err != nil {
		t.Fatal(err)
	}
	if all, _ := e.svc.Blueprints(ctx); len(all) != 1 {
		t.Fatalf("propor não pode criar blueprint: %+v", all)
	}

	info, err := e.svc.AgentEnvironment(ctx, sb.ID)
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
	}{{e.bia, p.ID}, {e.admin, p.ID}, {e.ana, first.ID}} {
		if _, err := e.svc.ApproveProposal(ctx, c.user, c.id); !errors.Is(err, cp.ErrNotFound) {
			t.Fatalf("%s aprovou %s: %v", c.user.Name, c.id, err)
		}
		if err := e.svc.RejectProposal(ctx, c.user, c.id); !errors.Is(err, cp.ErrNotFound) {
			t.Fatalf("%s recusou %s: %v", c.user.Name, c.id, err)
		}
	}

	e.prov.fail["snapshot"] = errors.New("sem espaço")
	if _, err := e.svc.ApproveProposal(ctx, e.ana, p.ID); err == nil {
		t.Fatal("a falha da cópia precisa chegar a quem aprovou")
	}
	if list, _ := e.svc.Proposals(ctx, e.ana); len(list) != 1 {
		t.Fatalf("a proposta continua esperando: %+v", list)
	}
	delete(e.prov.fail, "snapshot")

	bp, err := e.svc.ApproveProposal(ctx, e.ana, p.ID)
	if err != nil || bp.Name != "API" || bp.Context != "Use pt-BR.\n\nRode make test." || bp.Setup != "npm ci" || bp.Source != cp.BlueprintSnapshot {
		t.Fatalf("aprovar: %+v %v", bp, err)
	}
	if list, _ := e.svc.Proposals(ctx, e.ana); len(list) != 0 {
		t.Fatalf("sobrou proposta: %+v", list)
	}

	// A sandbox nova recebe o script; salvar a partir dela o mantém.
	next, err := e.svc.CreateSandbox(ctx, e.bia, cp.CreateSandboxRequest{Blueprint: bp.ID})
	if err != nil {
		t.Fatal(err)
	}
	waitState(t, e, next.ID, cp.StateRunning)
	if got := e.prov.specs[len(e.prov.specs)-1].Env["AGENTD_SETUP"]; got != "npm ci" {
		t.Fatalf("script na sandbox: %q", got)
	}
	again, err := e.svc.SaveBlueprint(ctx, e.bia, next.ID, cp.SaveBlueprintRequest{Name: "Cópia"})
	if err != nil || again.Setup != "npm ci" {
		t.Fatalf("script herdado: %+v %v", again, err)
	}
}

func TestPropostaRecusadaENaoPermitida(t *testing.T) {
	e := setup(t, nil, nil)
	ctx := context.Background()
	sb := sandboxRodando(t, e)

	for name, req := range map[string]cp.ProposeBlueprintRequest{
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
		if _, err := e.svc.ProposeBlueprint(ctx, sb.ID, req); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%s: %v", name, err)
		}
	}

	p, err := e.svc.ProposeBlueprint(ctx, sb.ID, cp.ProposeBlueprintRequest{Name: "API", Context: "linha 1\n\tlinha 2"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.RejectProposal(ctx, e.ana, p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.ProposeBlueprint(ctx, "sbx-nada", cp.ProposeBlueprintRequest{Name: "API"}); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("sandbox inexistente: %v", err)
	}
	if _, err := e.svc.Suspend(ctx, e.ana, sb.ID); err != nil {
		t.Fatal(err)
	}
	e.svc.Wait()
	if _, err := e.svc.AgentEnvironment(ctx, sb.ID); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("sandbox suspensa não tem agente: %v", err)
	}
}

func TestLimiteDeSessoesAbertasPeloAgente(t *testing.T) {
	ctx := context.Background()
	e := setup(t, nil, nil)
	sb := sandboxRodando(t, e)
	if _, _, err := e.svc.AgentSessionCommand(ctx, "sbx-nada", ""); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("sandbox inexistente: %v", err)
	}
	for name, live := range map[string]fakeLive{
		"cheia":          {list: []cp.LiveSandbox{{ID: sb.ID, Sessions: make([]protocol.SessionInfo, 10)}}},
		"relay sem rede": {err: errors.New("fora")},
	} {
		svc := cp.NewService(cp.Config{AgentKey: key}, e.store, e.prov, live, nil, builtin, quietLog())
		if _, _, err := svc.AgentSessionCommand(ctx, sb.ID, ""); err == nil {
			t.Errorf("%s: deveria falhar", name)
		}
	}
}

func TestPropostasComOBancoForaDoAr(t *testing.T) {
	ctx := context.Background()
	a, db := setupFaulty(t, nil)
	sb := runningSandbox(t, a)
	p, err := a.svc.ProposeBlueprint(ctx, sb.ID, cp.ProposeBlueprintRequest{Name: "API"})
	if err != nil {
		t.Fatal(err)
	}
	propose := func() error {
		_, err := a.svc.ProposeBlueprint(ctx, sb.ID, cp.ProposeBlueprintRequest{Name: "B"})
		return err
	}
	environment := func() error { _, err := a.svc.AgentEnvironment(ctx, sb.ID); return err }
	reject := func() error { return a.svc.RejectProposal(ctx, a.ana, p.ID) }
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
	if _, err := a.svc.ApproveProposal(ctx, a.ana, p.ID); err != nil {
		t.Fatal(err)
	}

	b, _ := setupFaulty(t, fakeSecrets{})
	other := runningSandbox(t, b)
	b.svc = cp.NewService(cp.Config{AgentKey: key}, b.store, b.prov, nil, fakeSecrets{err: errors.New("cofre fora")}, builtin, quietLog())
	if _, err := b.svc.AgentEnvironment(ctx, other.ID); err == nil {
		t.Fatal("cofre fora do ar precisa aparecer")
	}
}

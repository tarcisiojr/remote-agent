package controlplane_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
)

func examplePlaybook() cp.Playbook {
	return cp.Playbook{
		Name: "Corrigir defeito", Description: "Do relato ao teste.", Text: "Corrija {{defeito}} em {{ area }}.\nSeveridade: {{severidade}}",
		Fields: []cp.PlaybookField{
			{Key: "defeito", Label: "O defeito", Type: cp.FieldText, Required: true},
			{Key: "area", Label: "Área", Type: cp.FieldText, Initial: "loja"},
			{Key: "severidade", Label: "Severidade", Type: cp.FieldChoice, Options: []string{"alta", "baixa"}, Initial: "baixa"},
		},
	}
}

func TestPlaybookGuardadoVoltaIgual(t *testing.T) {
	p := examplePlaybook()
	p.Name, p.RepoURL, p.Blueprint, p.Agent = "  Corrigir defeito ", "https://git.example.com/acme/loja", "linux-claude", "claude"
	clean, err := p.Clean()
	if err != nil || clean.Name != "Corrigir defeito" {
		t.Fatalf("%+v %v", clean, err)
	}
	got, err := cp.PlaybookOf(cp.ProfileItem{Kind: cp.ProfilePlaybook, Files: clean.Files()})
	if err != nil || !reflect.DeepEqual(got, clean) {
		t.Errorf("%+v %v", got, err)
	}
	if _, err := cp.PlaybookOf(cp.ProfileItem{Kind: cp.ProfileSkill, Files: clean.Files()}); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("uma skill não é um playbook: %v", err)
	}
	if _, err := cp.PlaybookOf(cp.ProfileItem{Kind: cp.ProfilePlaybook}); err == nil {
		t.Error("conteúdo estragado deveria falhar")
	}
}

func TestPlaybookInvalido(t *testing.T) {
	for name, c := range map[string]struct {
		change func(*cp.Playbook)
		says   string
	}{
		"sem nome":              {func(p *cp.Playbook) { p.Name = " " }, "dê um nome"},
		"nome em duas linhas":   {func(p *cp.Playbook) { p.Name = "a\nb" }, "o nome"},
		"descrição longa":       {func(p *cp.Playbook) { p.Description = strings.Repeat("x", 301) }, "a descrição"},
		"repositório":           {func(p *cp.Playbook) { p.RepoURL = "file:///etc" }, ""},
		"agente":                {func(p *cp.Playbook) { p.Agent = "a b" }, "blueprint ou agente"},
		"sem texto":             {func(p *cp.Playbook) { p.Text = "" }, "escreva o pedido"},
		"texto enorme":          {func(p *cp.Playbook) { p.Text = strings.Repeat("x", cp.MaxFirstPrompt+1) }, "caracteres"},
		"comando do agente":     {func(p *cp.Playbook) { p.Text = "/clear {{defeito}}" }, "não pode começar"},
		"campo que falta":       {func(p *cp.Playbook) { p.Text += "{{outro}}" }, "{{outro}}"},
		"campo que sobra":       {func(p *cp.Playbook) { p.Text = "{{defeito}} {{area}}" }, "não aparece no texto"},
		"campo repetido":        {func(p *cp.Playbook) { p.Fields = append(p.Fields, p.Fields[0]) }, "há dois campos"},
		"campos demais":         {func(p *cp.Playbook) { p.Fields = make([]cp.PlaybookField, 21) }, "até 20 campos"},
		"chave":                 {func(p *cp.Playbook) { p.Fields[0].Key = "Título" }, "letras minúsculas"},
		"rótulo que fecha aspa": {func(p *cp.Playbook) { p.Fields[0].Label = `x"><y` }, "aspas"},
		"rótulo longo":          {func(p *cp.Playbook) { p.Fields[0].Label = strings.Repeat("x", 81) }, "o rótulo"},
		"tipo":                  {func(p *cp.Playbook) { p.Fields[0].Type = "date" }, "de texto"},
		"uma opção só":          {func(p *cp.Playbook) { p.Fields[2].Options = []string{"alta"} }, "2 a 30"},
		"opção repetida":        {func(p *cp.Playbook) { p.Fields[2].Options = []string{"alta", "alta"} }, "repetidas"},
		"opção longa":           {func(p *cp.Playbook) { p.Fields[2].Options = []string{"alta", strings.Repeat("x", 201)} }, "cada opção"},
		"inicial fora da lista": {func(p *cp.Playbook) { p.Fields[2].Initial = "média" }, "não é uma opção"},
	} {
		p := examplePlaybook()
		c.change(&p)
		if _, err := p.Clean(); !errors.Is(err, cp.ErrInvalidInput) || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestPlaybookPreenchido(t *testing.T) {
	p, err := examplePlaybook().Clean()
	if err != nil {
		t.Fatal(err)
	}
	// O valor não é lido como modelo: {{area}} dentro dele fica como está.
	got, err := p.Render(map[string]string{"defeito": "o {{area}} e $1", "severidade": "alta"}, nil)
	if err != nil || got != "Corrija o {{area}} e $1 em loja.\nSeveridade: alta" {
		t.Errorf("%q %v", got, err)
	}
	if got, err := p.Render(map[string]string{"defeito": "x", "area": ""}, nil); err != nil || !strings.Contains(got, "x em .") {
		t.Errorf("campo opcional apagado: %q %v", got, err)
	}
	for says, values := range map[string]map[string]string{
		"preencha o campo":       {},
		"não é uma opção":        {"defeito": "x", "severidade": "média"},
		"não tem o campo":        {"defeito": "x", "nada": "y"},
		"caracteres invisíveis":  {"defeito": "x\u200by"},
		"até 4000 caracteres":    {"defeito": strings.Repeat("x", 4001)},
		"preencha o campo \"O d": {"defeito": "  "},
	} {
		if _, err := p.Render(values, nil); !errors.Is(err, cp.ErrInvalidInput) || !strings.Contains(err.Error(), says) {
			t.Errorf("%s: %v", says, err)
		}
	}
}

func TestInstrucoesDoPlaybookDeUmGatilho(t *testing.T) {
	p, _ := examplePlaybook().Clean()
	got, err := cp.TriggerPlaybook{Content: p, Event: map[string]string{"defeito": cp.FromTitle}}.Instructions()
	if err != nil || !strings.Contains(got, `[campo "O defeito": o título do evento, em dados_de_terceiros`) || !strings.Contains(got, "em loja") {
		t.Errorf("%q %v", got, err)
	}
	for says, tp := range map[string]cp.TriggerPlaybook{
		"não tem o campo":  {Event: map[string]string{"nada": cp.FromTitle}},
		"recebe do evento": {Event: map[string]string{"defeito": "autor"}},
		"é de escolha":     {Event: map[string]string{"severidade": cp.FromBody}},
		"e não os dois":    {Event: map[string]string{"defeito": cp.FromURL}, Values: map[string]string{"defeito": "x"}},
		"preencha":         {},
	} {
		tp.Content = p
		if _, err := tp.Instructions(); !errors.Is(err, cp.ErrInvalidInput) || !strings.Contains(err.Error(), says) {
			t.Errorf("%s: %v", says, err)
		}
	}
}

func TestPedidoGuardadoComASandbox(t *testing.T) {
	ctx := context.Background()
	a, db := cptest.SetupFaulty(t, nil)
	create := func(u cp.User, prompt string) (cp.Sandbox, error) {
		sb, err := a.Svc.CreateSandbox(ctx, u, cp.CreateSandboxRequest{Blueprint: "linux-claude", Prompt: prompt})
		a.Svc.Wait()
		return sb, err
	}
	token := a.Ana
	token.Token = &cp.TokenUse{}
	if _, err := create(token, "faça"); !errors.Is(err, cp.ErrTokenForbidden) {
		t.Errorf("um token não manda o agente trabalhar: %v", err)
	}
	if _, err := create(a.Ana, "--perigo"); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("opção da linha de comando: %v", err)
	}
	sb, err := create(a.Ana, " corrija o login\r\n")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := a.Svc.FirstPrompt(ctx, a.Ana, sb.ID); err != nil || got.Text != "corrija o login" {
		t.Errorf("%q %v", got, err)
	}
	if _, err := a.Svc.FirstPrompt(ctx, a.Bia, sb.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("de outra pessoa: %v", err)
	}
	db.Fail("SetFirstPrompt")
	text, giveBack, err := a.Svc.TakeFirstPrompt(ctx, sb.ID)
	if err != nil || text != "corrija o login" {
		t.Fatalf("%q %v", text, err)
	}
	giveBack() // só registra
	if other, err := create(a.Ana, "outro"); err != nil {
		t.Errorf("a sandbox existe mesmo sem o pedido: %v", err)
	} else if _, err := a.Svc.FirstPrompt(ctx, a.Ana, other.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("pedido que não foi guardado: %v", err)
	}
	db.Fail()
	if _, _, err := a.Svc.TakeFirstPrompt(ctx, sb.ID); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("o pedido serve a uma sessão só: %v", err)
	}
	gone, cancel := context.WithCancel(ctx)
	cancel()
	giveBack()
	if _, giveBack, err = a.Svc.TakeFirstPrompt(gone, sb.ID); err != nil {
		t.Fatal(err)
	}
	giveBack() // mesmo que a pessoa já tenha ido embora
	if got, err := a.Svc.FirstPrompt(ctx, a.Ana, sb.ID); err != nil || got.Text != "corrija o login" {
		t.Errorf("devolvido: %+v %v", got, err)
	}
}

func TestSessaoQueComecaComOPedido(t *testing.T) {
	ctx := context.Background()
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	sb := cptest.RunningSandbox(t, a.Env)
	launch, err := a.Svc.AgentCommand(ctx, sb)
	if err != nil {
		t.Fatal(err)
	}
	got, err := a.Svc.WithPrompt(a.Ana, launch, "corrija o 'login'")
	if err != nil || !strings.HasPrefix(got.Command, launch.Command) || !strings.Contains(got.Command, "corrija o ") {
		t.Errorf("%q %v", got.Command, err)
	}
	if same, err := a.Svc.WithPrompt(a.Ana, launch, " "); err != nil || same.Command != launch.Command {
		t.Errorf("sem pedido: %q %v", same.Command, err)
	}
	if _, err := a.Svc.WithPrompt(a.Ana, launch, "!rm"); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("comando: %v", err)
	}
	if _, err := a.Svc.SaveAgent(ctx, a.Admin, cp.Agent{ID: "mudo", Name: "Mudo", Args: []string{"mudo"}, Prompt: cp.PromptNone}, true); err != nil {
		t.Fatal(err)
	}
	if err := a.Svc.SetAgents(ctx, a.Admin, &cp.AgentSettings{Enabled: []string{"claude", "mudo"}, Default: "claude"}); err != nil {
		t.Fatal(err)
	}
	mute, _, err := a.Svc.AgentSessionCommand(ctx, sb.ID, "mudo", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Svc.WithPrompt(a.Ana, mute, "faça"); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("agente que não recebe mensagem: %v", err)
	}
}

package memory_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/automation"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/memory"
)

func note(title string) memory.SaveRequest {
	return memory.SaveRequest{Title: title, Summary: "Quando rodar os testes", Content: "make test"}
}

// sandboxOf cria uma sandbox em execução da pessoa, num repositório.
func sandboxOf(t *testing.T, a cptest.Env, user cp.User, repo string) string {
	t.Helper()
	sb, err := a.Svc.CreateSandbox(context.Background(), user, cp.CreateSandboxRequest{Blueprint: "linux-claude", RepoURL: repo})
	if err != nil {
		t.Fatal(err)
	}
	cptest.WaitState(t, a, sb.ID, cp.StateRunning)
	return sb.ID
}

func TestMemoriaEntreAgentes(t *testing.T) {
	ctx := context.Background()
	ae, _ := cptest.SetupFaulty(t, cptest.Secrets{Vars: map[string]string{"DB_PASSWORD": "s3nha-longa", "PORT": "8080"}})
	a := ae.Env
	api := sandboxOf(t, a, a.Ana, "https://gitlab.com/g/api.git")

	if _, err := a.Memories.AgentSave(ctx, api, false, note("x")); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("desligada, não grava: %v", err)
	}
	if err := a.Memories.SetEnabled(ctx, a.Ana, true); err != nil {
		t.Fatal(err)
	}
	inRepo, err := a.Memories.AgentSave(ctx, api, false, note("Testes da API"))
	if err != nil || inRepo.Repo != "gitlab.com/g/api" || !inRepo.ByAgent || inRepo.SandboxID != api {
		t.Fatalf("%+v %v", inRepo, err)
	}
	if _, err := a.Memories.AgentSave(ctx, api, true, note("Proxy")); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Memories.AgentSave(ctx, api, false, note("testes da api")); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("título repetido: %v", err)
	}

	see := func(sandbox string) string {
		mem, err := a.Memories.ForAgent(ctx, sandbox)
		if err != nil {
			t.Fatal(err)
		}
		titles := []string{}
		list, _ := mem.Find("")
		for _, m := range list {
			titles = append(titles, m.Title)
		}
		return strings.Join(titles, ",")
	}
	again := sandboxOf(t, a, a.Ana, "https://gitlab.com/G/api")
	web := sandboxOf(t, a, a.Ana, "https://gitlab.com/g/web")
	if got := see(again); got != "Testes da API,Proxy" {
		t.Errorf("outra sandbox do repositório: %q", got)
	}
	if got := see(web); got != "Proxy" {
		t.Errorf("outro repositório só vê as gerais: %q", got)
	}
	webMem, _ := a.Memories.ForAgent(ctx, web)
	if _, err := webMem.Get(inRepo.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("nota de outro repositório: %v", err)
	}
	update := note("Trocada")
	update.ID = inRepo.ID
	if _, err := a.Memories.AgentSave(ctx, web, false, update); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("editar nota de outro repositório: %v", err)
	}
	// Cada pessoa tem a própria memória.
	_ = a.Memories.SetEnabled(ctx, a.Bia, true)
	if got := see(sandboxOf(t, a, a.Bia, "https://gitlab.com/g/api")); got != "" {
		t.Errorf("memória de outra pessoa: %q", got)
	}

	if got, err := a.Memories.AgentSave(ctx, again, false, update); err != nil || got.Title != "Trocada" {
		t.Fatalf("%+v %v", got, err)
	}
	// Depois que a pessoa edita, o agente não sobrescreve.
	if _, err := a.Memories.Save(ctx, a.Ana, update); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Memories.AgentSave(ctx, api, false, update); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("sobrescrever a pessoa: %v", err)
	}

	for name, text := range map[string]string{
		"valor de variável": "use s3nha-longa", "token": "glpat-abcdefghijkl", "token da plataforma": "rat_" + strings.Repeat("0a", 32), "segredo de webhook": "whsec_" + strings.Repeat("0a", 22), "invisível": "a\u200bb",
		"vazio": " ", "grande": strings.Repeat("x", 4001),
	} {
		req := note("Nova " + name)
		req.Content = text
		if _, err := a.Memories.AgentSave(ctx, api, false, req); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%s: %v", name, err)
		}
	}
	short := note("Porta")
	short.Content = "A API sobe na 8080."
	if _, err := a.Memories.AgentSave(ctx, api, false, short); err != nil {
		t.Errorf("valor curto não é segredo: %v", err)
	}

	if err := a.Memories.SetEnabled(ctx, a.Ana, false); err != nil {
		t.Fatal(err)
	}
	if got := see(api); got != "" {
		t.Errorf("desligada, o agente não lê: %q", got)
	}
	if list, _ := a.Memories.List(ctx, a.Ana); len(list) != 3 || list[0].Content != "" {
		t.Errorf("desligar não apaga, e a lista não traz o conteúdo: %+v", list)
	}
}

func TestMemoriaPelaInterface(t *testing.T) {
	ctx := context.Background()
	ae, _ := cptest.SetupFaulty(t, nil)
	a := ae.Env
	req := note("Banco")
	req.RepoURL = "https://github.com/g/api.git"
	m, err := a.Memories.Save(ctx, a.Ana, req)
	if err != nil || m.Repo != "github.com/g/api" || m.ByAgent {
		t.Fatalf("%+v %v", m, err)
	}
	if _, err := a.Memories.Get(ctx, a.Bia, m.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("ler nota alheia: %v", err)
	}
	if err := a.Memories.Delete(ctx, a.Bia, m.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("apagar nota alheia: %v", err)
	}
	for _, repo := range []string{"http://x/y", "https://github.com"} {
		req.RepoURL = repo
		if _, err := a.Memories.Save(ctx, a.Ana, req); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%s: %v", repo, err)
		}
	}
	if err := a.Memories.Delete(ctx, a.Ana, m.ID); err != nil {
		t.Fatal(err)
	}
	for i := range 200 {
		if _, err := a.Memories.Save(ctx, a.Ana, note(fmt.Sprint("Nota ", i))); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := a.Memories.Save(ctx, a.Ana, note("Demais")); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("limite: %v", err)
	}
	_ = a.Memories.SetEnabled(ctx, a.Ana, true)
	sb := sandboxOf(t, a, a.Ana, "")
	mem, _ := a.Memories.ForAgent(ctx, sb)
	if list, total := mem.Find(""); len(list) != 40 || total != 200 {
		t.Errorf("o índice é limitado: %d de %d", len(list), total)
	}
	if list, total := mem.Find("NOTA 199 make"); len(list) != 1 || total != 1 {
		t.Errorf("busca: %+v %d", list, total)
	}
	if _, err := a.Memories.AgentSave(ctx, sb, false, note("Sem repo")); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("sandbox sem repositório: %v", err)
	}
}

func TestInstrucoesDoGatilho(t *testing.T) {
	ctx := context.Background()
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	tr, _ := cptest.NewTrigger(t, a)
	if _, err := a.Auto.UpdateTrigger(ctx, a.Bia, tr.ID, automation.TriggerPatch{Instructions: new("x")}); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("só o dono muda: %v", err)
	}
	for _, text := range []string{strings.Repeat("x", 3001), "a\u202eb"} {
		if _, err := a.Auto.UpdateTrigger(ctx, a.Ana, tr.ID, automation.TriggerPatch{Instructions: new(text)}); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("inválida: %v", err)
		}
	}
	tr, err := a.Auto.UpdateTrigger(ctx, a.Ana, tr.ID, automation.TriggerPatch{Instructions: new("  Só analise; não abra MR.\r\n")})
	if err != nil || tr.Instructions != "Só analise; não abra MR." {
		t.Fatalf("%q %v", tr.Instructions, err)
	}
	in := automation.IssueInput{IID: 1, Title: "T", Description: "Texto da issue"}
	got := automation.IssuePrompt(in, "b", tr.Instructions, 0)
	if strings.Index(got, "Texto da issue") > strings.Index(got, "Só analise") || strings.Contains(got, "%!") {
		t.Errorf("prompt:\n%s", got)
	}
	if plain := automation.IssuePrompt(in, "b", "", 0); strings.Contains(plain, "configurou") || !strings.Contains(plain, "Siga estes passos:\n1.") {
		t.Errorf("sem instruções:\n%s", plain)
	}
	if _, _, err := a.Auto.CreateTrigger(ctx, a.Ana, automation.CreateTriggerRequest{
		RepoURL: "https://gitlab.com/a/b", Blueprint: "linux-claude", Instructions: "a\u200bb",
	}); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("criar com instrução inválida: %v", err)
	}
}

// A nota de uma parte chegaria às outras e à etapa final sem ninguém a ler antes.
func TestUmaParteSoLe(t *testing.T) {
	ctx := context.Background()
	a := cptest.Setup(t, nil, nil)
	if err := a.Memories.SetEnabled(ctx, a.Ana, true); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]error{"p1": cp.ErrConflict, cp.JoinKey: nil} {
		sb := cp.Sandbox{ID: "sbx-" + key, OwnerID: a.Ana.ID, Blueprint: "linux-claude", RepoURL: "https://git.example.com/acme/api", State: cp.StateRunning, OriginTask: "spl-a1-" + key + "-1"}
		if err := a.Store.CreateSandbox(ctx, sb, cp.Quota{}); err != nil {
			t.Fatal(err)
		}
		if _, err := a.Memories.AgentSave(ctx, sb.ID, false, note("De "+key)); !errors.Is(err, want) {
			t.Errorf("%s gravou: %v", key, err)
		}
	}
}

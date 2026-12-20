package controlplane_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
)

func TestRepoKey(t *testing.T) {
	for in, want := range map[string]string{
		"https://GitLab.com/Grupo/API.git": "gitlab.com/grupo/api",
		"https://gitlab.com/grupo/api/":    "gitlab.com/grupo/api",
		"https://gitlab.com/":              "",
		"":                                 "",
		"grupo/api":                        "",
	} {
		if got := cp.RepoKey(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}

func note(title string) cp.SaveMemoryRequest {
	return cp.SaveMemoryRequest{Title: title, Summary: "Quando rodar os testes", Content: "make test"}
}

// sandboxOf cria uma sandbox em execução da pessoa, num repositório.
func sandboxOf(t *testing.T, a env, user cp.User, repo string) string {
	t.Helper()
	sb, err := a.svc.CreateSandbox(context.Background(), user, cp.CreateSandboxRequest{Blueprint: "linux-claude", RepoURL: repo})
	if err != nil {
		t.Fatal(err)
	}
	waitState(t, a, sb.ID, cp.StateRunning)
	return sb.ID
}

func TestMemoriaEntreAgentes(t *testing.T) {
	ctx := context.Background()
	ae, _ := setupFaulty(t, fakeSecrets{env: map[string]string{"DB_PASSWORD": "s3nha-longa", "PORT": "8080"}})
	a := ae.env
	api := sandboxOf(t, a, a.ana, "https://gitlab.com/g/api.git")

	if _, err := a.svc.AgentSaveMemory(ctx, api, false, note("x")); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("desligada, não grava: %v", err)
	}
	if err := a.svc.SetMemoryEnabled(ctx, a.ana, true); err != nil {
		t.Fatal(err)
	}
	inRepo, err := a.svc.AgentSaveMemory(ctx, api, false, note("Testes da API"))
	if err != nil || inRepo.Repo != "gitlab.com/g/api" || !inRepo.ByAgent || inRepo.SandboxID != api {
		t.Fatalf("%+v %v", inRepo, err)
	}
	if _, err := a.svc.AgentSaveMemory(ctx, api, true, note("Proxy")); err != nil {
		t.Fatal(err)
	}
	if _, err := a.svc.AgentSaveMemory(ctx, api, false, note("testes da api")); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("título repetido: %v", err)
	}

	see := func(sandbox string) string {
		mem, err := a.svc.AgentMemory(ctx, sandbox)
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
	again := sandboxOf(t, a, a.ana, "https://gitlab.com/G/api")
	web := sandboxOf(t, a, a.ana, "https://gitlab.com/g/web")
	if got := see(again); got != "Testes da API,Proxy" {
		t.Errorf("outra sandbox do repositório: %q", got)
	}
	if got := see(web); got != "Proxy" {
		t.Errorf("outro repositório só vê as gerais: %q", got)
	}
	webMem, _ := a.svc.AgentMemory(ctx, web)
	if _, err := webMem.Get(inRepo.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("nota de outro repositório: %v", err)
	}
	update := note("Trocada")
	update.ID = inRepo.ID
	if _, err := a.svc.AgentSaveMemory(ctx, web, false, update); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("editar nota de outro repositório: %v", err)
	}
	// Cada pessoa tem a própria memória.
	_ = a.svc.SetMemoryEnabled(ctx, a.bia, true)
	if got := see(sandboxOf(t, a, a.bia, "https://gitlab.com/g/api")); got != "" {
		t.Errorf("memória de outra pessoa: %q", got)
	}

	if got, err := a.svc.AgentSaveMemory(ctx, again, false, update); err != nil || got.Title != "Trocada" {
		t.Fatalf("%+v %v", got, err)
	}
	// Depois que a pessoa edita, o agente não sobrescreve.
	if _, err := a.svc.SaveMemory(ctx, a.ana, update); err != nil {
		t.Fatal(err)
	}
	if _, err := a.svc.AgentSaveMemory(ctx, api, false, update); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("sobrescrever a pessoa: %v", err)
	}

	for name, text := range map[string]string{
		"valor de variável": "use s3nha-longa", "token": "glpat-abcdefghijkl", "invisível": "a\u200bb",
		"vazio": " ", "grande": strings.Repeat("x", 4001),
	} {
		req := note("Nova " + name)
		req.Content = text
		if _, err := a.svc.AgentSaveMemory(ctx, api, false, req); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%s: %v", name, err)
		}
	}
	short := note("Porta")
	short.Content = "A API sobe na 8080."
	if _, err := a.svc.AgentSaveMemory(ctx, api, false, short); err != nil {
		t.Errorf("valor curto não é segredo: %v", err)
	}

	if err := a.svc.SetMemoryEnabled(ctx, a.ana, false); err != nil {
		t.Fatal(err)
	}
	if got := see(api); got != "" {
		t.Errorf("desligada, o agente não lê: %q", got)
	}
	if list, _ := a.svc.Memories(ctx, a.ana); len(list) != 3 || list[0].Content != "" {
		t.Errorf("desligar não apaga, e a lista não traz o conteúdo: %+v", list)
	}
}

func TestMemoriaPelaInterface(t *testing.T) {
	ctx := context.Background()
	ae, _ := setupFaulty(t, nil)
	a := ae.env
	req := note("Banco")
	req.RepoURL = "https://github.com/g/api.git"
	m, err := a.svc.SaveMemory(ctx, a.ana, req)
	if err != nil || m.Repo != "github.com/g/api" || m.ByAgent {
		t.Fatalf("%+v %v", m, err)
	}
	if _, err := a.svc.Memory(ctx, a.bia, m.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("ler nota alheia: %v", err)
	}
	if err := a.svc.DeleteMemory(ctx, a.bia, m.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("apagar nota alheia: %v", err)
	}
	for _, repo := range []string{"http://x/y", "https://github.com"} {
		req.RepoURL = repo
		if _, err := a.svc.SaveMemory(ctx, a.ana, req); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%s: %v", repo, err)
		}
	}
	if err := a.svc.DeleteMemory(ctx, a.ana, m.ID); err != nil {
		t.Fatal(err)
	}
	for i := range 200 {
		if _, err := a.svc.SaveMemory(ctx, a.ana, note(fmt.Sprint("Nota ", i))); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := a.svc.SaveMemory(ctx, a.ana, note("Demais")); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("limite: %v", err)
	}
	_ = a.svc.SetMemoryEnabled(ctx, a.ana, true)
	sb := sandboxOf(t, a, a.ana, "")
	mem, _ := a.svc.AgentMemory(ctx, sb)
	if list, total := mem.Find(""); len(list) != 40 || total != 200 {
		t.Errorf("o índice é limitado: %d de %d", len(list), total)
	}
	if list, total := mem.Find("NOTA 199 make"); len(list) != 1 || total != 1 {
		t.Errorf("busca: %+v %d", list, total)
	}
	if _, err := a.svc.AgentSaveMemory(ctx, sb, false, note("Sem repo")); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("sandbox sem repositório: %v", err)
	}
}

func TestInstrucoesDoGatilho(t *testing.T) {
	ctx := context.Background()
	a := setupAuto(t, fakeAccounts{username: "ana"})
	tr, _ := newTrigger(t, a)
	if _, err := a.auto.UpdateTrigger(ctx, a.bia, tr.ID, cp.TriggerPatch{Instructions: new("x")}); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("só o dono muda: %v", err)
	}
	for _, text := range []string{strings.Repeat("x", 3001), "a\u202eb"} {
		if _, err := a.auto.UpdateTrigger(ctx, a.ana, tr.ID, cp.TriggerPatch{Instructions: new(text)}); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("inválida: %v", err)
		}
	}
	tr, err := a.auto.UpdateTrigger(ctx, a.ana, tr.ID, cp.TriggerPatch{Instructions: new("  Só analise; não abra MR.\r\n")})
	if err != nil || tr.Instructions != "Só analise; não abra MR." {
		t.Fatalf("%q %v", tr.Instructions, err)
	}
	in := cp.IssueInput{IID: 1, Title: "T", Description: "Texto da issue"}
	got := cp.IssuePrompt(in, "b", tr.Instructions)
	if strings.Index(got, "Texto da issue") > strings.Index(got, "Só analise") || strings.Contains(got, "%!") {
		t.Errorf("prompt:\n%s", got)
	}
	if plain := cp.IssuePrompt(in, "b", ""); strings.Contains(plain, "configurou") || !strings.Contains(plain, "Siga estes passos:\n1.") {
		t.Errorf("sem instruções:\n%s", plain)
	}
	if _, _, err := a.auto.CreateTrigger(ctx, a.ana, cp.CreateTriggerRequest{
		RepoURL: "https://gitlab.com/a/b", Blueprint: "linux-claude", Instructions: "a\u200bb",
	}); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("criar com instrução inválida: %v", err)
	}
}

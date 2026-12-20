package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
)

func TestMemoriaDoAgenteEDaPessoa(t *testing.T) {
	h := newHarness(t)
	c := h.login(t, ana)
	_, body := do(t, c, http.MethodPost, h.ts.URL+"/api/v1/sandboxes", `{"blueprint":"linux-claude","repoUrl":"https://gitlab.com/g/api"}`, csrf)
	var sb cp.Sandbox
	_ = json.Unmarshal([]byte(body), &sb)
	h.svc.Wait()
	url := h.ts.URL + "/api/v1/memories"

	if strings.Contains(connectTools(t, h.ts.URL, sb.ID).InitializeResult().Instructions, "list_memory") {
		t.Fatal("desligada, a memória não aparece para o agente")
	}
	if status, body := do(t, c, http.MethodPut, h.ts.URL+"/api/v1/memory-settings", `{"enabled":true}`, csrf); status != http.StatusNoContent {
		t.Fatalf("ligar: %d %s", status, body)
	}
	tools := connectTools(t, h.ts.URL, sb.ID)
	if !strings.HasPrefix(tools.InitializeResult().Instructions, "Memória:") {
		t.Fatal("o agente precisa saber que há memória")
	}
	input := map[string]any{"title": "Testes", "summary": "Como rodar", "content": "Use make test."}
	if out, failed := callTool(t, tools, "save_memory", input); failed || !strings.Contains(out, "repository") {
		t.Fatalf("gravar: %s", out)
	}
	input["scope"] = "outro"
	if _, failed := callTool(t, tools, "save_memory", input); !failed {
		t.Fatal("escopo inválido")
	}
	input["scope"] = "general"
	if out, failed := callTool(t, tools, "save_memory", input); failed || !strings.Contains(out, "general") {
		t.Fatalf("gravar geral: %s", out)
	}
	if out, _ := callTool(t, tools, "list_memory", map[string]any{"query": "make"}); !strings.Contains(out, "Como rodar") || strings.Contains(out, "Use make test") {
		t.Fatalf("o índice traz o resumo, não o conteúdo: %s", out)
	}

	if _, body := do(t, c, http.MethodGet, h.ts.URL+"/api/v1/memory-settings", "", nil); !strings.Contains(body, `"enabled":true`) {
		t.Fatalf("deveria estar ligada: %s", body)
	}
	_, body = do(t, c, http.MethodGet, url, "", nil)
	var list struct {
		Results []cp.Memory
	}
	_ = json.Unmarshal([]byte(body), &list)
	if len(list.Results) != 2 || !list.Results[1].ByAgent || list.Results[1].Repo != "gitlab.com/g/api" {
		t.Fatalf("a pessoa vê o que o agente gravou: %s", body)
	}
	id := list.Results[1].ID
	if out, failed := callTool(t, tools, "read_memory", map[string]any{"id": id}); failed || !strings.Contains(out, "Use make test") {
		t.Fatalf("ler: %s", out)
	}
	if _, failed := callTool(t, tools, "read_memory", map[string]any{"id": "mem-x"}); !failed {
		t.Fatal("nota inexistente")
	}
	if status, body := do(t, c, http.MethodPut, url+"/"+id, `{"title":"Testes","summary":"s","content":"Use make check."}`, csrf); status != http.StatusOK {
		t.Fatalf("editar: %d %s", status, body)
	}
	if _, body := do(t, c, http.MethodGet, url+"/"+id, "", nil); !strings.Contains(body, "make check") {
		t.Fatalf("depois de editar: %s", body)
	}
	if out, _ := callTool(t, tools, "read_memory", map[string]any{"id": id}); !strings.Contains(out, "person") {
		t.Fatalf("autoria: %s", out)
	}
	if status, body := do(t, c, http.MethodPost, url, `{"title":"Testes","summary":"s","content":"c","repoUrl":"https://gitlab.com/g/api"}`, csrf); status != http.StatusConflict {
		t.Fatalf("título repetido: %d %s", status, body)
	}
	if status, _ := do(t, h.login(t, bia), http.MethodGet, url+"/"+id, "", nil); status != http.StatusNotFound {
		t.Fatalf("outra pessoa: %d", status)
	}
	if status, _ := do(t, c, http.MethodDelete, url+"/"+id, "", csrf); status != http.StatusNoContent {
		t.Fatalf("apagar: %d", status)
	}
}

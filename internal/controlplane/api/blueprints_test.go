package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/blueprints"
)

func TestEditarBlueprintPelaAPI(t *testing.T) {
	h := newHarness(t)
	c := h.login(t, ops)
	bp := h.ts.URL + "/api/v1/blueprints/linux-claude"
	if status, body := do(t, c, http.MethodGet, bp, "", nil); status != http.StatusOK || !strings.Contains(body, `"editable":true`) {
		t.Fatalf("detalhe: %d %s", status, body)
	}
	edit := func(base int) string {
		data, _ := json.Marshal(blueprints.UpdateRequest{Devcontainer: `{"name": "Novo"}`, BaseVersion: base})
		return string(data)
	}
	if status, body := do(t, c, http.MethodPut, bp, edit(0), csrf); status != http.StatusAccepted || !strings.Contains(body, `"warnings":[]`) {
		t.Fatalf("salvar: %d %s", status, body)
	}
	if status, _ := do(t, c, http.MethodPut, bp, edit(0), csrf); status != http.StatusConflict {
		t.Fatalf("versão antiga: %d", status)
	}
	if status, _ := do(t, c, http.MethodPut, bp, `{"x": 1}`, csrf); status != http.StatusBadRequest {
		t.Fatalf("corpo inválido: %d", status)
	}
	status, body := do(t, c, http.MethodPost, bp+"/duplicate", "", csrf)
	if status != http.StatusCreated || !strings.Contains(body, "Novo (cópia)") {
		t.Fatalf("duplicar: %d %s", status, body)
	}
	if status, _ := do(t, c, http.MethodDelete, bp+"/versions", "", csrf); status != http.StatusNoContent {
		t.Fatalf("restaurar: %d", status)
	}
	nada := h.ts.URL + "/api/v1/blueprints/nada"
	for _, r := range [][3]string{{http.MethodGet, nada, ""}, {http.MethodPut, nada, edit(0)}, {http.MethodPost, nada + "/duplicate", ""}, {http.MethodDelete, nada + "/versions", ""}} {
		if status, body := do(t, c, r[0], r[1], r[2], csrf); status != http.StatusNotFound {
			t.Errorf("%s %s: %d %s", r[0], r[1], status, body)
		}
	}
}

func TestAgenteLeEPropoeMudancaNoBlueprint(t *testing.T) {
	h := newHarness(t)
	c := h.login(t, ops)
	tools := connectTools(t, h.ts.URL, newSandbox(t, h, c).ID)
	if out, failed := callTool(t, tools, "read_blueprint", map[string]any{"id": "linux-claude"}); failed || !strings.Contains(out, "customizations") {
		t.Fatalf("ler: %s", out)
	}
	change := map[string]any{"id": "linux-claude", "devcontainer": `{"name": "Mudado", "forwardPorts": []}`, "base_version": 0}
	if out, failed := callTool(t, tools, "propose_blueprint_change", change); failed || !strings.Contains(out, "forwardPorts") {
		t.Fatalf("propor: %s", out)
	}
	_, body := do(t, c, http.MethodGet, h.ts.URL+"/api/v1/blueprint-proposals", "", nil)
	if !strings.Contains(body, `"blueprintId":"linux-claude"`) {
		t.Fatalf("proposta: %s", body)
	}
	_ = h.store.CreateBlueprintVersion(t.Context(), cp.BlueprintVersion{BlueprintID: "linux-claude", Version: 1, Devcontainer: "{}", Status: cp.VersionFailed, Log: "apt falhou"})
	if out, _ := callTool(t, tools, "read_blueprint", map[string]any{"id": "linux-claude"}); !strings.Contains(out, "apt falhou") {
		t.Fatalf("log da falha: %s", out)
	}
	for name, args := range map[string]any{"read_blueprint": map[string]any{"id": "nada"}, "propose_blueprint_change": map[string]any{"id": "nada", "devcontainer": "{}", "base_version": 0}} {
		if _, failed := callTool(t, tools, name, args); !failed {
			t.Errorf("%s deveria falhar", name)
		}
	}
}

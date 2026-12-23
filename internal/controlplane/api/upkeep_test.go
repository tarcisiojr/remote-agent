package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
)

func TestManutencaoPelaAPI(t *testing.T) {
	h := newHarness(t)
	c := h.login(t, ops)
	bp := h.ts.URL + "/api/v1/blueprints/linux-claude"
	if status, body := do(t, c, http.MethodPut, bp+"/upkeep", `{"test":true}`, csrf); status != http.StatusOK || !strings.Contains(body, `"test":true`) {
		t.Fatalf("ligar: %d %s", status, body)
	}
	if status, body := do(t, c, http.MethodGet, bp+"/upkeep", "", nil); status != http.StatusOK || !strings.Contains(body, `"editable":true`) {
		t.Fatalf("ler: %d %s", status, body)
	}
	status, body := do(t, c, http.MethodPost, bp+"/runs", `{"kind":"test"}`, csrf)
	var run cp.BlueprintRun
	if err := json.Unmarshal([]byte(body), &run); err != nil || status != http.StatusAccepted || run.State != cp.RunWaiting {
		t.Fatalf("testar: %d %s", status, body)
	}
	// Uma por vez: a segunda diz qual versão está no caminho.
	if status, body := do(t, c, http.MethodPost, bp+"/runs", `{"kind":"test"}`, csrf); status != http.StatusConflict || !strings.Contains(body, `"trial_running"`) || !strings.Contains(body, "a versão original") {
		t.Fatalf("com outra em curso: %d %s", status, body)
	}
	if status, body := do(t, c, http.MethodGet, bp+"/runs", "", nil); status != http.StatusOK || !strings.Contains(body, run.ID) {
		t.Fatalf("lista: %d %s", status, body)
	}
	if status, body := do(t, c, http.MethodGet, bp+"/runs/"+run.ID, "", nil); status != http.StatusOK || !strings.Contains(body, `"state":"waiting"`) {
		t.Fatalf("detalhe: %d %s", status, body)
	}
	if status, body := do(t, c, http.MethodDelete, bp+"/runs/"+run.ID, "", csrf); status != http.StatusNoContent {
		t.Fatalf("cancelar: %d %s", status, body)
	}
	for _, r := range [][3]string{{http.MethodPut, bp + "/upkeep", `{"x":1}`}, {http.MethodPost, bp + "/runs", `{"kind":"nada"}`}} {
		if status, body := do(t, c, r[0], r[1], r[2], csrf); status != http.StatusBadRequest && status != http.StatusUnprocessableEntity {
			t.Errorf("%s %s: %d %s", r[0], r[1], status, body)
		}
	}
	for _, r := range [][3]string{
		{http.MethodPost, bp + "/runs", `{"kind":"image"}`},
		{http.MethodPut, bp + "/upkeep", `{"test":true,"refresh":true,"cron":"0 3 * * 0","timeZone":"UTC"}`},
	} {
		if status, body := do(t, c, r[0], r[1], r[2], csrf); status != http.StatusUnprocessableEntity || !strings.Contains(body, `"upkeep_not_supported"`) {
			t.Errorf("sem Dockerfile, %s %s: %d %s", r[0], r[1], status, body)
		}
	}
	if status, body := do(t, c, http.MethodGet, bp+"/workspace", "", nil); status != http.StatusNotFound {
		t.Errorf("sem workspace salvo: %d %s", status, body)
	}
	if err := h.store.CreateBlueprint(t.Context(), cp.Blueprint{ID: "salvo", Name: "Salvo", Source: cp.BlueprintSnapshot, TemplateVolume: "ra-tpl-salvo", CreatedBy: run.ResponsibleID}); err != nil {
		t.Fatal(err)
	}
	if status, body := do(t, c, http.MethodGet, h.ts.URL+"/api/v1/blueprints/salvo/workspace", "", nil); status != http.StatusOK || !strings.Contains(body, `"bytes":0`) {
		t.Errorf("o tamanho: %d %s", status, body)
	}
	_ = h.store.CreateBlueprintVersion(t.Context(), cp.BlueprintVersion{BlueprintID: "linux-claude", Version: 1, Devcontainer: "{}", Status: cp.VersionRejected})
	if status, body := do(t, c, http.MethodGet, h.ts.URL+"/api/v1/blueprints", "", nil); status != http.StatusOK || !strings.Contains(body, `"attention":"rejected"`) {
		t.Fatalf("a lista marca o que falhou: %d %s", status, body)
	}
}

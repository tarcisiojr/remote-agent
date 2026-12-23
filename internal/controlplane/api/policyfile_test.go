package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"remote-agents/internal/controlplane/policyfile"
)

// O arquivo exportado volta pela mesma API: compara, aplica com a revisão da comparação
// e é recusado inteiro quando algo nele não serve.
func TestPoliticaPorArquivoPelaAPI(t *testing.T) {
	h := newHarness(t)
	admin := h.login(t, ops)
	base := h.ts.URL + "/api/v1/organization/policy-file"
	send := func(path string, body any, want int) string {
		t.Helper()
		text, _ := json.Marshal(body)
		status, got := do(t, admin, http.MethodPost, base+path, string(text), csrf)
		if status != want {
			t.Fatalf("%s %s: %d %s", path, text, status, got)
		}
		return got
	}
	compare := func(body any) (c policyfile.Comparison) {
		t.Helper()
		if err := json.Unmarshal([]byte(send("/compare", body, http.StatusOK)), &c); err != nil {
			t.Fatal(err)
		}
		return c
	}

	status, exported := do(t, admin, http.MethodGet, base, "", nil)
	if status != http.StatusOK || !strings.Contains(exported, `"format":"remote-agents/policy"`) {
		t.Fatalf("exportar: %d %s", status, exported)
	}
	if c := compare(map[string]string{"file": exported}); len(c.Changes) != 0 || len(c.Kept) != 0 {
		t.Errorf("o que foi exportado agora não muda nada: %+v", c)
	}

	first := compare(map[string]string{"profile": "restricted"})
	apply := map[string]string{"profile": "restricted", "revision": first.Revision}
	send("/apply", apply, http.StatusOK)
	if got := send("/apply", apply, http.StatusConflict); !strings.Contains(got, `"conflict"`) {
		t.Errorf("a comparação ficou velha: %s", got)
	}
	if _, policy := do(t, admin, http.MethodGet, h.ts.URL+"/api/v1/token-policy", "", nil); !strings.Contains(policy, `"enabled":false`) {
		t.Errorf("o perfil fecha também os tokens: %s", policy)
	}

	bad := strings.Replace(exported, `"docker":`, `"dokcer":`, 1)
	if got := send("/compare", map[string]string{"file": bad}, http.StatusUnprocessableEntity); !strings.Contains(got, "rules.sandbox.dokcer") {
		t.Errorf("a recusa diz onde: %s", got)
	}
	send("/compare", map[string]string{"file": strings.Repeat(" ", policyfile.MaxSize+1)}, http.StatusUnprocessableEntity)
	send("/compare", map[string]string{"file": strings.Repeat(" ", maxPolicyBody)}, http.StatusRequestEntityTooLarge)
}

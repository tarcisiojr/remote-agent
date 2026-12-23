package api

import (
	"net/http"
	"strings"
	"testing"
)

// A fila mostra só o que espera nos gatilhos que a pessoa pode parar, e o que ela pode fazer.
func TestFilaPorPessoa(t *testing.T) {
	s := newTeam(t, false)
	trigger := s.fresh(t)["/triggers/"]
	for name, want := range map[string]string{
		"dona": `"can":["task:cancel"]`, "maintainer": `"can":["task:cancel"]`, "admin": `"can":["task:cancel"]`,
		"membro": `"results":[]`, "convidada": `"results":[]`, "auditor": `"results":[]`,
	} {
		status, body := do(t, s.clients[name], http.MethodGet, s.h.ts.URL+"/api/v1/queue", "", nil)
		if status != http.StatusOK || !strings.Contains(body, want) || strings.Contains(body, trigger) != strings.Contains(want, "cancel") {
			t.Errorf("%s: %d %s", name, status, body)
		}
	}
	if _, body := do(t, s.clients["dona"], http.MethodGet, s.h.ts.URL+"/api/v1/queue?kind=review", "", nil); !strings.Contains(body, `"results":[]`) {
		t.Errorf("filtro: %s", body)
	}
}

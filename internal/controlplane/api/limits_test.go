package api

import (
	"net/http"
	"strings"
	"testing"
)

func TestLimitesSaoDoAdministrador(t *testing.T) {
	h := newFullHarness(t)
	url := h.ts.URL + "/api/v1/limits"
	if status, _ := do(t, h.login(t, ana), http.MethodGet, url, "", csrf); status != http.StatusForbidden {
		t.Fatalf("dev: %d", status)
	}
	c := h.login(t, ops)
	const valid = `{"idleSuspend":3600,"doneSuspend":300,"doneKeep":0,"sandboxesPerUser":9,"notesPerHour":30,"eventsPerHour":10}`
	for _, s := range []struct {
		method, body string
		status       int
		want         string
	}{
		{http.MethodGet, "", http.StatusOK, `"defaults"`},
		{http.MethodPut, valid, http.StatusNoContent, ""},
		{http.MethodGet, "", http.StatusOK, `"sandboxesPerUser":9`},
		{http.MethodPut, strings.Replace(valid, "9", "0", 1), http.StatusUnprocessableEntity, "sandboxes por pessoa"},
		{http.MethodPut, "{", http.StatusBadRequest, ""},
		{http.MethodDelete, "", http.StatusNoContent, ""},
	} {
		if status, got := do(t, c, s.method, url, s.body, csrf); status != s.status || !strings.Contains(got, s.want) {
			t.Errorf("%s %s: %d %s", s.method, s.body, status, got)
		}
	}
	if _, got := do(t, c, http.MethodGet, url, "", csrf); strings.Contains(got, `"sandboxesPerUser":9`) {
		t.Errorf("deveria voltar ao padrão: %s", got)
	}
}

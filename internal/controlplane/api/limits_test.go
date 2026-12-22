package api

import (
	"encoding/json"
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

// O que falta no corpo não desfaz a política do time; vazio, sim.
func TestCorpoParcialDaPoliticaDoTime(t *testing.T) {
	h := newFullHarness(t)
	base := h.ts.URL + "/api/v1"
	admin := h.login(t, ops)
	status, body := do(t, admin, http.MethodPost, base+"/teams", `{"name":"T"}`, csrf)
	var team struct{ ID string }
	if err := json.Unmarshal([]byte(body), &team); err != nil || status != http.StatusCreated {
		t.Fatal(status, body)
	}
	const kept = `"limits":{"idleSuspend":0,"doneKeep":86400},"noWebhooks":true}`
	for _, c := range []struct{ policy, want string }{
		{`,"policy":{"maintainersEdit":true,"noWebhooks":true,"limits":{"doneKeep":86400,"idleSuspend":0}}`, `{"maintainersEdit":true,` + kept},
		{`,"policy":{"maintainersEdit":true}`, `{"maintainersEdit":true,` + kept},
		{`,"policy":{"limits":null}`, `{"maintainersEdit":false,` + kept},
		{``, `{"maintainersEdit":false,` + kept},
		{`,"policy":{"limits":{}}`, `{"maintainersEdit":false,"noWebhooks":true}`},
	} {
		status, body := do(t, admin, http.MethodPut, base+"/teams/"+team.ID, `{"name":"T"`+c.policy+`}`, csrf)
		var got struct{ Policy json.RawMessage }
		if err := json.Unmarshal([]byte(body), &got); err != nil || status != http.StatusOK || string(got.Policy) != c.want {
			t.Errorf("%s: %d %s, esperado %s", c.policy, status, got.Policy, c.want)
		}
	}
}

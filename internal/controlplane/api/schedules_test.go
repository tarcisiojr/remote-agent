package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestTarefasAgendadas(t *testing.T) {
	h := newFaultyHarness(t)
	c := h.login(t, ana)
	base := h.ts.URL + "/api/v1/schedules"
	const body = `{"name":"Ronda","blueprint":"linux-claude","instructions":"veja os logs","cron":"0 9 * * *","timeZone":"UTC"}`
	status, got := do(t, c, http.MethodPost, base, body, csrf)
	var created struct{ ID, NextRunAt string }
	if err := json.Unmarshal([]byte(got), &created); err != nil || status != http.StatusCreated || created.NextRunAt == "" {
		t.Fatalf("%d %s", status, got)
	}
	one := base + "/" + created.ID
	for _, s := range []struct {
		method, url, body string
		status            int
		want              string
	}{
		{http.MethodPost, base, "{", http.StatusBadRequest, ""},
		{http.MethodPost, base, strings.Replace(body, "0 9", "* *", 1), http.StatusUnprocessableEntity, "15 minutos"},
		{http.MethodGet, base, "", http.StatusOK, `"name":"Ronda"`},
		{http.MethodPut, one, strings.Replace(body, `"name"`, `"agent":"aider","name"`, 1), http.StatusUnprocessableEntity, "homologado"},
		{http.MethodPut, one, strings.Replace(body, `"name"`, `"agent":"opencode","name"`, 1), http.StatusOK, `"agent":"opencode"`},
		{http.MethodPut, one, strings.Replace(body, `"name"`, `"paused":true,"name"`, 1), http.StatusOK, `"nextRunAt":null`},
		{http.MethodPost, one + "/run", "", http.StatusAccepted, ""},
		{http.MethodPost, base + "/trg-nenhum/run", "", http.StatusNotFound, ""},
		{http.MethodDelete, one, "", http.StatusNoContent, ""},
		{http.MethodGet, base, "", http.StatusOK, `"results":[]`},
	} {
		if status, got := do(t, c, s.method, s.url, s.body, csrf); status != s.status || !strings.Contains(got, s.want) {
			t.Errorf("%s %s: %d %s", s.method, s.url, status, got)
		}
		h.auto.Wait()
		h.svc.Wait()
	}
}

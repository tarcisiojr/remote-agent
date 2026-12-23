package api

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestLimiteDoTimePelaAPI(t *testing.T) {
	h := newUsageHarness(t)
	admin, dev := h.login(t, ops), h.login(t, ana)
	const create = `{"blueprint":"linux-claude","teamId":"t1"}`
	put := func(body string, want int) {
		t.Helper()
		if status, got := h.send(t, admin, "PUT", "/teams/t1/budget", body); status != want {
			t.Fatalf("%s: %d %s", body, status, got)
		}
	}
	put(`{"block":true}`, 422)
	put(`{"running":-1}`, 422)
	put(`{"running":1}`, 204) // sem preço
	if status, body := h.send(t, dev, "POST", "/sandboxes", create); status != http.StatusCreated && status != http.StatusAccepted {
		t.Fatalf("a primeira cabe: %d %s", status, body)
	}
	h.svc.Wait()
	if status, body := h.send(t, dev, "POST", "/sandboxes", create); status != 409 || !strings.Contains(body, `"team_running_limit"`) || !strings.Contains(body, `"sandboxes":[{"id":"sbx-`) {
		t.Errorf("a segunda não, e a recusa diz qual suspender: %d %s", status, body)
	}
	if _, body := h.send(t, h.login(t, leo), "GET", "/teams/t1/budget", ""); !strings.Contains(body, `"running":1`) || !strings.Contains(body, `"on":1`) {
		t.Errorf("o maintainer vê o limite: %s", body)
	}
	put(`{"running":0}`, 204)

	h.price(t, "BRL")
	put(`{"amount":1,"block":true}`, 204)
	h.store.ElapseUsage(time.Second)
	if status, body := h.send(t, dev, "POST", "/sandboxes", create); status != 409 || !strings.Contains(body, `"team_budget_reached"`) {
		t.Errorf("sem verba: %d %s", status, body)
	}
	if _, body := h.send(t, dev, "GET", "/policy?teamId=t1", ""); !strings.Contains(body, `"budget":{"month":"`) || !strings.Contains(body, `"returnsOn":"`) {
		t.Errorf("a política conta antes: %s", body)
	}
	if status, body := h.send(t, dev, "GET", "/teams/t1/budget", ""); status != 404 {
		t.Errorf("os valores não são do membro: %d %s", status, body)
	}
}

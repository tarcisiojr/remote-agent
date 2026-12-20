package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestWebhookDeFerramentaDePontaAPonta(t *testing.T) {
	h := newFullHarness(t)
	c := h.login(t, ana)
	_, body := do(t, c, http.MethodPost, h.ts.URL+"/api/v1/triggers", `{"source":"grafana","name":"Alertas","blueprint":"linux-claude"}`, csrf)
	var tr struct{ ID, Secret, WebhookURL string }
	_ = json.Unmarshal([]byte(body), &tr)
	if tr.WebhookURL != "https://agents.empresa/api/hooks/events/"+tr.ID {
		t.Fatalf("gatilho: %s", body)
	}
	hookURL := h.ts.URL + "/api/hooks/events/" + tr.ID
	bearer := map[string]string{"Authorization": "Bearer " + tr.Secret}
	firing := func(start string) string {
		return `{"status":"firing","title":"CPU","groupKey":"g","alerts":[{"status":"firing","startsAt":"` + start + `"}]}`
	}
	mac := hmac.New(sha256.New, []byte(tr.Secret))
	mac.Write([]byte(firing("3")))
	signed := map[string]string{"X-Hub-Signature-256": "sha256=" + hex.EncodeToString(mac.Sum(nil))}
	for _, s := range []struct {
		name, body string
		header     map[string]string
		status     int
		want       string
	}{
		{"sem token", firing("1"), nil, 401, "token do webhook"},
		{"token errado", firing("1"), map[string]string{"X-Webhook-Token": "x"}, 401, "token do webhook"},
		{"corpo inválido", "x", bearer, 400, "Grafana"},
		{"grande demais", strings.Repeat("x", maxWebhookBody+1), bearer, 413, "too_large"},
		{"resolvido", `{"status":"resolved"}`, bearer, 202, "resolvido"},
		{"disparo", firing("1"), bearer, 202, "tarefa iniciada"},
		{"lembrete", firing("1"), bearer, 202, "já abriu uma tarefa"},
		{"token próprio", firing("2"), map[string]string{"X-Webhook-Token": tr.Secret}, 202, "tarefa iniciada"},
		{"assinatura", firing("3"), signed, 202, "tarefa iniciada"},
	} {
		status, got := do(t, http.DefaultClient, http.MethodPost, hookURL, s.body, s.header)
		if status != s.status || !strings.Contains(got, s.want) {
			t.Errorf("%s: %d %s", s.name, status, got)
		}
		if s.status != 413 {
			_, list := do(t, c, http.MethodGet, h.ts.URL+"/api/v1/triggers", "", nil)
			if !strings.Contains(list, s.want) {
				t.Errorf("%s: o dono deveria ver o resultado: %s", s.name, list)
			}
		}
		h.auto.Wait()
		h.svc.Wait()
	}
	req, _ := http.NewRequest(http.MethodPost, hookURL, strings.NewReader(firing("1")))
	req.SetBasicAuth("qualquer", tr.Secret)
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusAccepted {
		t.Fatalf("basic: %v %v", resp, err)
	}
	_ = resp.Body.Close()
}

func TestLimiteEFalhaDosEventos(t *testing.T) {
	h := newFaultyHarness(t)
	c := h.login(t, ana)
	_, body := do(t, c, http.MethodPost, h.ts.URL+"/api/v1/triggers", `{"source":"custom","name":"Loja","instructions":"Analise.","blueprint":"linux-claude"}`, csrf)
	var tr struct{ ID, Secret string }
	_ = json.Unmarshal([]byte(body), &tr)
	send := func(body string) (int, string) {
		return do(t, http.DefaultClient, http.MethodPost, h.ts.URL+"/api/hooks/events/"+tr.ID, body, map[string]string{"X-Webhook-Token": tr.Secret})
	}
	for _, method := range []string{"TriggerTasksSince", "CreateTask"} {
		h.db.Fail(method)
		if status, got := send("a"); status != http.StatusInternalServerError {
			t.Errorf("falha em %s: %d %s", method, status, got)
		}
	}
	h.db.Fail("SetTriggerEvent") // não saber registrar não impede a tarefa
	if status, got := send("a"); status != http.StatusAccepted {
		t.Errorf("%d %s", status, got)
	}
	for i := range 9 {
		send(strings.Repeat("b", i+1))
	}
	if _, got := send("demais"); !strings.Contains(got, "limite de tarefas") {
		t.Error(got)
	}
	h.auto.Wait()
	h.svc.Wait()
}

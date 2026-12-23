package api

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/jsonschema-go/jsonschema"

	cp "remote-agents/internal/controlplane"
)

func TestWebhooksDeSaida(t *testing.T) {
	h := newFaultyHarness(t)
	admin, dona, outra := h.login(t, ops), h.login(t, ana), h.login(t, bia)
	call := func(c *http.Client, method, path, body string, want int) string {
		t.Helper()
		status, out := do(t, c, method, h.ts.URL+"/api/v1"+path, body, csrf)
		if status != want {
			t.Fatalf("%s %s: %d %s, esperado %d", method, path, status, out, want)
		}
		return out
	}
	create := `{"name":"CI","url":"https://hooks.example.com/chave-secreta","scope":"personal","events":["sandbox.created","task.failed"]}`
	if out := call(dona, "GET", "/webhook-policy", "", 200); out != "{\"enabled\":false,\"hosts\":[]}\n" {
		t.Errorf("regras de fábrica: %q", out)
	}
	call(dona, "POST", "/webhooks", create, http.StatusConflict)
	call(dona, "PUT", "/webhook-policy", `{"enabled":true,"hosts":[]}`, http.StatusForbidden)
	call(admin, "PUT", "/webhook-policy", `{"enabled":true,"hosts":["*.example.com"]}`, 200)
	call(dona, "POST", "/webhooks", strings.Replace(create, "personal", "organization", 1), http.StatusForbidden)
	call(dona, "POST", "/webhooks", strings.Replace(create, "example.com", "example.org", 1), http.StatusUnprocessableEntity)
	call(dona, "POST", "/webhooks", `{`, http.StatusBadRequest)

	var hook struct {
		ID, Secret, URL string
		Can             []string
	}
	_ = json.Unmarshal([]byte(call(dona, "POST", "/webhooks", create, http.StatusCreated)), &hook)
	path := "/webhooks/" + hook.ID
	if !strings.HasPrefix(hook.Secret, "whsec_") || !slices.Contains(hook.Can, "webhook:edit") {
		t.Errorf("criado: %+v", hook)
	}
	if out := call(dona, "GET", "/webhooks", "", 200); strings.Contains(out, hook.Secret) || !strings.Contains(out, "chave-secreta") {
		t.Errorf("lista da dona: %s", out)
	}
	if out := call(admin, "GET", "/webhooks", "", 200); strings.Contains(out, "chave-secreta") || !strings.Contains(out, `"host":"hooks.example.com"`) {
		t.Errorf("lista da administração: %s", out)
	}
	for _, c := range []struct{ method, path, body string }{
		{"PATCH", path, `{}`}, {"DELETE", path, ""}, {"POST", path + "/secret", ""}, {"POST", path + "/ping", ""},
		{"GET", path + "/deliveries", ""}, {"POST", path + "/deliveries/whd-1/resend", ""},
	} {
		call(outra, c.method, c.path, c.body, http.StatusNotFound)
	}
	if out := call(dona, "POST", path+"/secret", "", 200); !strings.Contains(out, "whsec_") || strings.Contains(out, hook.Secret) {
		t.Errorf("segredo novo: %s", out)
	}
	call(dona, "PATCH", path, `{`, http.StatusBadRequest)

	// Um ping que chegou, visto no histórico e enviado de novo.
	call(dona, "POST", path+"/ping", "", http.StatusAccepted)
	now := time.Now().Add(time.Second)
	claimed, err := h.store.ClaimDeliveries(t.Context(), now, time.Minute, cp.DeliveryLimits{Total: 9, PerHost: 9, PerOwner: 9})
	if err != nil || len(claimed) != 1 {
		t.Fatalf("na fila: %+v %v", claimed, err)
	}
	if _, err := h.store.FinishDelivery(t.Context(), claimed[0].Delivery, cp.DeliveryResult{Status: cp.DeliveryFailed, At: now, StatusCode: 500, Duration: time.Second, Error: cp.ErrorRejected}); err != nil {
		t.Fatal(err)
	}
	out := call(dona, "GET", path+"/deliveries?status=failed&type=ping", "", 200)
	if !strings.Contains(out, `"statusCode":500`) || !strings.Contains(out, `"error":"rejected"`) || !strings.Contains(out, claimed[0].EventID) {
		t.Errorf("histórico: %s", out)
	}
	call(dona, "GET", path+"/deliveries?motivo=x", "", http.StatusBadRequest)
	call(dona, "POST", path+"/deliveries/"+claimed[0].ID+"/resend", "", http.StatusAccepted)
	if out := call(dona, "PATCH", path, `{"state":"paused"}`, 200); !strings.Contains(out, `"state":"paused"`) {
		t.Errorf("pausado: %s", out)
	}
	call(dona, "POST", path+"/ping", "", http.StatusConflict)
	call(admin, "DELETE", path, "", http.StatusNoContent)

	for _, c := range []struct{ fail, method, path, body string }{
		{"ListWebhooks", "GET", "/webhooks", ""}, {"WebhookPolicy", "GET", "/webhook-policy", ""}, {"SetWebhookPolicy", "PUT", "/webhook-policy", `{"enabled":true,"hosts":[]}`},
	} {
		h.db.Fail(c.fail)
		if out := call(admin, c.method, c.path, c.body, http.StatusInternalServerError); strings.Contains(out, "simulada") {
			t.Errorf("%s: %s", c.fail, out)
		}
	}
}

// O corpo que a plataforma monta é o que a especificação promete, com e sem os
// títulos.
func TestEventosSeguemAEspecificacao(t *testing.T) {
	sb := cp.Sandbox{ID: "sbx-1", Title: "Corrigir o login", Blueprint: "go", RepoURL: "https://git.example.com/acme/api", State: cp.StateRunning}
	task := cp.Task{ID: "tsk-1", TriggerID: "trg-1", SandboxID: "sbx-1", Session: "issue-1", Project: "acme/api", IssueIID: 1, IssueURL: "https://git.example.com/1", Title: "x", State: cp.TaskRunning}
	for typ, data := range cp.EventBodies() {
		set := newSchemas("#/$defs/")
		schema, err := eventSchema(set, typ, data)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range set.defs {
			d.AdditionalProperties = &jsonschema.Schema{Not: &jsonschema.Schema{}}
		}
		resolved, err := (&jsonschema.Schema{Defs: set.defs, AllOf: []*jsonschema.Schema{schema}}).Resolve(nil)
		if err != nil {
			t.Fatal(err)
		}
		fact := cp.Fact{Type: typ, Reason: "question", Sandbox: sb, Session: cp.EventSession{Name: "s1"}, Change: cp.Link{Source: "gitlab", Ref: "!1", Title: "x", URL: "https://git.example.com/2"}}
		if strings.HasPrefix(string(typ), "task.") {
			fact.Task, fact.Source = task, "gitlab"
		}
		if typ == cp.EventAuditRecorded {
			fact = cp.AuditFact(cp.AuditEntry{ID: "aud-1", ActorID: "u1", Actor: "Ana", TokenID: "tok-1", TokenName: "CI", Action: "team.create", Target: "t1", Detail: "Vendas"})
		}
		body := fact.Body("https://agentes.example.com", cp.EventPerson{ID: "u1", Name: "Ana"}, &cp.EventTeam{ID: "t1", Name: "Pagamentos"})
		if typ == cp.EventPing {
			body.Full = []byte(`{"id":"evt-1","type":"ping","version":1,"timestamp":"2026-01-01T00:00:00Z","data":{"webhook":{"id":"whk-1","name":"CI"}}}`)
			body.Hidden = body.Full
		}
		for _, raw := range [][]byte{body.Full, body.Hidden} {
			var v any
			_ = json.Unmarshal(raw, &v)
			if err := resolved.Validate(v); err != nil {
				t.Errorf("%s: %v\n%s", typ, err, raw)
			}
		}
		if resolved.Validate(map[string]any{"id": "evt-1", "type": "outro"}) == nil {
			t.Errorf("%s: o esquema não confere nada", typ)
		}
		if eventSummaries[typ] == "" {
			t.Errorf("%s sem resumo", typ)
		}
	}
}

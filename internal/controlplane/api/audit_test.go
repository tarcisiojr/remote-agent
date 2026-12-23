package api

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/auth"
)

func TestBaixarAAuditoria(t *testing.T) {
	h := newUsageHarness(t)
	ctx := context.Background()
	for _, e := range []cp.AuditEntry{
		{ActorID: h.users["ana"].ID, Actor: "=cmd|' /C calc'!A0", Action: "team.create", Target: "+t1", Detail: "-Vendas, \"Sul\"", TokenID: "tok-1", TokenName: "@CI"},
		{ActorID: h.users["ana"].ID, Actor: "Ana", Action: "task.instruction", Target: "t2", Detail: "texto digitado"},
	} {
		if err := h.store.AppendAudit(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	base := h.ts.URL + "/api/v1/audit/export"
	for id, want := range map[*auth.Identity]int{&ana: 403, &leo: 403, &aud: 200, &ops: 200} {
		if status, body := do(t, h.login(t, *id), http.MethodGet, base+"?format=csv", "", nil); status != want {
			t.Errorf("%s: %d %s", id.Subject, status, body)
		}
	}
	c := h.login(t, aud)
	for query, want := range map[string]int{
		"": 400, "?format=xml": 400, "?format=csv&format=jsonl": 400, "?format=csv&_limit=1": 400, "?format=csv&_cursor=x": 400, "?format=csv&_sort=at": 400,
		"?format=csv&nada=1": 400, "?format=csv&action=team.create": 200,
	} {
		if status, body := do(t, c, http.MethodGet, base+query, "", nil); status != want {
			t.Errorf("%q: %d %s", query, status, body)
		}
	}
	resp, err := c.Get(base + "?format=csv&action=team.create")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	rows, err := csv.NewReader(resp.Body).ReadAll()
	if err != nil || len(rows) != 2 || len(rows[1]) != len(auditColumns) || resp.Header.Get("Cache-Control") != "no-store" || !strings.HasPrefix(resp.Header.Get("Content-Disposition"), "attachment;") {
		t.Fatalf("%q %v %v", rows, err, resp.Header)
	}
	for i, cell := range rows[1] {
		if strings.ContainsAny(cell[:min(1, len(cell))], "=+-@\t\r") {
			t.Errorf("a planilha executaria %s: %q", auditColumns[i], cell)
		}
	}
	status, body := do(t, c, http.MethodGet, base+"?format=jsonl", "", nil)
	if status != http.StatusOK || strings.Contains(body, "texto digitado") {
		t.Errorf("%d %s", status, body)
	}
	lines := strings.Split(strings.TrimSpace(body), "\n")
	for _, line := range lines {
		var e cp.WebhookEvent
		if json.Unmarshal([]byte(line), &e) != nil || e.Type != cp.EventAuditRecorded || e.ID == "" {
			t.Errorf("linha: %s", line)
		}
	}
	// Um token só lê com o escopo próprio, e nunca com o de ler a auditoria.
	for scope, want := range map[cp.Scope]int{cp.AuditExport: 200, cp.AuditRead: 403} {
		if status, body := do(t, http.DefaultClient, http.MethodGet, base+"?format=csv", "", bearer(issue(t, h.store, h.users["aud"], scope))); status != want {
			t.Errorf("token com %s: %d %s", scope, status, body)
		}
	}
}

// O arquivo cortado no meio não passa por inteiro.
func TestDownloadCortado(t *testing.T) {
	h := newFaultyHarness(t)
	db := h.db
	for range 1000 { // uma página cheia: a exportação volta ao banco
		if err := db.AppendAudit(context.Background(), cp.AuditEntry{Actor: "Ana", Action: "team.create"}); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(2 * time.Millisecond)
	c := h.login(t, ops)
	db.FailAfter("PageAudit", 1)
	// Numa conexão reaproveitada, o cliente do Go repete sozinho o GET que caiu.
	c.Transport = &http.Transport{DisableKeepAlives: true}
	resp, err := c.Get(h.ts.URL + "/api/v1/audit/export?format=jsonl")
	if err != nil {
		return // caiu antes do cabeçalho: também não há arquivo
	}
	defer func() { _ = resp.Body.Close() }()
	if body, err := io.ReadAll(resp.Body); err == nil {
		t.Errorf("status %d, %d bytes, e a leitura terminou sem erro", resp.StatusCode, len(body))
	}
}

func TestPrazosPelaAPI(t *testing.T) {
	h := newHarness(t)
	c, url := h.login(t, ops), h.ts.URL+"/api/v1/retention"
	for name, r := range map[string]struct {
		method, path, body string
		want               int
	}{
		"campo que faltou":          {"PUT", "", `{"auditDays":0,"taskDays":0,"revision":0}`, 422},
		"sem a revisão":             {"PUT", "", `{"auditDays":0,"taskDays":0,"usageDays":0}`, 422},
		"prévia sem um campo":       {"POST", "/preview", `{"auditDays":0}`, 422},
		"campo desconhecido":        {"PUT", "", `{"auditDays":0,"taskDays":0,"usageDays":0,"revision":0,"x":1}`, 400},
		"corpo ruim na prévia":      {"POST", "/preview", `{`, 400},
		"prazo menor sem confirmar": {"PUT", "", `{"auditDays":200,"taskDays":0,"usageDays":400,"revision":0}`, 422},
		"revisão errada":            {"PUT", "", `{"auditDays":200,"taskDays":0,"usageDays":400,"revision":7,"confirm":true}`, 409},
		"prévia":                    {"POST", "/preview", `{"auditDays":200,"taskDays":0,"usageDays":400}`, 200},
	} {
		if status, body := do(t, c, r.method, url+r.path, r.body, csrf); status != r.want {
			t.Errorf("%s: %d %s", name, status, body)
		}
	}
	if status, body := do(t, c, "PUT", url, `{"auditDays":200,"taskDays":30,"usageDays":400,"revision":0,"confirm":true}`, csrf); status != http.StatusNoContent {
		t.Fatalf("%d %s", status, body)
	}
	if status, body := do(t, c, "GET", url, "", nil); status != http.StatusOK || !strings.Contains(body, `"retention":{"auditDays":200,"taskDays":30,"usageDays":400,"revision":1}`) {
		t.Errorf("%d %s", status, body)
	}
}

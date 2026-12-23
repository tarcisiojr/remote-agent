package api

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
)

const priceJSON = `{"currency":%q,"cpuHour":1000000,"gbHour":500000,"timeZone":"UTC"%s}`

func (h usageHarness) send(t *testing.T, c *http.Client, method, path, body string) (int, string) {
	t.Helper()
	return do(t, c, method, h.ts.URL+"/api/v1"+path, body, csrf)
}

func (h usageHarness) price(t *testing.T, currency string) {
	t.Helper()
	if status, body := h.send(t, h.login(t, ops), "PUT", "/budgets/price", fmt.Sprintf(priceJSON, currency, "")); status != http.StatusNoContent {
		t.Fatalf("preço: %d %s", status, body)
	}
}

// Sem configurar nada, a resposta e o arquivo são os de antes: os campos do JSON
// estão em TestOUsoNaoDizDeQuemEh.
func TestSemPrecoNaoHaCusto(t *testing.T) {
	h := newUsageHarness(t)
	c := h.login(t, ops)
	if _, file := h.get(t, c, "/export?scope=organization"); strings.Contains(file, "custo") || strings.Contains(file, "moeda") {
		t.Errorf("arquivo: %s", file)
	}
	if status, body := h.send(t, c, "GET", "/budgets", ""); status != 200 || strings.Contains(body, "price") || strings.Contains(body, "spent") || strings.Contains(body, "amount") {
		t.Errorf("orçamentos: %d %s", status, body)
	}
}

func TestCustoNoUso(t *testing.T) {
	h := newUsageHarness(t)
	h.price(t, "=1+1")
	c := h.login(t, ops)
	_, body := h.get(t, c, "?scope=organization")
	v := decodeUsage(t, body)
	// t1: 4 vCPU·h e 8 GB·h; pessoal: 1 e 2.
	if v.Currency != "=1+1" || *v.Totals.Cost/1e4 != 1000 || *v.Teams[0].Cost/1e4 != 800 || *v.Teams[1].Cost/1e4 != 200 || v.Days[0].Cost == nil || *v.Days[0].Cost != 0 {
		t.Errorf("custos: %s", body)
	}
	var raw any
	if err := json.Unmarshal([]byte(body), &raw); err != nil {
		t.Fatal(err)
	}
	keys := map[string]bool{}
	keysOf(raw, keys)
	if !keys["cost"] || !keys["currency"] || len(keys) != 36 { // os 34 de sempre
		t.Errorf("campos: %v", slices.Sorted(maps.Keys(keys)))
	}
	_, body = h.get(t, h.login(t, ana), "?scope=me")
	if v := decodeUsage(t, body); *v.Totals.Cost/1e4 != 800 {
		t.Errorf("o próprio: %s", body)
	}
	// No arquivo, as colunas novas vêm no fim, e a moeda não vira fórmula.
	_, file := h.get(t, c, "/export?scope=organization")
	rows, err := csv.NewReader(strings.NewReader(file)).ReadAll()
	if err != nil || !slices.Equal(rows[0], append(slices.Clone(usageColumns), "custo", "moeda")) {
		t.Fatalf("arquivo: %v %v", rows, err)
	}
	for i, cost := range []string{"8.00", "2.00"} {
		if got := rows[i+1][len(usageColumns):]; !slices.Equal(got, []string{cost, "'=1+1"}) {
			t.Errorf("linha %d: %v", i+1, got)
		}
	}
}

// O arquivo corta os centavos incompletos, como a tela: os dois dizem o mesmo valor.
func TestCustoDoArquivoNaoArredonda(t *testing.T) {
	for cost, want := range map[int64]string{0: "0.00", 9_999: "0.00", 1_239_999: "1.23", 1_004_375_000: "1004.37", 1<<53 - 1: "9007199254.74"} {
		view := cp.UsageView{Scope: cp.UsageMine, Currency: "BRL"}
		view.Totals.Cost = &cost
		rows, err := csv.NewReader(strings.NewReader(string(usageCSV(view)))).ReadAll()
		if err != nil || rows[1][len(usageColumns)] != want {
			t.Errorf("%d: %v %v, esperado %s", cost, rows, err, want)
		}
	}
}

func TestPrecoEOrcamentoPelaAPI(t *testing.T) {
	h := newUsageHarness(t)
	admin := h.login(t, ops)
	for name, tt := range map[string]struct {
		path, body string
		status     int
		code       string
	}{
		"sem preço":      {"/teams/t1/budget", `{"amount":5000000}`, 422, "validation_failed"},
		"preço zerado":   {"/budgets/price", `{"currency":"BRL","timeZone":"UTC"}`, 422, "validation_failed"},
		"fração":         {"/budgets/price", `{"currency":"BRL","cpuHour":0.5,"timeZone":"UTC"}`, 400, "invalid_request"},
		"campo a mais":   {"/budgets/price", `{"currency":"BRL","cpuHour":1,"timeZone":"UTC","x":1}`, 400, "invalid_request"},
		"corpo quebrado": {"/teams/t1/budget", `{`, 400, "invalid_request"},
	} {
		if status, body := h.send(t, admin, "PUT", tt.path, tt.body); status != tt.status || !strings.Contains(body, tt.code) {
			t.Errorf("%s: %d %s", name, status, body)
		}
	}
	h.price(t, "BRL")
	if status, body := h.send(t, admin, "PUT", "/teams/t1/budget", `{"amount":10000000}`); status != http.StatusNoContent {
		t.Fatalf("%d %s", status, body)
	}
	if status, body := h.send(t, admin, "PUT", "/teams/t9/budget", `{"amount":1}`); status != http.StatusNotFound {
		t.Errorf("time inexistente: %d %s", status, body)
	}
	var all cp.Budgets
	_, body := h.send(t, h.login(t, aud), "GET", "/budgets", "")
	if err := json.Unmarshal([]byte(body), &all); err != nil || all.Price.Currency != "BRL" || len(all.Teams) != 2 {
		t.Fatalf("auditor: %s", body)
	}
	for _, row := range all.Teams {
		if (row.TeamID == "t1") != (row.Amount != nil) || row.Spent == nil {
			t.Errorf("só t1 tem orçamento, e os dois têm gasto: %s", body)
		}
	}
	// O maintainer vê o do time dele, e só ele.
	keeper := h.login(t, leo)
	if status, body := h.send(t, keeper, "GET", "/teams/t1/budget", ""); status != 200 || !strings.Contains(body, `"amount":10000000`) {
		t.Errorf("maintainer: %d %s", status, body)
	}
	if status, _ := h.send(t, keeper, "GET", "/teams/t2/budget", ""); status != http.StatusNotFound {
		t.Errorf("outro time: %d", status)
	}
	if status, body := h.send(t, admin, "PUT", "/budgets/price", fmt.Sprintf(priceJSON, "USD", "")); status != http.StatusConflict || !strings.Contains(body, `"currency_change"`) || !strings.Contains(body, "1 time tem") {
		t.Errorf("trocar a moeda: %d %s", status, body)
	}
	if status, body := h.send(t, admin, "PUT", "/budgets/price", fmt.Sprintf(priceJSON, "USD", `,"confirmCurrency":true`)); status != http.StatusNoContent {
		t.Errorf("confirmada: %d %s", status, body)
	}
	for _, path := range []string{"/teams/t1/budget", "/budgets/price"} {
		if status, body := h.send(t, admin, "DELETE", path, ""); status != http.StatusNoContent {
			t.Errorf("%s: %d %s", path, status, body)
		}
	}
	if _, body := h.send(t, admin, "GET", "/budgets", ""); strings.Contains(body, "amount") || strings.Contains(body, "price") {
		t.Errorf("depois de remover: %s", body)
	}
}

// Quem pode por ser administrador não pode com um token, nem com todos os escopos.
func TestTokenNaoMudaAVerba(t *testing.T) {
	h := newUsageHarness(t)
	h.price(t, "BRL")
	token := bearer(issue(t, h.store, h.users["ops"], cp.Scopes...))
	for _, call := range [][3]string{{"PUT", "/teams/t1/budget", `{"amount":1}`}, {"DELETE", "/teams/t1/budget", ""}, {"PUT", "/budgets/price", fmt.Sprintf(priceJSON, "BRL", "")}, {"DELETE", "/budgets/price", ""}} {
		if status, body := do(t, http.DefaultClient, call[0], h.ts.URL+"/api/v1"+call[1], call[2], token); status != http.StatusForbidden {
			t.Errorf("%s %s: %d %s", call[0], call[1], status, body)
		}
	}
	if status, _ := do(t, http.DefaultClient, "GET", h.ts.URL+"/api/v1/budgets", "", token); status != 200 {
		t.Errorf("ler: %d", status)
	}
	if p, _ := h.store.UsagePrice(context.Background()); p == nil {
		t.Error("o preço continua")
	}
}

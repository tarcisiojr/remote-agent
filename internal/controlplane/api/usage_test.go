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
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/auth"
	"remote-agents/internal/controlplane/authorship"
)

var (
	leo = auth.Identity{Subject: "leo", Email: "leo@x.com", Name: "Leo", Role: cp.RoleDev}
	aud = auth.Identity{Subject: "aud", Email: "aud@x.com", Name: "Aud", Role: cp.RoleAuditor}
)

// usageHarness tem o time t1, com Ana (membro) e Leo (maintainer), o time t2, de
// ninguém, e 2 h de uso da Ana em t1 e 1 h da Bia sem time.
type usageHarness struct {
	harness
	users map[string]cp.User
}

func newUsageHarness(t *testing.T) usageHarness {
	t.Helper()
	ctx := context.Background()
	h := usageHarness{newHarness(t), map[string]cp.User{}}
	for _, id := range []auth.Identity{ana, bia, ops, leo, aud} {
		h.users[id.Subject] = person(t, h.store, id)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	for id, name := range map[string]string{"t1": "=1+1", "t2": `Vendas, "Sul"`} {
		must(h.store.CreateTeam(ctx, cp.Team{ID: id, Name: name, Policy: cp.Unrestricted}))
	}
	must(h.store.AddMember(ctx, "t1", h.users["ana"].ID, cp.TeamMember))
	must(h.store.AddMember(ctx, "t1", h.users["leo"].ID, cp.TeamMaintainer))
	must(h.store.CreateSandbox(ctx, cp.Sandbox{ID: "sbx-segredo", OwnerID: h.users["ana"].ID, TeamID: "t1", Title: "Título secreto", RepoURL: "https://git.example.com/acme/secreto.git", Blueprint: "linux-claude", State: cp.StateRunning, CPUs: 2, MemoryMB: 4096}, cp.Quota{}))
	must(h.store.PutSessionMark(ctx, cp.SessionMark{SandboxID: "sbx-segredo", Session: "sessão secreta", Mark: authorship.Mark{Agent: "Agente A", Mode: authorship.Assisted}}))
	h.store.ElapseUsage(time.Hour)
	must(h.store.CreateSandbox(ctx, cp.Sandbox{ID: "sbx-bia", OwnerID: h.users["bia"].ID, Blueprint: "linux-claude", State: cp.StateRunning, CPUs: 1, MemoryMB: 2048}, cp.Quota{}))
	h.store.ElapseUsage(time.Hour)
	must(h.store.DeleteSandbox(ctx, "sbx-segredo"))
	must(h.store.DeleteSandbox(ctx, "sbx-bia"))
	return h
}

func (h usageHarness) get(t *testing.T, c *http.Client, path string) (int, string) {
	t.Helper()
	return do(t, c, http.MethodGet, h.ts.URL+"/api/v1/usage"+path, "", nil)
}

func TestQuemVeCadaUso(t *testing.T) {
	h := newUsageHarness(t)
	const missing, denied = http.StatusNotFound, http.StatusForbidden
	want := map[string][4]int{ // o próprio, o time t1, o time t2 e a organização
		"ana": {200, missing, missing, denied},
		"bia": {200, missing, missing, denied},
		"leo": {200, 200, missing, denied},
		"aud": {200, 200, 200, 200},
		"ops": {200, 200, 200, 200},
	}
	queries := [4]string{"?scope=me", "?scope=team&teamId=t1", "?scope=team&teamId=t2", "?scope=organization"}
	for _, id := range []auth.Identity{ana, bia, leo, aud, ops} {
		c := h.login(t, id)
		token := bearer(issue(t, h.store, h.users[id.Subject], cp.UsageRead))
		for i, q := range queries {
			for _, path := range []string{"", "/export"} {
				if status, body := h.get(t, c, path+q); status != want[id.Subject][i] {
					t.Errorf("%s em %s%s: %d %s", id.Subject, path, q, status, body)
				}
				if status, body := do(t, http.DefaultClient, http.MethodGet, h.ts.URL+"/api/v1/usage"+path+q, "", token); status != want[id.Subject][i] {
					t.Errorf("%s, com token, em %s%s: %d %s", id.Subject, path, q, status, body)
				}
			}
		}
	}
	if status, _ := h.get(t, h.login(t, ops), "?scope=team&teamId=nenhum"); status != missing {
		t.Errorf("time que não existe: %d", status)
	}
	others := slices.DeleteFunc(slices.Clone(cp.Scopes), func(s cp.Scope) bool { return s == cp.UsageRead })
	token := bearer(issue(t, h.store, h.users["ops"], others...))
	if status, body := do(t, http.DefaultClient, http.MethodGet, h.ts.URL+"/api/v1/usage", "", token); status != denied || !strings.Contains(body, "usage:read") {
		t.Errorf("sem o escopo: %d %s", status, body)
	}
}

func decodeUsage(t *testing.T, body string) cp.UsageView {
	t.Helper()
	var v cp.UsageView
	if err := json.Unmarshal([]byte(body), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestNumerosDoUso(t *testing.T) {
	h := newUsageHarness(t)
	_, body := h.get(t, h.login(t, ana), "")
	v := decodeUsage(t, body)
	if v.Totals.RunSeconds/60 != 120 || v.Totals.CPUSeconds/60 != 240 || v.Totals.Sessions.Assisted != 1 || v.Totals.ActivePeople != nil || len(v.Days) != 30 || v.Teams != nil {
		t.Errorf("da Ana: %s", body)
	}
	_, body = h.get(t, h.login(t, leo), "")
	if v := decodeUsage(t, body); v.Totals.RunSeconds != 0 || v.Totals.Sessions.Total != 0 {
		t.Errorf("do Leo, que não usou: %s", body)
	}
	// A resposta do time não traz os dias.
	_, body = h.get(t, h.login(t, leo), "?scope=team&teamId=t1")
	if v := decodeUsage(t, body); v.TeamName != "=1+1" || *v.Totals.ActivePeople != 1 || v.Days != nil || v.Teams != nil {
		t.Errorf("do time: %s", body)
	}
	_, body = h.get(t, h.login(t, ops), "?scope=organization")
	v = decodeUsage(t, body)
	if len(v.Teams) != 2 || v.Teams[0].TeamID != "t1" || v.Teams[1].Kind != cp.UsageRowPersonal || *v.Totals.ActivePeople != 2 || v.Totals.RunSeconds/60 != 180 || len(v.Days) != 30 {
		t.Errorf("da organização: %s", body)
	}
	// Antes de medir, tudo é zero, e a resposta diz desde quando se mede.
	_, body = h.get(t, h.login(t, ops), "?scope=organization&from=2020-01-01&to=2020-01-31")
	if v := decodeUsage(t, body); v.Totals.RunSeconds != 0 || v.MeasuredSince.IsZero() || len(v.Teams) != 0 || len(v.Days) != 31 {
		t.Errorf("antes de medir: %s", body)
	}
}

// Uma planilha pode separar por ponto e vírgula ou tab: entre aspas, o nome fica numa
// célula só.
func TestNomeDeTimeNaoViraFormula(t *testing.T) {
	for name, want := range map[string]string{
		"x;=1+1": `"x;=1+1",`, "x\t=1+1": "\"x\t=1+1\",", "x\n=1+1": "\"x\n=1+1\",", `x";=1+1`: `"x"";=1+1",`, "@soma": `"'@soma",`,
	} {
		file := string(usageCSV(cp.UsageView{Scope: cp.UsageTeam, TeamName: name}))
		if _, row, _ := strings.Cut(file, "\n"); !strings.HasPrefix(row, want) {
			t.Errorf("%q: %q", name, row)
		}
		if rows, err := csv.NewReader(strings.NewReader(file)).ReadAll(); err != nil || len(rows) != 2 || len(rows[1]) != len(usageColumns) {
			t.Errorf("%q: %v %v", name, rows, err)
		}
	}
}

// keysOf são os nomes de todos os campos do JSON.
func keysOf(v any, into map[string]bool) {
	switch v := v.(type) {
	case map[string]any:
		for k, inner := range v {
			into[k] = true
			keysOf(inner, into)
		}
	case []any:
		for _, inner := range v {
			keysOf(inner, into)
		}
	}
}

// A lista é fechada: um campo novo passa por aqui antes de sair na resposta.
func TestOUsoNaoDizDeQuemEh(t *testing.T) {
	h := newUsageHarness(t)
	c := h.login(t, ops)
	_, body := h.get(t, c, "?scope=organization")
	var raw any
	if err := json.Unmarshal([]byte(body), &raw); err != nil {
		t.Fatal(err)
	}
	keys := map[string]bool{}
	keysOf(raw, keys)
	want := []string{
		"active", "activePeople", "agent", "assisted", "autonomous", "byAgent", "byKind", "canceled", "count", "cpuSeconds", "date", "days", "done", "failed", "from",
		"kind", "measuredSince", "memoryMbSeconds", "name", "person", "reserve", "runSeconds", "scope", "sessions", "stopped", "task", "tasks", "teamId",
		"teams", "timeZone", "to", "total", "totals", "unknownResources",
	}
	if got := slices.Sorted(maps.Keys(keys)); !slices.Equal(got, want) {
		t.Errorf("campos: %v", got)
	}
	_, file := h.get(t, c, "/export?scope=organization")
	for _, text := range []string{body, file} {
		for _, secret := range []string{h.users["ana"].ID, h.users["bia"].ID, "Ana", "Bia", "@x.com", "sbx-", "secret", "acme"} {
			if strings.Contains(text, secret) {
				t.Errorf("%q aparece em %s", secret, text)
			}
		}
	}
}

func TestArquivoDoUso(t *testing.T) {
	h := newUsageHarness(t)
	ctx := context.Background()
	c := h.login(t, ops)
	export := func(c *http.Client, q string) (*http.Response, [][]string) {
		t.Helper()
		resp, err := c.Get(h.ts.URL + "/api/v1/usage/export" + q)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		rows, err := csv.NewReader(resp.Body).ReadAll()
		if err != nil {
			t.Fatal(err)
		}
		return resp, rows
	}
	// Um time com vírgula e aspas também usa.
	if err := h.store.AddMember(ctx, "t2", h.users["bia"].ID, cp.TeamMember); err != nil {
		t.Fatal(err)
	}
	if err := h.store.CreateSandbox(ctx, cp.Sandbox{ID: "sbx-3", OwnerID: h.users["bia"].ID, TeamID: "t2", Blueprint: "linux-claude", State: cp.StateRunning, CPUs: 1, MemoryMB: 1024}, cp.Quota{}); err != nil {
		t.Fatal(err)
	}
	h.store.ElapseUsage(90 * time.Minute)
	if err := h.store.DeleteSandbox(ctx, "sbx-3"); err != nil {
		t.Fatal(err)
	}
	resp, rows := export(c, "?scope=organization")
	today := time.Now().UTC()
	name := fmt.Sprintf(`attachment; filename="uso_%s_%s.csv"`, today.AddDate(0, 0, -29).Format(time.DateOnly), today.Format(time.DateOnly))
	if resp.Header.Get("Content-Type") != "text/csv; charset=utf-8" || resp.Header.Get("Content-Disposition") != name {
		t.Errorf("cabeçalhos: %v", resp.Header)
	}
	if len(rows) != 4 || !slices.Equal(rows[0], usageColumns) {
		t.Fatalf("arquivo: %v", rows)
	}
	if rows[1][0] != "'=1+1" || rows[2][0] != `Vendas, "Sul"` || rows[3][0] != "Pessoal" {
		t.Errorf("grupos: %q %q %q", rows[1][0], rows[2][0], rows[3][0])
	}
	if got := rows[1][13:]; !slices.Equal(got, []string{"2.00", "2.00", "0.00", "0.00", "4.00", "8.00"}) {
		t.Errorf("horas: %v", got)
	}
	if err := h.store.DeleteTeam(ctx, "t2"); err != nil {
		t.Fatal(err)
	}
	if _, rows := export(c, "?scope=organization"); rows[3][0] != "Times apagados" || rows[3][13] != "1.50" {
		t.Errorf("sem o time: %v", rows)
	}
	if _, rows := export(h.login(t, leo), "?scope=team&teamId=t1"); len(rows) != 2 || rows[1][0] != "'=1+1" || rows[1][4] != "1" {
		t.Errorf("do time: %v", rows)
	}
	if _, rows := export(h.login(t, ana), "?scope=me"); len(rows) != 2 || rows[1][0] != "Meu uso" || rows[1][4] != "" {
		t.Errorf("o próprio: %v", rows)
	}
	// Levar o uso de outros fica na auditoria; o próprio, não.
	page, err := h.store.PageAudit(ctx, cp.PageQuery{Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	var exports []string
	for _, a := range page {
		if a.Action == "usage.export" {
			exports = append(exports, a.Actor+" "+a.Target+" "+strings.Fields(a.Detail)[0])
		}
	}
	if want := []string{"Leo t1 alcance=team", "Ops  alcance=organization", "Ops  alcance=organization"}; !slices.Equal(exports, want) {
		t.Errorf("auditoria: %q", exports)
	}
}

func TestTextoQueViraFormula(t *testing.T) {
	for in, want := range map[string]string{
		"=1+1": "'=1+1", "+1": "'+1", "-1": "'-1", "@soma": "'@soma", "\tx": "'\tx", "\rx": "'\rx", "\nx": "'\nx", "Time": "Time", "a=1": "a=1", "": "", "É": "É",
	} {
		if got := plainCell(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}

func TestParametrosInvalidosDoUso(t *testing.T) {
	h := newUsageHarness(t)
	c := h.login(t, ops)
	for query, field := range map[string]string{
		"?from=ontem": "from", "?from=2026-01-01&to=2025-01-01": "from", "?from=2026-01-01&to=2026-04-03": "from", "?to=2026-13-01": "to",
		"?timeZone=": "timeZone", "?timeZone=Local": "timeZone", "?timeZone=../etc": "timeZone", "?days=30": "days", "?scope=me&scope=team": "scope",
		"?scope=person": "scope", "?scope=team": "teamId", "?teamId=t1": "teamId",
	} {
		for _, path := range []string{"", "/export"} {
			status, body := h.get(t, c, path+query)
			var e errorBody
			if json.Unmarshal([]byte(body), &e) != nil || status != http.StatusBadRequest || len(e.Error.Details) != 1 || e.Error.Details[0].Field != field || e.Error.Message == "" {
				t.Errorf("%s%s: %d %s", path, query, status, body)
			}
		}
	}
}

package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
)

func TestListasPelaAPI(t *testing.T) {
	s := newTeam(t, false)
	s.fresh(t)
	org, team, account := "/organization/repositories", "/teams/team-1/repositories", "/connections/con-1"
	call := func(who, method, path, body string) (int, string) {
		t.Helper()
		return do(t, s.clients[who], method, s.h.ts.URL+"/api/v1"+path, body, csrf)
	}
	for _, who := range everyone {
		for _, r := range [][3]string{{"GET", org, ""}, {"PUT", org, sameRepos}, {"POST", org + "/impact", allRepos}} {
			want := http.StatusForbidden
			if who == "admin" {
				want = http.StatusOK
			}
			if status, body := call(who, r[0], r[1], r[2]); status != want {
				t.Errorf("%s %s, %s: %d %s", r[0], r[1], who, status, body)
			}
		}
	}
	const closed = `{"all":false,"only":["gitlab.com/acme"]}`
	change := func(previous string) string {
		return `{"all":false,"only":["gitlab.com/acme"],"previous":` + previous + `}`
	}
	for _, path := range []string{org, team} {
		if status, body := call("admin", "PUT", path, change(allRepos)); status != http.StatusOK || strings.TrimSpace(body) != closed {
			t.Fatalf("%s: %d %s", path, status, body)
		}
		// Um campo ausente nunca reabre a lista.
		for body, want := range map[string]int{`{}`: 422, `{"all":true}`: 422, `{"only":[]}`: 422, `{"all":null,"only":[]}`: 422, `{`: 400, `{"all":true,"only":[],"x":1}`: 400, `{"all":false,"only":["acme"]}`: 422} {
			// O mesmo corpo, com a lista em vigor: a resposta é pelo que falta nele.
			put := strings.Replace(body, "{", `{"previous":`+closed+`,`, 1)
			if status, got := call("admin", "PUT", path, strings.Replace(put, ",}", "}", 1)); status != want {
				t.Errorf("%s com %s: %d %s", path, body, status, got)
			}
			if status, got := call("admin", "POST", path+"/impact", body); status != want {
				t.Errorf("%s/impact com %s: %d %s", path, body, status, got)
			}
		}
		// Sem dizer a lista que se viu, ou com uma que já mudou, nada é gravado.
		if status, got := call("admin", "PUT", path, allRepos); status != 422 || !strings.Contains(got, "previous") {
			t.Errorf("%s sem previous: %d %s", path, status, got)
		}
		if status, got := call("admin", "PUT", path, sameRepos); status != 409 || !strings.Contains(got, "mudou desde que você a abriu") {
			t.Errorf("%s com a lista antiga: %d %s", path, status, got)
		}
		if _, body := call("admin", "GET", path, ""); strings.TrimSpace(body) != closed {
			t.Errorf("%s mudou: %s", path, body)
		}
	}
	// Quem salva o nome e as regras, como a tela de hoje, não mexe na lista.
	call("admin", "PUT", "/organization", `{"name":"Acme"}`)
	call("admin", "PUT", "/teams/team-1", `{"name":"team-1"}`)
	for _, path := range []string{org, team} {
		if _, body := call("admin", "GET", path, ""); strings.TrimSpace(body) != closed {
			t.Errorf("%s reabriu: %s", path, body)
		}
	}
	if status, body := call("dona", "PATCH", account, `{"repositories":`+change(allRepos)+`}`); status != http.StatusOK || !strings.Contains(body, `"repositories":`+closed) {
		t.Errorf("conta: %d %s", status, body)
	}
	if status, body := call("dona", "PATCH", account, `{"name":"Outro"}`); status != http.StatusOK || !strings.Contains(body, `"repositories":`+closed) {
		t.Errorf("a conta reabriu: %d %s", status, body)
	}
	// Um pedido pela metade não fecha nem reabre a conta.
	for body, want := range map[string]int{`{}`: 422, `{"all":true}`: 422, `{"only":[]}`: 422, `{"all":true,"only":[]}`: 422, sameRepos: 409, `{"all":true,"only":[],"previous":{"all":false}}`: 422} {
		if status, got := call("dona", "PATCH", account, `{"repositories":`+body+`}`); status != want {
			t.Errorf("mudar a conta com %s: %d %s", body, status, got)
		}
	}
	for _, body := range []string{`{}`, `{"all":true}`, `{"only":[]}`} {
		if status, got := call("dona", "POST", "/connections", `{"provider":"gitlab","token":"bom","repositories":`+body+`}`); status != 422 || !strings.Contains(got, "all e only") {
			t.Errorf("conectar com %s: %d %s", body, status, got)
		}
	}
	if _, body := call("dona", "GET", "/connections", ""); !strings.Contains(body, `"repositories":`+closed) {
		t.Errorf("a conta mudou: %s", body)
	}
	for body, want := range map[string]int{allRepos: 200, `{}`: 422, `{`: 400} {
		if status, got := call("dona", "POST", account+"/repositories/impact", body); status != want {
			t.Errorf("impacto da conta com %s: %d %s", body, status, got)
		}
	}
	// A recusa tem código próprio, e o gatilho aparece parado, com o motivo.
	if status, body := call("dona", "POST", "/sandboxes", `{"blueprint":"linux-claude","repoUrl":"https://gitlab.com/g/p"}`); status != http.StatusForbidden || !strings.Contains(body, `"repository_not_allowed"`) || !strings.Contains(body, "a organização não deixa") {
		t.Errorf("criar: %d %s", status, body)
	}
	if status, body := call("dona", "GET", "/schedules", ""); status != http.StatusOK || !strings.Contains(body, `"blocked":"a organização não deixa`) {
		t.Errorf("agendamento: %d %s", status, body)
	}
	if status, body := call("dona", "GET", "/triggers", ""); status != http.StatusOK || !strings.Contains(body, `"blocked":""`) {
		t.Errorf("gatilho sem repositório: %d %s", status, body)
	}
}

func TestListasComOBancoForaDoAr(t *testing.T) {
	h := newFaultyHarness(t)
	ctx := context.Background()
	c := h.login(t, ops)
	me, _ := h.store.UpsertUser(ctx, cp.User{Subject: ops.Subject, Email: ops.Email, Name: ops.Name, Role: ops.Role})
	err := errors.Join(
		h.store.CreateTrigger(ctx, cp.Trigger{ID: "trg-1", OwnerID: me.ID, Provider: cp.ProviderGitLab, RepoURL: "https://gitlab.com/a/b", Blueprint: "linux-claude"}),
		h.store.CreateTrigger(ctx, cp.Trigger{ID: "sch-1", OwnerID: me.ID, Provider: cp.ProviderSchedule, RepoURL: "https://gitlab.com/a/b", Blueprint: "linux-claude"}),
	)
	if err != nil {
		t.Fatal(err)
	}
	h.db.Fail("OrganizationRepos")
	for _, r := range [][3]string{
		{"GET", "/organization/repositories", ""}, {"POST", "/organization/repositories/impact", allRepos},
		{"GET", "/triggers", ""}, {"GET", "/schedules", ""},
	} {
		if status, body := do(t, c, r[0], h.ts.URL+"/api/v1"+r[1], r[2], csrf); status != http.StatusInternalServerError || strings.Contains(body, "simulada") {
			t.Errorf("%s %s: %d %s", r[0], r[1], status, body)
		}
	}
	// O que já foi gravado não responde erro por não dar para conferir a lista.
	for _, r := range [][3]string{
		{"PATCH", "/triggers/trg-1", `{"instructions":"x"}`},
		{"PUT", "/schedules/sch-1", `{"name":"n","repoUrl":"https://gitlab.com/a/b","blueprint":"linux-claude","instructions":"i","cron":"0 9 * * *","timeZone":"UTC"}`},
	} {
		if status, body := do(t, c, r[0], h.ts.URL+"/api/v1"+r[1], r[2], csrf); status != http.StatusOK || !strings.Contains(body, `"blocked":""`) {
			t.Errorf("%s %s: %d %s", r[0], r[1], status, body)
		}
	}
}

func TestBuscaPelaAPI(t *testing.T) {
	h := newFullHarness(t)
	c := h.login(t, ana)
	id := connect(t, h.harness, c, `{"provider":"gitlab","token":"bom","repositories":{"all":false,"only":["acme"]}}`)
	search := func(client *http.Client, path string) (int, string) {
		t.Helper()
		return do(t, client, http.MethodGet, h.ts.URL+"/api/v1/connections/"+id+"/repositories"+path, "", nil)
	}
	status, body := search(c, "?search=a&page=2")
	var got struct {
		Items []struct {
			Name    string
			Allowed bool
		}
		NextPage *int
	}
	if err := json.Unmarshal([]byte(body), &got); err != nil || status != http.StatusOK || len(got.Items) != 2 || !got.Items[0].Allowed || got.Items[1].Allowed || got.NextPage != nil {
		t.Fatalf("%d %s", status, body)
	}
	if strings.Contains(h.logs.String(), "outro/x") {
		t.Errorf("o resultado foi para os registros: %s", h.logs)
	}
	for path, want := range map[string]int{"?page=x": 400, "?page=0": 422, "?page=1001": 422, "?teamId=alheio": 422} {
		if status, body := search(c, path); status != want {
			t.Errorf("%s: %d %s", path, status, body)
		}
	}
	if _, body := search(c, "?page=0"); !strings.Contains(body, "a página vai de 1") {
		t.Errorf("a mensagem fala da página: %s", body)
	}
	if status, _ := search(h.login(t, ops), ""); status != http.StatusNotFound {
		t.Errorf("conta alheia: %d", status)
	}
	if err := h.secrets.SetConnectionToken(context.Background(), cp.Connection{ID: id, OwnerID: "x", Provider: "gitlab", BaseURL: h.gl.URL, Username: "ana"}, "ruim"); err != nil {
		t.Fatal(err)
	}
	if status, body := search(c, ""); status != http.StatusUnprocessableEntity || !strings.Contains(body, "gitlab_rejected") {
		t.Errorf("token que não lista: %d %s", status, body)
	}
}

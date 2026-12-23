package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
)

// O robô do cadastro ao uso: o token entra uma vez e não volta em resposta,
// auditoria nem registro, nem quando o servidor de código recusa.
func TestContasDoTimePelaAPI(t *testing.T) {
	h := newFullHarness(t)
	ctx := context.Background()
	member, admin := h.login(t, ana), h.login(t, ops)
	_, me := do(t, member, "GET", h.ts.URL+"/api/v1/me", "", nil)
	var who struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(me), &who); err != nil {
		t.Fatal(err)
	}
	for _, err := range []error{
		h.store.SetOrganization(ctx, cp.Organization{Name: "Acme", Policy: cp.TeamPolicy{TeamAccounts: true}}),
		h.store.CreateTeam(ctx, cp.Team{ID: "web", Name: "Web", Policy: cp.Unrestricted}), h.store.AddMember(ctx, "web", who.ID, cp.TeamMember),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	call := func(c *http.Client, method, path, body string) (int, string) {
		t.Helper()
		status, got := do(t, c, method, h.ts.URL+"/api/v1"+path, body, csrf)
		if strings.Contains(got, `"token":`) || tokenBom.MatchString(got) {
			t.Fatalf("%s %s devolveu o token: %s", method, path, got)
		}
		return status, got
	}
	const base = "/teams/web/connections"
	status, body := call(admin, "POST", base, `{"provider":"gitlab","token":"bom","name":"Robô","repositories":{"all":false,"only":["acme"]}}`)
	var created cp.Connection
	if err := json.Unmarshal([]byte(body), &created); err != nil || status != http.StatusCreated || created.TeamID != "web" {
		t.Fatalf("cadastrar: %d %s", status, body)
	}
	bot := base + "/" + created.ID
	repo := strings.Replace(h.gl.URL, "http:", "https:", 1) + "/acme/api"
	for name, r := range map[string]struct {
		c                  *http.Client
		method, path, body string
		status             int
		want, never        string
	}{
		"token recusado":         {admin, "POST", base, `{"provider":"gitlab","token":"ruim","repositories":{"all":false,"only":["acme"]}}`, 422, "gitlab_rejected", "ruim"},
		"todos sem permissão":    {admin, "POST", base, `{"provider":"gitlab","token":"bom","repositories":` + allRepos + `}`, 422, "não permite todos", ""},
		"lista, para o membro":   {member, "GET", base, "", 200, `"rules":{"enabled":true,"anyRepo":false}`, "createdBy"},
		"lista, para quem cuida": {admin, "GET", base, "", 200, `"createdBy":`, ""},
		"busca do membro":        {member, "GET", bot + "/repositories?search=o", "", 200, `"nextPage":null`, "outro/x"},
		"busca de quem cuida":    {admin, "GET", bot + "/repositories", "", 200, "outro/x", ""},
		"página ruim":            {admin, "GET", bot + "/repositories?page=x", "", 400, "invalid_parameter", ""},
		"permissões":             {admin, "GET", bot + "/permissions", "", 200, "", ""},
		"uso":                    {admin, "GET", bot + "/usage", "", 200, `{"sandboxes":[],"triggers":[`, ""},
		"impacto":                {admin, "POST", bot + "/repositories/impact", `{"all":false,"only":[]}`, 200, `"sandboxes":[]`, ""},
		"renomear":               {admin, "PATCH", bot, `{"name":"Robô da Acme"}`, 200, `"name":"Robô da Acme"`, ""},
		"corpo torto":            {admin, "PATCH", bot, `{`, 400, "invalid_request", ""},
		"pela rota pessoal":      {admin, "PATCH", "/connections/" + created.ID, `{"name":"x"}`, 404, "not_found", ""},
		"o repo usa o robô":      {member, "GET", "/connections/match?teamId=web&repoUrl=" + repo, "", 200, `"connectionId":"` + created.ID + `"`, ""},
		"gatilho com o robô": {member, "POST", "/triggers", fmt.Sprintf(`{"repoUrl":%q,"blueprint":"linux-claude","teamId":"web","connectionId":%q}`, repo, created.ID),
			412, "connection_without_commander", ""},
		"gatilho com quem comande": {member, "POST", "/triggers", fmt.Sprintf(`{"repoUrl":%q,"blueprint":"linux-claude","teamId":"web","allowedUsers":["bruno"]}`, repo),
			201, `"commanders":["bruno"]`, ""},
		"agendamento com o robô": {member, "POST", "/schedules", fmt.Sprintf(`{"name":"x","repoUrl":%q,"blueprint":"linux-claude","teamId":"web","instructions":"i","cron":"0 9 * * *","timeZone":"UTC"}`, repo),
			201, `"teamAccount":"`, ""},
	} {
		status, body := call(r.c, r.method, r.path, r.body)
		if status != r.status || !strings.Contains(body, r.want) || r.never != "" && strings.Contains(body, r.never) {
			t.Errorf("%s: %d %s", name, status, body)
		}
	}
	// Quem já usa a conta como pessoal faz o cadastro pedir confirmação.
	connect(t, h.harness, member, `{"provider":"gitlab","token":"bom"}`)
	again := `{"provider":"gitlab","token":"bom","name":"Outro","repositories":{"all":false,"only":["acme"]}%s}`
	if status, body := call(admin, "POST", base, fmt.Sprintf(again, "")); status != http.StatusConflict || !strings.Contains(body, "personal_account") {
		t.Errorf("sem confirmar: %d %s", status, body)
	}
	if status, body := call(admin, "POST", base, fmt.Sprintf(again, `,"confirm":true`)); status != http.StatusCreated {
		t.Errorf("confirmada: %d %s", status, body)
	}
	if status, _ := call(admin, "DELETE", bot, ""); status != http.StatusNoContent {
		t.Errorf("apagar: %d", status)
	}
	if status, body := call(admin, "GET", "/audit", ""); status != http.StatusOK || !strings.Contains(body, "team.connection_delete") {
		t.Errorf("auditoria: %d %s", status, body)
	}
	if tokenBom.MatchString(h.logs.String()) {
		t.Error("o token foi parar nos registros")
	}
}

// Um token de API não muda o que age com a conta do time, por nenhuma rota: seria
// usá-la. Ele para, apaga e executa o que já está configurado.
func TestTokenNaoMudaOQueUsaAContaDoTime(t *testing.T) {
	s := newTeam(t, true)
	ids := s.fresh(t)
	ctx := context.Background()
	bot, team := ids["{bot}"], ids["/teams/"]
	var targets []string
	for _, who := range []string{"dona", "maintainer"} {
		token := issue(t, s.h.store, s.users[who], cp.TriggersRead, cp.TriggersWrite, cp.SchedulesRead, cp.SchedulesWrite)
		as := func(method, path, body string) (int, string) {
			t.Helper()
			return do(t, http.DefaultClient, method, s.h.ts.URL+"/api/v1"+path, body, bearer(token))
		}
		create := func(path, body string) string {
			t.Helper()
			status, got := do(t, s.clients["dona"], "POST", s.h.ts.URL+"/api/v1"+path, body, csrf)
			var v struct{ ID, TeamAccount string }
			if err := json.Unmarshal([]byte(got), &v); err != nil || status != http.StatusCreated || v.TeamAccount != "acme-bot" {
				t.Fatalf("%s pelo navegador: %d %s", path, status, got)
			}
			return v.ID
		}
		schedule := func(change string) string {
			fields := map[string]any{"name": "n", "repoUrl": "https://gitlab.com/g/p", "blueprint": "linux-claude", "teamId": team, "instructions": "i", "cron": "0 9 * * *", "timeZone": "UTC", "permissionMode": "bypassPermissions"}
			if err := json.Unmarshal([]byte(change), &fields); err != nil {
				t.Fatal(err)
			}
			body, _ := json.Marshal(fields)
			return string(body)
		}
		trg := "/triggers/" + create("/triggers", `{"repoUrl":"https://gitlab.com/g/p","blueprint":"linux-claude","teamId":"`+team+`","connectionId":"`+bot+`","allowedUsers":["bruno","acme-bot"]}`)
		sch := "/schedules/" + create("/schedules", schedule(`{"connectionId":"`+bot+`"}`))
		targets = append(targets, sch[len("/schedules/"):])
		flow := `{"boardId":"1","stages":{"queue":"label:Fila"}}`
		type call struct{ method, path, body string }
		denied := []call{
			{"PATCH", trg, `{"instructions":"outra"}`}, {"PATCH", trg, `{"warm":1}`}, {"PATCH", trg, `{"agent":""}`}, {"PATCH", trg, `{"listen":"all"}`},
			{"PUT", sch, schedule(`{"instructions":"outra"}`)}, {"PUT", sch, schedule(`{"name":"outro"}`)}, {"PUT", sch, schedule(`{"cron":"0 8 * * *"}`)}, {"PUT", sch, schedule(`{"timeZone":"America/Sao_Paulo"}`)},
			{"PUT", sch, schedule(`{"paused":true,"instructions":"outra"}`)},
		}
		if who == "dona" { // o resto só quem é dono poderia, pelo navegador
			denied = append(denied, call{"PATCH", trg, `{"allowedUsers":["x"]}`}, call{"PATCH", trg, `{"connectionId":"` + ids["/connections/"] + `"}`},
				call{"PUT", sch, schedule(`{"repoUrl":"https://gitlab.com/g/outro"}`)}, call{"PUT", sch, schedule(`{"teamId":""}`)}, call{"PUT", sch, schedule(`{"permissionMode":"plan"}`)},
				call{"PUT", sch, schedule(`{"connectionId":"` + ids["/connections/"] + `"}`)},
				call{"GET", trg + "/boards", ""}, call{"POST", trg + "/flow/check", flow}, call{"PUT", trg + "/flow", flow}, call{"DELETE", trg + "/flow", ""})
		}
		before := s.stored(t, trg, sch)
		for _, c := range denied {
			if status, got := as(c.method, c.path, c.body); status != http.StatusForbidden || !strings.Contains(got, "token_not_allowed") {
				t.Errorf("%s: %s %s %s: %d %s", who, c.method, c.path, c.body, status, got)
			}
		}
		if after := s.stored(t, trg, sch); after != before {
			t.Errorf("%s: mudou:\n%s\n%s", who, before, after)
		}
		for _, path := range []string{"/triggers", "/schedules"} {
			if status, got := as("GET", path, ""); status != http.StatusOK || strings.Contains(got, "teamAccount") || strings.Contains(got, "ignoredUsers") {
				t.Errorf("%s: o token vê a conta do time em %s: %d %s", who, path, status, got)
			}
		}
		if who == "dona" {
			if status, got := as("POST", sch+"/run", ""); status != http.StatusAccepted {
				t.Errorf("executar: %d %s", status, got)
			}
			s.h.auto.Wait()
		}
		if status, got := as("PUT", sch, schedule(`{"paused":true}`)); status != http.StatusOK || strings.Contains(got, "teamAccount") {
			t.Errorf("%s: pausar: %d %s", who, status, got)
		}
		if status, got := as("PUT", sch, schedule(`{}`)); status != http.StatusForbidden {
			t.Errorf("%s: religar: %d %s", who, status, got)
		}
		s.h.db.Fail("GetConnection")
		if status, got := as("PATCH", trg, `{"instructions":"outra"}`); status < 500 {
			t.Errorf("%s: sem saber de quem é a conta: %d %s", who, status, got)
		}
		s.h.db.Fail()
		for _, path := range []string{trg, sch} {
			if status, got := as("DELETE", path, ""); status != http.StatusNoContent {
				t.Errorf("%s: apagar %s: %d %s", who, path, status, got)
			}
		}
	}
	audit, err := s.h.store.TargetAudit(ctx, targets, 200)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]int{}
	for _, e := range audit {
		seen[e.Action]++
		if (e.Action == "schedule.create" || e.Action == "schedule.update") && !strings.Contains(e.Detail, " do time "+team) {
			t.Errorf("a auditoria não diz que a conta é do time: %+v", e)
		}
	}
	if seen["schedule.create"] != 2 || seen["schedule.update"] != 2 {
		t.Errorf("auditoria: %v", seen)
	}
}

// stored é o que o banco guarda dos dois, para comparar.
func (s *team) stored(t *testing.T, paths ...string) string {
	t.Helper()
	var out []cp.Trigger
	for _, p := range paths {
		tr, err := s.h.store.GetTrigger(context.Background(), p[strings.LastIndex(p, "/")+1:])
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, tr)
	}
	body, _ := json.Marshal(out)
	return string(body)
}

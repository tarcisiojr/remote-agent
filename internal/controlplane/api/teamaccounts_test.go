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
		if strings.Contains(got, `"token"`) || tokenBom.MatchString(got) {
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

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

func personID(t *testing.T, h fullHarness, c *http.Client) string {
	t.Helper()
	_, me := do(t, c, "GET", h.ts.URL+"/api/v1/me", "", nil)
	var who struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(me), &who); err != nil {
		t.Fatal(err)
	}
	return who.ID
}

// Os nomes escolhidos são da dona: maintainer, administração e tokens só veem o modo.
func TestSoADonaVeOsNomesEscolhidos(t *testing.T) {
	h := newFullHarness(t)
	ctx := context.Background()
	member, admin := h.login(t, ana), h.login(t, ops)
	who, boss := personID(t, h, member), personID(t, h, admin)
	if err := h.store.CreateTeam(ctx, cp.Team{ID: "web", Name: "Web", Policy: cp.Unrestricted}); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(h.store.AddMember(ctx, "web", who, cp.TeamMember), h.store.AddMember(ctx, "web", boss, cp.TeamMaintainer)); err != nil {
		t.Fatal(err)
	}
	const chosen = `"variables":{"mode":"named","names":["CHAVE_DA_ANA"]}`
	for _, c := range []struct{ list, body, edit string }{
		{"/triggers", `{"repoUrl":"https://gitlab.com/g/p","blueprint":"linux-claude","teamId":"web",` + chosen + `}`, `{"variables":{"mode":"none"}}`},
		{"/schedules", `{"name":"Diária","repoUrl":"https://gitlab.com/g/p","blueprint":"linux-claude","teamId":"web","instructions":"x","cron":"0 9 * * *","timeZone":"UTC",` + chosen + `}`, ""},
	} {
		if status, got := do(t, member, "POST", h.ts.URL+"/api/v1"+c.list, c.body, csrf); status != 201 || !strings.Contains(got, `"variablesMode":"named"`) {
			t.Fatalf("%s: %d %s", c.list, status, got)
		}
		if _, got := do(t, member, "GET", h.ts.URL+"/api/v1"+c.list, "", nil); !strings.Contains(got, "CHAVE_DA_ANA") {
			t.Errorf("%s, a dona: %s", c.list, got)
		}
		_, got := do(t, admin, "GET", h.ts.URL+"/api/v1"+c.list, "", nil)
		if strings.Contains(got, "CHAVE_DA_ANA") || !strings.Contains(got, `"variablesMode":"named"`) {
			t.Errorf("%s, a administração: %s", c.list, got)
		}
		if c.edit == "" {
			continue
		}
		var list struct {
			Results []struct {
				ID string `json:"id"`
			} `json:"results"`
		}
		_ = json.Unmarshal([]byte(got), &list)
		if len(list.Results) != 1 {
			t.Fatalf("%s", got)
		}
		if status, got := do(t, admin, "PATCH", h.ts.URL+"/api/v1"+c.list+"/"+list.Results[0].ID, c.edit, csrf); status != 404 {
			t.Errorf("a administração mudou a escolha: %d %s", status, got)
		}
		if status, got := do(t, member, "PATCH", h.ts.URL+"/api/v1"+c.list+"/"+list.Results[0].ID, c.edit, csrf); status != 200 || !strings.Contains(got, `"variablesMode":"none"`) {
			t.Errorf("a dona: %d %s", status, got)
		}
	}
}

// O agente recebe um erro claro, com o nome que pediu, e a dona libera por ele.
func TestPedidoDeVariavelNumaTarefa(t *testing.T) {
	h := newFullHarness(t)
	ctx := context.Background()
	member := h.login(t, ana)
	sb, err := h.svc.CreateSandbox(ctx, mustUser(t, h.store, personID(t, h, member)), cp.CreateSandboxRequest{Blueprint: "linux-claude", Auto: true})
	if err != nil {
		t.Fatal(err)
	}
	h.svc.Wait()
	path := h.ts.URL + "/api/v1/sandboxes/" + sb.ID + "/variables"
	tools := connectSession(t, h.ts.URL, sb.ID, "s1")
	ask := func() string {
		out, failed := callTool(t, tools, "request_secret", map[string]any{"name": "STRIPE_KEY", "reason": "testes"})
		if failed {
			t.Fatal(out)
		}
		return out
	}
	if out := ask(); !strings.Contains(out, "pedida") || !strings.Contains(out, "STRIPE_KEY") {
		t.Errorf("o pedido: %s", out)
	}
	if status, got := do(t, member, "PUT", path+"/STRIPE_KEY", "", csrf); status != 204 {
		t.Fatalf("liberar: %d %s", status, got)
	}
	if _, got := do(t, member, "GET", path, "", nil); !strings.Contains(got, `"freed":["STRIPE_KEY"]`) {
		t.Errorf("a tela: %s", got)
	}
	if status, _ := do(t, member, "PUT", path+"/PATH", "", csrf); status != 422 {
		t.Errorf("nome reservado: %d", status)
	}
	if status, _ := do(t, member, "DELETE", path+"/STRIPE_KEY", "", csrf); status != 204 {
		t.Errorf("desfazer: %d", status)
	}
	if err := h.store.SetOrganization(ctx, cp.Organization{Name: "Acme", Policy: cp.TeamPolicy{Sandbox: cp.SandboxRules{TaskVariables: new(false)}}}); err != nil {
		t.Fatal(err)
	}
	if out := ask(); !strings.Contains(out, "recusada") {
		t.Errorf("com a regra fechada: %s", out)
	}
	if status, _ := do(t, member, "PUT", path+"/STRIPE_KEY", "", csrf); status != 422 {
		t.Errorf("liberar contra a regra: %d", status)
	}
}

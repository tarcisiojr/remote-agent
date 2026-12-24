package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"

	cp "remote-agents/internal/controlplane"
)

const fixPlaybook = `{"name":"Corrigir","text":"Corrija {{defeito}}.","fields":[{"key":"defeito","label":"Defeito","type":"text","required":true}]}`

func TestPlaybooksPelaAPI(t *testing.T) {
	h := newFullHarness(t)
	s := &sharedScene{harness: h.harness, t: t}
	s.ana, s.bia, s.ops = h.login(t, ana), h.login(t, bia), h.login(t, ops)
	idOf := func(body string) string {
		var v struct{ ID string }
		_ = json.Unmarshal([]byte(body), &v)
		return v.ID
	}
	has := func(what, got, want string) {
		t.Helper()
		if !strings.Contains(got, want) {
			t.Errorf("%s: %s", what, got)
		}
	}
	mine := idOf(s.call(s.ana, http.MethodPost, "/profiles/me/playbooks", fixPlaybook, 201))
	s.call(s.ana, http.MethodPost, "/profiles/me/playbooks", fixPlaybook, 409)
	s.call(s.ana, http.MethodPost, "/profiles/me/playbooks", `{"name":"x","text":"{{y}}"}`, 422)
	has("segredo", s.call(s.ana, http.MethodPost, "/profiles/me/playbooks", `{"name":"x","text":"use glpat-`+strings.Repeat("a1B2", 5)+`"}`, 422), "credencial")
	s.call(s.ana, http.MethodPost, "/profiles/me/playbooks", `{`, 400)
	s.call(s.ana, http.MethodPost, "/profiles/organization/playbooks", fixPlaybook, 403)
	org := idOf(s.call(s.ops, http.MethodPost, "/profiles/organization/playbooks", strings.Replace(fixPlaybook, "Corrigir", "Da casa", 1), 201))

	item := "/profile-items/" + mine
	has("detalhe", s.call(s.ana, http.MethodGet, item, "", 200), `"text":"Corrija {{defeito}}."`)
	has("no perfil", s.call(s.ana, http.MethodGet, "/profiles/me", "", 200), `"name":"Corrigir"`)
	has("edição", s.call(s.ana, http.MethodPut, item+"/playbook", `{"version":1,"playbook":`+strings.Replace(fixPlaybook, "Corrija", "Resolva", 1)+`}`, 200), `"version":2`)
	s.call(s.ana, http.MethodPut, item+"/playbook", `{"version":1,"playbook":`+fixPlaybook+`}`, 409)
	s.call(s.ana, http.MethodPut, item+"/playbook", `{`, 400)
	has("pronto", s.call(s.ana, http.MethodPost, item+"/render", `{"values":{"defeito":"o login"}}`, 200), `"text":"Resolva o login."`)
	has("versão antiga", s.call(s.ana, http.MethodPost, item+"/render", `{"version":1,"values":{"defeito":"o login"}}`, 200), `"text":"Corrija o login."`)
	s.call(s.ana, http.MethodPost, item+"/render", `{}`, 422)
	s.call(s.ana, http.MethodPost, item+"/render", `{`, 400)
	s.call(s.bia, http.MethodPost, item+"/render", `{"values":{"defeito":"x"}}`, 404)
	has("exemplos", s.call(s.ana, http.MethodGet, "/playbook-examples", "", 200), `{{`)

	list := s.call(s.bia, http.MethodGet, "/playbooks", "", 200)
	if !strings.Contains(list, org) || strings.Contains(list, mine) {
		t.Errorf("a Bia vê o da organização e não o da Ana: %s", list)
	}

	// Onde está em uso: cada um vê os gatilhos que alcança.
	pick := `"playbook":{"id":"` + org + `","version":1,"values":{"defeito":"x"}}`
	s.call(s.ana, http.MethodPost, "/schedules", `{"name":"Noturno","repoUrl":"https://gitlab.com/g/p","blueprint":"linux-claude","instructions":"","cron":"0 9 * * *","timeZone":"UTC",`+pick+`}`, 201)
	has("dona", s.call(s.ana, http.MethodGet, "/profile-items/"+org+"/uses", "", 200), `"name":"Noturno"`)
	has("agendamento", s.call(s.ana, http.MethodGet, "/schedules", "", 200), `"name":"Da casa"`)
	other := s.call(s.bia, http.MethodGet, "/profile-items/"+org+"/uses", "", 200)
	if !strings.Contains(other, `"others":1`) || strings.Contains(other, "Noturno") {
		t.Errorf("a Bia só sabe quantos: %s", other)
	}

	// A organização proíbe os pessoais.
	s.call(s.ops, http.MethodPut, "/profile-policy", `{"personalSkills":true,"commands":false,"maxFileKb":256,"maxFiles":50,"maxSkills":30,"maxLevelKb":1024,"personalPlaybooks":false,"maxPlaybooks":50,"personalMcp":true,"mcpLogins":true,"maxMcpServers":10,"maxMcpKb":1024,"mcpSeconds":60}`, 204)
	has("proibido", s.call(s.ana, http.MethodPost, item+"/render", `{"values":{"defeito":"x"}}`, 422), "pessoais")
	if list := s.call(s.ana, http.MethodGet, "/playbooks", "", 200); strings.Contains(list, mine) || !strings.Contains(list, org) {
		t.Errorf("só o da organização: %s", list)
	}
}

func TestSessaoComPedidoPelaAPI(t *testing.T) {
	s := newSharedScene(t)
	var p struct{ ID string }
	_ = json.Unmarshal([]byte(s.call(s.ana, http.MethodPost, "/profiles/me/playbooks", strings.Replace(fixPlaybook, `{"name"`, `{"agent":"claude","name"`, 1), 201)), &p)
	var sb cp.Sandbox
	s.call(s.ana, http.MethodPost, "/sandboxes", `{"blueprint":"linux-claude","prompt":"x","playbookId":"nao"}`, 404)
	_ = json.Unmarshal([]byte(s.call(s.ana, http.MethodPost, "/sandboxes", `{"blueprint":"linux-claude","prompt":"corrija o login","playbookId":"`+p.ID+`"}`, 202)), &sb)
	s.svc.Wait()
	at := "/sandboxes/" + sb.ID
	if got := s.call(s.ana, http.MethodGet, at+"/prompt", "", 200); !strings.Contains(got, "corrija o login") {
		t.Errorf("guardado: %s", got)
	}
	s.call(s.ana, http.MethodPost, at+"/sessions", `{"withPrompt":true,"prompt":"outro"}`, 422)
	s.call(s.ana, http.MethodPost, at+"/sessions", `{"prompt":"x","playbookId":"nao"}`, 404)
	refuse := func(err error) { s.relay.mu.Lock(); defer s.relay.mu.Unlock(); s.relay.refuse = err }
	refuse(errors.New("relay fora do ar"))
	s.call(s.ana, http.MethodPost, at+"/sessions", `{"withPrompt":true}`, 502)
	refuse(nil)
	if got := s.call(s.ana, http.MethodGet, at+"/prompt", "", 200); !strings.Contains(got, `"agent":"claude"`) {
		t.Errorf("a sessão que não abriu devolve o pedido: %s", got)
	}
	// Duas abas ao mesmo tempo: uma abre, a outra sabe que já foi.
	var wg sync.WaitGroup
	for range 6 {
		wg.Go(func() {
			_, _ = do(t, s.ana, http.MethodPost, s.ts.URL+"/api/v1"+at+"/sessions", `{"withPrompt":true}`, csrf)
		})
	}
	wg.Wait()
	s.call(s.ana, http.MethodGet, at+"/prompt", "", 404)
	s.call(s.ana, http.MethodPost, at+"/sessions", `{"withPrompt":true}`, 409)
	s.call(s.ana, http.MethodPost, at+"/sessions", `{"prompt":"revise os testes","playbookId":"`+p.ID+`"}`, 201)
	s.relay.mu.Lock()
	created := strings.Join(s.relay.created, "\n")
	s.relay.mu.Unlock()
	if len(strings.Split(created, "\n")) != 2 || !strings.Contains(created, "corrija o login") || !strings.Contains(created, "revise os testes") {
		t.Errorf("sessões: %s", created)
	}
	if got := s.call(s.ana, http.MethodGet, "/profile-items/"+p.ID, "", 200); !strings.Contains(got, `"uses":2`) {
		t.Errorf("contagem: %s", got)
	}
}

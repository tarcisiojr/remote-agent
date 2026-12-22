package controlplane_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/storetest"
	"remote-agents/internal/protocol"
)

// O alerta vira evento sem canal de aviso e com a pessoa olhando, uma vez, e sem
// o texto dele. Com o banco fora, a passada seguinte tenta de novo.
func TestAlertaViraEvento(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	sb := cptest.RunningSandbox(t, e)
	live := &liveSessions{}
	db := storetest.NewFaulty(e.Store)
	e.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}}, db, e.Prov, live, nil)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(db.CreateTrigger(ctx, cp.Trigger{ID: "trg-1", OwnerID: sb.OwnerID, Provider: "gitlab"}))
	must(db.CreateTask(ctx, cp.Task{ID: "tsk-1", TriggerID: "trg-1", OwnerID: sb.OwnerID, SandboxID: sb.ID, Session: "s1", State: cp.TaskStarting}))
	must(db.SetWebhookPolicy(ctx, cp.WebhookPolicy{Enabled: true}))
	must(db.CreateWebhook(ctx, cp.Webhook{ID: "whk-1", OwnerID: sb.OwnerID, Scope: cp.WebhookPersonal, State: cp.WebhookActive, Events: cp.EventTypes,
		CreatedAt: time.Now().Add(-48 * time.Hour)}, 1))
	now := time.Now()
	live.set(sb.ID,
		alerted("s1", protocol.AlertApproval, "apagar /segredo", now, 1),
		alerted("velha", protocol.AlertQuestion, "", now.Add(-25*time.Hour), 0),
		alerted("pronta", protocol.AlertDone, "", now, 0))
	for _, method := range []string{"GetSandbox", "ListTasks", "EmitEvents"} {
		db.Fail(method)
		if err := e.Svc.NotifyAlerts(ctx); !errors.Is(err, storetest.ErrInjected) {
			t.Errorf("com %s fora: %v", method, err)
		}
	}
	db.Fail()
	must(e.Svc.NotifyAlerts(ctx))
	must(e.Svc.NotifyAlerts(ctx))
	list, err := db.PageDeliveries(ctx, "whk-1", cp.PageQuery{Limit: 10})
	must(err)
	types := []string{}
	for _, d := range list {
		types = append(types, string(d.Type))
		if strings.Contains(d.Body, "segredo") || !strings.Contains(d.Body, `"reason":"approval"`) {
			t.Errorf("corpo: %s", d.Body)
		}
	}
	slices.Sort(types)
	if !slices.Equal(types, []string{"session.waiting", "task.waiting"}) {
		t.Errorf("eventos: %v", types)
	}

	live.set("sbx-apagada", alerted("s1", protocol.AlertQuestion, "", now, 0))
	must(e.Svc.NotifyAlerts(ctx))
}

func TestFatosDasSandboxes(t *testing.T) {
	at := func(state cp.SandboxState, pool string) *cp.Sandbox {
		return &cp.Sandbox{ID: "sbx-1", State: state, Pool: pool}
	}
	for name, c := range map[string]struct {
		before, after *cp.Sandbox
		want          string
	}{
		"nasce provisionando":        {nil, at(cp.StateProvisioning, ""), "[sandbox.created]"},
		"nasce pronta":               {nil, at(cp.StateRunning, ""), "[sandbox.created sandbox.ready]"},
		"reserva nasce":              {nil, at(cp.StateProvisioning, "p"), "[]"},
		"reserva é apagada":          {at(cp.StateRunning, "p"), nil, "[]"},
		"reserva suspensa é pega":    {at(cp.StateSuspended, "p"), at(cp.StateSuspended, ""), "[sandbox.created]"},
		"sem mudar de estado":        {at(cp.StateRunning, ""), at(cp.StateRunning, ""), "[]"},
		"suspende":                   {at(cp.StateSuspending, ""), at(cp.StateSuspended, ""), "[sandbox.suspended]"},
		"passagem não é evento":      {at(cp.StateRunning, ""), at(cp.StateDeleting, ""), "[]"},
		"falha":                      {at(cp.StateResuming, ""), at(cp.StateFailed, ""), "[sandbox.failed]"},
		"apagada, com último estado": {at(cp.StateDeleting, ""), nil, "[sandbox.deleted]"},
	} {
		types := []cp.EventType{}
		for _, f := range cp.SandboxFacts(c.before, c.after) {
			types = append(types, f.Type)
		}
		if got := fmt.Sprint(types); got != c.want {
			t.Errorf("%s: %s, esperado %s", name, got, c.want)
		}
	}
}

// O endereço que o agente ou um evento de fora escreveu só sai se for da web e
// sem credencial.
func TestEnderecosDosCorpos(t *testing.T) {
	for raw, out := range map[string]bool{
		"https://git.example.com/acme/api/-/merge_requests/3": true,
		"http://git.example.com/x":                            true,
		"https://oauth2:segredo@git.example.com/x":            false,
		"javascript:alert(1)":                                 false,
		"git@git.example.com:acme/api.git":                    false,
		"https://%zz":                                         false,
		"":                                                    false,
	} {
		f := cp.ChangeFacts(cp.Sandbox{ID: "sbx-1"}, cp.Link{Kind: cp.LinkChange, State: cp.LinkOpen, URL: raw})[0]
		var body struct {
			Data cp.ChangeEventData `json:"data"`
		}
		if err := json.Unmarshal(f.Body("", cp.EventPerson{}, nil).Full, &body); err != nil {
			t.Fatal(err)
		}
		if (body.Data.Change.URL == raw && raw != "") != out || body.Data.Sandbox.URL != "" {
			t.Errorf("%q saiu como %q", raw, body.Data.Change.URL)
		}
	}
}

// O nome da sessão, como o título, só vai a quem é dono dela, nem no endereço.
func TestSessaoSoVaiAoDono(t *testing.T) {
	sb := cp.Sandbox{ID: "sbx-1", Title: "Título"}
	task := cp.Task{ID: "tsk-1", TriggerID: "trg-1", SandboxID: "sbx-1", Session: "nome-da-sessao", State: cp.TaskRunning}
	facts := append(cp.AlertFacts(sb, cp.EventSession{Name: "nome-da-sessao"}, "question", "k", time.Now(), &task), cp.TaskFacts("", task)...)
	if len(facts) != 3 {
		t.Fatalf("fatos: %+v", facts)
	}
	for _, f := range facts {
		body := f.Body("https://agentes.example.com", cp.EventPerson{}, nil)
		if n := strings.Count(string(body.For(cp.WebhookPersonal)), "nome-da-sessao"); n != 2 {
			t.Errorf("%s para o dono: %s", f.Type, body.Full)
		}
		for _, scope := range []cp.WebhookScope{cp.WebhookTeam, cp.WebhookOrganization} {
			if out := string(body.For(scope)); strings.Contains(out, "nome-da-sessao") || !strings.Contains(out, "/#/sandbox/sbx-1\"") {
				t.Errorf("%s para %s: %s", f.Type, scope, out)
			}
		}
	}
}

func TestConferirWebhook(t *testing.T) {
	valid := func() cp.Webhook {
		return cp.Webhook{Name: " CI  do site ", URL: " https://Hooks.Example.com.:8443/a?b=c ", Events: []cp.EventType{cp.EventTaskFailed, cp.EventTaskStarted, cp.EventTaskFailed}}
	}
	w := valid()
	if err := w.Check(); err != nil || w.Name != "CI do site" || w.Host != "hooks.example.com" ||
		!slices.Equal(w.Events, []cp.EventType{cp.EventTaskStarted, cp.EventTaskFailed}) {
		t.Errorf("webhook: %+v %v", w, err)
	}
	for _, good := range []string{"https://10.0.0.1/x", "https://[2001:db8::1]/x", "https://interno/x", "https://a_b.example.com"} {
		if w = valid(); true {
			w.URL = good
			if err := w.Check(); err != nil {
				t.Errorf("%s: %v", good, err)
			}
		}
	}
	for name, change := range map[string]func(*cp.Webhook){
		"sem nome":         func(w *cp.Webhook) { w.Name = " " },
		"nome longo":       func(w *cp.Webhook) { w.Name = strings.Repeat("é", 61) },
		"nome que engana":  func(w *cp.Webhook) { w.Name = "a\u202eb" },
		"sem evento":       func(w *cp.Webhook) { w.Events = nil },
		"evento de fora":   func(w *cp.Webhook) { w.Events = []cp.EventType{"task.nova"} },
		"ping":             func(w *cp.Webhook) { w.Events = []cp.EventType{cp.EventPing} },
		"http":             func(w *cp.Webhook) { w.URL = "http://example.com" },
		"sem host":         func(w *cp.Webhook) { w.URL = "https:///x" },
		"com senha":        func(w *cp.Webhook) { w.URL = "https://a:b@example.com" },
		"com #":            func(w *cp.Webhook) { w.URL = "https://example.com/#a" },
		"longo":            func(w *cp.Webhook) { w.URL = "https://example.com/" + strings.Repeat("a", 2000) },
		"IP abreviado":     func(w *cp.Webhook) { w.URL = "https://127.1/x" },
		"IP em decimal":    func(w *cp.Webhook) { w.URL = "https://2130706433/x" },
		"IP em hexa":       func(w *cp.Webhook) { w.URL = "https://0x7f000001/x" },
		"IP com zona":      func(w *cp.Webhook) { w.URL = "https://[fe80::1%25en0]/x" },
		"domínio estranho": func(w *cp.Webhook) { w.URL = "https://exa$mple.com/x" },
	} {
		w := valid()
		change(&w)
		if err := w.Check(); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestDestinosDaOrganizacao(t *testing.T) {
	p := cp.WebhookPolicy{Hosts: []string{"CI.example.com", ".example.org", "ci.example.com", "10.0.0.5"}}
	if err := p.Check(); err != nil || !slices.Equal(p.Hosts, []string{".example.org", "10.0.0.5", "ci.example.com"}) {
		t.Fatalf("destinos: %v %v", p.Hosts, err)
	}
	for host, want := range map[string]bool{
		"ci.example.com": true, "a.ci.example.com": false, "example.org": true, "a.b.example.org": true, "notexample.org": false, "10.0.0.5": true, "10.0.0.6": false,
	} {
		if p.Allows(host) != want {
			t.Errorf("%s: %v", host, !want)
		}
	}
	if !(cp.WebhookPolicy{}).Allows("qualquer.example.com") {
		t.Error("sem lista, todo destino vale")
	}
	bad := cp.WebhookPolicy{Hosts: []string{"exa mple.com"}}
	many := cp.WebhookPolicy{Hosts: make([]string, 101)}
	for _, p := range []cp.WebhookPolicy{bad, many} {
		if err := p.Check(); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("lista inválida: %v", err)
		}
	}
}

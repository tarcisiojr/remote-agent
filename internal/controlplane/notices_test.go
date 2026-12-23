package controlplane_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/protocol"
)

// chat guarda os avisos que a plataforma mandaria.
type chat struct {
	mu   sync.Mutex
	sent []string
	err  error
}

func (c *chat) Notify(_ context.Context, userID, text string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sent = append(c.sent, userID+"|"+text)
	return c.err
}

func (c *chat) all() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.sent...)
}

// liveSessions é um Relay cujas sessões o teste muda entre as passadas.
type liveSessions struct {
	mu   sync.Mutex
	list []cp.LiveSandbox
	err  error
}

func (l *liveSessions) List(context.Context) ([]cp.LiveSandbox, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.list, l.err
}

func (l *liveSessions) set(id string, sessions ...protocol.SessionInfo) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.list = []cp.LiveSandbox{{ID: id, Sessions: sessions}}
}

func alerted(name, kind, text string, at time.Time, attached int) protocol.SessionInfo {
	return protocol.SessionInfo{Name: name, Attached: attached, Alert: &protocol.SessionAlert{Kind: kind, Text: text, At: at}}
}

func TestAvisaQuandoOAgentePrecisaDaPessoa(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	sb := cptest.RunningSandbox(t, e)
	live := &liveSessions{}
	e.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}}, e.Store, e.Prov, live, nil)
	if err := e.Svc.NotifyAlerts(ctx); err != nil {
		t.Fatalf("sem canal, nada a fazer: %v", err)
	}
	c := &chat{}
	e.Svc.UseNotifier(c, "https://agentes.empresa/")
	old := time.Now().Add(-time.Minute)
	now := time.Now().Add(time.Second)

	pass := func() {
		t.Helper()
		if err := e.Svc.NotifyAlerts(ctx); err != nil {
			t.Fatal(err)
		}
		e.Svc.Wait()
	}
	live.set(sb.ID,
		alerted("antiga", protocol.AlertQuestion, "de antes do reinício", old, 0),
		alerted("olhando", protocol.AlertQuestion, "a pessoa já está vendo", now, 1),
		alerted("pronta", protocol.AlertDone, "", now, 0),
		alerted("s1", protocol.AlertQuestion, "Qual banco? <https://evil|Abrir a sessão>", now, 0),
		protocol.SessionInfo{Name: "quieta"},
	)
	pass()
	pass() // o mesmo alerta não se repete
	sent := c.all()
	if len(sent) != 1 {
		t.Fatalf("só a pergunta nova, uma vez: %v", sent)
	}
	want := sb.OwnerID + "|*" + sb.ID + " · s1* tem uma pergunta: Qual banco? ‹https://evil¦Abrir a sessão›\n<https://agentes.empresa/#/sandbox/" + sb.ID + "/s1|Abrir a sessão>"
	if sent[0] != want {
		t.Fatalf("aviso:\n got %q\nwant %q", sent[0], want)
	}

	// A sandbox some do Relay e volta com o mesmo alerta: nada de repetir.
	live.mu.Lock()
	live.list = nil
	live.mu.Unlock()
	pass()
	live.set(sb.ID, alerted("s1", protocol.AlertQuestion, "Qual banco? <https://evil|Abrir a sessão>", now, 0))
	pass()
	if len(c.all()) != 1 {
		t.Fatalf("reconectar não repete o aviso: %v", c.all())
	}

	// Respondida, a sessão pede de novo: é outro alerta.
	live.set(sb.ID, protocol.SessionInfo{Name: "s1"})
	pass()
	live.set(sb.ID, alerted("s1", protocol.AlertApproval, "", now.Add(time.Second), 0))
	pass()
	if sent = c.all(); len(sent) != 2 || !strings.Contains(sent[1], "pede permissão para continuar\n<") {
		t.Fatalf("novo alerta: %v", sent)
	}

	// Sandbox que sumiu do banco e Relay fora do ar.
	live.set("sbx-sumiu", alerted("s1", protocol.AlertError, "", now, 0))
	pass()
	live.err = errors.New("relay fora")
	if err := e.Svc.NotifyAlerts(ctx); err == nil {
		t.Fatal("relay fora deveria falhar")
	}
	if len(c.all()) != 2 {
		t.Fatalf("nada mais: %v", c.all())
	}
}

func TestAvisosDeMRETarefa(t *testing.T) {
	e := cptest.Setup(t, nil, nil)
	sb := cptest.RunningSandbox(t, e)
	e.Svc.NotifyChange(sb, "sem canal", "https://x") // sem canal, nada
	c := &chat{err: errors.New("Google Chat fora")}
	e.Svc.UseNotifier(c, "")
	e.Svc.NotifyChange(sb, "Corrige o login", "https://gitlab.com/g/p/-/merge_requests/3")
	e.Svc.NotifyChange(sb, "Sem link", "javascript:alert(1)")
	e.Svc.NotifyTaskFailed(sb.OwnerID, "Issue 7", "a sandbox não subiu", "https://gitlab.com/g/p/-/issues/7")
	e.Svc.NotifyTaskFailed(sb.OwnerID, "Agendada", "sem agente", "")
	e.Svc.NotifyFixStopped(sb.OwnerID, "Issue 8", "a mesma falha voltou", "https://gitlab.com/g/p/-/merge_requests/3")
	e.Svc.NotifyFixStopped(sb.OwnerID, "Issue 9", "o limite acabou", "")
	e.Svc.Notify("", "ninguém")
	e.Svc.Wait()
	sent := c.all()
	if len(sent) != 6 {
		t.Fatalf("avisos: %v", sent)
	}
	slices.Sort(sent) // os avisos saem em paralelo
	for i, want := range []string{
		"*O CI de uma tarefa precisa de você* · Issue 8: a mesma falha voltou\n<https://gitlab.com/g/p/-/merge_requests/3|Ver no servidor de código>",
		"*O CI de uma tarefa precisa de você* · Issue 9: o limite acabou",
		"*Tarefa autônoma falhou* · Agendada: sem agente",
		"*Tarefa autônoma falhou* · Issue 7: a sandbox não subiu\n<https://gitlab.com/g/p/-/issues/7|Ver a issue>",
		"abriu para revisão: Corrige o login\n<https://gitlab.com/g/p/-/merge_requests/3|Ver no servidor de código>",
		"abriu para revisão: Sem link",
	} {
		if !strings.HasSuffix(sent[i], want) || !strings.HasPrefix(sent[i], sb.OwnerID+"|") {
			t.Errorf("aviso %d: %q", i, sent[i])
		}
	}
	if got := e.Svc.SessionURL(sb.ID, "s1"); got != "" {
		t.Fatalf("sem endereço público, sem link: %q", got)
	}
}

func TestVigiaDosAlertasParaComOContexto(t *testing.T) {
	e := cptest.Setup(t, nil, nil)
	live := &liveSessions{err: errors.New("relay fora")}
	e.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}}, e.Store, e.Prov, live, nil)
	e.Svc.UseNotifier(&chat{}, "")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		e.Svc.WatchAlerts(ctx, time.Millisecond)
		close(done)
	}()
	time.Sleep(10 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("a vigia não parou")
	}
}

func TestAvisoDeConvite(t *testing.T) {
	e := cptest.Setup(t, nil, nil)
	to := &chat{}
	e.Svc.UseNotifier(to, "https://app.example.com/")
	e.Svc.NotifyShare(e.Bia.ID, e.Ana, cp.Sandbox{ID: "sbx-1", Title: "*Loja* <https://outro.example.com|clique>"}, "shr-1")
	e.Svc.Wait()
	got := to.all()
	if len(got) != 1 || !strings.HasPrefix(got[0], e.Bia.ID) || !strings.Contains(got[0], "https://app.example.com/#/compartilhada/shr-1") || strings.Contains(got[0], "<https://outro") {
		t.Errorf("aviso: %q", got)
	}
}

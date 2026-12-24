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

// allowChatContent liga a regra que deixa a conversa sair para o chat.
func allowChatContent(t *testing.T, e cptest.Env) {
	t.Helper()
	if err := e.Store.SetOrganization(context.Background(), cp.Organization{Name: "Acme", Policy: cp.TeamPolicy{Sharing: cp.Sharing{ChatContent: new(true)}}}); err != nil {
		t.Fatal(err)
	}
}

// De fábrica, o aviso não leva o que se conversa: nem o pedido, nem o título que o agente deu.
func TestAvisoSemOConteudoDaConversa(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	sb := cptest.RunningSandbox(t, e)
	live := &liveSessions{}
	e.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}}, e.Store, e.Prov, live, nil)
	c := &chat{}
	e.Svc.UseNotifier(c, "https://agentes.empresa/")
	s := alerted("s1", protocol.AlertApproval, "Bash: cat segredo.txt", time.Now().Add(time.Second), 0)
	s.Title = "Demitir o Caio"
	live.set(sb.ID, s)
	if err := e.Svc.NotifyAlerts(ctx); err != nil {
		t.Fatal(err)
	}
	e.Svc.Wait()
	want := sb.OwnerID + "|*" + sb.ID + " · s1* pede permissão para continuar\n<https://agentes.empresa/#/sandbox/" + sb.ID + "/s1|Abrir a sessão>"
	if got := c.all(); len(got) != 1 || got[0] != want {
		t.Fatalf("%q", got)
	}
}

// O time só fecha, e o que veio de um time que não existe mais, ou de vários, não sai.
func TestConteudoNoChatEhDaOrganizacaoEDosTimes(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	allows := func(sb cp.Sandbox) bool {
		t.Helper()
		got, err := e.Svc.ChatContent(ctx, sb)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if allows(cp.Sandbox{}) {
		t.Error("de fábrica, não sai")
	}
	allowChatContent(t, e)
	for id, choice := range map[string]*bool{"aberto": nil, "fechado": new(false)} {
		if err := e.Store.CreateTeam(ctx, cp.Team{ID: id, Name: id, Policy: cp.TeamPolicy{Sharing: cp.Sharing{ChatContent: choice}}}); err != nil {
			t.Fatal(err)
		}
	}
	for name, c := range map[string]struct {
		sb   cp.Sandbox
		want bool
	}{
		"pessoal":          {cp.Sandbox{}, true},
		"do time":          {cp.Sandbox{TeamID: "aberto"}, true},
		"time que fecha":   {cp.Sandbox{TeamID: "fechado"}, false},
		"veio de um assim": {cp.Sandbox{TeamID: "aberto", OriginTeam: "fechado"}, false},
		"time que sumiu":   {cp.Sandbox{OriginTeam: "sumiu"}, false},
		"veio de vários":   {cp.Sandbox{OriginTeam: cp.ManyTeams}, false},
	} {
		if got := allows(c.sb); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
	for name, c := range map[string]struct {
		sb      cp.Sandbox
		content bool
		want    string
	}{
		"nome da pessoa":  {cp.Sandbox{ID: "sbx-1", Title: "API", TitleByUser: true}, false, "API"},
		"nome do agente":  {cp.Sandbox{ID: "sbx-1", Title: "Demitir", RepoURL: "https://git.example.com/acme/api"}, false, "git.example.com/acme/api"},
		"com o conteúdo":  {cp.Sandbox{ID: "sbx-1", Title: "Demitir"}, true, "Demitir"},
		"sem repositório": {cp.Sandbox{ID: "sbx-1", Title: "Demitir"}, false, "sbx-1"},
	} {
		if got := cp.ChatTitle(c.sb, c.content); got != c.want {
			t.Errorf("%s: %q", name, got)
		}
	}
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
	allowChatContent(t, e)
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
	allowChatContent(t, e)
	e.Svc.NotifyChange(t.Context(), sb, "sem canal", "https://x") // sem canal, nada
	c := &chat{err: errors.New("Google Chat fora")}
	e.Svc.UseNotifier(c, "")
	e.Svc.NotifyChange(t.Context(), sb, "Corrige o login", "https://gitlab.com/g/p/-/merge_requests/3")
	e.Svc.NotifyChange(t.Context(), sb, "Sem link", "javascript:alert(1)")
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
	e.Svc.NotifyShare(t.Context(), e.Bia.ID, e.Ana, cp.Sandbox{ID: "sbx-1", Title: "*Loja* <https://outro.example.com|clique>"}, "shr-1")
	e.Svc.Wait()
	got := to.all()
	if len(got) != 1 || !strings.HasPrefix(got[0], e.Bia.ID) || !strings.Contains(got[0], "https://app.example.com/#/compartilhada/shr-1") || strings.Contains(got[0], "<https://outro") {
		t.Errorf("aviso: %q", got)
	}
}

// O título da sandbox e o do MR são textos que o agente pode escolher: sem a regra do conteúdo,
// nenhum aviso os leva. O nome que a pessoa deu, sim.
func TestTextoDoAgenteSoSaiComARegra(t *testing.T) {
	e := cptest.Setup(t, nil, nil)
	ctx := t.Context()
	to := &chat{}
	e.Svc.UseNotifier(to, "https://app.example.com/")
	const leak = "vazou-daqui"
	sb := cptest.RunningSandbox(t, e)
	title := func(text string, byUser bool) {
		t.Helper()
		if err := e.Store.SetSandboxTitle(ctx, sb.ID, text, byUser); err != nil {
			t.Fatal(err)
		}
		got, err := e.Store.GetSandbox(ctx, sb.ID)
		if err != nil {
			t.Fatal(err)
		}
		sb = got
	}
	all := func() string {
		t.Helper()
		to.mu.Lock()
		to.sent = nil
		to.mu.Unlock()
		h := cp.Handoff{ID: "hof-1", SandboxID: sb.ID, OwnerID: e.Ana.ID, UserID: e.Bia.ID, Title: sb.Title}
		e.Svc.NotifyChange(ctx, sb, "MR "+leak, "https://git.example.com/mr/3")
		e.Svc.NotifyShare(ctx, e.Bia.ID, e.Ana, sb, "shr-1")
		e.Svc.NotifySuggestion(ctx, e.Bia, sb, "s1")
		e.Svc.NotifyHandoff(ctx, h, e.Ana)
		e.Svc.NotifyHandoffAnswer(ctx, h, e.Bia, "aceitou o trabalho que você passou")
		e.Svc.NotifyMoveStuck(ctx, sb, &cp.RunningLimitError{Limit: 3})
		e.Svc.Wait()
		sent := to.all()
		if len(sent) != 6 {
			t.Fatalf("avisos: %q", sent)
		}
		return strings.Join(sent, "\n")
	}

	title(leak, false)
	if got := all(); strings.Contains(got, leak) || !strings.Contains(got, sb.ID) || !strings.Contains(got, "um pedido de mudança\n<https://git.example.com/mr/3|") {
		t.Errorf("sem a regra: %s", got)
	}
	title("Loja da Ana", true)
	if got := all(); strings.Contains(got, leak) || strings.Count(got, "Loja da Ana") != 6 {
		t.Errorf("o nome é da pessoa, e o do MR não: %s", got)
	}
	title(leak, false)
	allowChatContent(t, e)
	if got := all(); strings.Count(got, leak) != 7 {
		t.Errorf("com a regra: %s", got)
	}
}

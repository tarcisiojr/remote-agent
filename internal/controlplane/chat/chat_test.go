package chat

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/storetest"
	"remote-agents/internal/protocol"
)

var ctx = context.Background()

// service é um serviço de chat simulado: a assinatura é o cabeçalho X-Ok, e o corpo, o
// Incoming em JSON.
type service struct {
	mu     sync.Mutex
	app    App
	sent   []sent
	fail   error
	failTo map[string]error // por conversa
	onSend func()
	fios   int
}

type sent struct {
	To Address
	Message
}

func (*service) ID() string            { return "slack" }
func (*service) Name() string          { return "Slack" }
func (*service) SecretNames() []string { return []string{"chave", "token"} }

func (f *service) Probe(_ context.Context, s Secrets) (App, error) {
	if s["token"] == "ruim" {
		return App{}, &Refused{"o token do bot não vale"}
	}
	return f.app, f.fail
}

func (f *service) Receive(_ context.Context, r Request) (Event, error) {
	if r.Header.Get("X-Ok") != r.Secrets["chave"] {
		return Event{}, ErrSignature
	}
	if len(r.Body) == 0 {
		return Event{Reply: "oi"}, nil
	}
	var m Incoming
	err := json.Unmarshal(r.Body, &m)
	return Event{Message: &m}, err
}

func (f *service) Send(_ context.Context, _ Secrets, to Address, m Message) (Address, error) {
	f.mu.Lock()
	hook := f.onSend
	f.mu.Unlock()
	if hook != nil {
		hook()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := cmp.Or(f.failTo[to.Channel], f.fail); err != nil {
		return to, err
	}
	if to.Thread == "" {
		f.fios++
		to.Thread = fmt.Sprint("fio-", f.fios)
	}
	f.sent = append(f.sent, sent{to, m})
	return to, nil
}

// take devolve o que saiu desde a última vez.
func (f *service) take() []sent {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.sent
	f.sent = nil
	return out
}

// sandbox são as sessões, o terminal e a resposta do agente.
type sandbox struct {
	mu       sync.Mutex // os avisos saem em paralelo
	onReply  func(id string)
	list     []cp.LiveSandbox
	listErr  error
	typed    []string
	delivery cp.SuggestionDelivery
	typeErr  error
	onType   func()
	reply    protocol.Reply
	replyErr error
	asked    []string
}

func (s *sandbox) List(context.Context) ([]cp.LiveSandbox, error) { return s.list, s.listErr }

func (s *sandbox) SuggestInput(_ context.Context, id, session string, _ time.Time, text string, lineEmpty bool) (cp.SuggestionDelivery, error) {
	s.mu.Lock()
	s.typed = append(s.typed, fmt.Sprintf("%s/%s %v %s", id, session, lineEmpty, text))
	s.mu.Unlock()
	if s.onType != nil {
		s.onType()
	}
	return s.delivery, s.typeErr
}

func (s *sandbox) Workspace(_ context.Context, id, path string, out any) error {
	if s.onReply != nil {
		s.onReply(id)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.asked = append(s.asked, id+" "+path)
	*out.(*protocol.Reply) = s.reply
	return s.replyErr
}

type scene struct {
	*testing.T
	cptest.Env
	s   *Service
	f   *service
	box *sandbox
	db  *storetest.Faulty
	now time.Time
	n   int
}

const dm = "D1"

func start(t *testing.T) *scene {
	t.Helper()
	c := &scene{T: t, Env: cptest.Setup(t, nil, nil), f: &service{app: App{"T1/B1", "robô (Acme)"}}, box: &sandbox{delivery: cp.DeliverySent}, now: time.Date(2026, 3, 2, 10, 0, 0, 123456789, time.UTC)}
	c.db = storetest.NewFaulty(c.Store)
	c.restart()
	c.Svc.UseNotifier(nil, "https://agentes.example.com/")
	c.must(c.s.Configure(ctx, c.Admin, "slack", Settings{Enabled: true, Secrets: map[string]string{"chave": "k", "token": "t"}}))
	c.content(true)
	for _, u := range []*cp.User{&c.Ana, &c.Bia} { // entraram agora, pelo provedor
		u.LastLoginAt = c.now
		saved, err := c.Store.UpsertUser(ctx, *u)
		c.must(err)
		*u = saved
	}
	for _, id := range []string{"sbx-ana", "sbx-bia"} {
		owner := c.Ana.ID
		if id == "sbx-bia" {
			owner = c.Bia.ID
		}
		c.must(c.Store.CreateSandbox(ctx, cp.Sandbox{ID: id, OwnerID: owner, State: cp.StateRunning}, cp.Quota{Owned: 5, Running: 5}))
	}
	return c
}

// restart é o control plane começando de novo, ou outra réplica assumindo.
func (c *scene) restart() {
	c.s = New(Deps{
		Store: c.db, Vault: c.Keys, Platform: c.Svc, Live: c.box, Typist: c.box, Replies: c.box, Providers: []Provider{c.f},
		HookURL: "https://hooks.example.com/", PublicURL: "https://agentes.example.com/", Log: cptest.QuietLog(), Now: func() time.Time { return c.now },
	})
}

func (c *scene) must(err error) {
	c.Helper()
	if err != nil {
		c.Fatal(err)
	}
}

func (c *scene) content(on bool) {
	c.Helper()
	c.must(c.Store.SetOrganization(ctx, cp.Organization{Name: "Acme", Policy: cp.TeamPolicy{Sharing: cp.Sharing{ChatContent: &on}}}))
}

// receive entrega a mensagem e espera a resposta.
func (c *scene) receive(m Incoming) error {
	c.Helper()
	body, _ := json.Marshal(m)
	_, err := c.s.Receive(ctx, "slack", http.Header{"X-Ok": {"k"}}, body)
	c.s.Wait()
	return err
}

// says manda um texto da conta na conversa direta e devolve o que o app respondeu.
func (c *scene) says(account, thread, text string) string {
	c.Helper()
	c.n++
	c.now = c.now.Add(10 * time.Second) // longe do limite de taxa
	c.must(c.receive(Incoming{ID: fmt.Sprint("ev-", c.n), Account: account, At: Address{dm, thread}, Direct: true, Text: text}))
	var out []string
	for _, s := range c.f.take() {
		if s.To != (Address{dm, thread}) {
			c.Errorf("a resposta foi para %v", s.To)
		}
		out = append(out, s.Title+s.Text)
	}
	return strings.Join(out, "|")
}

func (c *scene) linkAna() {
	c.Helper()
	code, err := c.s.NewCode(ctx, c.Ana, "slack")
	c.must(err)
	if got := c.says("U-ana", "topo", code.Code); !strings.Contains(got, "Conta ligada") || !strings.Contains(got, c.Ana.Email) {
		c.Fatalf("ligação: %q", got)
	}
}

// alert põe a sessão s1 da sandbox com este alerta.
func (c *scene) alert(id, kind, text, input string) {
	c.now = c.now.Add(time.Second)
	s := protocol.SessionInfo{Name: "s1", Title: "Pagamentos", CreatedAt: time.Unix(100, 0), Input: input}
	if kind != "" {
		s.Alert = &protocol.SessionAlert{Kind: kind, Text: text, At: c.now}
	}
	c.box.list = []cp.LiveSandbox{{ID: id, Sessions: []protocol.SessionInfo{s}}}
}

// pass roda uma volta dos avisos e devolve o que saiu.
func (c *scene) pass() []sent {
	c.Helper()
	c.must(c.s.Pass(ctx))
	return c.f.take()
}

// asked deixa a Ana ligada, com um fio aberto por uma pergunta que se responde nele.
func (c *scene) asked() {
	c.Helper()
	c.linkAna()
	c.alert("sbx-ana", protocol.AlertQuestion, "Qual banco?", protocol.InputReady)
	if out := c.pass(); len(out) != 1 || out[0].To != (Address{dm, "fio-1"}) || out[0].Quote != "Qual banco?" || !strings.Contains(out[0].Text, "tem uma pergunta. Responda neste fio") {
		c.Fatalf("aviso: %+v", out)
	}
}

func (c *scene) audit() []string {
	c.Helper()
	list, err := c.Store.PageAudit(ctx, cp.PageQuery{Limit: 50})
	c.must(err)
	var out []string
	for _, a := range list {
		if strings.HasPrefix(a.Action, "chat.") {
			out = append(out, a.Actor+" "+a.Action+" "+a.Target+" "+a.Detail)
		}
	}
	slices.Reverse(out)
	return out
}

func TestIdaEVoltaPeloFio(t *testing.T) {
	c := start(t)
	c.asked()
	if out := c.pass(); len(out) != 0 {
		t.Errorf("o mesmo alerta, uma vez: %+v", out)
	}
	c.restart()
	if out := c.pass(); len(out) != 0 {
		t.Errorf("nem depois de reiniciar: %+v", out)
	}

	if got := c.says("U-ana", "fio-1", "/clear\nPostgres"); !strings.HasPrefix(got, "Entregue.") {
		t.Errorf("%q", got)
	}
	if want := []string{"sbx-ana/s1 false Mensagem pelo Slack: /clear Postgres"}; !slices.Equal(c.box.typed, want) {
		t.Errorf("digitado: %q", c.box.typed)
	}
	// O alerta do turno anterior segue na tela por um instante: não é a resposta.
	if out := c.pass(); len(out) != 0 {
		t.Errorf("%+v", out)
	}
	// No meio do trabalho ele pede permissão: vai o link, e a espera pela resposta continua.
	c.alert("sbx-ana", protocol.AlertApproval, "Bash: rm x", protocol.InputWaiting)
	if out := c.pass(); len(out) != 1 || !strings.Contains(out[0].Text, "só se responde na sessão") || out[0].Links[0].URL != "https://agentes.example.com/#/sandbox/sbx-ana/s1" {
		t.Errorf("%+v", out)
	}
	c.alert("sbx-ana", protocol.AlertDone, "Feito.", protocol.InputReady)
	c.box.reply = protocol.Reply{Text: "Feito.\n\nA senha é password=hunter22 e\u202e pronto.", At: c.now}
	out := c.pass()
	if len(out) != 1 || out[0].To.Thread != "fio-1" || out[0].Title != "sbx-ana · Pagamentos" || !strings.HasPrefix(out[0].Quote, "Feito.\n\n") {
		t.Fatalf("%+v", out)
	}
	if strings.Contains(out[0].Quote, "hunter22") || strings.Contains(out[0].Quote, "\u202e") {
		t.Errorf("o segredo ou o caractere escondido saiu: %q", out[0].Quote)
	}
	if want := []string{"sbx-ana remote-agents:reply/s1"}; !slices.Equal(c.box.asked, want) {
		t.Errorf("%q", c.box.asked)
	}
	// Um fim de turno que não veio do chat não interessa ao fio.
	c.alert("sbx-ana", protocol.AlertDone, "Outra coisa", protocol.InputReady)
	if out := c.pass(); len(out) != 0 {
		t.Errorf("%+v", out)
	}
	want := []string{"Ops chat.channel slack ligado, segredos trocados", "Ana chat.link slack conta U-ana", "Ana chat.message sbx-ana sessão s1, pelo Slack"}
	if got := c.audit(); !slices.Equal(got, want) {
		t.Errorf("auditoria: %q", got)
	}
}

func TestRespostaQueNaoCabeOuNaoVem(t *testing.T) {
	for name, tc := range map[string]struct {
		alert     string
		reply     string
		err       error
		old       bool
		quote     string
		text      string
		noContent bool
	}{
		"longa":               {reply: strings.Repeat("é", maxQuote+1), quote: strings.Repeat("é", maxQuote) + "…", text: "Este é o começo"},
		"sandbox antiga":      {alert: "Primeira linha", err: errors.New("não existe"), quote: "Primeira linha", text: "Este é o começo"},
		"já é de outro turno": {alert: "Primeira linha", reply: "de outro", old: true, quote: "Primeira linha", text: "Este é o começo"},
		"sem texto":           {err: errors.New("não existe"), text: "sem um texto"},
		"a regra fechou":      {alert: "Primeira linha", reply: "tudo", noContent: true, text: "não deixam a resposta sair"},
	} {
		t.Run(name, func(t *testing.T) {
			c := start(t)
			c.asked()
			c.says("U-ana", "fio-1", "vai")
			c.content(!tc.noContent)
			c.alert("sbx-ana", protocol.AlertDone, tc.alert, protocol.InputReady)
			c.box.reply, c.box.replyErr = protocol.Reply{Text: tc.reply, At: c.now}, tc.err
			if tc.old {
				c.box.reply.At = c.now.Add(-time.Minute)
			}
			if out := c.pass(); len(out) != 1 || out[0].Quote != tc.quote || !strings.Contains(out[0].Text, tc.text) {
				t.Errorf("%+v", out)
			}
		})
	}
}

// O que o agente pede não se responde pelo chat, e o que não pode ser entregue não some.
func TestQuandoNaoDaParaEntregar(t *testing.T) {
	refused := func(code string) error { return &cp.NotTypedError{Code: code} }
	for name, tc := range map[string]struct {
		prepare func(c *scene)
		text    string
		want    string
		typed   bool
	}{
		"pedido de permissão aberto": {func(c *scene) { c.alert("sbx-ana", protocol.AlertApproval, "Bash: rm x", protocol.InputWaiting) }, "sim", "espera a resposta a um pedido", false},
		"plano aberto":               {func(c *scene) { c.alert("sbx-ana", protocol.AlertPlan, "", protocol.InputWaiting) }, "1", "espera a resposta a um pedido", false},
		"o pedido abriu na hora":     {func(c *scene) { c.box.typeErr = refused(protocol.ErrCodeAgentWaiting) }, "sim", "espera a resposta a um pedido", true},
		"trabalhando":                {func(c *scene) { c.alert("sbx-ana", "", "", protocol.InputBusy) }, "oi", "está trabalhando", false},
		"client que não diz":         {func(c *scene) { c.alert("sbx-ana", "", "", "") }, "oi", "o programa dele pode não informar", false},
		"recusa que não conhecemos":  {func(c *scene) { c.box.typeErr = refused("nova") }, "oi", "o programa dele pode não informar", true},
		"rascunho na linha":          {func(c *scene) { c.box.typeErr = refused(protocol.ErrCodeDraft) }, "oi", "texto por enviar", true},
		"sessão fechada":             {func(c *scene) { c.box.list = nil }, "oi", "não está mais aberta", false},
		"outra com o mesmo nome":     {func(c *scene) { c.box.list[0].Sessions[0].CreatedAt = time.Unix(200, 0) }, "oi", "não está mais aberta", false},
		"sem o Enter":                {func(c *scene) { c.box.delivery = cp.DeliveryUnsent }, "oi", "não foi enviada", true},
		"não se sabe":                {func(c *scene) { c.box.delivery, c.box.typeErr = "", errors.New("caiu") }, "oi", "Não sei se a mensagem chegou", true},
		"relay fora":                 {func(c *scene) { c.box.listErr = errors.New("fora") }, "oi", "não chegou ao agente. Mande de novo", false},
		"suspensa": {func(c *scene) {
			c.must(c.Store.UpdateSandbox(ctx, "sbx-ana", cp.StateRunning, cp.StateSuspending, "", ""))
		}, "oi", "não está ligada", false},
		"regra desligada":      {func(c *scene) { c.content(false) }, "oi", "só o aviso", false},
		"tecla de controle":    {func(*scene) {}, "oi\x03", "não aparecem", false},
		"credencial":           {func(*scene) {}, "use ghp_" + strings.Repeat("a1B2", 9), "credencial", false},
		"longa demais":         {func(*scene) {}, strings.Repeat("a", cp.MaxSuggestionLength+1), "até 2000 caracteres", false},
		"só espaço":            {func(*scene) {}, " \n ", "não tem texto", false},
		"banco fora ao gravar": {func(c *scene) { c.db.Fail("PutChatThread") }, "oi", "não chegou ao agente", false},
	} {
		t.Run(name, func(t *testing.T) {
			c := start(t)
			c.asked()
			tc.prepare(c)
			got := c.says("U-ana", "fio-1", tc.text)
			if !strings.Contains(got, tc.want) || strings.Contains(got, "Entregue") {
				t.Errorf("%q", got)
			}
			if typed := len(c.box.typed) > 0; typed != tc.typed {
				t.Errorf("digitou: %q", c.box.typed)
			}
			if tc.typed && strings.Contains(got, "A mensagem não chegou.") {
				threads, _ := c.Store.ChatThreads(ctx, cp.ChatThreadFilter{Awaiting: true})
				if len(threads) != 0 {
					t.Error("nada foi enviado: não há resposta a esperar")
				}
			}
		})
	}
}

func TestSoADonaComPermissaoDeAgora(t *testing.T) {
	c := start(t)
	c.asked()
	// Outra pessoa, no mesmo fio ou num espaço com mais gente.
	if got := c.says("U-bia", "fio-1", "apague tudo"); !strings.Contains(got, "não está ligada") {
		t.Errorf("%q", got)
	}
	code, _ := c.s.NewCode(ctx, c.Bia, "slack")
	c.says("U-bia", "topo", code.Code)
	if got := c.says("U-bia", "fio-1", "apague tudo"); !strings.Contains(got, "abro um fio aqui") {
		t.Errorf("o fio é de cada pessoa: %q", got)
	}
	c.must(c.receive(Incoming{ID: "outros", Account: "U-ana", At: Address{dm, "fio-1"}, Text: "oi"}))
	if out := c.f.take(); len(out) != 0 {
		t.Errorf("a conversa dos outros não é com o app: %+v", out)
	}
	c.must(c.receive(Incoming{ID: "grupo", Account: "U-ana", At: Address{dm, "fio-1"}, Mention: true, Text: "oi"}))
	if out := c.f.take(); len(out) != 1 || !strings.Contains(out[0].Text, "Só converso em mensagem direta") || len(out[0].Links) != 0 {
		t.Errorf("%+v", out)
	}
	// A sessão mudou de dono.
	c.must(c.Store.DeleteSandbox(ctx, "sbx-ana"))
	c.must(c.Store.CreateSandbox(ctx, cp.Sandbox{ID: "sbx-ana", OwnerID: c.Bia.ID, State: cp.StateRunning}, cp.Quota{Owned: 5, Running: 5}))
	c.must(c.Store.PutChatThread(ctx, cp.ChatThread{ID: "cht-x", UserID: c.Ana.ID, Service: "slack", SandboxID: "sbx-ana", Session: "s1", SessionCreatedAt: time.Unix(100, 0), Channel: dm, Thread: "fio-1"}))
	if got := c.says("U-ana", "fio-1", "oi"); !strings.Contains(got, "não é mais sua") {
		t.Errorf("%q", got)
	}
	// Bloqueada, nada entra nem sai.
	c.must(c.Store.SetUserAccess(ctx, c.Ana.ID, cp.RoleDev, true))
	if got := c.says("U-ana", "fio-1", "oi"); !strings.Contains(got, "não pode usar agentes agora") {
		t.Errorf("%q", got)
	}
	c.must(c.Store.SetUserAccess(ctx, c.Bia.ID, cp.RoleDev, true))
	c.alert("sbx-ana", protocol.AlertQuestion, "E agora?", protocol.InputReady)
	if out := c.pass(); len(out) != 0 {
		t.Errorf("%+v", out)
	}
	if len(c.box.typed) != 0 {
		t.Errorf("algo chegou ao agente: %q", c.box.typed)
	}
	if err := c.s.permit(ctx, cp.User{Role: cp.RoleDev, MustChangePassword: true}); !errors.Is(err, cp.ErrForbidden) {
		t.Errorf("senha por trocar: %v", err)
	}
}

// Quem não tem o segundo fator que a organização passou a exigir não conversa, até ligá-lo.
func TestSegundoFatorExigido(t *testing.T) {
	c := start(t)
	// Só uma conta própria tem segundo fator aqui: a de quem entra por SSO é do provedor.
	lia, err := c.Store.UpsertUser(ctx, cp.User{Subject: cp.LocalPrefix + "lia", Email: "lia@x.com", Name: "Lia", Role: cp.RoleDev})
	c.must(err)
	c.Ana = lia
	c.must(c.Store.DeleteSandbox(ctx, "sbx-ana"))
	c.must(c.Store.CreateSandbox(ctx, cp.Sandbox{ID: "sbx-ana", OwnerID: lia.ID, State: cp.StateRunning}, cp.Quota{Owned: 5, Running: 5}))
	c.asked()
	on := true
	org := cp.Organization{Name: "Acme", Policy: cp.TeamPolicy{Sharing: cp.Sharing{ChatContent: &on}}}
	org.Policy.Login.SecondFactor = cp.SecondFactorEveryone
	c.must(c.Store.SetOrganization(ctx, org))
	if got := c.says("U-ana", "fio-1", "oi"); !strings.Contains(got, "não pode usar agentes agora") {
		t.Errorf("%q", got)
	}
	c.alert("sbx-ana", protocol.AlertQuestion, "E agora?", protocol.InputReady)
	if out := c.pass(); len(out) != 0 || len(c.box.typed) != 0 {
		t.Errorf("saiu %+v e chegou %q", out, c.box.typed)
	}
	if _, err := c.Store.PutPendingFactor(ctx, cp.SecondFactor{ID: "f", UserID: c.Ana.ID, Kind: cp.FactorTOTP, CreatedAt: c.now}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Store.ActivateFactor(ctx, cp.FactorActivation{ID: "f", UserID: c.Ana.ID, At: c.now}); err != nil {
		t.Fatal(err)
	}
	if out := c.pass(); len(out) != 1 {
		t.Errorf("com o segundo fator ligado, o aviso sai: %+v", out)
	}
	if got := c.says("U-ana", "fio-1", "oi"); !strings.Contains(got, "Entregue") {
		t.Errorf("%q", got)
	}
	c.db.Fail("Organization")
	if err := c.s.permit(ctx, lia); !errors.Is(err, storetest.ErrInjected) {
		t.Errorf("sem saber a regra, não passa: %v", err)
	}
}

// De fábrica, o aviso só leva o nome e o link, e o fio não conversa.
func TestSemOConteudo(t *testing.T) {
	c := start(t)
	c.content(false)
	c.linkAna()
	c.alert("sbx-ana", protocol.AlertApproval, "Bash: cat segredo", protocol.InputWaiting)
	out := c.pass()
	if len(out) != 1 || out[0].Title != "sbx-ana · s1" || out[0].Quote != "" || strings.Contains(fmt.Sprint(out), "segredo") || len(out[0].Links) != 1 {
		t.Errorf("%+v", out)
	}
	c.must(c.receive(Incoming{ID: "l", Account: "U-ana", At: Address{dm, "topo"}, Direct: true, Text: "Sessões"}))
	if out := c.f.take(); len(out) != 1 || len(out[0].Links) != 1 || out[0].Links[0].Label != "sbx-ana · s1: pede permissão para continuar" {
		t.Errorf("%+v", out)
	}
}

func TestComandos(t *testing.T) {
	c := start(t)
	c.asked()
	if got := c.says("U-ana", "topo", "e aí?"); !strings.Contains(got, "escreva “sessões”") {
		t.Errorf("%q", got)
	}
	if got := c.says("U-ana", "topo", "sessoes"); got != "Esperam por você" {
		t.Errorf("%q", got)
	}
	// As de outra pessoa não aparecem, e a lista tem um fim.
	mine := c.box.list[0]
	for i := range maxListed + 1 {
		s := mine.Sessions[0]
		s.Name = fmt.Sprint("n", i)
		mine.Sessions = append(mine.Sessions, s)
	}
	c.box.list = []cp.LiveSandbox{mine, {ID: "sbx-bia", Sessions: mine.Sessions}, {ID: "sumiu", Sessions: mine.Sessions}}
	if got := c.says("U-ana", "topo", "sessões"); !strings.Contains(got, "há mais 2") {
		t.Errorf("%q", got)
	}
	c.box.list = nil
	if got := c.says("U-ana", "topo", "/sessões"); got != "Nenhuma sessão sua espera por você." {
		t.Errorf("%q", got)
	}
	// Silenciada, a sessão não avisa; escrever nela volta a acompanhar.
	if got := c.says("U-ana", "fio-1", "Silenciar"); !strings.Contains(got, "Não aviso mais") {
		t.Errorf("%q", got)
	}
	c.alert("sbx-ana", protocol.AlertQuestion, "Outra?", protocol.InputReady)
	if out := c.pass(); len(out) != 0 {
		t.Errorf("silenciada: %+v", out)
	}
	c.says("U-ana", "fio-1", "voltei")
	c.alert("sbx-ana", protocol.AlertQuestion, "Mais uma?", protocol.InputReady)
	if out := c.pass(); len(out) != 1 {
		t.Errorf("%+v", out)
	}
	c.must(c.receive(Incoming{ID: "anexo", Account: "U-ana", At: Address{dm, "fio-1"}, Direct: true, Text: "veja", Files: true}))
	if out := c.f.take(); len(out) != 1 || !strings.Contains(out[0].Text, "Anexos não chegam") {
		t.Errorf("%+v", out)
	}
}

func TestCodigoDeLigacao(t *testing.T) {
	c := start(t)
	if got := c.says("U-ana", "topo", "oi"); !strings.Contains(got, "gere um código") {
		t.Errorf("%q", got)
	}
	code, err := c.s.NewCode(ctx, c.Ana, "slack")
	c.must(err)
	if !code.ExpiresAt.Equal(c.now.Add(codeLife)) || len(code.Code) != codeSize+1 {
		t.Errorf("%+v", code)
	}
	c.now = c.now.Add(codeLife)
	if got := c.says("U-ana", "topo", code.Code); !strings.Contains(got, "não vale") {
		t.Errorf("vencido: %q", got)
	}
	c.linkAna()
	code, _ = c.s.NewCode(ctx, c.Bia, "slack")
	if got := c.says("U-ana", "topo", strings.ToLower(strings.ReplaceAll(code.Code, "-", ""))); !strings.Contains(got, "já está ligada a outra") {
		t.Errorf("%q", got)
	}
	if list, err := c.s.Accounts(ctx, c.Ana); err != nil || !list.Content || len(list.Items) != 1 || !list.Items[0].Linked || list.Items[0].App != "robô (Acme)" || list.Items[0].LinkedAt == nil {
		t.Errorf("%+v %v", list, err)
	}
	c.must(c.s.Unlink(ctx, c.Ana, "slack"))
	if err := c.s.Unlink(ctx, c.Ana, "slack"); !errors.Is(err, cp.ErrNotFound) {
		t.Error(err)
	}
	if got := c.says("U-ana", "topo", "sessões"); !strings.Contains(got, "não está ligada") {
		t.Errorf("%q", got)
	}
	for _, text := range []string{"", "ABCDE-FGHJ", "ABCDE--FGHJK", "ABCDE FGHJK", "ABCDEFGHI0"} {
		if _, ok := parseCode(text); ok {
			t.Errorf("%q não é um código", text)
		}
	}
	if _, err := c.s.NewCode(ctx, cp.User{Role: cp.RoleDev, Disabled: true}, "slack"); !errors.Is(err, cp.ErrForbidden) {
		t.Error(err)
	}
	if _, err := c.s.NewCode(ctx, c.Ana, "teams"); !errors.Is(err, cp.ErrNotFound) {
		t.Error(err)
	}
}

func TestRepeticaoTaxaEAssinatura(t *testing.T) {
	c := start(t)
	c.asked()
	if _, err := c.s.Receive(ctx, "slack", http.Header{"X-Ok": {"outra"}}, []byte("{}")); !errors.Is(err, ErrSignature) {
		t.Error(err)
	}
	if _, err := c.s.Receive(ctx, "teams", nil, nil); !errors.Is(err, cp.ErrNotFound) {
		t.Error(err)
	}
	if reply, err := c.s.Receive(ctx, "slack", http.Header{"X-Ok": {"k"}}, nil); err != nil || reply != "oi" {
		t.Error(reply, err)
	}
	m := Incoming{ID: "um", Account: "U-ana", At: Address{dm, "fio-1"}, Direct: true, Text: "vai"}
	c.must(c.receive(m))
	c.must(c.receive(m))
	c.restart()
	c.must(c.receive(m))
	if len(c.box.typed) != 1 || len(c.f.take()) != 1 {
		t.Errorf("a entrega repetida vale uma vez: %q", c.box.typed)
	}
	c.now = c.now.Add(2 * rateWindow)
	c.box.typed = nil
	for i := range perMinute + 5 {
		m.ID = fmt.Sprint("muitas-", i)
		c.must(c.receive(m))
	}
	out := c.f.take()
	if len(c.box.typed) != perMinute || len(out) != perMinute+1 || !strings.Contains(out[perMinute].Text, "demais") {
		t.Errorf("%d digitadas, %d respostas", len(c.box.typed), len(out))
	}
	// Sem reservar, nada é tratado, e o serviço tenta de novo.
	c.db.Fail("TakeChatMessage")
	m.ID = "sem-banco"
	if c.receive(m) == nil {
		t.Error("o serviço precisa saber que falhou")
	}
}

// O processo caiu com a mensagem na mão, ou a resposta não saiu.
func TestMensagemPerdidaEContada(t *testing.T) {
	c := start(t)
	c.asked()
	c.f.fail = ErrUnavailable
	c.must(c.receive(Incoming{ID: "x", Account: "U-ana", At: Address{dm, "fio-1"}, Direct: true, Text: "vai"}))
	c.f.fail = nil
	c.box.list = nil
	if out := c.pass(); len(out) != 0 {
		t.Errorf("ainda no prazo: %+v", out)
	}
	c.now = c.now.Add(lostAfter)
	// Enquanto não der para contar, ela não se dá por encerrada.
	c.f.fail = ErrUnavailable
	c.pass()
	c.f.fail = nil
	if out := c.pass(); len(out) != 0 {
		t.Errorf("no descanso: %+v", out)
	}
	c.must(c.s.Configure(ctx, c.Admin, "slack", Settings{}))
	c.now = c.now.Add(restAfterDown)
	if out := c.pass(); len(out) != 0 {
		t.Errorf("com o canal desligado: %+v", out)
	}
	c.must(c.s.Configure(ctx, c.Admin, "slack", Settings{Enabled: true}))
	if out := c.pass(); len(out) != 1 || out[0].To != (Address{dm, "fio-1"}) || !strings.Contains(out[0].Text, "Não sei se") {
		t.Errorf("%+v", out)
	}
	if out := c.pass(); len(out) != 0 {
		t.Errorf("uma vez só: %+v", out)
	}
}

func TestServicoForaNaoPerdeOAviso(t *testing.T) {
	for name, tc := range map[string]struct {
		err  error
		rest time.Duration
	}{
		"não respondeu":      {ErrUnavailable, restAfterDown},
		"recusou":            {&Refused{"o app foi desinstalado"}, restAfterRefusal},
		"pediu para esperar": {&Busy{After: time.Minute}, time.Minute},
		"não disse quanto":   {&Busy{}, restAfterDown},
		"pediu tempo demais": {&Busy{After: time.Hour}, maxRest},
	} {
		t.Run(name, func(t *testing.T) {
			c := start(t)
			c.linkAna()
			c.alert("sbx-ana", protocol.AlertQuestion, "Qual?", protocol.InputReady)
			tries := 0
			c.f.fail, c.f.onSend = tc.err, func() { tries++ }
			c.pass()
			c.pass()
			if tries != 1 {
				t.Errorf("insistiu %d vezes", tries)
			}
			list, err := c.s.Channels(ctx, c.Admin)
			if err != nil || list[0].Failure != reason(tc.err) || list[0].FailedAt == nil || list[0].People != 1 {
				t.Errorf("quem administra precisa ver: %+v %v", list, err)
			}
			c.f.fail = nil
			c.now = c.now.Add(tc.rest)
			if out := c.pass(); len(out) != 1 {
				t.Errorf("o aviso se perdeu: %+v", out)
			}
		})
	}
}

func TestOQueNaoViraAviso(t *testing.T) {
	c := start(t)
	c.alert("sbx-ana", protocol.AlertQuestion, "De antes", protocol.InputReady)
	c.linkAna()
	if out := c.pass(); len(out) != 0 {
		t.Errorf("de antes da ligação: %+v", out)
	}
	c.alert("sbx-ana", protocol.AlertQuestion, "Olhando", protocol.InputReady)
	c.box.list[0].Sessions[0].Attached = 1
	if out := c.pass(); len(out) != 0 {
		t.Errorf("com o terminal aberto: %+v", out)
	}
	c.box.list[0].Sessions[0].Attached = 0
	if out := c.pass(); len(out) != 1 {
		t.Errorf("fechou o terminal sem responder: %+v", out)
	}
	c.alert("sbx-ana", protocol.AlertQuestion, "Velho", protocol.InputReady)
	c.now = c.now.Add(alertLife + time.Second)
	if out := c.pass(); len(out) != 0 {
		t.Errorf("velho: %+v", out)
	}
	c.alert("sumiu", protocol.AlertQuestion, "?", protocol.InputReady)
	if out := c.pass(); len(out) != 0 {
		t.Errorf("%+v", out)
	}
	// Desligado, nada sai nem entra.
	c.alert("sbx-ana", protocol.AlertQuestion, "Desligado", protocol.InputReady)
	c.must(c.s.Configure(ctx, c.Admin, "slack", Settings{}))
	if out := c.pass(); len(out) != 0 {
		t.Errorf("%+v", out)
	}
	if err := c.receive(Incoming{ID: "z"}); !errors.Is(err, cp.ErrNotFound) {
		t.Error(err)
	}
	if list, _ := c.s.Accounts(ctx, c.Ana); len(list.Items) != 1 {
		t.Error("quem ligou ainda pode desfazer")
	}
	if list, _ := c.s.Accounts(ctx, c.Bia); len(list.Items) != 0 {
		t.Error("quem não ligou não vê o canal desligado")
	}
	if _, err := c.s.NewCode(ctx, c.Bia, "slack"); !errors.Is(err, cp.ErrNotFound) {
		t.Error(err)
	}
}

// A pessoa responde enquanto o fim do turno anterior ainda está saindo: a mensagem dela espera
// a vez, e nem uma resposta nem a outra se perde.
func TestRespostaNoMeioDoAviso(t *testing.T) {
	c := start(t)
	c.asked()
	c.says("U-ana", "fio-1", "um")
	c.alert("sbx-ana", protocol.AlertDone, "Fim do um", protocol.InputReady)
	var once sync.Once
	c.f.onSend = func() {
		once.Do(func() {
			body, _ := json.Marshal(Incoming{ID: "dois", Account: "U-ana", At: Address{dm, "fio-1"}, Direct: true, Text: "dois"})
			_, err := c.s.Receive(ctx, "slack", http.Header{"X-Ok": {"k"}}, body)
			c.must(err)
			time.Sleep(50 * time.Millisecond) // o bastante para ela entrar, se nada a segurasse
			c.box.mu.Lock()
			defer c.box.mu.Unlock()
			if len(c.box.typed) != 1 {
				t.Error("digitou no meio do aviso")
			}
		})
	}
	c.must(c.s.Pass(ctx))
	c.s.Wait()
	if out := c.f.take(); len(out) != 2 || out[0].Quote != "Fim do um" || !strings.Contains(out[1].Text, "Entregue") {
		t.Errorf("%+v", out)
	}
	c.alert("sbx-ana", protocol.AlertDone, "Fim do dois", protocol.InputReady)
	if out := c.pass(); len(out) != 1 || out[0].Quote != "Fim do dois" {
		t.Errorf("a resposta se perdeu: %+v", out)
	}
}

// A resposta pronta e ainda não enviada sai antes de a mensagem nova a tirar de vista.
func TestRespostaPendenteSaiAntes(t *testing.T) {
	ready := func(t *testing.T) *scene {
		c := start(t)
		c.asked()
		c.says("U-ana", "fio-1", "um")
		c.alert("sbx-ana", protocol.AlertDone, "Fim do um", protocol.InputReady)
		return c
	}
	send := func(c *scene) []sent {
		c.must(c.receive(Incoming{ID: "dois", Account: "U-ana", At: Address{dm, "fio-1"}, Direct: true, Text: "dois"}))
		return c.f.take()
	}
	t.Run("sai", func(t *testing.T) {
		c := ready(t)
		if out := send(c); len(out) != 2 || out[0].Quote != "Fim do um" || !strings.Contains(out[1].Text, "Entregue") || len(c.box.typed) != 2 {
			t.Errorf("%+v", out)
		}
		if out := c.pass(); len(out) != 0 {
			t.Errorf("uma vez só: %+v", out)
		}
	})
	t.Run("não dá para mandar", func(t *testing.T) {
		c := ready(t)
		c.f.fail = &Busy{}
		c.pass()
		c.f.fail = nil
		if out := send(c); len(out) != 1 || !strings.Contains(out[0].Text, "não pôde vir para cá") || len(out[0].Links) != 1 {
			t.Errorf("%+v", out)
		}
	})
	t.Run("o acesso acabou enquanto saía", func(t *testing.T) {
		c := ready(t)
		c.f.onSend = func() { c.must(c.Store.SetUserAccess(ctx, c.Ana.ID, cp.RoleDev, true)) }
		if out := send(c); len(out) != 2 || !strings.Contains(out[1].Text, "não pode usar agentes agora") || len(c.box.typed) != 1 {
			t.Errorf("%+v %q", out, c.box.typed)
		}
	})
	t.Run("a conta foi desligada enquanto saía", func(t *testing.T) {
		c := ready(t)
		var once sync.Once
		c.f.onSend = func() { once.Do(func() { c.must(c.Store.DeleteChatLink(ctx, c.Ana.ID, "slack")) }) }
		if out := send(c); len(out) != 2 || !strings.Contains(out[1].Text, "deixou de estar ligada") || len(c.box.typed) != 1 {
			t.Errorf("%+v %q", out, c.box.typed)
		}
	})
	t.Run("a nova não foi digitada", func(t *testing.T) {
		c := ready(t)
		c.box.typeErr = &cp.NotTypedError{Code: protocol.ErrCodeDraft}
		if out := send(c); len(out) != 2 || !strings.Contains(out[1].Text, "texto por enviar") {
			t.Errorf("%+v", out)
		}
		if out := c.pass(); len(out) != 0 {
			t.Errorf("a resposta já tinha saído: %+v", out)
		}
	})
}

// link liga a conta da pessoa, numa conversa só dela.
func (c *scene) link(u cp.User, account, channel string) {
	c.Helper()
	code, err := c.s.NewCode(ctx, u, "slack")
	c.must(err)
	c.must(c.receive(Incoming{ID: "liga-" + account, Account: account, At: Address{channel, "topo"}, Direct: true, Text: code.Code}))
	if out := c.f.take(); len(out) != 1 || out[0].Title != "Conta ligada" {
		c.Fatalf("%+v", out)
	}
	c.now = c.now.Add(time.Second)
}

// both põe uma pergunta na sessão da Ana e outra na da Bia, cada uma na sua conversa.
func (c *scene) both() {
	c.Helper()
	c.link(c.Ana, "U-ana", "D-ana")
	c.link(c.Bia, "U-bia", "D-bia")
	c.alert("sbx-bia", protocol.AlertQuestion, "Qual?", protocol.InputReady)
	bia := c.box.list
	c.alert("sbx-ana", protocol.AlertQuestion, "Qual?", protocol.InputReady)
	c.box.list = append(c.box.list, bia...)
}

func TestUmaConversaNaoCalaAsOutras(t *testing.T) {
	for name, err := range map[string]error{"mensagens demais": &Busy{After: time.Hour}, "recusada": &Refused{"a conversa não existe mais"}} {
		t.Run(name, func(t *testing.T) {
			c := start(t)
			c.both()
			c.f.failTo = map[string]error{"D-ana": err}
			all := c.box.list
			c.box.list = all[:1] // a da Ana falha antes de a Bia ter o que ouvir
			if out := c.pass(); len(out) != 0 {
				t.Errorf("%+v", out)
			}
			c.box.list = all
			if out := c.pass(); len(out) != 1 || out[0].To.Channel != "D-bia" {
				t.Errorf("o aviso da Bia ficou preso ao da Ana: %+v", out)
			}
			c.f.failTo = nil
			c.now = c.now.Add(maxRest)
			if out := c.pass(); len(out) != 1 || out[0].To.Channel != "D-ana" {
				t.Errorf("o descanso tem um teto: %+v", out)
			}
		})
	}
}

// A sandbox da Ana não responde: a Bia é avisada sem esperar por ela.
func TestSandboxLentaSoAtrasaODono(t *testing.T) {
	c := start(t)
	c.both()
	c.pass()
	for _, who := range []string{"ana", "bia"} {
		c.must(c.receive(Incoming{ID: "m-" + who, Account: "U-" + who, At: Address{"D-" + who, threadOf(c, who)}, Direct: true, Text: "vai"}))
	}
	c.f.take()
	c.now = c.now.Add(time.Second)
	for i := range c.box.list {
		c.box.list[i].Sessions[0].Alert = &protocol.SessionAlert{Kind: protocol.AlertDone, Text: "Feito", At: c.now}
	}
	told := make(chan struct{})
	c.f.onSend = sync.OnceFunc(func() { close(told) })
	c.box.onReply = func(id string) {
		if id == "sbx-ana" {
			select {
			case <-told:
			case <-time.After(5 * time.Second):
				t.Error("a Bia esperou pela sandbox da Ana")
			}
		}
	}
	if out := c.pass(); len(out) != 2 || out[0].To.Channel != "D-bia" {
		t.Errorf("%+v", out)
	}
}

func threadOf(c *scene, who string) string {
	c.Helper()
	threads, err := c.Store.ChatThreads(ctx, cp.ChatThreadFilter{Channel: "D-" + who})
	c.must(err)
	if len(threads) != 1 {
		c.Fatalf("fios de %s: %+v", who, threads)
	}
	return threads[0].Thread
}

// A plataforma está parando, ou o prazo de quem espera acabou: ninguém fica preso à vez de
// outro, e o serviço não leva a culpa.
func TestDesistirNaoCulpaOServico(t *testing.T) {
	c := start(t)
	c.linkAna()
	gone, cancel := context.WithCancel(ctx)
	release, err := c.s.hold(ctx, c.Ana.ID, "slack")
	c.must(err)
	cancel()
	if _, err := c.s.hold(gone, c.Ana.ID, "slack"); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
	c.alert("sbx-ana", protocol.AlertQuestion, "Qual?", protocol.InputReady)
	if err := c.s.Pass(gone); !errors.Is(err, context.Canceled) || len(c.f.take()) != 0 {
		t.Errorf("avisou sem a vez: %v", err)
	}
	release()
	c.f.fail = ErrUnavailable
	if _, err := c.s.send(gone, c.f, nil, Address{dm, ""}, Message{Text: "x"}); err == nil {
		t.Error("não saiu")
	}
	c.f.fail = nil
	if list, _ := c.s.Channels(ctx, c.Admin); list[0].Failure != "" || c.s.resting("slack", dm) {
		t.Errorf("%+v", list[0])
	}
	if out := c.pass(); len(out) != 1 {
		t.Errorf("o aviso continua devido: %+v", out)
	}
}

// Uma sandbox pode inventar quantos alertas quiser: a pessoa recebe alguns por minuto, e os
// outros esperam.
func TestLimiteDeAvisosPorPessoa(t *testing.T) {
	c := start(t)
	c.both()
	one := c.box.list[0].Sessions[0]
	for i := range maxNotices + 2 {
		one.Name = fmt.Sprint("n", i)
		c.box.list[0].Sessions = append(c.box.list[0].Sessions, one)
	}
	count := map[string]int{}
	for range 3 {
		for _, s := range c.pass() {
			count[s.To.Channel]++
		}
	}
	if count["D-ana"] != maxNotices || count["D-bia"] != 1 {
		t.Errorf("%v", count)
	}
	c.now = c.now.Add(rateWindow)
	if out := c.pass(); len(out) != 3 {
		t.Errorf("os outros não se perdem: %d", len(out))
	}
}

func TestMensagensPerdidasEmLotes(t *testing.T) {
	c := start(t)
	c.linkAna()
	for i := range sweepBatch + 5 {
		_, err := c.Store.TakeChatMessage(ctx, cp.ChatMessage{Service: "slack", ID: fmt.Sprintf("p-%02d", i), Account: "U-ana", Channel: dm, Thread: fmt.Sprint("t-", i/2), ReceivedAt: c.now}, c.now)
		c.must(err)
	}
	c.now = c.now.Add(lostAfter + time.Second)
	if out := c.pass(); len(out) != sweepBatch/2 {
		t.Errorf("uma por fio, e só o lote: %d", len(out))
	}
	c.f.fail = ErrUnavailable
	c.pass()
	c.f.fail = nil
	c.now = c.now.Add(keepMessages)
	if out := c.pass(); len(out) != 0 {
		t.Errorf("de ontem não interessa mais: %+v", out)
	}
	if lost, _ := c.Store.LostChatMessages(ctx, "slack", c.now, nil, 99); len(lost) != 0 {
		t.Errorf("sobrou %+v", lost)
	}
}

// Quem saiu do provedor de login não entra mais, e a plataforma não fica sabendo: sem um login
// recente, nada entra nem sai, mesmo com os tokens de API desligados.
func TestLoginRecente(t *testing.T) {
	c := start(t)
	c.asked()
	ana, err := c.Store.GetUser(ctx, c.Ana.ID)
	c.must(err)
	policy, err := c.Store.APITokenPolicy(ctx)
	c.must(err)
	if policy.Enabled || policy.LoginDays != 30 {
		t.Fatalf("de fábrica: %+v", policy)
	}
	c.now = ana.LastLoginAt.Add(30*24*time.Hour - time.Minute)
	if got := c.says("U-ana", "fio-1", "oi"); strings.Contains(got, "Faz tempo demais") {
		t.Errorf("ainda no prazo: %q", got)
	}
	c.now, c.box.typed = ana.LastLoginAt.Add(30*24*time.Hour), nil
	c.alert("sbx-ana", protocol.AlertQuestion, "E agora?", protocol.InputReady)
	if got := c.says("U-ana", "fio-1", "oi"); !strings.Contains(got, "saia e entre de novo") {
		t.Errorf("%q", got)
	}
	if out := c.pass(); len(out) != 0 || len(c.box.typed) != 0 {
		t.Errorf("saiu %+v e chegou %q", out, c.box.typed)
	}
	if err := c.s.permit(ctx, cp.User{Role: cp.RoleDev, Subject: cp.LocalPrefix + "lia"}); err != nil {
		t.Errorf("a conta própria não é de um provedor: %v", err)
	}
	policy.LoginDays = 0
	c.must(c.Store.SetAPITokenPolicy(ctx, policy))
	if out := c.pass(); len(out) != 1 {
		t.Errorf("0 não exige: %+v", out)
	}
}

// Quem liga uma conta com um código alheio, ou tomou a conta da pessoa, não passa despercebido.
func TestContaNovaEAvisada(t *testing.T) {
	c := start(t)
	to := &inbox{}
	c.Svc.UseNotifier(to, "https://agentes.example.com/")
	code, err := c.s.NewCode(ctx, c.Ana, "slack")
	c.must(err)
	c.must(c.receive(Incoming{ID: "l", Account: "T1/U9", At: Address{dm, "topo"}, Direct: true, Text: code.Code}))
	c.Svc.Wait()
	if len(to.got) != 1 || !strings.HasPrefix(to.got[0], c.Ana.ID+" ") || !strings.Contains(to.got[0], "(U9)") || !strings.Contains(to.got[0], "Se não foi você") {
		t.Errorf("%q", to.got)
	}
	if list, _ := c.s.Accounts(ctx, c.Ana); list.Items[0].ID != "U9" {
		t.Errorf("%+v", list)
	}
}

type inbox struct{ got []string }

func (i *inbox) Notify(_ context.Context, userID, text string) error {
	i.got = append(i.got, userID+" "+text)
	return nil
}

// O canal não foi gravado: os segredos do app novo não ficam com o canal do antigo.
func TestSegredosVoltamSeOCanalNaoFoiGravado(t *testing.T) {
	c := start(t)
	fail := func() {
		c.Helper()
		c.db.Fail("PutChatChannel")
		if err := c.s.Configure(ctx, c.Admin, "slack", Settings{Enabled: true, Secrets: map[string]string{"chave": "k2", "token": "t2"}}); !errors.Is(err, storetest.ErrInjected) {
			t.Error(err)
		}
		c.db.Fail()
	}
	fail()
	if saved, _ := c.Keys.ChatSecrets(ctx, "slack"); saved["chave"] != "k" || saved["token"] != "t" {
		t.Errorf("%v", saved)
	}
	c.must(c.s.Remove(ctx, c.Admin, "slack"))
	fail()
	if saved, _ := c.Keys.ChatSecrets(ctx, "slack"); len(saved) != 0 {
		t.Errorf("sobrou %v", saved)
	}
}

func TestAdministrarOCanal(t *testing.T) {
	c := start(t)
	c.linkAna()
	for name, call := range map[string]func(cp.User) error{
		"listar":     func(u cp.User) error { _, err := c.s.Channels(ctx, u); return err },
		"configurar": func(u cp.User) error { return c.s.Configure(ctx, u, "slack", Settings{Enabled: true}) },
		"testar":     func(u cp.User) error { return c.s.Test(ctx, u, "slack") },
	} {
		if err := call(c.Ana); !errors.Is(err, cp.ErrForbidden) {
			t.Errorf("%s: %v", name, err)
		}
		c.must(call(c.Admin))
	}
	if err := c.s.Remove(ctx, c.Ana, "slack"); !errors.Is(err, cp.ErrForbidden) {
		t.Error(err)
	}
	list, _ := c.s.Channels(ctx, c.Admin)
	if raw, _ := json.Marshal(list); strings.Contains(string(raw), `"k"`) || list[0].Endpoint != "https://hooks.example.com/api/hooks/chat/slack" || !list[0].Configured || list[0].ReceivedAt == nil || list[0].SentAt == nil {
		t.Errorf("%s", raw)
	}
	for name, bad := range map[string]map[string]string{
		"outro segredo": {"nada": "x"}, "grande": {"chave": strings.Repeat("a", maxSecret+1)}, "recusado": {"token": "ruim"},
	} {
		if err := c.s.Configure(ctx, c.Admin, "slack", Settings{Enabled: true, Secrets: bad}); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if saved, _ := c.Keys.ChatSecrets(ctx, "slack"); saved["token"] != "t" {
		t.Errorf("o recusado não toma o lugar do que vale: %v", saved)
	}
	c.f.fail = ErrUnavailable
	if err := c.s.Test(ctx, c.Admin, "slack"); !errors.Is(err, cp.ErrInvalidInput) {
		t.Error(err)
	}
	c.f.fail = nil
	// Trocar um segredo mantém o outro; trocar de app desfaz as ligações.
	c.f.app = App{"T2/B9", "outro"}
	c.now = c.now.Add(time.Second)
	c.must(c.s.Configure(ctx, c.Admin, "slack", Settings{Enabled: true, Secrets: map[string]string{"chave": "k2"}}))
	if saved, _ := c.Keys.ChatSecrets(ctx, "slack"); saved["token"] != "t" || saved["chave"] != "k2" {
		t.Errorf("%v", saved)
	}
	if _, err := c.s.Receive(ctx, "slack", http.Header{"X-Ok": {"k"}}, nil); !errors.Is(err, ErrSignature) {
		t.Errorf("o segredo antigo deixou de valer: %v", err)
	}
	if links, _ := c.Store.ChatLinks(ctx, ""); len(links) != 0 {
		t.Errorf("%+v", links)
	}
	c.must(c.s.Remove(ctx, c.Admin, "slack"))
	c.must(c.s.Remove(ctx, c.Admin, "slack"))
	if saved, _ := c.Keys.ChatSecrets(ctx, "slack"); len(saved) != 0 {
		t.Errorf("sobrou segredo: %v", saved)
	}
	if err := c.s.Test(ctx, c.Admin, "slack"); !errors.Is(err, cp.ErrNotFound) {
		t.Error(err)
	}
	if err := c.s.Configure(ctx, c.Admin, "slack", Settings{Enabled: true}); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("sem segredos: %v", err)
	}
	for _, call := range []error{c.s.Test(ctx, c.Admin, "x"), c.s.Remove(ctx, c.Admin, "x"), c.s.Configure(ctx, c.Admin, "x", Settings{})} {
		if !errors.Is(call, cp.ErrNotFound) {
			t.Error(call)
		}
	}
}

// Cada falha do banco aparece, e nenhuma digita nem repete.
func TestBancoFora(t *testing.T) {
	down := storetest.ErrInjected
	c := start(t)
	c.asked()
	for _, op := range []string{"ChatChannels", "LostChatMessages", "ForgetChatMessages", "ChatLinks", "GetSandbox", "GetUser", "APITokenPolicy", "ChatThreads"} {
		c.alert("sbx-ana", protocol.AlertQuestion, "Outra?", protocol.InputReady)
		c.db.Fail(op)
		if err := c.s.Pass(ctx); !errors.Is(err, down) {
			t.Errorf("%s: %v", op, err)
		}
	}
	for _, op := range []string{"ChatAccount", "GetUser", "APITokenPolicy", "ChatThreads", "GetSandbox"} {
		c.db.Fail(op)
		if got := c.says("U-ana", "fio-1", "oi"); !strings.Contains(got, "Algo falhou aqui") {
			t.Errorf("%s: %q", op, got)
		}
	}
	for op, call := range map[string]func() error{
		"ChatChannels":      func() error { _, err := c.s.Channels(ctx, c.Admin); return err },
		"ChatLinks":         func() error { _, err := c.s.Channels(ctx, c.Admin); return err },
		"PutChatChannel":    func() error { return c.s.Configure(ctx, c.Admin, "slack", Settings{Enabled: true}) },
		"DeleteChatChannel": func() error { return c.s.Remove(ctx, c.Admin, "slack") },
		"PutChatCode":       func() error { _, err := c.s.NewCode(ctx, c.Ana, "slack"); return err },
	} {
		c.db.Fail(op)
		if err := call(); !errors.Is(err, down) {
			t.Errorf("%s: %v", op, err)
		}
	}
	// O aviso saiu e o fio não foi guardado: repetir a cada volta seria pior.
	c.f.take()
	c.alert("sbx-ana", protocol.AlertQuestion, "Outra?", protocol.InputReady)
	c.db.Fail("PutChatThread")
	if out := c.pass(); len(out) != 1 {
		t.Errorf("%+v", out)
	}
	if out := c.pass(); len(out) != 0 {
		t.Errorf("%+v", out)
	}
	c.db.Fail()
	c.box.listErr = down
	if err := c.s.Pass(ctx); !errors.Is(err, down) {
		t.Error(err)
	}
}

func TestBancoForaAoLigarEComandar(t *testing.T) {
	down := storetest.ErrInjected
	c := start(t)
	// Sem ler o canal ou reservar a mensagem, o serviço tenta de novo: nada se perde.
	for _, op := range []string{"ChatChannels", "TakeChatMessage"} {
		c.db.Fail(op)
		if err := c.receive(Incoming{ID: "ev-" + op, Account: "U-ana", At: Address{dm, ""}, Direct: true, Text: "oi"}); !errors.Is(err, down) {
			t.Errorf("%s: %v", op, err)
		}
	}
	for _, op := range []string{"ChatChannels", "ChatLinks"} {
		c.db.Fail(op)
		if _, err := c.s.Accounts(ctx, c.Ana); !errors.Is(err, down) {
			t.Errorf("%s: %v", op, err)
		}
	}
	c.db.Fail("ChatChannels")
	_, noCode := c.s.NewCode(ctx, c.Ana, "slack")
	for name, err := range map[string]error{
		"configurar": c.s.Configure(ctx, c.Admin, "slack", Settings{Enabled: true}),
		"testar":     c.s.Test(ctx, c.Admin, "slack"),
		"código":     noCode,
	} {
		if !errors.Is(err, down) {
			t.Errorf("%s: %v", name, err)
		}
	}
	c.db.Fail()
	code, err := c.s.NewCode(ctx, c.Ana, "slack")
	c.must(err)
	c.db.Fail("TakeChatCode")
	if got := c.says("U-ana", "topo", code.Code); !strings.Contains(got, "Algo falhou aqui") {
		t.Errorf("%q", got)
	}
	c.db.Fail()
	c.asked()
	fails := func(op, thread, text string) {
		t.Helper()
		c.db.Fail(op)
		if got := c.says("U-ana", thread, text); !strings.Contains(got, "Algo falhou aqui") {
			t.Errorf("%s, %s: %q", op, text, got)
		}
	}
	fails("GetSandbox", "topo", "sessões")
	fails("PutChatThread", "fio-1", "silenciar")
	fails("PutChatThread", "fio-1", "postgres")
	if len(c.box.typed) != 0 {
		t.Errorf("nada podia ter sido digitado: %v", c.box.typed)
	}
	// A situação do canal e o fim da mensagem não guardados não estragam a conversa.
	c.db.Fail("NoteChatChannel", "EndChatMessage")
	if got := c.says("U-ana", "fio-1", "postgres"); !strings.Contains(got, "Entregue") {
		t.Errorf("%q", got)
	}
	c.box.listErr = down
	fails("", "topo", "sessões")
	fails("", "fio-1", "postgres")
}

func TestSegredoPartidoPorUmCaractereInvisivel(t *testing.T) {
	const token = "ghp_0123456789abcdefghijklmnopqrstuvwxyz"
	got, _ := outgoing("use "+token[:12]+"\u200b"+token[12:]+" agora", maxQuote)
	if strings.Contains(got, token[:12]) || !strings.Contains(got, "agora") {
		t.Errorf("%q", got)
	}
}

// A sandbox pode forjar uma resposta enorme: ela é cortada antes de se procurar credenciais, e
// o corte não parte uma ao meio.
func TestTextoEnormeECortadoAntes(t *testing.T) {
	const token = "ghp_0123456789abcdefghijklmnopqrstuvwxyz"
	long := strings.Repeat("a ", protocol.MaxReply/2-4) + token + strings.Repeat(" b", 1<<20)
	if got, cut := shorten(long); !cut || len(got) > protocol.MaxReply || strings.Contains(got, "ghp_") {
		t.Errorf("%d %v %q", len(got), cut, got[len(got)-20:])
	}
	if got, cut := shorten(token); cut || got != token {
		t.Errorf("%q", got)
	}
	if got, cut := outgoing("a"+strings.Repeat(" ", protocol.MaxReply), maxQuote); !cut || got != "a…" {
		t.Errorf("%q %v", got, cut)
	}
}

func TestWatchParaComOContexto(t *testing.T) {
	c := start(t)
	c.linkAna()
	c.alert("sbx-ana", protocol.AlertQuestion, "Qual?", protocol.InputReady)
	stop, cancel := context.WithCancel(ctx)
	c.f.onSend = cancel
	c.s.Watch(stop, time.Hour)
	if out := c.f.take(); len(out) != 1 {
		t.Errorf("%+v", out)
	}
}

func TestFormato(t *testing.T) {
	m := Message{Title: "T", Text: "x", Quote: "a\nb", Links: []Link{{"u", "l"}}}
	got := m.Format(strings.ToUpper, func(s string) string { return "*" + s + "*" }, func(l Link) string { return l.Label + "=" + l.URL })
	if got != "*T*\nX\n> A\n> B\nl=u" {
		t.Errorf("%q", got)
	}
}

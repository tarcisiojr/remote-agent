package sharing

import (
	"context"
	"errors"
	"fmt"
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

const sbx = "sbx-1"

// born é quando as sessões da cena nasceram, como o tmux conta: em segundos.
var born = time.Unix(1_700_000_000, 0)

// connected é o que o Relay vê.
type connected struct {
	list []cp.LiveSandbox
	err  error
}

func (c *connected) List(context.Context) ([]cp.LiveSandbox, error) { return c.list, c.err }

// scene é a sandbox da Ana, no time web com a Bia e o Caio (que administra).
// Duda está só na plataforma.
type scene struct {
	*testing.T
	cptest.Env
	db     *storetest.Faulty
	live   *connected
	typist typist
	files  attachments
	s      *Service
	duda   cp.User
	// clock é a hora do serviço.
	mu    sync.Mutex
	clock time.Time
}

// typist é a sandbox que digita; answer nil entrega.
type typist struct {
	mu     sync.Mutex
	typed  []string
	answer func() (cp.SuggestionDelivery, error)
}

func (p *typist) SuggestInput(_ context.Context, sandboxID, session string, at time.Time, text string, lineEmpty bool) (cp.SuggestionDelivery, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.typed = append(p.typed, fmt.Sprintf("%s/%s %d %v %s", sandboxID, session, at.Unix(), lineEmpty, text))
	if p.answer != nil {
		return p.answer()
	}
	return cp.DeliverySent, nil
}

func (p *typist) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.typed)
}

func newScene(t *testing.T) *scene {
	t.Helper()
	c := &scene{T: t, Env: cptest.Setup(t, nil, nil), clock: time.Now(), live: &connected{list: []cp.LiveSandbox{{ID: sbx, Sessions: []protocol.SessionInfo{{Name: "main", CreatedAt: born}, {Name: "outra", CreatedAt: born}}, Reported: true, Attachments: true}}}}
	c.duda = c.Person(t, "duda", cp.RoleDev)
	c.Team(t, "web", map[*cp.User]cp.TeamRole{&c.Ana: cp.TeamMember, &c.Bia: cp.TeamMember, &c.Admin: cp.TeamMaintainer})
	c.must(c.Store.CreateSandbox(ctx, cp.Sandbox{ID: sbx, OwnerID: c.Ana.ID, TeamID: "web", Title: "Loja", Blueprint: "linux-claude", State: cp.StateRunning}, cp.Quota{}))
	c.db = storetest.NewFaulty(c.Store)
	c.s = New(c.db, c.Svc, c.live, &c.typist, &c.files, cptest.QuietLog())
	c.s.now = func() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.clock }
	return c
}

func (c *scene) must(err error) {
	c.Helper()
	if err != nil {
		c.Fatal(err)
	}
}

func (c *scene) pass(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.clock = c.clock.Add(d)
}

func (c *scene) policy(org, team cp.Sharing) {
	c.Helper()
	c.must(c.Store.SetOrganization(ctx, cp.Organization{Name: "Acme", Policy: cp.TeamPolicy{Sharing: org}}))
	c.must(c.Store.UpdateTeam(ctx, cp.Team{ID: "web", Name: "web", Policy: cp.TeamPolicy{Sharing: team}}))
}

func (c *scene) invite(email string) Share {
	c.Helper()
	got, err := c.s.Share(ctx, c.Ana, sbx, "main", Request{Email: email, Seconds: 3600})
	if err != nil || len(got) != 1 {
		c.Fatalf("convite a %s: %+v %v", email, got, err)
	}
	return got[0]
}

func signedIn(context.Context) error { return nil }

func (c *scene) open(user cp.User, id string) *Watch {
	c.Helper()
	w, err := c.s.Open(ctx, user, id, signedIn)
	c.must(err)
	c.Cleanup(w.Close)
	return w
}

// ended confere que a conexão acabou pelo motivo.
func (c *scene) ended(w *Watch, why Reason) {
	c.Helper()
	select {
	case <-w.Done():
	case <-time.After(5 * time.Second):
		c.Fatal("a conexão continua aberta")
	}
	if got := context.Cause(w); !errors.Is(got, why) {
		c.Errorf("motivo: %v, esperado %v", got, why)
	}
}

func (c *scene) alive(w *Watch) {
	c.Helper()
	if w.Err() != nil {
		c.Fatalf("a conexão caiu: %v", context.Cause(w))
	}
}

func (c *scene) list(user cp.User, sandboxID, session string) ([]Share, error) {
	o, err := c.s.Overview(ctx, user, sandboxID, session)
	return o.Shares, err
}

func (c *scene) audited() string {
	c.Helper()
	list, err := c.Store.PageAudit(ctx, cp.PageQuery{Limit: 100, Asc: true})
	c.must(err)
	out := []string{}
	for _, a := range list {
		if strings.HasPrefix(a.Action, "session.") {
			out = append(out, a.Actor+" "+a.Action+" "+a.Detail)
		}
	}
	return strings.Join(out, "\n")
}

func TestConvidarAcompanharEParar(t *testing.T) {
	c := newScene(t)
	share := c.invite(" BIA@x.com ")
	if share.Name != "Bia" || share.TeamID != "web" || share.Watching || !share.ExpiresAt.Equal(c.clock.UTC().Truncate(time.Microsecond).Add(time.Hour)) {
		t.Errorf("convite: %+v", share)
	}
	got, err := c.s.Received(ctx, c.Bia)
	if err != nil || len(got) != 1 || got[0].SandboxTitle != "Loja" || got[0].OwnerName != "Ana" || got[0].Session != "main" || got[0].ID != share.ID {
		t.Fatalf("recebidos: %+v %v", got, err)
	}
	w := c.open(c.Bia, share.ID)
	if strings.Contains(c.audited(), "watch_open") {
		t.Error("registrou a abertura antes de a tela aparecer")
	}
	w.Opened()
	w.Opened()
	list, err := c.list(c.Ana, sbx, "main")
	if err != nil || len(list) != 1 || !list[0].Watching {
		t.Errorf("quem está vendo: %+v %v", list, err)
	}
	// Convidar de novo mantém o endereço e a conexão.
	if again := c.invite("bia@x.com"); again.ID != share.ID || !again.Watching {
		t.Errorf("convite refeito: %+v", again)
	}
	c.alive(w)
	c.must(c.s.Stop(ctx, c.Ana, sbx, cp.ShareFilter{ID: share.ID}))
	c.ended(w, Revoked)
	w.Close()
	w.Close() // de novo, não conta duas saídas
	if _, err := c.s.Open(ctx, c.Bia, share.ID, signedIn); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("depois de revogado: %v", err)
	}
	if err := c.s.Stop(ctx, c.Ana, sbx, cp.ShareFilter{ID: share.ID}); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("parar de novo: %v", err)
	}
	log := c.audited()
	for _, want := range []string{"session.share sessão=main com=bia@x.com até=", "Bia session.watch_open sessão=main dono=ana@x.com",
		"Ana session.unshare sessão=main com=bia@x.com motivo=revogado", "Bia session.watch_close sessão=main dono=ana@x.com duração=0s motivo=revogado"} {
		if strings.Count(log, want) < 1 || strings.Contains(want, "session.watch_") && strings.Count(log, want) != 1 {
			t.Errorf("auditoria sem %q:\n%s", want, log)
		}
	}
}

func TestQuemNaoPodeCompartilhar(t *testing.T) {
	c := newScene(t)
	share := c.invite("bia@x.com")
	req := Request{Email: "duda@x.com", Seconds: 3600}
	for name, user := range map[string]cp.User{"convidada": c.Bia, "administrador e maintainer": c.Admin, "de fora": c.duda} {
		_, invite := c.s.Share(ctx, user, sbx, "main", req)
		_, list := c.list(user, sbx, "main")
		for what, err := range map[string]error{"convidar": invite, "listar": list, "parar": c.s.Stop(ctx, user, sbx, cp.ShareFilter{})} {
			if !errors.Is(err, cp.ErrNotFound) {
				t.Errorf("%s, %s: %v", name, what, err)
			}
		}
		if user.ID != c.Bia.ID {
			if _, err := c.s.Open(ctx, user, share.ID, signedIn); !errors.Is(err, cp.ErrNotFound) {
				t.Errorf("%s com o convite de outra pessoa: %v", name, err)
			}
		}
	}
	token := c.Ana
	token.Token = &cp.TokenUse{ID: "t", Scopes: cp.Scopes}
	if _, err := c.s.Share(ctx, token, sbx, "main", req); !errors.Is(err, cp.ErrForbidden) {
		t.Errorf("token de API convidando: %v", err)
	}
	guest := c.Bia
	guest.Token = token.Token
	if _, err := c.s.Open(ctx, guest, share.ID, signedIn); !errors.Is(err, cp.ErrForbidden) {
		t.Errorf("token de API acompanhando: %v", err)
	}
	if got, err := c.s.Received(ctx, guest); err != nil || len(got) != 0 {
		t.Errorf("token de API listando: %+v %v", got, err)
	}
	for _, id := range []string{"", "shr-nao"} {
		if _, err := c.s.Open(ctx, c.Bia, id, signedIn); !errors.Is(err, cp.ErrNotFound) {
			t.Errorf("convite %q: %v", id, err)
		}
	}
}

func TestQuemNaoPodeSerConvidado(t *testing.T) {
	c := newScene(t)
	ask := func(req Request) error {
		_, err := c.s.Share(ctx, c.Ana, sbx, "main", req)
		return err
	}
	// O e-mail que ninguém usa e o de quem é de fora respondem o mesmo.
	unknown, outsider := ask(Request{Email: "ninguem@x.com", Seconds: 3600}), ask(Request{Email: "duda@x.com", Seconds: 3600})
	if !errors.Is(unknown, cp.ErrInvalidInput) || unknown.Error() != outsider.Error() {
		t.Errorf("a recusa conta quem tem conta: %v / %v", unknown, outsider)
	}
	// Quem só audita não acompanha: do time, a recusa diz por quê; de fora, não.
	audits := c.Person(t, "aud", cp.RoleAuditor)
	c.must(c.Store.AddMember(ctx, "web", audits.ID, cp.TeamMember))
	if err := ask(Request{Email: "aud@x.com", Seconds: 3600}); !errors.Is(err, cp.ErrInvalidInput) || !strings.Contains(err.Error(), "só audita") {
		t.Errorf("auditor do time: %v", err)
	}
	for name, req := range map[string]Request{
		"si mesma": {Email: "ana@x.com", Seconds: 3600}, "ninguém": {Seconds: 3600}, "os dois": {Email: "bia@x.com", TeamID: "web", Seconds: 3600},
		"sem prazo": {Email: "bia@x.com"}, "prazo curto": {Email: "bia@x.com", Seconds: 299}, "prazo longo": {Email: "bia@x.com", Seconds: 86401},
		"time alheio": {TeamID: "nao", Seconds: 3600},
	} {
		if err := ask(req); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, session := range []string{"nao", ""} {
		if _, err := c.s.Share(ctx, c.Ana, sbx, session, Request{Email: "bia@x.com", Seconds: 3600}); !errors.Is(err, cp.ErrConflict) {
			t.Errorf("sessão %q: %v", session, err)
		}
	}
	// Quem administra segue a mesma regra de times que qualquer pessoa.
	c.must(c.Store.RemoveMember(ctx, "web", c.Admin.ID))
	if err := ask(Request{Email: "ops@x.com", Seconds: 3600}); err == nil || err.Error() != unknown.Error() {
		t.Errorf("administrador de fora: %v", err)
	}
	// Com a regra ligada, quem é de fora entra; quem audita, não, nem o e-mail diz.
	c.must(c.Store.RemoveMember(ctx, "web", audits.ID))
	c.policy(cp.Sharing{OutsideTeam: new(true)}, cp.Sharing{})
	if share := c.invite("duda@x.com"); share.TeamID != "" {
		t.Errorf("de fora: %+v", share)
	}
	c.invite("ops@x.com")
	if err := ask(Request{Email: "aud@x.com", Seconds: 3600}); err == nil || err.Error() != unknown.Error() {
		t.Errorf("auditor de fora: %v", err)
	}
	c.policy(cp.Sharing{}, cp.Sharing{Watch: new(false)})
	if err := ask(Request{Email: "bia@x.com", Seconds: 3600}); !errors.Is(err, cp.ErrForbidden) {
		t.Errorf("desligado pelo time: %v", err)
	}
	c.live.list = nil
	c.policy(cp.Sharing{}, cp.Sharing{})
	if err := ask(Request{Email: "bia@x.com", Seconds: 3600}); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("sandbox desconectada: %v", err)
	}
}

// O convite ao time vale para quem está nele agora, menos quem administra.
func TestConviteAoTime(t *testing.T) {
	c := newScene(t)
	got, err := c.s.Share(ctx, c.Ana, sbx, "main", Request{TeamID: "web", Seconds: 3600})
	if err != nil || len(got) != 1 || got[0].UserID != c.Bia.ID {
		t.Fatalf("convidados: %+v %v", got, err)
	}
	w := c.open(c.Bia, got[0].ID)
	c.must(c.Store.AddMember(ctx, "web", c.duda.ID, cp.TeamMember))
	c.duda, _ = c.Store.GetUser(ctx, c.duda.ID)
	if list, err := c.s.Received(ctx, c.duda); err != nil || len(list) != 0 {
		t.Errorf("quem entrou depois: %+v %v", list, err)
	}
	// Sair e voltar não devolve o acesso.
	c.must(c.Store.RemoveMember(ctx, "web", c.Bia.ID))
	c.must(c.Store.AddMember(ctx, "web", c.Bia.ID, cp.TeamMember))
	c.must(c.s.Refresh(ctx))
	c.ended(w, Lost)
	c.must(c.Store.RemoveMember(ctx, "web", c.Bia.ID))
	c.must(c.Store.RemoveMember(ctx, "web", c.duda.ID))
	if _, err := c.s.Share(ctx, c.Ana, sbx, "main", Request{TeamID: "web", Seconds: 3600}); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("time sem ninguém: %v", err)
	}
}

// Tudo o que tira o acesso derruba a conexão aberta e apaga o convite: desfazer
// a mudança não o devolve.
func TestOQueEncerraOAcesso(t *testing.T) {
	state := func(c *scene, to cp.SandboxState) {
		c.must(c.Store.UpdateSandbox(ctx, sbx, cp.StateRunning, to, "", ""))
	}
	for name, step := range map[string]struct {
		why Reason
		do  func(c *scene)
	}{
		"bloquear a convidada":  {Lost, func(c *scene) { c.must(c.Store.SetUserAccess(ctx, c.Bia.ID, cp.RoleDev, true)) }},
		"virar auditora":        {Lost, func(c *scene) { c.must(c.Store.SetUserAccess(ctx, c.Bia.ID, cp.RoleAuditor, false)) }},
		"bloquear a dona":       {Lost, func(c *scene) { c.must(c.Store.SetUserAccess(ctx, c.Ana.ID, cp.RoleDev, true)) }},
		"a organização desliga": {Lost, func(c *scene) { c.policy(cp.Sharing{Watch: new(false)}, cp.Sharing{}) }},
		"o time desliga":        {Lost, func(c *scene) { c.policy(cp.Sharing{}, cp.Sharing{Watch: new(false)}) }},
		"o prazo máximo encurta": {Expired, func(c *scene) {
			c.pass(10 * time.Minute)
			c.policy(cp.Sharing{MaxSeconds: new(int64(300))}, cp.Sharing{})
		}},
		"o prazo acaba":          {Expired, func(c *scene) { c.pass(time.Hour) }},
		"a sandbox suspende":     {SessionEnded, func(c *scene) { state(c, cp.StateSuspending) }},
		"tirar do time":          {Lost, func(c *scene) { c.must(c.Store.RemoveMember(ctx, "web", c.Bia.ID)) }},
		"a dona sai do time":     {Lost, func(c *scene) { c.must(c.Store.RemoveMember(ctx, "web", c.Ana.ID)) }},
		"apagar o time":          {Lost, func(c *scene) { c.must(c.Store.DeleteTeam(ctx, "web")) }},
		"apagar a sandbox":       {Lost, func(c *scene) { c.must(c.Store.DeleteSandbox(ctx, sbx)) }},
		"encerrar a sessão":      {SessionEnded, func(c *scene) { c.must(c.s.EndSession(ctx, sbx, "main")) }},
		"encerrar as da sandbox": {SessionEnded, func(c *scene) { c.must(c.s.EndSession(ctx, sbx, "")) }},
	} {
		t.Run(name, func(t *testing.T) {
			c := newScene(t)
			w := c.open(c.Bia, c.invite("bia@x.com").ID)
			c.must(c.s.Refresh(ctx))
			c.alive(w)
			step.do(c)
			c.must(c.s.Refresh(ctx))
			c.ended(w, step.why)
			if left, _ := c.Store.SessionShares(ctx, cp.ShareFilter{}); len(left) != 0 {
				t.Errorf("o convite ficou: %+v", left)
			}
			if _, err := c.s.Open(ctx, c.Bia, w.ID, signedIn); !errors.Is(err, cp.ErrNotFound) {
				t.Errorf("reabrir: %v", err)
			}
		})
	}
}

func TestEncerrarUmaSessaoNaoMexeNasOutras(t *testing.T) {
	c := newScene(t)
	other, err := c.s.Share(ctx, c.Ana, sbx, "outra", Request{Email: "bia@x.com", Seconds: 3600})
	c.must(err)
	first, second := c.open(c.Bia, c.invite("bia@x.com").ID), c.open(c.Bia, other[0].ID)
	c.must(c.s.EndSession(ctx, "", ""))
	c.must(c.s.EndSession(ctx, sbx, "main"))
	c.ended(first, SessionEnded)
	c.alive(second)
	c.must(c.s.Stop(ctx, c.Ana, sbx, cp.ShareFilter{Session: "outra"}))
	c.ended(second, Revoked)
}

func TestPrazoFechaSozinho(t *testing.T) {
	c := newScene(t)
	share := c.invite("bia@x.com")
	c.pass(time.Hour - 50*time.Millisecond)
	c.ended(c.open(c.Bia, share.ID), Expired)
	c.pass(time.Second)
	if list, err := c.list(c.Ana, sbx, "main"); err != nil || len(list) != 0 {
		t.Errorf("vencido na lista: %+v %v", list, err)
	}
	if list, err := c.s.Received(ctx, c.Bia); err != nil || len(list) != 0 {
		t.Errorf("vencido entre os recebidos: %+v %v", list, err)
	}
}

// Trocar o que a pessoa pode fazer, sem dizer o prazo, não muda até quando.
func TestTrocarONivelNaoMudaOPrazo(t *testing.T) {
	c := newScene(t)
	change := Request{Email: "bia@x.com", Level: cp.ShareSuggest}
	if _, err := c.s.Share(ctx, c.Ana, sbx, "main", change); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("sem convite: %v", err)
	}
	if _, err := c.s.Share(ctx, c.Ana, sbx, "main", Request{TeamID: "web"}); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("ao time, sem prazo: %v", err)
	}
	made := c.invite("bia@x.com")
	w := c.open(c.Bia, made.ID)
	c.pass(58 * time.Minute) // falta menos que o menor prazo de um convite
	for _, level := range []cp.ShareLevel{cp.ShareSuggest, cp.ShareWatch} {
		change.Level = level
		got, err := c.s.Share(ctx, c.Ana, sbx, "main", change)
		if err != nil || got[0].ID != made.ID || got[0].Level != level || !got[0].ExpiresAt.Equal(made.ExpiresAt) {
			t.Errorf("%s: %+v %v, esperado até %s", level, got, err, made.ExpiresAt)
		}
	}
	c.alive(w)
	if _, err := c.s.Share(ctx, c.Ana, sbx, "outra", change); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("na outra sessão: %v", err)
	}
	c.live.list[0].Sessions[0].CreatedAt = born.Add(time.Hour)
	if _, err := c.s.Share(ctx, c.Ana, sbx, "main", change); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("em outra sessão de mesmo nome: %v", err)
	}
	c.live.list[0].Sessions[0].CreatedAt = born
	c.db.Fail("SessionShares")
	if _, err := c.s.Share(ctx, c.Ana, sbx, "main", change); err == nil {
		t.Error("sem o banco, deveria falhar")
	}
	c.db.Fail()
	c.pass(3 * time.Minute)
	if _, err := c.s.Share(ctx, c.Ana, sbx, "main", change); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("vencido: %v", err)
	}
}

func TestFimDoLogin(t *testing.T) {
	c := newScene(t)
	var login error
	w, err := c.s.Open(ctx, c.Bia, c.invite("bia@x.com").ID, func(context.Context) error { return login })
	c.must(err)
	defer w.Close()
	c.must(c.s.Refresh(ctx))
	c.alive(w)
	login = errors.New("banco fora")
	if err := c.s.Refresh(ctx); err == nil {
		t.Error("a falha precisa aparecer")
	}
	c.alive(w)
	login = cp.ErrLoginEnded
	c.must(c.s.Refresh(ctx))
	c.ended(w, SignedOut)
}

// Sem o banco, a conexão dura um pouco e fecha: não dá para saber se ainda vale.
func TestSemOBancoAConexaoFecha(t *testing.T) {
	for _, method := range []string{"SessionShares", "GetUser", "Organization"} {
		t.Run(method, func(t *testing.T) {
			c := newScene(t)
			w := c.open(c.Bia, c.invite("bia@x.com").ID)
			c.db.Fail(method)
			c.pass(30 * time.Second)
			if err := c.s.Refresh(ctx); !errors.Is(err, storetest.ErrInjected) {
				t.Errorf("falha: %v", err)
			}
			c.alive(w)
			c.pass(31 * time.Second)
			_ = c.s.Refresh(ctx)
			c.ended(w, Unavailable)
			c.db.Fail()
			c.open(c.Bia, w.ID) // o convite continua: o banco só não respondia
		})
	}
}

// Se o convite não pôde ser apagado, quem perdeu o acesso sai do mesmo jeito.
func TestFalhaAoApagarNaoDeixaAConexao(t *testing.T) {
	c := newScene(t)
	w := c.open(c.Bia, c.invite("bia@x.com").ID)
	c.policy(cp.Sharing{Watch: new(false)}, cp.Sharing{})
	c.db.Fail("DeleteSessionShares")
	if err := c.s.Refresh(ctx); !errors.Is(err, storetest.ErrInjected) {
		t.Errorf("falha: %v", err)
	}
	c.ended(w, Lost)
	if err := c.s.Stop(ctx, c.Ana, sbx, cp.ShareFilter{}); !errors.Is(err, storetest.ErrInjected) {
		t.Errorf("parar sem o banco: %v", err)
	}
}

func TestFalhasDoBancoNaoLiberam(t *testing.T) {
	c := newScene(t)
	share := c.invite("bia@x.com")
	for _, method := range []string{"SessionShares", "GetSandbox", "GetUser", "Organization", "GetTeam"} {
		c.db.Fail(method)
		if _, err := c.s.Open(ctx, c.Bia, share.ID, signedIn); !errors.Is(err, storetest.ErrInjected) && method != "GetTeam" {
			t.Errorf("%s: %v", method, err)
		}
	}
	for _, method := range []string{"PutSessionShares", "GetSandbox", "Organization"} {
		c.db.Fail(method)
		if _, err := c.s.Share(ctx, c.Ana, sbx, "main", Request{Email: "bia@x.com", Seconds: 3600}); !errors.Is(err, storetest.ErrInjected) {
			t.Errorf("convidar sem %s: %v", method, err)
		}
	}
	for _, method := range []string{"GetUser", "ListUsers", "ListMembers", "SessionShares", "GetTeam"} {
		c.db.Fail(method)
		for what, try := range map[string]func() error{
			"convidar": func() error {
				_, err := c.s.Share(ctx, c.Ana, sbx, "main", Request{Email: "bia@x.com", Seconds: 3600})
				return err
			},
			"ao time": func() error {
				_, err := c.s.Share(ctx, c.Ana, sbx, "main", Request{TeamID: "web", Seconds: 3600})
				return err
			},
			"ver convites": func() error { _, err := c.s.Overview(ctx, c.Ana, sbx, "main"); return err },
			"recebidas":    func() error { _, err := c.s.Received(ctx, c.Bia); return err },
		} {
			// A falha aparece; o que não depende do que falhou segue funcionando.
			if err := try(); err != nil && !errors.Is(err, storetest.ErrInjected) {
				t.Errorf("%s sem %s: %v", what, method, err)
			}
		}
	}
	c.db.Fail()
	c.live.err = errors.New("relay fora")
	if _, err := c.s.Share(ctx, c.Ana, sbx, "main", Request{Email: "bia@x.com", Seconds: 3600}); !errors.Is(err, c.live.err) {
		t.Errorf("sem o relay: %v", err)
	}
}

// revoking apaga o convite logo depois da primeira leitura, como um dono que
// para de compartilhar enquanto a pessoa entra.
type revoking struct {
	*storetest.Faulty
	reads int
}

func (r *revoking) SessionShares(ctx context.Context, f cp.ShareFilter) ([]cp.SessionShare, error) {
	list, err := r.Faulty.SessionShares(ctx, f)
	if r.reads++; r.reads == 1 {
		_, _ = r.DeleteSessionShares(ctx, f)
	}
	return list, err
}

func TestRevogarEnquantoAPessoaEntra(t *testing.T) {
	c := newScene(t)
	share := c.invite("bia@x.com")
	c.s.store = &revoking{Faulty: c.db}
	if _, err := c.s.Open(ctx, c.Bia, share.ID, signedIn); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("entrou: %v", err)
	}
	if len(c.s.watching.list()) != 0 {
		t.Error("a conexão ficou registrada")
	}
}

func TestQuantosAcompanham(t *testing.T) {
	c := newScene(t)
	share := c.invite("bia@x.com")
	var last *Watch
	for range maxWindows {
		last = c.open(c.Bia, share.ID)
	}
	if _, err := c.s.Open(ctx, c.Bia, share.ID, signedIn); !errors.Is(err, TooManyWindows) {
		t.Errorf("janela a mais: %v", err)
	}
	last.Close()
	c.open(c.Bia, share.ID)

	for i := range maxWatching {
		name := "p" + string(rune('a'+i))
		p := c.Person(t, name, cp.RoleDev)
		c.must(c.Store.AddMember(ctx, "web", p.ID, cp.TeamMember))
		p, _ = c.Store.GetUser(ctx, p.ID)
		_, err := c.s.Open(ctx, p, c.invite(name+"@x.com").ID, signedIn)
		if full := i == maxWatching-1; full != errors.Is(err, Full) {
			t.Errorf("pessoa %d: %v", i+2, err)
		}
	}
}

// Conferir, revogar, entrar e sair ao mesmo tempo não deixa ninguém para trás.
func TestTudoAoMesmoTempo(t *testing.T) {
	c := newScene(t)
	var wg sync.WaitGroup
	var mu sync.Mutex
	opened := []*Watch{}
	share := c.invite("bia@x.com")
	for range 20 {
		wg.Go(func() {
			if w, err := c.s.Open(ctx, c.Bia, share.ID, signedIn); err == nil {
				mu.Lock()
				opened = append(opened, w)
				mu.Unlock()
			}
		})
		wg.Go(func() { _ = c.s.Refresh(ctx) })
	}
	wg.Go(func() { _ = c.s.Stop(ctx, c.Ana, sbx, cp.ShareFilter{}) })
	wg.Wait()
	for _, w := range opened {
		<-w.Done()
		// Quem confere no meio da revogação só vê que o convite sumiu.
		if why := context.Cause(w); !errors.Is(why, Revoked) && !errors.Is(why, Lost) {
			t.Errorf("motivo: %v", why)
		}
		w.Close()
	}
	if left := c.s.watching.list(); len(left) != 0 {
		t.Errorf("%d conexões ficaram", len(left))
	}
}

func TestRunParaComOContexto(t *testing.T) {
	c := newScene(t)
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	c.s.Run(stopped)
}

func TestTodoMotivoTemNomeNaAuditoria(t *testing.T) {
	seen := []string{}
	for _, r := range []Reason{Revoked, Expired, SessionEnded, Lost, SignedOut, Unavailable, TooManyWindows, Full} {
		if r.code() == "" || r.Error() == "" || slices.Contains(seen, r.code()) {
			t.Errorf("%q: %q", r, r.code())
		}
		seen = append(seen, r.code())
	}
}

// O nome da sessão se repete. O convite é da conversa em que foi feito: nem quem
// entra depois nem quem confere de tempos em tempos o leva para a seguinte.
func TestOConviteNaoPassaParaOutraSessaoDeMesmoNome(t *testing.T) {
	for name, sessions := range map[string][]protocol.SessionInfo{
		"outra com o nome": {{Name: "main", CreatedAt: born.Add(time.Second)}},
		"só acabou":        {},
	} {
		t.Run(name, func(t *testing.T) {
			c := newScene(t)
			w := c.open(c.Bia, c.invite("bia@x.com").ID)
			c.live.list[0].Sessions = sessions
			if _, err := c.s.Open(ctx, c.Bia, w.ID, signedIn); !errors.Is(err, cp.ErrNotFound) {
				t.Errorf("abriu: %v", err)
			}
			for what, count := range map[string]func() int{
				"recebidos":   func() int { l, _ := c.s.Received(ctx, c.Bia); return len(l) },
				"para a dona": func() int { l, _ := c.list(c.Ana, sbx, "main"); return len(l) },
			} {
				if n := count(); n != 0 {
					t.Errorf("%s: %d", what, n)
				}
			}
			c.must(c.s.Refresh(ctx))
			c.ended(w, SessionEnded)
			if left, _ := c.Store.SessionShares(ctx, cp.ShareFilter{}); len(left) != 0 {
				t.Errorf("o convite ficou: %+v", left)
			}
		})
	}
}

// Sem saber se a sessão é a mesma, a tela não abre, mas o convite fica: a
// sandbox pode só ter perdido a conexão, ou acabado de voltar.
func TestSemConfirmarASessaoATelaNaoAbre(t *testing.T) {
	for name, lose := range map[string]func(c *scene){
		"desconectada":          func(c *scene) { c.live.list = nil },
		"ainda sem relatório":   func(c *scene) { c.live.list = []cp.LiveSandbox{{ID: sbx}} },
		"Relay fora de alcance": func(c *scene) { c.live.err = errors.New("relay fora") },
	} {
		t.Run(name, func(t *testing.T) {
			c := newScene(t)
			share, before := c.invite("bia@x.com"), c.live.list
			lose(c)
			if _, err := c.s.Open(ctx, c.Bia, share.ID, signedIn); !errors.Is(err, Unavailable) {
				t.Errorf("abriu: %v", err)
			}
			c.must(c.s.Refresh(ctx))
			if got, err := c.s.Received(ctx, c.Bia); err != nil || len(got) != 1 {
				t.Errorf("recebidos: %+v %v", got, err)
			}
			c.live.list, c.live.err = before, nil
			c.open(c.Bia, share.ID)
		})
	}
}

// stuck é o banco que não responde nem falha: só o contexto o solta.
type stuck struct{ *storetest.Faulty }

func (stuck) SessionShares(ctx context.Context, _ cp.ShareFilter) ([]cp.SessionShare, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestBancoTravadoNaoSeguraAConexao(t *testing.T) {
	c := newScene(t)
	w := c.open(c.Bia, c.invite("bia@x.com").ID)
	c.s.store, c.s.patience = stuck{c.db}, 10*time.Millisecond
	c.pass(grace + time.Second)
	done := make(chan struct{})
	go func() { c.s.Recheck(ctx); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("a conferência ficou presa ao banco")
	}
	c.ended(w, Unavailable)
}

// Quem pediu foi embora antes da resposta: o que ele pediu termina assim mesmo.
func TestEncerrarNaoParaNoMeio(t *testing.T) {
	gone, cancel := context.WithCancel(ctx)
	cancel()
	for name, end := range map[string]func(c *scene) error{
		"a sessão acabou":     func(c *scene) error { return c.s.EndSession(gone, sbx, "main") },
		"a dona parou":        func(c *scene) error { return c.s.Stop(gone, c.Ana, sbx, cp.ShareFilter{}) },
		"alguém saiu do time": func(c *scene) error { c.s.Leaving(ctx, "web", c.Bia.ID)(gone); return nil },
	} {
		t.Run(name, func(t *testing.T) {
			c := newScene(t)
			w := c.open(c.Bia, c.invite("bia@x.com").ID)
			c.s.store = heeding{c.db}
			c.must(end(c))
			if w.Err() == nil {
				t.Error("a conexão continua aberta")
			}
		})
	}
}

// heeding é um banco que recusa o contexto que já acabou, como o de verdade.
type heeding struct{ *storetest.Faulty }

func (h heeding) DeleteSessionShares(ctx context.Context, f cp.ShareFilter) ([]cp.SessionShare, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return h.Faulty.DeleteSessionShares(ctx, f)
}

// A saída do time leva só os convites que ele sustentava, e cada fim é registrado.
func TestSairDoTimeRegistraOFim(t *testing.T) {
	for name, who := range map[string]func(c *scene) string{
		"a convidada":  func(c *scene) string { return c.Bia.ID },
		"a dona":       func(c *scene) string { return c.Ana.ID },
		"o time acaba": func(*scene) string { return "" },
	} {
		t.Run(name, func(t *testing.T) {
			c := newScene(t)
			w := c.open(c.Bia, c.invite("bia@x.com").ID)
			c.s.Leaving(ctx, "outro", who(c))(ctx)
			c.s.Leaving(ctx, "web", c.duda.ID)(ctx)
			c.alive(w)
			c.s.Leaving(ctx, "web", who(c))(ctx)
			c.ended(w, Lost)
			if log := c.audited(); strings.Count(log, "session.share_end sessão=main com=bia@x.com motivo=acesso ou política") != 1 {
				t.Errorf("auditoria:\n%s", log)
			}
		})
	}
	c := newScene(t)
	c.db.Fail("SessionShares")
	c.s.Leaving(ctx, "web", "")(ctx) // sem o banco, a saída do time segue
}

// Quem administra a plataforma só acompanha se o dono o convidar pelo nome.
func TestQuemAdministraSoEntraPeloNome(t *testing.T) {
	c := newScene(t)
	byTeam, err := c.s.Share(ctx, c.Ana, sbx, "main", Request{TeamID: "web", Seconds: 3600})
	if c.must(err); len(byTeam) != 1 || byTeam[0].UserID != c.Bia.ID {
		t.Fatalf("o convite ao time chegou a quem administra: %+v", byTeam)
	}
	if got, err := c.s.Received(ctx, c.Admin); err != nil || len(got) != 0 {
		t.Errorf("sem convite: %+v %v", got, err)
	}
	if _, err := c.s.Open(ctx, c.Admin, byTeam[0].ID, signedIn); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("com o convite de outra pessoa: %v", err)
	}
	w := c.open(c.Admin, c.invite("ops@x.com").ID)
	// Convidar o time depois não desfaz o convite dela.
	_, err = c.s.Share(ctx, c.Ana, sbx, "main", Request{TeamID: "web", Seconds: 3600})
	c.must(err)
	c.must(c.s.Refresh(ctx))
	c.alive(w)
	c.policy(cp.Sharing{Watch: new(false)}, cp.Sharing{})
	c.must(c.s.Refresh(ctx))
	c.ended(w, Lost)
}

// Quem passa a administrar mantém o convite feito pelo nome e perde o do time.
func TestPromocaoAAdministrador(t *testing.T) {
	for name, req := range map[string]Request{"pelo nome": {Email: "bia@x.com", Seconds: 3600}, "pelo time": {TeamID: "web", Seconds: 3600}} {
		t.Run(name, func(t *testing.T) {
			c := newScene(t)
			made, err := c.s.Share(ctx, c.Ana, sbx, "main", req)
			c.must(err)
			w := c.open(c.Bia, made[0].ID)
			c.must(c.Store.SetUserAccess(ctx, c.Bia.ID, cp.RoleAdmin, false))
			c.must(c.s.Refresh(ctx))
			if req.TeamID == "" {
				c.alive(w)
				return
			}
			c.ended(w, Lost)
			if left, _ := c.Store.SessionShares(ctx, cp.ShareFilter{}); len(left) != 0 {
				t.Errorf("o convite ficou: %+v", left)
			}
		})
	}
}

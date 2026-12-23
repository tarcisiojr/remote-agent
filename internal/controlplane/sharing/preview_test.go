package sharing

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/storetest"
)

const port = 3000

// newPreviewScene é a cena das partes com o preview da Bia ligado na porta 3000.
func newPreviewScene(t *testing.T) *partsScene {
	t.Helper()
	c := newPartsScene(t)
	c.live.list[0].Ports = []int{port, 5173}
	c.policy(cp.Sharing{Preview: new(true)}, cp.Sharing{})
	c.must(c.show(port))
	return c
}

func (c *partsScene) show(port int) error {
	return c.s.SetAccess(ctx, c.Ana, sbx, "main", AccessRequest{ShareID: c.share.ID, PreviewPort: &port})
}

func (c *partsScene) guest(user cp.User) PreviewGuest {
	return PreviewGuest{UserID: user.ID, LoginID: "lgn-1", ShareID: c.share.ID, Port: port}
}

// enter abre o preview como a Bia, e fica nele.
func (c *partsScene) enter() *PreviewVisit {
	c.Helper()
	v, err := c.s.EnterPreview(ctx, c.guest(c.Bia), signedIn)
	c.must(err)
	c.Cleanup(v.Leave)
	return v
}

func (c *partsScene) enterErr(who PreviewGuest) error {
	v, err := c.s.EnterPreview(ctx, who, signedIn)
	if err == nil {
		v.Leave()
	}
	return err
}

func TestQuemAbreOPreviewDoConvite(t *testing.T) {
	c := newPartsScene(t)
	c.live.list[0].Ports = []int{port}
	if err := c.enterErr(c.guest(c.Bia)); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("o convite sozinho: %v", err)
	}
	// Cada regra que fecha basta: a da organização, a do time, a do preview das sandboxes e a
	// instalação sem domínio.
	offers := map[string]func(){
		"de fábrica": func() { c.policy(cp.Sharing{}, cp.Sharing{}) },
		"o time":     func() { c.policy(cp.Sharing{Preview: new(true)}, cp.Sharing{Preview: new(false)}) },
		"as sandboxes da organização": func() {
			c.must(c.Store.SetOrganization(ctx, cp.Organization{Name: "Acme", Policy: cp.TeamPolicy{Sharing: cp.Sharing{Preview: new(true)}, Sandbox: cp.SandboxRules{Preview: new(false)}}}))
		},
		"as sandboxes do time": func() {
			c.policy(cp.Sharing{Preview: new(true)}, cp.Sharing{})
			c.must(c.Store.UpdateTeam(ctx, cp.Team{ID: "web", Name: "web", Policy: cp.TeamPolicy{Sandbox: cp.SandboxRules{Preview: new(false)}}}))
		},
		"sem domínio": func() { c.policy(cp.Sharing{Preview: new(true)}, cp.Sharing{}); c.s.previews = false },
	}
	for name, close := range offers {
		close()
		if err := c.show(port); codeOf(err) != PartNotOffered {
			t.Errorf("%s: %v", name, err)
		}
		c.s.UsePreview()
	}
	c.policy(cp.Sharing{Preview: new(true)}, cp.Sharing{})
	if err := c.show(5173); codeOf(err) != PortClosed {
		t.Errorf("porta que ninguém abriu: %v", err)
	}
	for _, bad := range []int{-1, 65536} {
		if err := c.show(bad); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("porta %d: %v", bad, err)
		}
	}
	if got, err := c.s.Received(ctx, c.Bia); err != nil || got[0].PreviewPort != 0 || got[0].PreviewUp {
		t.Errorf("antes de ligar: %+v %v", got, err)
	}
	c.must(c.show(port))
	over, err := c.s.Overview(ctx, c.Ana, sbx, "main")
	if err != nil || over.Shares[0].PreviewPort != port || !slices.Equal(over.Ports, []int{port}) {
		t.Errorf("a dona vê: %+v %v", over, err)
	}
	if v := c.enter(); v.SandboxID != sbx {
		t.Errorf("sandbox: %q", v.SandboxID)
	}
	if got, err := c.s.OpenPreview(ctx, c.Bia, c.share.ID); err != nil || got != port {
		t.Errorf("abrir: %d %v", got, err)
	}
	for _, want := range []string{"Ana session.access_on sessão=main com=bia@x.com acesso=preview porta=3000", "Bia session.preview_open sessão=main dono=ana@x.com porta=3000"} {
		if n := strings.Count(c.audited(), want); n != 1 {
			t.Errorf("%q, %d vezes:\n%s", want, n, c.audited())
		}
	}
	// O endereço é de uma pessoa e de uma porta, e o preview não abre as outras partes.
	other := c.guest(c.Bia)
	other.Port = 5173
	for name, who := range map[string]PreviewGuest{"outra porta": other, "administrador": c.guest(c.Admin), "a dona": c.guest(c.Ana), "de fora": c.guest(c.duda), "ninguém": {ShareID: c.share.ID, Port: port}} {
		if err := c.enterErr(who); !errors.Is(err, cp.ErrNotFound) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, user := range map[string]cp.User{"administrador": c.Admin, "a dona": c.Ana} {
		if _, err := c.s.OpenPreview(ctx, user, c.share.ID); !errors.Is(err, cp.ErrNotFound) {
			t.Errorf("abrir, %s: %v", name, err)
		}
	}
	token := c.Bia
	token.Token = &cp.TokenUse{ID: "t", Scopes: cp.Scopes}
	if _, err := c.s.OpenPreview(ctx, token, c.share.ID); !errors.Is(err, cp.ErrForbidden) {
		t.Errorf("token de API: %v", err)
	}
	c.refused("só com o preview", true)
	// A aplicação saiu do ar: a permissão fica, e a tela diz.
	c.live.list[0].Ports = nil
	if got, err := c.s.Received(ctx, c.Bia); err != nil || got[0].PreviewPort != port || got[0].PreviewUp {
		t.Errorf("fora do ar: %+v %v", got, err)
	}
}

// previewCuts são os fins das outras partes e os que só o preview tem.
func previewCuts() map[string]previewCut {
	out := map[string]previewCut{
		"a organização desliga o preview das sandboxes": {PartOff, func(c *partsScene) {
			c.must(c.Store.SetOrganization(ctx, cp.Organization{Name: "Acme", Policy: cp.TeamPolicy{Sharing: cp.Sharing{Preview: new(true)}, Sandbox: cp.SandboxRules{Preview: new(false)}}}))
		}},
		"o time desliga o preview das sandboxes": {PartOff, func(c *partsScene) {
			c.must(c.Store.UpdateTeam(ctx, cp.Team{ID: "web", Name: "web", Policy: cp.TeamPolicy{Sandbox: cp.SandboxRules{Preview: new(false)}}}))
		}},
	}
	for name, cut := range cuts {
		out[name] = previewCut{cut.why, cut.do}
	}
	return out
}

type previewCut struct {
	why Reason
	do  func(c *partsScene)
}

// Cada fim derruba na hora a visita, com ou sem pedido em andamento, e desfazê-lo não
// devolve o acesso.
func TestOQueCortaOPreview(t *testing.T) {
	for name, cut := range previewCuts() {
		t.Run(name, func(t *testing.T) {
			c := newPreviewScene(t)
			inUse := c.enter()
			who := c.guest(c.Bia)
			who.LoginID = "lgn-2"
			idle, err := c.s.EnterPreview(ctx, who, signedIn)
			c.must(err)
			idle.Leave()
			c.must(c.s.Refresh(ctx))
			c.alive(inUse.Watch)
			c.alive(idle.Watch)
			cut.do(c)
			c.s.Recheck(ctx)
			c.ended(inUse.Watch, cut.why)
			c.ended(idle.Watch, cut.why)
			for _, g := range []PreviewGuest{c.guest(c.Bia), who} {
				if err := c.enterErr(g); !errors.Is(err, cp.ErrNotFound) {
					t.Errorf("depois do fim: %v", err)
				}
			}
			c.nothingGiven()
			*c.moved = moved{Store: c.db}
			c.must(c.Store.SetOrganization(ctx, cp.Organization{Name: "Acme", Policy: cp.TeamPolicy{Sharing: cp.Sharing{Preview: new(true)}}}))
			if err := c.Store.UpdateTeam(ctx, cp.Team{ID: "web", Name: "web"}); err != nil && !errors.Is(err, cp.ErrNotFound) {
				t.Fatal(err)
			}
			if err := c.enterErr(who); !errors.Is(err, cp.ErrNotFound) {
				t.Errorf("desfeito: %v", err)
			}
		})
	}
}

// O banco falha na hora do corte: o que está aberto não recebe pedido novo, e cai quando ele
// volta, ou em um minuto se não voltar.
func TestCorteDoPreviewComOBancoForaPorInstantes(t *testing.T) {
	for name, cut := range previewCuts() {
		t.Run(name, func(t *testing.T) {
			c := newPreviewScene(t)
			v := c.enter()
			c.db.Fail("SessionShares")
			c.s.Recheck(ctx)
			c.alive(v.Watch)
			if err := c.enterErr(c.guest(c.Bia)); !errors.Is(err, storetest.ErrInjected) {
				t.Errorf("com o banco fora: %v", err)
			}
			c.db.Fail()
			cut.do(c)
			c.s.Recheck(ctx)
			c.ended(v.Watch, cut.why)
			if err := c.enterErr(c.guest(c.Bia)); !errors.Is(err, cp.ErrNotFound) {
				t.Errorf("com o banco de volta: %v", err)
			}
		})
	}
	c := newPreviewScene(t)
	v := c.enter()
	c.db.Fail("SessionShares")
	c.pass(61 * time.Second)
	c.s.Recheck(ctx)
	c.ended(v.Watch, Unavailable)
	c.db.Fail()
	c.enter()
	// A dona tira e o banco recusa: ela vê a falha, e quem estava lá sai do mesmo jeito.
	v = c.enter()
	c.db.Fail("SetSharePart")
	if err := c.show(0); !errors.Is(err, storetest.ErrInjected) {
		t.Errorf("sem poder gravar: %v", err)
	}
	c.ended(v.Watch, PartOff)
}

func TestPreviewAcabaComOLoginEComOPrazo(t *testing.T) {
	c := newPreviewScene(t)
	var gone atomic.Bool
	login := func(context.Context) error {
		if gone.Load() {
			return cp.ErrLoginEnded
		}
		return nil
	}
	v, err := c.s.EnterPreview(ctx, c.guest(c.Bia), login)
	c.must(err)
	defer v.Leave()
	gone.Store(true)
	c.must(c.s.Refresh(ctx))
	c.ended(v.Watch, SignedOut)
	if _, err := c.s.EnterPreview(ctx, c.guest(c.Bia), login); !errors.Is(err, cp.ErrLoginEnded) {
		t.Errorf("sem o login: %v", err)
	}
	// O login, ou a permissão, que acaba enquanto a visita é registrada.
	// Nesta ordem: o segundo caso fecha o preview.
	for _, tc := range []struct {
		want error
		end  func() error
	}{
		{cp.ErrLoginEnded, func() error { return cp.ErrLoginEnded }},
		{cp.ErrNotFound, func() error { return c.show(0) }},
	} {
		calls := 0
		_, err := c.s.EnterPreview(ctx, c.guest(c.Bia), func(context.Context) error {
			if calls++; calls == 2 {
				return tc.end()
			}
			return nil
		})
		if !errors.Is(err, tc.want) || calls != 2 {
			t.Errorf("%v no meio: %v, %d conferências", tc.want, err, calls)
		}
	}
	c = newPreviewScene(t)
	c.pass(time.Hour - 50*time.Millisecond)
	c.ended(c.enter().Watch, Expired) // sozinha, sem conferência
}

// A porta trocada derruba quem estava na anterior; repetir a mesma não muda nada.
func TestTrocarAPortaDoPreview(t *testing.T) {
	c := newPreviewScene(t)
	v := c.enter()
	c.must(c.show(port))
	c.alive(v.Watch)
	c.must(c.show(5173))
	c.ended(v.Watch, PartOff)
	if err := c.enterErr(c.guest(c.Bia)); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("a porta de antes: %v", err)
	}
	now := c.guest(c.Bia)
	now.Port = 5173
	c.must(c.enterErr(now))
	if n := strings.Count(c.audited(), "acesso=preview"); n != 2 {
		t.Errorf("auditoria, %d:\n%s", n, c.audited())
	}
	// Convidar de novo mantém a permissão.
	if again := c.invite("bia@x.com"); again.PreviewPort != 5173 {
		t.Errorf("convite refeito: %+v", again)
	}
}

// Os pedidos de uma página dividem uma visita, conferida uma vez, que acaba sem eles.
func TestPedidosDividemAVisita(t *testing.T) {
	c := newPreviewScene(t)
	c.s.visitLinger = 20 * time.Millisecond
	var checks atomic.Int32
	var all sync.WaitGroup
	got := make([]*PreviewVisit, 20)
	for i := range got {
		all.Go(func() {
			v, err := c.s.EnterPreview(ctx, c.guest(c.Bia), func(context.Context) error { checks.Add(1); return nil })
			if err != nil {
				t.Error(err)
				return
			}
			got[i] = v
		})
	}
	all.Wait()
	if t.Failed() {
		return
	}
	if n := checks.Load(); n != 2 { // antes e depois de registrar
		t.Errorf("%d conferências do login", n)
	}
	if list, err := c.list(c.Ana, sbx, "main"); err != nil || list[0].Watching {
		t.Errorf("usar a aplicação não é ver a tela: %+v %v", list, err)
	}
	for _, v := range got[1:] {
		v.Leave()
		v.Leave() // sair duas vezes conta uma
	}
	time.Sleep(3 * c.s.visitLinger)
	c.alive(got[0].Watch)
	got[0].Leave()
	select {
	case <-got[0].Done():
	case <-time.After(5 * time.Second):
		t.Fatal("a visita ficou aberta sem ninguém")
	}
	c.s.visits.mu.Lock()
	defer c.s.visits.mu.Unlock()
	if len(c.s.visits.open) != 0 || len(c.s.watching.list()) != 0 {
		t.Errorf("sobrou: %v", c.s.visits.open)
	}
}

// Quem desiste enquanto outro pedido confere não espera por ele.
func TestDesistirDeEntrarNoPreview(t *testing.T) {
	c := newPreviewScene(t)
	checking, answer := make(chan struct{}, 1), make(chan struct{}) // com uma vaga: o aviso pode vir antes de alguém ouvir
	done := make(chan error, 1)
	go func() {
		v, err := c.s.EnterPreview(ctx, c.guest(c.Bia), func(context.Context) error {
			select {
			case checking <- struct{}{}:
			default:
			}
			<-answer
			return nil
		})
		if err == nil {
			v.Leave()
		}
		done <- err
	}()
	<-checking
	gone, leave := context.WithCancel(ctx)
	leave()
	if _, err := c.s.EnterPreview(gone, c.guest(c.Bia), signedIn); !errors.Is(err, context.Canceled) {
		t.Errorf("quem desistiu: %v", err)
	}
	close(answer)
	if err := <-done; err != nil {
		t.Errorf("quem ficou: %v", err)
	}
}

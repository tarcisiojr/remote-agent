package sharing

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/protocol"
)

// newDriveScene é a cena com a política ligada, a Ana na sessão e a Bia acompanhando.
func newDriveScene(t *testing.T) (c *scene, share Share, watch *Watch) {
	t.Helper()
	c = newScene(t)
	c.policy(cp.Sharing{Drive: new(true)}, cp.Sharing{})
	c.live.list[0].Terminals, c.live.list[0].Drives, c.live.list[0].RelayDrives = map[string]int{"main": 1}, true, true
	share = c.invite("bia@x.com")
	return c, share, c.open(c.Bia, share.ID)
}

func (c *scene) give(share string, seconds int64) (Control, error) {
	return c.s.GiveControl(ctx, c.Ana, sbx, share, ControlRequest{Seconds: seconds})
}

func (c *scene) drive(share string) *Drive {
	c.Helper()
	d, err := c.s.OpenDrive(ctx, c.Bia, share, signedIn)
	c.must(err)
	c.Cleanup(d.Close)
	return d
}

func sent(context.Context) error { return nil }

func refusalCode(err error) string {
	if r, ok := errors.AsType[*Refusal](err); ok {
		return r.Code
	}
	return ""
}

func TestConduzirERetomar(t *testing.T) {
	c, share, watch := newDriveScene(t)
	if _, err := c.s.OpenDrive(ctx, c.Bia, share.ID, signedIn); !errors.Is(err, ControlOff) {
		t.Fatalf("conduziu sem o dono deixar: %v", err)
	}
	control, err := c.give(share.ID, 900)
	if err != nil || control.Connected || !control.ExpiresAt.Equal(c.clock.UTC().Truncate(time.Microsecond).Add(15*time.Minute)) {
		t.Fatalf("controle: %+v %v", control, err)
	}
	got, err := c.s.Received(ctx, c.Bia)
	if err != nil || got[0].ControlUntil == nil || !got[0].ControlUntil.Equal(control.ExpiresAt) {
		t.Errorf("quem recebeu não vê o controle: %+v %v", got, err)
	}
	d := c.drive(share.ID)
	d.Started()
	d.Started()
	// O que parece resposta do terminal não marca, e por isso não segue.
	c.must(d.Type([]byte("\x1b[?62;c"), func(context.Context) error { t.Error("seguiu sem marca"); return nil }))
	if people, err := c.Store.SandboxDrivers(ctx, sbx); err != nil || len(people) != 0 {
		t.Errorf("sem digitar, já consta: %+v %v", people, err)
	}
	typed := 0
	for range 3 {
		c.must(d.Type([]byte("x"), func(context.Context) error { typed++; return nil }))
	}
	if list, err := c.list(c.Ana, sbx, "main"); err != nil || list[0].Control == nil || !list[0].Control.Connected {
		t.Errorf("o dono não vê quem conduz: %+v %v", list, err)
	}
	if people, err := c.Store.SandboxDrivers(ctx, sbx); err != nil || len(people) != 1 || people[0].ID != c.Bia.ID {
		t.Errorf("quem digitou: %+v %v", people, err)
	}
	for range 2 { // o segundo clique não é um erro
		c.must(c.s.TakeControl(ctx, c.Ana, sbx, share.ID))
	}
	c.ended(d.Watch, ControlTaken)
	if err := d.Type([]byte("x"), func(context.Context) error { typed++; return nil }); !errors.Is(err, ControlTaken) || typed != 3 {
		t.Errorf("uma tecla passou depois do corte: %d %v", typed, err)
	}
	c.alive(watch) // só o controle acaba
	log := c.audited()
	for _, want := range []string{
		"Ana session.control_give sessão=main com=bia@x.com até=", "Bia session.control_start sessão=main dono=ana@x.com",
		"Ana session.control_end sessão=main com=bia@x.com motivo=retomado duração=0s digitou=sim",
	} {
		if strings.Count(log, want) != 1 {
			t.Errorf("auditoria sem um %q:\n%s", want, log)
		}
	}
}

func TestQuemNaoPodeDarOControle(t *testing.T) {
	c, share, _ := newDriveScene(t)
	token := c.Ana
	token.Token = &cp.TokenUse{ID: "t", Scopes: cp.Scopes}
	for name, x := range map[string]struct {
		user cp.User
		want error
	}{"convidada": {c.Bia, cp.ErrNotFound}, "administrador": {c.Admin, cp.ErrNotFound}, "de fora": {c.duda, cp.ErrNotFound}, "token de API": {token, cp.ErrForbidden}} {
		if _, err := c.s.GiveControl(ctx, x.user, sbx, share.ID, ControlRequest{Seconds: 900}); !errors.Is(err, x.want) {
			t.Errorf("%s dando: %v", name, err)
		}
		if err := c.s.TakeControl(ctx, x.user, sbx, share.ID); !errors.Is(err, x.want) {
			t.Errorf("%s retomando: %v", name, err)
		}
	}
	for _, id := range []string{"", "shr-nao"} {
		if _, err := c.give(id, 900); !errors.Is(err, cp.ErrNotFound) {
			t.Errorf("convite %q: %v", id, err)
		}
	}
	for _, seconds := range []int64{0, 299, 1801, 3601} {
		if _, err := c.give(share.ID, seconds); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%d s: %v", seconds, err)
		}
	}
	if _, err := c.give(share.ID, 900); err != nil {
		t.Fatal(err)
	}
	guest := c.Bia
	guest.Token = token.Token
	if _, err := c.s.OpenDrive(ctx, guest, share.ID, signedIn); !errors.Is(err, cp.ErrForbidden) {
		t.Errorf("token de API conduzindo: %v", err)
	}
	if err := c.s.ReturnControl(ctx, c.duda, share.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("devolver o de outra pessoa: %v", err)
	}
	for _, user := range []cp.User{c.Ana, c.Admin, c.duda} {
		if _, err := c.s.OpenDrive(ctx, user, share.ID, signedIn); !errors.Is(err, cp.ErrNotFound) {
			t.Errorf("%s conduziu com o controle da Bia: %v", user.Name, err)
		}
	}
}

func TestQuandoNaoDaParaDarOControle(t *testing.T) {
	for name, x := range map[string]struct {
		change func(*scene, *Watch)
		want   string
	}{
		"de fábrica":           {func(c *scene, _ *Watch) { c.policy(cp.Sharing{}, cp.Sharing{}) }, DriveNotAllowed},
		"o time fechou":        {func(c *scene, _ *Watch) { c.policy(cp.Sharing{Drive: new(true)}, cp.Sharing{Drive: new(false)}) }, DriveNotAllowed},
		"o time não liga":      {func(c *scene, _ *Watch) { c.policy(cp.Sharing{}, cp.Sharing{Drive: new(true)}) }, DriveNotAllowed},
		"o dono não está":      {func(c *scene, _ *Watch) { c.live.list[0].Terminals = nil }, OwnerAway},
		"o dono está em outra": {func(c *scene, _ *Watch) { c.live.list[0].Terminals = map[string]int{"outra": 1} }, OwnerAway},
		"a sandbox é antiga":   {func(c *scene, _ *Watch) { c.live.list[0].Drives = false }, SandboxOutdated},
		"o Relay é anterior": {func(c *scene, _ *Watch) { // e não conta nada do que não conhece
			c.live.list[0].Terminals, c.live.list[0].Drives, c.live.list[0].RelayDrives = nil, false, false
		}, PlatformUpdating},
		"ela não está vendo": {func(_ *scene, w *Watch) { w.Close() }, GuestAway},
		"sem o Relay":        {func(c *scene, _ *Watch) { c.live.err = errors.New("fora") }, SessionUnconfirmed},
	} {
		c, share, watch := newDriveScene(t)
		x.change(c, watch)
		if _, err := c.give(share.ID, 900); refusalCode(err) != x.want {
			t.Errorf("%s: %v", name, err)
		}
		if shares, err := c.Store.SessionShares(ctx, cp.ShareFilter{}); err != nil || len(shares) != 1 {
			t.Errorf("%s: a recusa gastou o convite: %+v %v", name, shares, err)
		}
	}
	// Quem não divide um time com o dono acompanha, e só.
	c := newScene(t)
	c.policy(cp.Sharing{Drive: new(true), OutsideTeam: new(true)}, cp.Sharing{})
	c.live.list[0].Terminals, c.live.list[0].Drives, c.live.list[0].RelayDrives = map[string]int{"main": 1}, true, true
	share := c.invite("duda@x.com")
	c.open(c.duda, share.ID)
	if _, err := c.give(share.ID, 900); refusalCode(err) != DriveNotAllowed {
		t.Errorf("de fora do time: %v", err)
	}
}

func TestUmaPessoaPorVez(t *testing.T) {
	c, bia, _ := newDriveScene(t)
	ops := c.invite("ops@x.com")
	c.open(c.Admin, ops.ID)
	if _, err := c.give(bia.ID, 300); err != nil {
		t.Fatal(err)
	}
	if _, err := c.give(ops.ID, 300); refusalCode(err) != DriveTaken || !strings.Contains(err.Error(), "Bia") {
		t.Fatalf("duas pessoas: %v", err)
	}
	c.pass(5 * time.Minute) // o que venceu não segura a sandbox
	if _, err := c.give(ops.ID, 300); err != nil {
		t.Fatal(err)
	}
	if _, err := c.s.OpenDrive(ctx, c.Bia, bia.ID, signedIn); !errors.Is(err, ControlOff) {
		t.Errorf("a primeira ainda conduz: %v", err)
	}
	if !strings.Contains(c.audited(), "motivo=prazo do controle") {
		t.Errorf("auditoria:\n%s", c.audited())
	}
}

func TestRenovarOPrazo(t *testing.T) {
	c, share, _ := newDriveScene(t)
	if _, err := c.give(share.ID, 300); err != nil {
		t.Fatal(err)
	}
	d := c.drive(share.ID)
	c.pass(4 * time.Minute)
	again, err := c.give(share.ID, 600)
	if err != nil || !again.Connected {
		t.Fatalf("%+v %v", again, err)
	}
	c.pass(9 * time.Minute)
	defer c.ownerHere()()
	c.must(d.Type([]byte("x"), sent))
	c.pass(time.Minute)
	if err := d.Type([]byte("x"), sent); !errors.Is(err, ControlExpired) {
		t.Errorf("digitou depois do prazo: %v", err)
	}
	// O controle nunca passa do convite.
	c, share, _ = newDriveScene(t)
	c.pass(50 * time.Minute)
	if got, err := c.give(share.ID, 1800); err != nil || !got.ExpiresAt.Equal(share.ExpiresAt) {
		t.Errorf("passou do convite: %+v, até %v, %v", got, share.ExpiresAt, err)
	}
}

// O prazo corta sozinho, sem ninguém digitar nem conferir.
func TestPrazoDoControleCorta(t *testing.T) {
	c, share, _ := newDriveScene(t)
	if _, err := c.give(share.ID, 300); err != nil {
		t.Fatal(err)
	}
	c.pass(5*time.Minute - 50*time.Millisecond)
	c.ended(c.drive(share.ID).Watch, ControlExpired)
}

func TestOQueCortaQuemConduz(t *testing.T) {
	for name, x := range map[string]struct {
		do    func(*scene, *Drive)
		why   Reason
		keeps bool // o convite continua
	}{
		"devolver":       {func(c *scene, d *Drive) { c.must(c.s.ReturnControl(ctx, c.Bia, d.Received.ID)) }, ControlReturned, true},
		"o dono digitou": {func(_ *scene, d *Drive) { d.Ended(ControlTaken) }, ControlTaken, true},
		"o dono saiu":    {func(_ *scene, d *Drive) { d.Ended(OwnerLeft) }, OwnerLeft, true},
		"o dono sumiu":   {func(c *scene, _ *Drive) { c.live.list[0].Terminals = nil; c.must(c.s.Refresh(ctx)) }, OwnerLeft, true},
		"o dono ausente": {func(c *scene, _ *Drive) { c.pass(5 * time.Minute); c.must(c.s.Refresh(ctx)) }, OwnerIdle, true},
		"a política":     {func(c *scene, _ *Drive) { c.policy(cp.Sharing{}, cp.Sharing{}); c.must(c.s.Refresh(ctx)) }, ControlOff, true},
		"parar convite":  {func(c *scene, d *Drive) { c.must(c.s.Stop(ctx, c.Ana, sbx, cp.ShareFilter{ID: d.Received.ID})) }, Revoked, false},
		"sair do time":   {func(c *scene, _ *Drive) { c.must(c.Store.RemoveMember(ctx, "web", c.Bia.ID)); c.must(c.s.Refresh(ctx)) }, Lost, false},
		"outra janela":   {func(c *scene, d *Drive) { c.drive(d.Received.ID) }, ControlMoved, true},
		"suspender": {func(c *scene, _ *Drive) {
			c.must(c.Store.UpdateSandbox(ctx, sbx, cp.StateRunning, cp.StateSuspended, "", ""))
			c.must(c.s.Refresh(ctx))
		}, SessionEnded, false},
	} {
		t.Run(name, func(t *testing.T) {
			c, share, _ := newDriveScene(t)
			if _, err := c.give(share.ID, 900); err != nil {
				t.Fatal(err)
			}
			d := c.drive(share.ID)
			c.must(d.Type([]byte("x"), sent))
			x.do(c, d)
			c.ended(d.Watch, x.why)
			if err := d.Type([]byte("x"), sent); err == nil {
				t.Error("uma tecla passou depois do corte")
			}
			left, err := c.Store.SessionDrives(ctx, cp.DriveFilter{})
			if err != nil || (len(left) > 0) != (x.why == ControlMoved) {
				t.Errorf("controles que ficaram: %+v %v", left, err)
			}
			if shares, err := c.Store.SessionShares(ctx, cp.ShareFilter{}); err != nil || (len(shares) > 0) != x.keeps {
				t.Errorf("convites que ficaram: %+v %v", shares, err)
			}
		})
	}
}

// Quem corta espera a tecla que está passando: quando a retomada responde, acabou.
func TestRetomarEsperaATeclaQueEstaPassando(t *testing.T) {
	c, share, _ := newDriveScene(t)
	if _, err := c.give(share.ID, 900); err != nil {
		t.Fatal(err)
	}
	d := c.drive(share.ID)
	passing, stopped := make(chan struct{}), false
	go d.Type([]byte("x"), func(ctx context.Context) error {
		close(passing)
		<-ctx.Done() // o corte também interrompe o envio que travou
		time.Sleep(20 * time.Millisecond)
		stopped = true
		return ctx.Err()
	})
	<-passing
	c.must(c.s.TakeControl(ctx, c.Ana, sbx, share.ID))
	if !stopped {
		t.Error("a retomada respondeu com uma tecla ainda passando")
	}
}

// Com o banco fora do ar, o corte vale do mesmo jeito e o controle não volta.
func TestCorteComOBancoForaDoAr(t *testing.T) {
	c, share, _ := newDriveScene(t)
	if _, err := c.give(share.ID, 900); err != nil {
		t.Fatal(err)
	}
	d := c.drive(share.ID)
	c.db.Fail("EndSessionDrives")
	if err := c.s.TakeControl(ctx, c.Ana, sbx, share.ID); err == nil {
		t.Error("disse que gravou")
	}
	c.ended(d.Watch, ControlTaken)
	if _, err := c.s.OpenDrive(ctx, c.Bia, share.ID, signedIn); !errors.Is(err, ControlTaken) {
		t.Errorf("o controle voltou: %v", err)
	}
	if got, err := c.s.Received(ctx, c.Bia); err != nil || got[0].ControlUntil != nil {
		t.Errorf("a tela ainda o oferece: %+v %v", got, err)
	}
	if err := c.s.Refresh(ctx); err == nil {
		t.Error("a conferência escondeu a falha")
	}
	c.db.Fail()
	c.must(c.s.Refresh(ctx))
	if !strings.Contains(c.audited(), "motivo=retomado") {
		t.Errorf("o motivo se perdeu:\n%s", c.audited())
	}
	// Sem registrar a primeira tecla, os commits não diriam quem conduziu: ela não passa.
	if _, err := c.give(share.ID, 900); err != nil {
		t.Fatal(err)
	}
	d = c.drive(share.ID)
	c.db.Fail("MarkDriveTyped")
	if err := d.Type([]byte("x"), func(context.Context) error { t.Error("a tecla passou"); return nil }); !errors.Is(err, Unavailable) {
		t.Errorf("sem registro: %v", err)
	}
	for _, method := range []string{"SessionDrives", "PutSessionDrive"} {
		c.db.Fail(method)
		if _, err := c.give(share.ID, 900); err == nil {
			t.Errorf("deu o controle sem %s", method)
		}
	}
	c.db.Fail("SessionDrives")
	if _, err := c.s.OpenDrive(ctx, c.Bia, share.ID, signedIn); err == nil {
		t.Error("conduziu sem conferir")
	}
	if _, err := c.s.Received(ctx, c.Bia); err == nil {
		t.Error("listou sem conferir")
	}
	if _, err := c.list(c.Ana, sbx, "main"); err == nil {
		t.Error("o dono listou sem conferir")
	}
	if err := c.s.Refresh(ctx); err == nil {
		t.Error("conferiu sem o banco")
	}
}

// Um reinício derruba a tela do dono: nenhum controle sobrevive a ele.
func TestReinicioEncerraOsControles(t *testing.T) {
	c, share, _ := newDriveScene(t)
	if _, err := c.give(share.ID, 900); err != nil {
		t.Fatal(err)
	}
	c.must(c.s.Reconcile(ctx))
	if _, err := c.s.OpenDrive(ctx, c.Bia, share.ID, signedIn); !errors.Is(err, ControlOff) {
		t.Errorf("o controle voltou com a plataforma: %v", err)
	}
	if !strings.Contains(c.audited(), "motivo=reinício duração=0s digitou=não") {
		t.Errorf("auditoria:\n%s", c.audited())
	}
}

// between é o banco com algo acontecendo no meio de uma operação do serviço.
type between struct {
	Store
	ending func() // antes de gravar o fim dos controles
	shares func() // depois de ler os convites
}

func (b *between) EndSessionDrives(ctx context.Context, f cp.DriveFilter, at time.Time, reason string) ([]cp.SessionDrive, error) {
	if b.ending != nil {
		b.ending()
	}
	return b.Store.EndSessionDrives(ctx, f, at, reason)
}

func (b *between) SessionShares(ctx context.Context, f cp.ShareFilter) ([]cp.SessionShare, error) {
	out, err := b.Store.SessionShares(ctx, f)
	if b.shares != nil {
		b.shares()
	}
	return out, err
}

// Quem reconecta depois do corte e antes da gravação ainda lê o controle em vigor.
func TestReconectarNoMeioDoFimNaoEscapa(t *testing.T) {
	for name, x := range map[string]struct {
		end func(*scene, *Drive) error
		why Reason
	}{
		"retomar":        {func(c *scene, d *Drive) error { return c.s.TakeControl(ctx, c.Ana, sbx, d.Received.ID) }, ControlTaken},
		"devolver":       {func(c *scene, d *Drive) error { return c.s.ReturnControl(ctx, c.Bia, d.Received.ID) }, ControlReturned},
		"o dono digitou": {func(_ *scene, d *Drive) error { d.Ended(ControlTaken); return nil }, ControlTaken},
		"o dono saiu":    {func(_ *scene, d *Drive) error { d.Ended(OwnerLeft); return nil }, OwnerLeft},
	} {
		t.Run(name, func(t *testing.T) {
			c, share, _ := newDriveScene(t)
			if _, err := c.give(share.ID, 900); err != nil {
				t.Fatal(err)
			}
			first := c.drive(share.ID)
			c.must(first.Type([]byte("x"), sent))
			first.Close() // a conexão caiu
			var back *Drive
			c.s.store = &between{Store: c.db, ending: func() { back = c.drive(share.ID) }}
			c.must(x.end(c, first))
			c.ended(back.Watch, x.why)
			if err := back.Type([]byte("x"), sent); err == nil {
				t.Error("digitou depois do fim")
			}
		})
	}
}

// A conferência derruba a conexão que ficou sem controle no banco.
func TestConferenciaDerrubaConexaoOrfa(t *testing.T) {
	c, share, watch := newDriveScene(t)
	if _, err := c.give(share.ID, 900); err != nil {
		t.Fatal(err)
	}
	d := c.drive(share.ID)
	c.must(c.s.Refresh(ctx))
	c.alive(d.Watch)
	if _, err := c.Store.EndSessionDrives(ctx, cp.DriveFilter{}, c.clock, "outro caminho"); err != nil {
		t.Fatal(err)
	}
	c.must(c.s.Refresh(ctx))
	c.ended(d.Watch, ControlOff)
	c.alive(watch)
}

// O que muda entre a conferência e o registro de quem conduz vale para a conexão nova.
func TestMudancaEnquantoAConexaoAbre(t *testing.T) {
	opening := func(t *testing.T, change func(*scene, Share)) (*scene, *Drive, error) {
		c, share, _ := newDriveScene(t)
		if _, err := c.give(share.ID, 900); err != nil {
			t.Fatal(err)
		}
		reads := 0
		db := &between{Store: c.db}
		db.shares = func() {
			if reads++; reads == 3 { // a última conferência de quem acompanha
				change(c, share)
			}
		}
		c.s.store = db
		d, err := c.s.OpenDrive(ctx, c.Bia, share.ID, signedIn)
		if err == nil {
			c.Cleanup(d.Close)
		}
		return c, d, err
	}
	if _, _, err := opening(t, func(c *scene, s Share) { c.must(c.s.TakeControl(ctx, c.Ana, sbx, s.ID)) }); !errors.Is(err, ControlOff) {
		t.Errorf("retomado: %v", err)
	}
	if _, _, err := opening(t, func(c *scene, s Share) { c.must(c.s.Stop(ctx, c.Ana, sbx, cp.ShareFilter{ID: s.ID})) }); err == nil {
		t.Error("revogado, e conduziu")
	}
	// Retomado e dado de novo: o controle é outro.
	if _, _, err := opening(t, func(c *scene, s Share) {
		c.must(c.s.TakeControl(ctx, c.Ana, sbx, s.ID))
		_, err := c.give(s.ID, 900)
		c.must(err)
	}); !errors.Is(err, ControlOff) {
		t.Errorf("trocado por outro: %v", err)
	}
	for seconds, want := range map[int64]error{300: ControlExpired, 1800: nil} {
		c, d, err := opening(t, func(c *scene, s Share) { _, err := c.give(s.ID, seconds); c.must(err) })
		c.must(err)
		c.pass(map[int64]time.Duration{300: 6, 1800: 20}[seconds] * time.Minute)
		defer c.ownerHere()()
		if err := d.Type([]byte("x"), sent); !errors.Is(err, want) {
			t.Errorf("renovado para %d s: %v", seconds, err)
		}
	}
}

// O dono tirou o controle com a pessoa desconectada: só o Relay viu.
func TestFimQueSoORelayViu(t *testing.T) {
	for _, x := range []struct {
		left bool
		why  string
	}{{false, "motivo=retomado"}, {true, "motivo=" + OwnerLeft.code()}} {
		for name, notice := range map[string]func(*scene, string) error{
			"conferência": func(c *scene, _ string) error { return c.s.Refresh(ctx) },
			"dar de novo": func(c *scene, share string) error {
				got, err := c.give(share, 900)
				if err == nil && got.Connected {
					err = errors.New("o controle velho foi renovado")
				}
				return err
			},
		} {
			c, share, watch := newDriveScene(t)
			if _, err := c.give(share.ID, 900); err != nil {
				t.Fatal(err)
			}
			d := c.drive(share.ID)
			d.Started()
			d.Close()
			if list, err := c.list(c.Ana, sbx, "main"); err != nil || !list[0].Control.Connected {
				t.Errorf("uma queda desfez o que a pessoa assumiu: %+v %v", list, err)
			}
			c.live.list[0].DriveEnds = map[string]protocol.DriveEnd{"main": {Control: d.ID(), OwnerLeft: x.left}}
			c.must(notice(c, share.ID))
			if !strings.Contains(c.audited(), x.why) {
				t.Errorf("%s: auditoria sem %q:\n%s", name, x.why, c.audited())
			}
			c.alive(watch)
		}
	}
}

package sharing

import (
	"context"
	"strings"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
)

// ownerLogin é um login da Ana no navegador, com o uso de agora.
func (c *scene) ownerLogin(id string) (used func()) {
	c.Helper()
	c.must(c.Store.CreateWebLogin(ctx, "token-"+id, cp.WebLogin{ID: id, UserID: c.Ana.ID, CreatedAt: c.s.now(), LastSeenAt: c.s.now(), ExpiresAt: c.s.now().Add(12 * time.Hour)}))
	return func() { c.Helper(); c.must(c.Store.TouchWebLogin(ctx, id, c.s.now())) }
}

// ownerHere é a Ana usando a sessão agora.
func (c *scene) ownerHere() (closed func()) {
	c.Helper()
	c.ownerLogin("aqui")
	return c.s.OwnerScreen(sbx, "main", "aqui")
}

func (c *scene) idleIn() int64 {
	c.Helper()
	list, err := c.list(c.Ana, sbx, "main")
	if err != nil || len(list) != 1 || list[0].Control == nil || list[0].Control.IdleIn == nil {
		c.Fatalf("o dono não vê quanto falta: %+v %v", list, err)
	}
	return *list[0].Control.IdleIn
}

// Só o uso no login que está com a sessão aberta mantém o controle.
func TestPresencaDoDono(t *testing.T) {
	c, share, watch := newDriveScene(t)
	here, elsewhere := c.ownerLogin("aqui"), c.ownerLogin("outro")
	closeFirst, closeSecond := c.s.OwnerScreen(sbx, "main", "aqui"), c.s.OwnerScreen(sbx, "main", "aqui")
	defer c.s.OwnerScreen(sbx, "outra", "outro")()
	if _, err := c.give(share.ID, 1800); err != nil {
		t.Fatal(err)
	}
	d := c.drive(share.ID)
	c.pass(4 * time.Minute)
	if got := c.idleIn(); got != 60 {
		t.Errorf("faltam %d s, esperado 60", got)
	}
	here()
	closeFirst() // a outra janela do mesmo login continua
	if got := c.idleIn(); got != 300 {
		t.Errorf("depois do uso, faltam %d s, esperado 300", got)
	}
	c.pass(4 * time.Minute)
	c.must(c.s.Refresh(ctx))
	c.alive(d.Watch)
	c.pass(time.Minute)
	elsewhere() // de lá, ele não vê este terminal
	if got := c.idleIn(); got != 0 {
		t.Errorf("o uso em outro lugar contou: faltam %d s", got)
	}
	if _, err := c.s.OpenDrive(ctx, c.Bia, share.ID, signedIn); err != OwnerIdle {
		t.Errorf("reconectou com o dono ausente: %v", err)
	}
	c.must(c.s.Refresh(ctx))
	c.ended(d.Watch, OwnerIdle)
	c.alive(watch)
	if log := c.audited(); !strings.Contains(log, "session.control_end sessão=main com=bia@x.com motivo=dono ausente duração=9m0s") {
		t.Errorf("auditoria:\n%s", log)
	}
	closeSecond()
	if len(c.s.screens.open) != 1 {
		t.Errorf("telas esquecidas: %+v", c.s.screens.open)
	}
}

// O corte vem na hora, sem esperar a conferência de tempos em tempos, e quem usou a
// plataforma enquanto isso continua.
func TestDonoAusenteCortaSozinho(t *testing.T) {
	c, share, _ := newDriveScene(t)
	c.policy(cp.Sharing{Drive: new(true), DriveIdleSeconds: new(int64(900))}, cp.Sharing{DriveIdleSeconds: new(int64(180))})
	used := c.ownerLogin("aqui")
	defer c.s.OwnerScreen(sbx, "main", "aqui")()
	if _, err := c.give(share.ID, 1800); err != nil {
		t.Fatal(err)
	}
	d := c.drive(share.ID)
	c.pass(2 * time.Minute)
	used()
	c.pass(3*time.Minute - 50*time.Millisecond)
	c.must(c.s.Refresh(ctx)) // remarca pelo uso
	c.must(d.Type([]byte("x"), sent))
	c.pass(50 * time.Millisecond)
	c.ended(d.Watch, OwnerIdle)
}

// Diminuir o prazo vale para o controle em andamento.
func TestDiminuirAEsperaPeloDono(t *testing.T) {
	c, share, _ := newDriveScene(t)
	if _, err := c.give(share.ID, 1800); err != nil {
		t.Fatal(err)
	}
	d := c.drive(share.ID)
	c.pass(4 * time.Minute)
	c.must(c.s.Refresh(ctx))
	c.alive(d.Watch)
	c.policy(cp.Sharing{Drive: new(true)}, cp.Sharing{DriveIdleSeconds: new(int64(180))})
	c.must(c.s.Refresh(ctx))
	c.ended(d.Watch, OwnerIdle)
}

// Sem saber do dono, ninguém começa a conduzir, a conferência não esconde a falha, e quem já
// conduz para no prazo, e não quando o banco voltar.
func TestPresencaSemOBanco(t *testing.T) {
	for name, fail := range map[string][]string{
		"só os logins":    {"ListWebLogins"},
		"o banco inteiro": {"ListWebLogins", "SessionDrives", "SessionShares", "GetSandbox", "GetUser", "GetTeam", "Organization", "MarkDriveTyped", "EndSessionDrives"},
	} {
		t.Run(name, func(t *testing.T) {
			c, share, _ := newDriveScene(t)
			used := c.ownerLogin("aqui")
			defer c.s.OwnerScreen(sbx, "main", "aqui")()
			if _, err := c.give(share.ID, 1800); err != nil {
				t.Fatal(err)
			}
			d := c.drive(share.ID)
			c.must(d.Type([]byte("x"), sent))
			c.db.Fail(fail...)
			if _, err := c.s.OpenDrive(ctx, c.Bia, share.ID, signedIn); err == nil {
				t.Error("conduziu sem conferir o dono")
			}
			if _, err := c.list(c.Ana, sbx, "main"); err == nil {
				t.Error("o dono listou sem conferir")
			}
			if err := c.s.Refresh(ctx); err == nil {
				t.Error("a conferência escondeu a falha")
			}
			c.pass(5*time.Minute - time.Second)
			c.must(d.Type([]byte("x"), sent)) // ainda no prazo
			c.pass(time.Second)
			if err := d.Type([]byte("x"), func(context.Context) error { t.Error("a tecla passou"); return nil }); err != Unavailable {
				t.Errorf("motivo: %v", err)
			}
			c.ended(d.Watch, Unavailable)
			// O banco volta: se o dono usou, a pessoa segue; senão, é a ausência dele.
			c.db.Fail()
			if _, err := c.s.OpenDrive(ctx, c.Bia, share.ID, signedIn); err != OwnerIdle {
				t.Errorf("com o dono ausente: %v", err)
			}
			used()
			c.must(c.drive(share.ID).Type([]byte("x"), sent))
		})
	}
}

// A tecla confere por conta própria, sem esperar o relógio nem a conferência de todos.
func TestATeclaConfereODono(t *testing.T) {
	c, share, _ := newDriveScene(t)
	used := c.ownerLogin("aqui")
	defer c.s.OwnerScreen(sbx, "main", "aqui")()
	if _, err := c.give(share.ID, 1800); err != nil {
		t.Fatal(err)
	}
	d := c.drive(share.ID)
	c.pass(4 * time.Minute)
	used()
	c.pass(time.Minute)
	c.must(d.Type([]byte("x"), sent)) // o uso ainda não tinha sido lido
	c.pass(4 * time.Minute)
	if err := d.Type([]byte("x"), func(context.Context) error { t.Error("a tecla passou"); return nil }); err != OwnerIdle {
		t.Errorf("motivo: %v", err)
	}
	c.ended(d.Watch, OwnerIdle)
	if log := c.audited(); !strings.Contains(log, "motivo=dono ausente duração=9m0s") {
		t.Errorf("auditoria:\n%s", log)
	}
}

// slowLogins só responde quando o pedido desiste.
type slowLogins struct {
	Store
	asked chan struct{}
}

func (s slowLogins) ListWebLogins(ctx context.Context, _ string) ([]cp.WebLogin, error) {
	close(s.asked)
	<-ctx.Done()
	return nil, ctx.Err()
}

// O dono retoma na hora, mesmo com uma tecla à espera do banco.
func TestRetomarNaoEsperaAConferencia(t *testing.T) {
	c, share, _ := newDriveScene(t)
	if _, err := c.give(share.ID, 1800); err != nil {
		t.Fatal(err)
	}
	d := c.drive(share.ID)
	slow := slowLogins{c.s.store, make(chan struct{})}
	c.s.store = slow
	c.pass(5 * time.Minute)
	typed := make(chan error)
	go func() { typed <- d.Type([]byte("x"), sent) }()
	<-slow.asked
	c.must(c.s.TakeControl(ctx, c.Ana, sbx, share.ID))
	if err := <-typed; err != ControlTaken {
		t.Errorf("motivo: %v", err)
	}
}

// Recarregar a página em uso não apaga o uso, com outro navegador do dono ainda na sessão.
func TestRecarregarNaoViraAusencia(t *testing.T) {
	c, share, _ := newDriveScene(t)
	used := c.ownerLogin("em uso")
	c.ownerLogin("parado")
	reload := c.s.OwnerScreen(sbx, "main", "em uso")
	defer c.s.OwnerScreen(sbx, "main", "parado")()
	if _, err := c.give(share.ID, 1800); err != nil {
		t.Fatal(err)
	}
	d := c.drive(share.ID)
	c.pass(4 * time.Minute)
	used()
	c.must(c.s.Refresh(ctx))
	c.pass(2 * time.Minute)
	reload()
	c.must(c.s.Refresh(ctx))
	c.alive(d.Watch)
	if got := c.idleIn(); got != 180 {
		t.Errorf("faltam %d s, esperado 180", got)
	}
	c.must(c.s.TakeControl(ctx, c.Ana, sbx, share.ID))
	if len(c.s.driving.seen) != 0 {
		t.Errorf("usos esquecidos: %+v", c.s.driving.seen)
	}
}

// O Relay de versão anterior não conta quem está na sessão: isso não é o dono ter saído. O
// prazo de ausência continua valendo.
func TestRelayAnteriorNaoTiraODono(t *testing.T) {
	c, share, _ := newDriveScene(t)
	if _, err := c.give(share.ID, 1800); err != nil {
		t.Fatal(err)
	}
	d := c.drive(share.ID)
	c.live.list[0].Terminals, c.live.list[0].Drives, c.live.list[0].RelayDrives = nil, false, false
	c.must(c.s.Refresh(ctx))
	c.alive(d.Watch)
	c.pass(5 * time.Minute)
	c.must(c.s.Refresh(ctx))
	c.ended(d.Watch, OwnerIdle)
}

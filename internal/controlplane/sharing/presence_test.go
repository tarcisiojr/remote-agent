package sharing

import (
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

// Sem saber do dono, ninguém começa a conduzir, e a conferência não esconde a falha.
func TestPresencaSemOBanco(t *testing.T) {
	c, share, _ := newDriveScene(t)
	if _, err := c.give(share.ID, 900); err != nil {
		t.Fatal(err)
	}
	c.db.Fail("ListWebLogins")
	if _, err := c.s.OpenDrive(ctx, c.Bia, share.ID, signedIn); err == nil {
		t.Error("conduziu sem conferir o dono")
	}
	if _, err := c.list(c.Ana, sbx, "main"); err == nil {
		t.Error("o dono listou sem conferir")
	}
	if err := c.s.Refresh(ctx); err == nil {
		t.Error("a conferência escondeu a falha")
	}
}

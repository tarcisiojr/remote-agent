package controlplane_test

import (
	"context"
	"errors"
	"testing"

	cp "remote-agents/internal/controlplane"
)

func TestAdministradorAjustaOsLimites(t *testing.T) {
	ctx := context.Background()
	e := setup(t, nil, nil)
	admin := cp.User{ID: "adm", Role: cp.RoleAdmin}
	l, err := e.svc.Limits(ctx)
	if err != nil || l != e.svc.DefaultLimits() || l.SandboxesPerUser != 2 {
		t.Fatalf("padrões: %+v %v", l, err)
	}
	l.SandboxesPerUser, l.IdleSuspend, l.DoneKeep = 1, 0, 0 // 0 desliga
	if err := e.svc.SetLimits(ctx, e.ana, &l); !errors.Is(err, cp.ErrForbidden) {
		t.Fatalf("só o administrador: %v", err)
	}
	if err := e.svc.SetLimits(ctx, admin, &l); err != nil {
		t.Fatal(err)
	}
	sandboxRodando(t, e)
	if _, err := e.svc.CreateSandbox(ctx, e.ana, cp.CreateSandboxRequest{Blueprint: "linux-claude"}); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("o limite novo vale na hora: %v", err)
	}
	for name, change := range map[string]func(*cp.Limits){
		"nenhuma sandbox":      func(l *cp.Limits) { l.SandboxesPerUser = 0 },
		"inatividade curta":    func(l *cp.Limits) { l.IdleSuspend = 10 },
		"apagar em uma hora":   func(l *cp.Limits) { l.DoneKeep = 3600 },
		"tempo negativo":       func(l *cp.Limits) { l.DoneSuspend = -1 },
		"comentários sem fim":  func(l *cp.Limits) { l.NotesPerHour = 1e6 },
		"nenhum evento aceito": func(l *cp.Limits) { l.EventsPerHour = 0 },
	} {
		bad := l
		change(&bad)
		if err := e.svc.SetLimits(ctx, admin, &bad); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := e.svc.SetLimits(ctx, admin, nil); err != nil {
		t.Fatal(err)
	}
	if l, _ := e.svc.Limits(ctx); l != e.svc.DefaultLimits() {
		t.Fatalf("deveria voltar ao padrão: %+v", l)
	}
}

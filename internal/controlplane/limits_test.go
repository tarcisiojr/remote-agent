package controlplane_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
)

func TestAdministradorAjustaOsLimites(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	admin := cp.User{ID: "adm", Role: cp.RoleAdmin}
	l, err := e.Svc.Limits(ctx)
	if err != nil || !reflect.DeepEqual(l, e.Svc.DefaultLimits()) || l.SandboxesPerUser != 2 {
		t.Fatalf("padrões: %+v %v", l, err)
	}
	l.SandboxesPerUser, l.IdleSuspend, l.DoneKeep = 1, 0, 0 // 0 desliga
	if err := e.Svc.SetLimits(ctx, e.Ana, &l); !errors.Is(err, cp.ErrForbidden) {
		t.Fatalf("só o administrador: %v", err)
	}
	if err := e.Svc.SetLimits(ctx, admin, &l); err != nil {
		t.Fatal(err)
	}
	cptest.RunningSandbox(t, e)
	if _, err := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude"}); !errors.Is(err, cp.ErrConflict) {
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
		if err := e.Svc.SetLimits(ctx, admin, &bad); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := e.Svc.SetLimits(ctx, admin, nil); err != nil {
		t.Fatal(err)
	}
	if l, _ := e.Svc.Limits(ctx); !reflect.DeepEqual(l, e.Svc.DefaultLimits()) {
		t.Fatalf("deveria voltar ao padrão: %+v", l)
	}
}

package storetest

import (
	"errors"
	"reflect"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
)

func testAgentLogins(t *testing.T, s cp.Store) {
	ana, _ := s.UpsertUser(ctx, cp.User{Subject: "ana", Email: "ana@x.com", Name: "Ana"})
	bia, _ := s.UpsertUser(ctx, cp.User{Subject: "bia", Email: "bia@x.com", Name: "Bia"})
	at := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	login := cp.AgentLogin{Agent: "claude", AgentLoginData: cp.AgentLoginData{
		Accounts: []string{"org-a", ""}, Known: true, Found: true, Current: "org-b", SeenAt: at, Asked: &cp.AskedLogin{From: "org-a", To: "org-b", At: at, Fresh: true, Odd: true},
	}}
	if list, err := s.AgentLogins(ctx, ana.ID); err != nil || len(list) != 0 {
		t.Fatalf("sem nada: %+v %v", list, err)
	}
	if err := s.PutAgentLogin(ctx, ana.ID, login); err != nil {
		t.Fatal(err)
	}
	if err := s.PutAgentLogin(ctx, ana.ID, login); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("criar de novo: %v", err)
	}
	list, err := s.AgentLogins(ctx, ana.ID)
	login.Version = 1
	if err != nil || len(list) != 1 || !reflect.DeepEqual(list[0], login) {
		t.Fatalf("lido de volta: %+v %v", list, err)
	}
	login.Accounts, login.Asked = append(login.Accounts, "org-b"), nil
	if err := s.PutAgentLogin(ctx, ana.ID, login); err != nil {
		t.Fatal(err)
	}
	if err := s.PutAgentLogin(ctx, ana.ID, login); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("com a versão de antes: %v", err)
	}
	if list, _ := s.AgentLogins(ctx, ana.ID); len(list) != 1 || list[0].Version != 2 || list[0].Asked != nil || len(list[0].Accounts) != 3 {
		t.Errorf("mudado: %+v", list)
	}
	if err := s.PutAgentLogin(ctx, ana.ID, cp.AgentLogin{Agent: "agente"}); err != nil {
		t.Fatal(err)
	}
	if list, _ := s.AgentLogins(ctx, ana.ID); len(list) != 2 || list[0].Agent != "agente" {
		t.Errorf("a ordem: %+v", list)
	}
	if list, _ := s.AgentLogins(ctx, bia.ID); len(list) != 0 {
		t.Errorf("de outra pessoa: %+v", list)
	}
	if err := s.PutAgentLogin(ctx, "00000000-0000-0000-0000-000000000000", login); err == nil {
		t.Error("de quem não existe")
	}
}

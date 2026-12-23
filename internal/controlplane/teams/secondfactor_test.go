package teams_test

import (
	"errors"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/policyfile"
	"remote-agents/internal/controlplane/teams"
)

// Nem a tela nem o perfil deixam quem administra exigir o que ainda não tem.
func TestExigirOSegundoFatorSemTerOSeu(t *testing.T) {
	e := cptest.Setup(t, nil, nil)
	s := teams.New(e.Store, e.Svc, cptest.NoAccounts{})
	boss, err := e.Store.CreateLocalUser(ctx, cp.User{Subject: cp.LocalPrefix + "boss@x.com", Email: "boss@x.com", Name: "Boss", Role: cp.RoleAdmin}, "h")
	if err != nil {
		t.Fatal(err)
	}
	restricted := teams.PolicySource{Profile: policyfile.Restricted}
	apply := func(by cp.User) error {
		seen, err := s.ComparePolicy(ctx, by, restricted)
		if err != nil {
			t.Fatal(err)
		}
		_, err = s.ApplyPolicy(ctx, by, restricted, seen.Revision)
		if refused := errors.As(err, new(cp.OwnFactorNeededError)); seen.NeedsOwnFactor != refused {
			t.Errorf("a comparação avisa antes: %v, e aplicar deu %v", seen.NeedsOwnFactor, err)
		}
		return err
	}
	set := func(by cp.User, r cp.SecondFactorRule) error {
		_, err := s.SetOrganization(ctx, by, "Acme", teams.PolicyChange{Login: &cp.LoginRules{SecondFactor: r}}, "")
		return err
	}
	if err := set(boss, cp.SecondFactorAdmins); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("pela tela: %v", err)
	}
	if err := apply(boss); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("pelo perfil: %v", err)
	}
	if o, _ := e.Store.Organization(ctx); o.Policy.Login.SecondFactor != "" {
		t.Fatalf("a recusa gravou %+v", o.Policy.Login)
	}
	if err := set(boss, "sempre"); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("valor desconhecido: %v", err)
	}
	boss.SecondFactor = true
	if err := set(boss, cp.SecondFactorAdmins); err != nil {
		t.Error(err)
	}
	if err := apply(e.Admin); err != nil {
		t.Errorf("quem entra por SSO: %v", err)
	}
	if o, _ := e.Store.Organization(ctx); o.Policy.Login.SecondFactor != cp.SecondFactorEveryone {
		t.Errorf("o Restrito exige de todos: %+v", o.Policy.Login)
	}
}

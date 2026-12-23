package controlplane

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestDeQuemOSegundoFatorEhExigido(t *testing.T) {
	const local = LocalPrefix + "x"
	for name, c := range map[string]struct {
		rule    SecondFactorRule
		user    User
		demands bool
	}{
		"de fábrica, de ninguém":             {"", User{Subject: local, Role: RoleAdmin}, false},
		"opcional":                           {SecondFactorOptional, User{Subject: local, Role: RoleAdmin}, false},
		"de quem administra":                 {SecondFactorAdmins, User{Subject: local, Role: RoleAdmin}, true},
		"dos administradores, não de um dev": {SecondFactorAdmins, User{Subject: local, Role: RoleDev}, false},
		"de todos":                           {SecondFactorEveryone, User{Subject: local, Role: RoleAuditor}, true},
		"nunca de quem entra por SSO":        {SecondFactorEveryone, User{Subject: "kc|x", Role: RoleAdmin}, false},
	} {
		p := EffectiveLogin(LoginRules{SecondFactor: c.rule})
		if got := p.Demands(c.user); got != c.demands {
			t.Errorf("%s: %v", name, got)
		}
		if got := (WebLogin{}).Proven(p, c.user); got == c.demands {
			t.Errorf("%s: o login só com a senha vale: %v", name, got)
		}
		// O fator que o login provou pode já ter sido desligado.
		if got := (WebLogin{SecondFactor: true}).Proven(p, c.user); got == c.demands {
			t.Errorf("%s: o login que provou um fator que a pessoa não tem mais: %v", name, got)
		}
		// Quem tem o fator precisa dele, mesmo sem a regra.
		with := c.user
		with.SecondFactor = with.IsLocal()
		if !(WebLogin{SecondFactor: true}).Proven(p, with) || with.IsLocal() && (WebLogin{}).Proven(p, with) {
			t.Errorf("%s: quem tem o fator entra só com ele", name)
		}
	}
}

func TestQuemExigeOSegundoFatorPrecisaTerOSeu(t *testing.T) {
	admin := User{Subject: LocalPrefix + "x", Role: RoleAdmin}
	with := admin
	with.SecondFactor = true
	sso := User{Subject: "kc|x", Role: RoleAdmin}
	off, admins, all := LoginRules{}, LoginRules{SecondFactor: SecondFactorAdmins}, LoginRules{SecondFactor: SecondFactorEveryone}
	for name, c := range map[string]struct {
		by       User
		from, to LoginRules
		ok       bool
	}{
		"sem o próprio":         {admin, off, all, false},
		"com o próprio":         {with, off, all, true},
		"entra por SSO":         {sso, off, all, true},
		"já era exigido":        {admin, admins, all, true},
		"deixa de exigir":       {admin, all, off, true},
		"não mexe na exigência": {admin, off, off, true},
	} {
		if err := CheckSecondFactorRule(c.by, c.from, c.to); (err == nil) != c.ok || err != nil && !errors.Is(err, ErrConflict) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestValoresDeAcrEAmr(t *testing.T) {
	got, err := CleanFactorValues([]string{" mfa ", "", "mfa", "urn:acme:gold"})
	if err != nil || !slices.Equal(got, []string{"mfa", "urn:acme:gold"}) {
		t.Errorf("%q %v", got, err)
	}
	if got, err := CleanFactorValues(nil); err != nil || got == nil {
		t.Errorf("vazia: %#v %v", got, err)
	}
	many := strings.Split(strings.Repeat("x,", 21), ",")
	for i := range many {
		many[i] += strings.Repeat("y", i)
	}
	for _, bad := range [][]string{{"dois valores"}, {"ção"}, {strings.Repeat("x", 201)}, many} {
		if _, err := CleanFactorValues(bad); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

package controlplane

import (
	"errors"
	"reflect"
	"testing"
)

// Uma regra nova fora de TeamPolicy também diz se afrouxou.
func TestTodaRegraDeSegurancaTemLado(t *testing.T) {
	ofTeam := map[string]bool{}
	for _, name := range ruleFields("", reflect.TypeFor[TeamPolicy]()) {
		ofTeam[name] = true
	}
	extra := 0
	for _, part := range []string{"apiTokens", "profiles"} {
		f, _ := reflect.TypeFor[SecurityRules]().FieldByName(map[string]string{"apiTokens": "APITokens", "profiles": "Profiles"}[part])
		for _, name := range ruleFields(part+".", f.Type) {
			extra++
			if ofTeam[name] || securityLoosens[name] == nil {
				t.Errorf("%s não está em securityLoosens", name)
			}
		}
	}
	if extra != len(securityLoosens) || reflect.TypeFor[SecurityRules]().NumField() != 3 {
		t.Errorf("securityLoosens tem %d regras, e as políticas, %d", len(securityLoosens), extra)
	}
}

func TestDirectionOf(t *testing.T) {
	base := SecurityRules{APITokens: DefaultAPITokenPolicy, Profiles: DefaultProfilePolicy}
	with := func(change func(*SecurityRules)) SecurityRules {
		r := base
		change(&r)
		return r
	}
	for name, c := range map[string]struct {
		rule     string
		from, to SecurityRules
		want     Direction
	}{
		"ligar tokens":                {"apiTokens.enabled", base, with(func(r *SecurityRules) { r.APITokens.Enabled = true }), Loosened},
		"token por menos tempo":       {"apiTokens.maxDays", base, with(func(r *SecurityRules) { r.APITokens.MaxDays = 7 }), Tightened},
		"não exigir login":            {"apiTokens.loginDays", base, with(func(r *SecurityRules) { r.APITokens.LoginDays = 0 }), Loosened},
		"exigir login":                {"apiTokens.loginDays", with(func(r *SecurityRules) { r.APITokens.LoginDays = 0 }), base, Tightened},
		"skills com comandos":         {"profiles.commands", base, with(func(r *SecurityRules) { r.Profiles.Commands = true }), Loosened},
		"skills menores":              {"profiles.maxFileKb", base, with(func(r *SecurityRules) { r.Profiles.MaxFileKB = 16 }), Tightened},
		"proibir webhooks":            {"noWebhooks", base, with(func(r *SecurityRules) { r.NoWebhooks = true }), Tightened},
		"o padrão já protege":         {"git.protectDefault", base, with(func(r *SecurityRules) { r.Git.ProtectDefault = level(LevelTasks) }), Loosened},
		"um branch no lugar de outro": {"git.protected", with(func(r *SecurityRules) { r.Git.Protected = []string{"a"} }), with(func(r *SecurityRules) { r.Git.Protected = []string{"b"} }), Loosened},
		"mais um branch":              {"git.protected", base, with(func(r *SecurityRules) { r.Git.Protected = []string{"a"} }), Tightened},
		"a autoria não tem lado":      {"authorship.commit", base, with(func(r *SecurityRules) { r.Authorship.Commit = new(false) }), Changed},
		"o mesmo valor":               {"sandbox.docker", base, with(func(r *SecurityRules) { r.Sandbox.Docker = new(true) }), Changed},
	} {
		if got := DirectionOf(c.rule, c.from, c.to); got != c.want {
			t.Errorf("%s: %s, esperado %s", name, got, c.want)
		}
	}
}

func TestSecurityRulesCheck(t *testing.T) {
	ok := SecurityRules{APITokens: DefaultAPITokenPolicy, Profiles: DefaultProfilePolicy}
	if err := ok.Check(); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*SecurityRules){
		"tokens":  func(r *SecurityRules) { r.APITokens.MaxDays = 0 },
		"login":   func(r *SecurityRules) { r.APITokens.LoginDays = 366 },
		"skills":  func(r *SecurityRules) { r.Profiles.MaxFiles = 0 },
		"revisor": func(r *SecurityRules) { r.Review.MaxMinutes = new(int64(0)) },
		"branch":  func(r *SecurityRules) { r.Git.Protected = []string{"*"} },
	} {
		bad := ok
		if change(&bad); !errors.Is(bad.Check(), ErrInvalidInput) {
			t.Errorf("%s: aceito", name)
		}
	}
}

package controlplane

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// ruleFields são os campos de uma política pelo nome na API.
func ruleFields(prefix string, t reflect.Type) (out []string) {
	for i := range t.NumField() {
		f := t.Field(i)
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if f.Type.Kind() == reflect.Struct {
			out = append(out, ruleFields(prefix+name+".", f.Type)...)
			continue
		}
		out = append(out, prefix+name)
	}
	return out
}

// Uma regra nova diz se afrouxou, ou por que não é barreira.
func TestTodaRegraDizSeAfrouxa(t *testing.T) {
	fields := ruleFields("", reflect.TypeFor[TeamPolicy]())
	for _, name := range fields {
		if _, ok := ruleLoosens[name]; !ok {
			t.Errorf("%s não está em ruleLoosens", name)
		}
	}
	if len(fields) != len(ruleLoosens) {
		t.Errorf("ruleLoosens tem %d regras, e a política, %d", len(ruleLoosens), len(fields))
	}
}

func TestRuleChanges(t *testing.T) {
	limits := func(l TeamLimits) TeamPolicy { return TeamPolicy{Limits: l} }
	git := func(g GitRules) TeamPolicy { return TeamPolicy{Git: g} }
	sandbox := func(s SandboxRules) TeamPolicy { return TeamPolicy{Sandbox: s} }
	for name, c := range map[string]struct {
		from, to TeamPolicy
		org      bool
		want     string
	}{
		"nada":                      {TeamPolicy{}, TeamPolicy{}, false, "[]"},
		"maintainers ligam":         {TeamPolicy{}, TeamPolicy{MaintainersEdit: true}, false, "[maintainersEdit de false para true (afrouxou)]"},
		"webhooks fecham":           {TeamPolicy{}, TeamPolicy{NoWebhooks: true}, false, "[noWebhooks de herdado para true]"},
		"webhooks abrem":            {TeamPolicy{NoWebhooks: true}, TeamPolicy{}, false, "[noWebhooks de true para herdado (afrouxou)]"},
		"prazo menor":               {limits(TeamLimits{}), limits(TeamLimits{IdleSuspend: new(int64(60))}), false, "[limits.idleSuspend de herdado para 60]"},
		"prazo que vira nunca":      {limits(TeamLimits{IdleSuspend: new(int64(60))}), limits(TeamLimits{IdleSuspend: new(int64(0))}), false, "[limits.idleSuspend de 60 para 0 (afrouxou)]"},
		"zero que proíbe":           {limits(TeamLimits{KeepOnMax: new(int64(60))}), limits(TeamLimits{KeepOnMax: new(int64(0))}), false, "[limits.keepOnMax de 60 para 0]"},
		"menos tamanhos":            {limits(TeamLimits{Sizes: []string{"P", "M"}}), limits(TeamLimits{Sizes: []string{"P"}}), false, `[limits.sizes de ["P","M"] para ["P"]]`},
		"outro tamanho":             {limits(TeamLimits{Sizes: []string{"P"}}), limits(TeamLimits{Sizes: []string{"G"}}), false, `[limits.sizes de ["P"] para ["G"] (afrouxou)]`},
		"a autoria não é barra":     {TeamPolicy{Authorship: Authorship{Commit: new(true)}}, TeamPolicy{}, false, "[authorship.commit de true para herdado]"},
		"o endereço sai no git":     {TeamPolicy{Authorship: Authorship{SessionLink: new(false)}}, TeamPolicy{}, true, "[authorship.sessionLink de false para herdado (afrouxou)]"},
		"o time publica o endereço": {TeamPolicy{}, TeamPolicy{Authorship: Authorship{SessionLink: new(true)}}, false, "[authorship.sessionLink de herdado para true (afrouxou)]"},
		"o time o esconde":          {TeamPolicy{}, TeamPolicy{Authorship: Authorship{SessionLink: new(false)}}, false, "[authorship.sessionLink de herdado para false]"},
		"os times podem mudar":      {TeamPolicy{}, TeamPolicy{Authorship: Authorship{TeamsChange: true}}, true, "[authorship.teamsChange de herdado para true (afrouxou)]"},
		"a organização abre":        {git(GitRules{}), git(GitRules{ProtectDefault: level(LevelTasks)}), true, "[git.protectDefault de herdado para tasks (afrouxou)]"},
		"o time fecha igual":        {git(GitRules{}), git(GitRules{ProtectDefault: level(LevelTasks)}), false, "[git.protectDefault de herdado para tasks]"},
		"a organização volta":       {git(GitRules{PushOptions: level(LevelAll)}), git(GitRules{}), true, "[git.pushOptions de all para herdado (afrouxou)]"},
		"troca de branch":           {git(GitRules{Protected: []string{"a"}}), git(GitRules{Protected: []string{"b"}}), true, `[git.protected de ["a"] para ["b"] (afrouxou)]`},
		"mais um branch":            {git(GitRules{Protected: []string{"a"}}), git(GitRules{Protected: []string{"b", "a"}}), true, `[git.protected de ["a"] para ["b","a"]]`},
		"o preview do convite":      {TeamPolicy{}, TeamPolicy{Sharing: Sharing{Preview: new(true)}}, true, "[sharing.preview de herdado para true (afrouxou)]"},
		"o time volta a seguir":     {TeamPolicy{Sharing: Sharing{Preview: new(false)}}, TeamPolicy{}, false, "[sharing.preview de false para herdado (afrouxou)]"},
		"sem Docker, com preview":   {sandbox(SandboxRules{Preview: new(false)}), sandbox(SandboxRules{Docker: new(false)}), true, "[sandbox.docker de herdado para false sandbox.preview de false para herdado (afrouxou)]"},
		"sem perguntar do login":    {TeamPolicy{}, sandbox(SandboxRules{ConfirmLogin: new(false)}), true, "[sandbox.confirmLogin de herdado para false (afrouxou)]"},
		"o login volta à pergunta":  {sandbox(SandboxRules{ConfirmLogin: new(false)}), TeamPolicy{}, true, "[sandbox.confirmLogin de false para herdado]"},
		"o time deixa de perguntar": {sandbox(SandboxRules{ConfirmLogin: new(true)}), TeamPolicy{}, false, "[sandbox.confirmLogin de true para herdado (afrouxou)]"},
	} {
		compare := TeamChanges
		if c.org {
			compare = OrganizationChanges
		}
		if got := fmt.Sprint(compare(c.from, c.to)); got != c.want {
			t.Errorf("%s: %s, esperado %s", name, got, c.want)
		}
	}
}

// A regra que protege é o contrário das outras: o time só a liga.
func TestRegraDoLoginSoOTimeLiga(t *testing.T) {
	for name, c := range map[string]struct {
		org, team *bool
		want      Toggle
	}{
		"de fábrica":            {nil, nil, Toggle{true, FromInstallation}},
		"a organização desliga": {new(false), nil, Toggle{false, FromOrganization}},
		"o time liga":           {new(false), new(true), Toggle{true, FromTeam}},
		"o time não desliga":    {nil, new(false), Toggle{true, FromInstallation}},
	} {
		if got := EffectiveSandbox(SandboxRules{ConfirmLogin: c.org}, &SandboxRules{ConfirmLogin: c.team}).ConfirmLogin; got != c.want {
			t.Errorf("%s: %+v, esperado %+v", name, got, c.want)
		}
	}
}

func TestEffectiveSandbox(t *testing.T) {
	for name, c := range map[string]struct {
		org  SandboxRules
		team *SandboxRules
		want Toggle
	}{
		"sem escolha":              {want: Toggle{true, FromInstallation}},
		"a organização desliga":    {org: SandboxRules{Docker: new(false)}, team: &SandboxRules{Docker: new(true)}, want: Toggle{false, FromOrganization}},
		"o time desliga":           {team: &SandboxRules{Docker: new(false)}, want: Toggle{false, FromTeam}},
		"o time só segue":          {org: SandboxRules{Docker: new(true)}, team: &SandboxRules{}, want: Toggle{true, FromOrganization}},
		"o time repete o que vale": {team: &SandboxRules{Docker: new(true)}, want: Toggle{true, FromInstallation}},
	} {
		p := EffectiveSandbox(c.org, c.team)
		if p.Docker != c.want || p.Preview != (Toggle{true, FromInstallation}) {
			t.Errorf("%s: %+v, esperado %+v", name, p, c.want)
		}
	}
}

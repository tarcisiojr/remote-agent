package controlplane

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func level(l Level) *Level { return &l }

func TestEffectiveGit(t *testing.T) {
	list := func(origin PolicyOrigin, names ...string) BranchList {
		return BranchList{append([]string{}, names...), origin}
	}
	options := LevelSetting{LevelTasks, FromInstallation}
	for name, c := range map[string]struct {
		org  GitRules
		team *GitRules
		want GitPolicy
	}{
		"sem escolha vale o padrão de fábrica": {
			want: GitPolicy{LevelSetting{LevelAll, FromInstallation}, list(FromInstallation), options},
		},
		"a organização afrouxa": {
			org:  GitRules{ProtectDefault: level(LevelOff)},
			want: GitPolicy{LevelSetting{LevelOff, FromOrganization}, list(FromInstallation), options},
		},
		"o time herda": {
			org: GitRules{ProtectDefault: level(LevelTasks), Protected: []string{"prod"}}, team: &GitRules{},
			want: GitPolicy{LevelSetting{LevelTasks, FromOrganization}, list(FromOrganization, "prod"), options},
		},
		"o time fecha": {
			org: GitRules{ProtectDefault: level(LevelTasks), Protected: []string{"prod"}}, team: &GitRules{ProtectDefault: level(LevelAll), Protected: []string{"prod", "release/*"}},
			want: GitPolicy{LevelSetting{LevelAll, FromTeam}, list(FromTeam, "prod", "release/*"), options},
		},
		"o time não abre": {
			team: &GitRules{ProtectDefault: level(LevelOff), Protected: []string{}},
			want: GitPolicy{LevelSetting{LevelAll, FromInstallation}, list(FromInstallation), options},
		},
		"as opções de push, abertas pela organização": {
			org: GitRules{PushOptions: level(LevelOff)}, team: &GitRules{PushOptions: level(LevelTasks)},
			want: GitPolicy{LevelSetting{LevelAll, FromInstallation}, list(FromInstallation), LevelSetting{LevelTasks, FromTeam}},
		},
		"o time não repete o que já é da organização": {
			org: GitRules{Protected: []string{"prod"}}, team: &GitRules{ProtectDefault: level(LevelAll), Protected: []string{"prod"}},
			want: GitPolicy{LevelSetting{LevelAll, FromInstallation}, list(FromOrganization, "prod"), options},
		},
	} {
		if got := EffectiveGit(c.org, c.team); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %+v, esperado %+v", name, got, c.want)
		}
	}
}

func TestLevelDesconhecidoValeComoOMaisFechado(t *testing.T) {
	if l := Level("futuro"); !l.Covers(false) || !l.Covers(true) {
		t.Error("um nível que não se conhece não pode abrir a regra")
	}
}

func TestRefused(t *testing.T) {
	policy := func(l Level, names ...string) GitPolicy {
		return EffectiveGit(GitRules{ProtectDefault: &l, Protected: names}, nil)
	}
	push := func(refs ...string) (out []BranchUpdate) {
		for _, ref := range refs {
			name, creates := strings.CutPrefix(ref, "+")
			out = append(out, BranchUpdate{Ref: name, Creates: creates})
		}
		return out
	}
	for name, c := range map[string]struct {
		policy  GitPolicy
		updates []BranchUpdate
		def     string
		task    bool
		want    string
	}{
		"o branch padrão":                      {policy(LevelAll), push("refs/heads/main"), "main", false, "main"},
		"outro branch passa":                   {policy(LevelAll), push("+refs/heads/ideia"), "main", false, ""},
		"o padrão no meio de outros":           {policy(LevelAll), push("+refs/heads/ideia", "refs/heads/main"), "main", false, "main"},
		"branch padrão com barra":              {policy(LevelAll), push("refs/heads/feature/x"), "feature/x", false, "feature/x"},
		"só o fim do nome não basta":           {policy(LevelAll), push("refs/heads/x"), "feature/x", false, ""},
		"maiúsculas não escapam":               {policy(LevelAll), push("refs/heads/Main"), "main", false, "Main"},
		"tag com o nome do branch passa":       {policy(LevelAll), push("refs/tags/main"), "main", false, ""},
		"o primeiro push do repositório":       {policy(LevelAll), push("+refs/heads/main"), "main", false, ""},
		"repositório vazio, sem branch padrão": {policy(LevelAll), push("+refs/heads/main"), "", false, ""},
		"desligado":                            {policy(LevelOff), push("refs/heads/main"), "main", true, ""},
		"só tarefas, numa tarefa":              {policy(LevelTasks), push("refs/heads/main"), "main", true, "main"},
		"só tarefas, com a pessoa":             {policy(LevelTasks), push("refs/heads/main"), "main", false, ""},
		"da lista, ao criar":                   {policy(LevelAll, "release/*"), push("+refs/heads/release/1.0"), "main", false, "release/1.0"},
		"da lista, com mais barras":            {policy(LevelAll, "release/*"), push("refs/heads/release/1/fix"), "main", false, "release/1/fix"},
		"da lista, parecido":                   {policy(LevelAll, "release/*"), push("refs/heads/releases/1"), "main", false, ""},
		"da lista, com caracteres especiais":   {policy(LevelAll, "ação#1+x"), push("refs/heads/ação#1+x"), "main", false, "ação#1+x"},
		"a lista vale com o padrão aberto":     {policy(LevelOff, "prod"), push("refs/heads/prod"), "main", false, "prod"},
		"a lista não segue o nível do padrão":  {policy(LevelTasks, "prod"), push("refs/heads/prod"), "main", false, "prod"},
	} {
		if got, _, refused := c.policy.Refused(c.updates, c.def, c.task); got != c.want || refused != (c.want != "") {
			t.Errorf("%s: %q %v, esperado %q", name, got, refused, c.want)
		}
	}
	if open := policy(LevelOff); open.Guards(true) || open.GuardsDefault(true) {
		t.Error("sem proteção, nada precisa ser perguntado ao servidor")
	}
	free := EffectiveGit(GitRules{ProtectDefault: level(LevelOff), PushOptions: level(LevelOff)}, nil)
	if free.RefusesOptions(true) {
		t.Error("a organização liberou as opções de push")
	}
	if guarded := EffectiveGit(GitRules{PushOptions: level(LevelOff)}, nil); !guarded.RefusesOptions(false) {
		t.Error("com branch protegido, uma opção aceitaria o MR sozinha")
	}
	if listed := policy(LevelOff, "prod"); !listed.Guards(false) || listed.GuardsDefault(false) {
		t.Error("só com a lista, o branch padrão não precisa ser perguntado")
	}
}

func TestMatchBranch(t *testing.T) {
	for _, c := range []struct {
		pattern, name string
		want          bool
	}{
		{"a*b*c", "axxbyyc", true},
		{"a*b*c", "ac", false},
		{"a*a", "a", false},
		{"*-stable", "3.2-stable", true},
		{"*-stable", "3.2-stable-x", false},
		{"v*.*", "v1.2.3", true},
		{"main", "main2", false},
		{"Release/*", "release/1", true},
	} {
		if got := matchBranch(c.pattern, c.name); got != c.want {
			t.Errorf("%s com %s: %v", c.pattern, c.name, got)
		}
	}
}

func TestGitRulesCheck(t *testing.T) {
	many := make([]string, maxProtected+1)
	for i := range many {
		many[i] = "x"
	}
	for _, bad := range []GitRules{
		{ProtectDefault: level("talvez")}, {PushOptions: level("")}, {Protected: many}, {Protected: []string{""}}, {Protected: []string{"*"}}, {Protected: []string{"**"}},
		{Protected: []string{"refs/heads/main"}}, {Protected: []string{"/a"}}, {Protected: []string{"a/"}}, {Protected: []string{"a//b"}},
		{Protected: []string{"a..b"}}, {Protected: []string{"a b"}}, {Protected: []string{"a\nb"}}, {Protected: []string{"a?"}},
		{Protected: []string{strings.Repeat("x", maxBranchPattern+1)}},
	} {
		if err := bad.Check(); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("%.60v deveria ser recusado: %v", bad, err)
		}
	}
	if err := (GitRules{ProtectDefault: level(LevelTasks), Protected: []string{"release/*", "*-stable", "Ação#1"}}).Check(); err != nil {
		t.Error(err)
	}
}

// Um nome com o que ninguém vê não protegeria nada. O que já está gravado continua lido.
func TestBranchComCaractereInvisivel(t *testing.T) {
	for _, name := range []string{"main\u200b", "\ufeffmain", "ma\u202ein", "main\ufffd", "main\xff", "main\u0085"} {
		rules := GitRules{Protected: []string{name}}
		if err := rules.Check(); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("%q: %v", name, err)
		}
		if got := EffectiveGit(rules, nil).Protected.Value; len(got) != 1 {
			t.Errorf("%q: ficou %v", name, got)
		}
	}
	if err := (GitRules{Protected: []string{"versão/*"}}).Check(); err != nil {
		t.Errorf("acento é visível: %v", err)
	}
}

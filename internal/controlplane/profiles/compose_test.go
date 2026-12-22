package profiles

import (
	"slices"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
)

func item(id string, level cp.ProfileLevel, name string) cp.ProfileItem {
	return cp.ProfileItem{ID: id, ProfileRef: cp.ProfileRef{Level: level}, Kind: cp.ProfileSkill, Name: name, Description: "d", Enabled: true, Version: 1, Hash: id, Files: map[string]string{"SKILL.md": id}}
}

func with(i cp.ProfileItem, change func(*cp.ProfileItem)) cp.ProfileItem {
	change(&i)
	return i
}

func TestComposicao(t *testing.T) {
	org, team, mine := item("o", cp.ProfileOrg, "deploy"), item("t", cp.ProfileTeam, "deploy"), item("p", cp.ProfilePerson, "deploy")
	off := func(i *cp.ProfileItem) { i.Enabled = false }
	must := func(i *cp.ProfileItem) { i.Required = true }
	runs := func(i *cp.ProfileItem) { i.Commands = true }
	noPersonal := cp.DefaultProfilePolicy
	noPersonal.PersonalSkills = false
	cases := map[string]struct {
		items     []cp.ProfileItem
		dismissed []string
		policy    cp.ProfilePolicy
		want      string
	}{
		"nada":                                {nil, nil, cp.DefaultProfilePolicy, ""},
		"só a pessoa":                         {[]cp.ProfileItem{mine}, nil, cp.DefaultProfilePolicy, "p:active"},
		"a de cima prevalece":                 {[]cp.ProfileItem{mine, team, org}, nil, cp.DefaultProfilePolicy, "o:active t:hidden(o) p:hidden(o)"},
		"desligada não esconde":               {[]cp.ProfileItem{with(org, off), team, mine}, nil, cp.DefaultProfilePolicy, "o:disabled t:active p:hidden(t)"},
		"dispensada não esconde":              {[]cp.ProfileItem{org, team, mine}, []string{"o", "t"}, cp.DefaultProfilePolicy, "o:dismissed t:dismissed p:active"},
		"obrigatória não se dispensa":         {[]cp.ProfileItem{with(org, must), mine}, []string{"o"}, cp.DefaultProfilePolicy, "o:active p:hidden(o)"},
		"obrigatória desligada":               {[]cp.ProfileItem{with(org, func(i *cp.ProfileItem) { must(i); off(i) })}, nil, cp.DefaultProfilePolicy, "o:disabled"},
		"com comandos, regra fechada":         {[]cp.ProfileItem{with(org, runs), team}, nil, cp.DefaultProfilePolicy, "o:blocked t:active"},
		"com comandos, regra aberta":          {[]cp.ProfileItem{with(org, runs), team}, nil, open(), "o:active t:hidden(o)"},
		"pessoais fechadas":                   {[]cp.ProfileItem{mine, with(team, func(i *cp.ProfileItem) { i.Name = "outra" })}, nil, noPersonal, "t:active p:blocked"},
		"nomes diferentes convivem":           {[]cp.ProfileItem{org, with(mine, func(i *cp.ProfileItem) { i.Name = "testes" })}, nil, cp.DefaultProfilePolicy, "o:active p:active"},
		"a pessoal não se dispensa, apaga-se": {[]cp.ProfileItem{mine}, []string{"p"}, cp.DefaultProfilePolicy, "p:active"},
	}
	for name, c := range cases {
		got := []string{}
		for _, s := range compose(c.items, c.dismissed, c.policy, labels{}).Skills {
			text := s.ID + ":" + string(s.State)
			if s.HiddenBy != "" {
				text += "(" + s.HiddenBy + ")"
			}
			got = append(got, text)
		}
		if strings.Join(got, " ") != c.want {
			t.Errorf("%s: %v, esperado %s", name, got, c.want)
		}
	}
}

func TestTextoDizAOrigem(t *testing.T) {
	text := func(level cp.ProfileLevel, content string) cp.ProfileItem {
		return cp.ProfileItem{ID: content, ProfileRef: cp.ProfileRef{Level: level}, Kind: cp.ProfileInstructions, Enabled: true, Files: map[string]string{cp.InstructionsFile: content}}
	}
	c := compose([]cp.ProfileItem{text(cp.ProfilePerson, "da Ana"), text(cp.ProfileTeam, "do time"), text(cp.ProfileOrg, "da org"), item("t", cp.ProfileTeam, "deploy")}, nil, cp.DefaultProfilePolicy, labels{team: "Pagamentos", person: "Ana"})
	got := c.Text()
	at := []int{}
	for _, want := range []string{"siga a que vem antes", "Perfil da organização", "\nda org", "Perfil do time Pagamentos", "\ndo time\n", "Perfil pessoal de Ana", "\nda Ana", "- Perfil do time Pagamentos: deploy"} {
		at = append(at, strings.Index(got, want))
	}
	if at[0] < 0 || !slices.IsSorted(at) {
		t.Errorf("ordem %v em:\n%s", at, got)
	}
	if empty := compose(nil, nil, cp.DefaultProfilePolicy, labels{}); empty.Text() != "" || len(empty.bundle().Skills) != 0 {
		t.Error("sem perfil não há texto")
	}
	b := c.bundle()
	if err := b.Check(); err != nil || len(b.Skills) != 1 || len(c.layers()) != 4 {
		t.Errorf("pacote: %+v %v", b, err)
	}
	b.Skills[0].Files["SKILL.md"] = "trocado"
	if b.Check() == nil {
		t.Error("conteúdo trocado deveria falhar no hash")
	}
}

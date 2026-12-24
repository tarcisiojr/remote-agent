package controlplane

import (
	"reflect"
	"testing"
)

// leaves chama visit com cada campo de uma política.
func leaves(v reflect.Value, name string, visit func(string, reflect.Value)) {
	for i := range v.NumField() {
		f, field := v.Field(i), name+v.Type().Field(i).Name
		if f.Kind() == reflect.Struct {
			leaves(f, field+".", visit)
			continue
		}
		visit(field, f)
	}
}

// choices são os valores que um campo pode ter, além de ausente.
func choices(t *testing.T, name string, kind reflect.Type) []any {
	t.Helper()
	switch reflect.New(kind).Elem().Interface().(type) {
	case bool:
		return []any{true}
	case *bool:
		return []any{new(true), new(false)}
	case *int64:
		return []any{new(int64(MinShareSeconds)), new(int64(MaxShareSeconds))}
	case *string:
		return []any{new("robô")}
	case []string:
		return []any{[]string{"release/*"}}
	case *Level:
		return []any{level(LevelOff), level(LevelTasks), level(LevelAll)}
	case SecondFactorRule:
		return []any{SecondFactorOptional, SecondFactorAdmins, SecondFactorEveryone}
	case *Severity:
		return []any{new(SeverityNever), new(SeverityHigh), new(SeverityMedium)}
	}
	t.Fatalf("%s: diga em choices os valores de %s", name, kind)
	return nil
}

// Todo campo de TeamPolicy muda o que vale: um campo novo fora de EffectiveRules
// seria uma regra que ninguém impõe.
func TestTodaRegraEntraNoCalculo(t *testing.T) {
	// Os tempos e tamanhos se juntam a Limits, em EffectivePolicy. As contas e quem
	// move cartões estão ligados, porque sem eles a recusa do time não diz nada.
	base := func() (org, team TeamPolicy) {
		return TeamPolicy{TeamAccounts: true, MaintainersEdit: true, BoardMovers: true}, TeamPolicy{MaintainersEdit: true}
	}
	org, team := base()
	leaves(reflect.ValueOf(&org).Elem(), "", func(name string, f reflect.Value) {
		if len(name) > 7 && name[:7] == "Limits." || name == "TeamAccounts" || name == "MaintainersEdit" || name == "BoardMovers" {
			return
		}
		for _, value := range choices(t, name, f.Type()) {
			changed := false
			for _, inTeam := range []bool{false, true} {
				org, team := base()
				before := EffectiveRules(org, &team)
				target := &org
				if inTeam {
					target = &team
				}
				leaves(reflect.ValueOf(target).Elem(), "", func(other string, g reflect.Value) {
					if other == name {
						g.Set(reflect.ValueOf(value))
					}
				})
				changed = changed || !reflect.DeepEqual(before, EffectiveRules(org, &team))
			}
			if !changed {
				t.Errorf("%s = %v não muda nada em EffectiveRules", name, value)
			}
		}
	})
	_ = team
}

// O que o time escolhe nunca deixa uma regra mais aberta do que a organização
// deixou. Quem diz o que é mais aberto é a tabela da auditoria.
func TestOTimeNuncaAmplia(t *testing.T) {
	orgs := []TeamPolicy{
		{}, {MaintainersEdit: true, TeamAccounts: true, TeamAccountsAnyRepo: true, BoardMovers: true},
		{NoWebhooks: true, Sharing: Sharing{Watch: new(false), Suggest: new(false), Handoff: new(false), OutsideTeam: new(false)}, Sandbox: SandboxRules{Docker: new(false), Preview: new(false)}},
		{Git: GitRules{ProtectDefault: level(LevelTasks), PushOptions: level(LevelTasks), Protected: []string{"main"}}},
		{Git: GitRules{ProtectDefault: level(LevelOff), PushOptions: level(LevelOff), Protected: []string{"prod"}}},
		{Blueprints: BlueprintRules{BlockFrom: new(SeverityNever)}}, {Blueprints: BlueprintRules{BlockFrom: new(SeverityHigh), Unfixed: new(true), Unverified: new(true)}},
	}
	// Conferido pelo efeito: subir um nível não pode abrir outro branch.
	blocks := func(p GitPolicy) (n int) {
		for _, task := range []bool{true, false} {
			for _, ref := range []string{"refs/heads/main", "refs/heads/prod"} {
				if _, _, refused := p.Refused([]BranchUpdate{{Ref: ref}}, "main", task); refused {
					n++
				}
			}
			if p.RefusesOptions(task) {
				n++
			}
		}
		return n
	}
	for _, org := range orgs {
		alone := EffectiveRules(org, nil)
		var sample TeamPolicy
		leaves(reflect.ValueOf(&sample).Elem(), "", func(name string, f reflect.Value) {
			if len(name) > 7 && name[:7] == "Limits." {
				return
			}
			for _, value := range choices(t, name, f.Type()) {
				team := TeamPolicy{MaintainersEdit: true}
				leaves(reflect.ValueOf(&team).Elem(), "", func(other string, g reflect.Value) {
					if other == name {
						g.Set(reflect.ValueOf(value))
					}
				})
				got := EffectiveRules(org, &team)
				for rule, open := range map[string]bool{
					"maintainersEdit": got.MaintainersEdit.Value && !alone.MaintainersEdit.Value,
					"webhooks":        got.Webhooks.Value && !alone.Webhooks.Value,
					"teamAccounts":    got.TeamAccounts.Enabled.Value && !alone.TeamAccounts.Enabled.Value,
					"anyRepo":         got.TeamAccounts.AnyRepo.Value && !alone.TeamAccounts.AnyRepo.Value,
					"boardMovers":     got.BoardMovers.Value && !alone.BoardMovers.Value,
					"watch":           got.Sharing.Watch.Value && !alone.Sharing.Watch.Value,
					"suggest":         got.Sharing.Suggest.Value && !alone.Sharing.Suggest.Value,
					"handoff":         got.Sharing.Handoff.Value && !alone.Sharing.Handoff.Value,
					"outsideTeam":     got.Sharing.OutsideTeam.Value && !alone.Sharing.OutsideTeam.Value,
					"maxSeconds":      got.Sharing.MaxSeconds.Value > alone.Sharing.MaxSeconds.Value,
					"docker":          got.Sandbox.Docker.Value && !alone.Sandbox.Docker.Value,
					"preview":         got.Sandbox.Preview.Value && !alone.Sandbox.Preview.Value,
					"protectDefault":  got.Git.ProtectDefault.Value.rank() < alone.Git.ProtectDefault.Value.rank(),
					"pushOptions":     got.Git.PushOptions.Value.rank() < alone.Git.PushOptions.Value.rank(),
					"protected":       !contains(got.Git.Protected.Value, alone.Git.Protected.Value),
					"blockFrom":       got.Blueprints.BlockFrom.Value.rank() < alone.Blueprints.BlockFrom.Value.rank(),
					"review":          got.Review.Enabled.Value && !alone.Review.Enabled.Value,
					"forkLogin":       got.Review.ForkLogin.Value && !alone.Review.ForkLogin.Value,
					"maxDiffKB":       got.Review.MaxDiffKB.Value > alone.Review.MaxDiffKB.Value,
					"maxMinutes":      got.Review.MaxMinutes.Value > alone.Review.MaxMinutes.Value,
					"maxComments":     got.Review.MaxComments.Value > alone.Review.MaxComments.Value,
					"recording":       got.Recording.Enabled.Value && !alone.Recording.Enabled.Value,
					"keepDays":        got.Recording.KeepDays.Value > alone.Recording.KeepDays.Value,
					"sessionMB":       got.Recording.SessionMB.Value > alone.Recording.SessionMB.Value,
					"personMB":        got.Recording.PersonMB.Value > alone.Recording.PersonMB.Value,
					"fix":             got.Fix.Enabled.Value && !alone.Fix.Enabled.Value,
					"pipelineFiles":   got.Fix.PipelineFiles.Value && !alone.Fix.PipelineFiles.Value,
					"maxAttempts":     got.Fix.MaxAttempts.Value > alone.Fix.MaxAttempts.Value,
					"logKB":           got.Fix.LogKB.Value > alone.Fix.LogKB.Value,
					"split":           got.Split.Enabled.Value && !alone.Split.Enabled.Value,
					"maxParts":        got.Split.MaxParts.Value > alone.Split.MaxParts.Value,
					"parallel":        got.Split.Parallel.Value > alone.Split.Parallel.Value,
					"unfixed":         !got.Blueprints.Unfixed.Value && alone.Blueprints.Unfixed.Value,
					"unverified":      !got.Blueprints.Unverified.Value && alone.Blueprints.Unverified.Value,
					"git":             blocks(got.Git) < blocks(alone.Git),
				} {
					if open {
						t.Errorf("com %s = %v no time, %s ficou mais aberta", name, value, rule)
					}
				}
			}
		})
	}
}

// As regras que são uma chave simples dizem de quem é o valor.
func TestOrigemDasChaves(t *testing.T) {
	on := TeamPolicy{MaintainersEdit: true, TeamAccounts: true, TeamAccountsAnyRepo: true, BoardMovers: true}
	for name, c := range map[string]struct {
		org                              TeamPolicy
		team                             *TeamPolicy
		edit, hooks, robots, any, movers Toggle
	}{
		"ninguém escolheu":        {TeamPolicy{}, nil, Toggle{false, FromInstallation}, Toggle{true, FromInstallation}, Toggle{false, FromInstallation}, Toggle{false, FromInstallation}, Toggle{false, FromInstallation}},
		"a organização":           {on, nil, Toggle{true, FromOrganization}, Toggle{true, FromInstallation}, Toggle{true, FromOrganization}, Toggle{true, FromOrganization}, Toggle{true, FromOrganization}},
		"o time fecha":            {on, &TeamPolicy{NoWebhooks: true, NoTeamAccounts: true, NoBoardMovers: true}, Toggle{false, FromTeam}, Toggle{false, FromTeam}, Toggle{false, FromTeam}, Toggle{false, FromTeam}, Toggle{false, FromTeam}},
		"a organização já fechou": {TeamPolicy{NoWebhooks: true}, &TeamPolicy{NoWebhooks: true, MaintainersEdit: true}, Toggle{false, FromInstallation}, Toggle{false, FromOrganization}, Toggle{false, FromInstallation}, Toggle{false, FromInstallation}, Toggle{false, FromInstallation}},
	} {
		r := EffectiveRules(c.org, c.team)
		if r.MaintainersEdit != c.edit || r.Webhooks != c.hooks || r.TeamAccounts != (TeamAccountPolicy{c.robots, c.any}) || r.BoardMovers != c.movers {
			t.Errorf("%s: %+v %+v %+v %+v", name, r.MaintainersEdit, r.Webhooks, r.TeamAccounts, r.BoardMovers)
		}
	}
}

package controlplane_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
)

func TestPoliticaEfetivaDosTempos(t *testing.T) {
	const hour = 3600
	inherit := (*int64)(nil)
	org, team := cp.FromOrganization, cp.FromTeam
	for name, c := range map[string]struct {
		org  int64
		team *int64
		time cp.Setting // nos tempos, 0 é "nunca"
		most cp.Setting // no prazo de manter ligada, 0 é "proibido"
	}{
		"herda":                 {2 * hour, inherit, cp.Setting{Value: 2 * hour, Origin: org}, cp.Setting{Value: 2 * hour, Origin: org}},
		"herda o zero":          {0, inherit, cp.Setting{Origin: org}, cp.Setting{Origin: org}},
		"time menor":            {2 * hour, new(int64(hour)), cp.Setting{Value: hour, Origin: team}, cp.Setting{Value: hour, Origin: team}},
		"time maior não amplia": {hour, new(int64(2 * hour)), cp.Setting{Value: hour, Origin: org}, cp.Setting{Value: hour, Origin: org}},
		"time igual":            {hour, new(int64(hour)), cp.Setting{Value: hour, Origin: org}, cp.Setting{Value: hour, Origin: org}},
		"zero do time":          {hour, new(int64(0)), cp.Setting{Value: hour, Origin: org}, cp.Setting{Origin: team}},
		"zero da organização":   {0, new(int64(hour)), cp.Setting{Value: hour, Origin: team}, cp.Setting{Origin: org}},
		"zero dos dois":         {0, new(int64(0)), cp.Setting{Origin: org}, cp.Setting{Origin: org}},
	} {
		l := cp.Limits{IdleSuspend: c.org, DoneSuspend: c.org, DoneKeep: c.org, KeepSuspended: c.org, KeepOnMax: c.org, SandboxesPerUser: 4, RunningPerUser: 2, PinnedPerUser: 1}
		p := cp.EffectivePolicy(l, org, &cp.TeamLimits{IdleSuspend: c.team, DoneSuspend: c.team, DoneKeep: c.team, KeepSuspended: c.team, KeepOnMax: c.team})
		for field, got := range map[string]cp.Setting{"idleSuspend": p.IdleSuspend, "doneSuspend": p.DoneSuspend, "doneKeep": p.DoneKeep, "keepSuspended": p.KeepSuspended} {
			if got != c.time {
				t.Errorf("%s, %s: %+v, esperado %+v", name, field, got, c.time)
			}
		}
		if p.KeepOnMax != c.most {
			t.Errorf("%s, keepOnMax: %+v, esperado %+v", name, p.KeepOnMax, c.most)
		}
		if p.SandboxesPerUser.Value != 4 || p.RunningPerUser != (cp.Setting{Value: 2, Origin: org}) || p.PinnedPerUser.Value != 1 {
			t.Errorf("%s: os limites por pessoa são da organização: %+v", name, p)
		}
		// O recurso pessoal segue a organização.
		if personal := cp.EffectivePolicy(l, cp.FromInstallation, nil); personal.IdleSuspend != (cp.Setting{Value: c.org, Origin: cp.FromInstallation}) {
			t.Errorf("%s, pessoal: %+v", name, personal.IdleSuspend)
		}
	}
}

func TestPoliticaEfetivaDosTamanhos(t *testing.T) {
	small, medium, large := cp.Size{Name: "Pequeno", CPUs: 1, MemoryMB: 1024}, cp.Size{Name: "Médio", CPUs: 2, MemoryMB: 4096}, cp.Size{Name: "Grande", CPUs: 8, MemoryMB: 16384}
	all := []cp.Size{large, small, medium}
	policy := func(sizes []cp.Size, team ...string) cp.Policy {
		return cp.EffectivePolicy(cp.Limits{Sizes: sizes}, cp.FromOrganization, &cp.TeamLimits{Sizes: team})
	}
	for name, c := range map[string]struct {
		got    cp.Policy
		want   []cp.Size
		origin cp.PolicyOrigin
	}{
		"herda todos":            {policy(all), all, cp.FromOrganization},
		"tira alguns":            {policy(all, "Médio", "Pequeno"), []cp.Size{small, medium}, cp.FromTeam},
		"todos escolhidos":       {policy(all, "Médio", "Pequeno", "Grande"), all, cp.FromOrganization},
		"não acrescenta":         {policy([]cp.Size{small}, "Pequeno", "Enorme"), []cp.Size{small}, cp.FromOrganization},
		"nenhum existe mais":     {policy(all, "Enorme"), []cp.Size{small}, cp.FromTeam},
		"organização sem tabela": {policy(nil, "Grande"), []cp.Size{}, cp.FromOrganization},
	} {
		if !reflect.DeepEqual(c.got.Sizes.Value, c.want) || c.got.Sizes.Origin != c.origin {
			t.Errorf("%s: %+v", name, c.got.Sizes)
		}
	}

	huge := cp.Blueprint{CPUs: 16, MemoryMB: 32768}
	for name, c := range map[string]struct {
		policy cp.Policy
		bp     cp.Blueprint
		size   string
		cpus   int
		memory int
	}{
		"sem catálogo, o blueprint decide":    {policy(nil), huge, "", 16, 32768},
		"tamanho da sandbox":                  {policy(all), huge, "Médio", 2, 4096},
		"tamanho do blueprint":                {policy(all), cp.Blueprint{Size: "Pequeno"}, "", 1, 1024},
		"o da sandbox vence":                  {policy(all), cp.Blueprint{Size: "Pequeno"}, "Médio", 2, 4096},
		"o que saiu volta ao do blueprint":    {policy(all), cp.Blueprint{Size: "Pequeno"}, "Enorme", 1, 1024},
		"nada passa do maior":                 {policy(all), huge, "", 8, 16384},
		"o time reduz o blueprint":            {policy(all, "Pequeno"), cp.Blueprint{Size: "Grande"}, "Grande", 1, 1024},
		"menor que o catálogo fica como está": {policy([]cp.Size{large}), cp.Blueprint{CPUs: 1, MemoryMB: 1024}, "", 1, 1024},
	} {
		if r := c.policy.Resources(c.bp, c.size); r.CPUs != c.cpus || r.MemoryMB != c.memory {
			t.Errorf("%s: %+v", name, r)
		}
	}
	if p := policy(all, "Pequeno"); p.CheckSize("Pequeno") != nil || p.CheckSize("") != nil || !errors.Is(p.CheckSize("Grande"), cp.ErrInvalidInput) {
		t.Error("só os tamanhos permitidos podem ser escolhidos")
	}
}

func TestLimitesDoTimeSaoConferidos(t *testing.T) {
	for name, l := range map[string]cp.TeamLimits{
		"tempo curto":      {IdleSuspend: new(int64(1))},
		"tempo negativo":   {KeepSuspended: new(int64(-1))},
		"apagar em um dia": {KeepSuspended: new(int64(86400))},
		"zero sem sentido": {DoneSuspend: new(int64(0))},
		"tamanho sem nome": {Sizes: []string{""}},
		"tamanhos demais":  {Sizes: make([]string, 11)},
	} {
		if err := l.Check(); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := (cp.TeamLimits{IdleSuspend: new(int64(0)), KeepOnMax: new(int64(0)), Sizes: []string{"Pequeno"}}).Check(); err != nil {
		t.Errorf("valores aceitos: %v", err)
	}
}

func TestCatalogoDeTamanhosInvalido(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	ok := cp.Size{Name: "P", CPUs: 1, MemoryMB: 1024}
	for name, sizes := range map[string][]cp.Size{
		"sem nome":         {{CPUs: 1, MemoryMB: 1024}},
		"espaço no nome":   {{Name: " P", CPUs: 1, MemoryMB: 1024}},
		"repetido":         {ok, {Name: "p", CPUs: 2, MemoryMB: 2048}},
		"sem processador":  {{Name: "P", MemoryMB: 1024}},
		"memória de menos": {{Name: "P", CPUs: 1, MemoryMB: 128}},
		"memória demais":   {{Name: "P", CPUs: 1, MemoryMB: 1 << 30}},
		"tamanhos demais":  make([]cp.Size, 11),
	} {
		l := e.Svc.DefaultLimits()
		l.Sizes = sizes
		if err := e.Svc.SetLimits(ctx, e.Admin, &l); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestQuemVeAPolitica(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	e.Team(t, "web", map[*cp.User]cp.TeamRole{&e.Ana: cp.TeamMember})
	team, _ := e.Store.GetTeam(ctx, "web")
	team.Policy.Limits.KeepSuspended = new(int64(30 * 86400))
	if err := e.Store.UpdateTeam(ctx, team); err != nil {
		t.Fatal(err)
	}
	if p, err := e.Svc.ViewPolicy(ctx, e.Ana, "web"); err != nil || p.KeepSuspended != (cp.Setting{Value: 30 * 86400, Origin: cp.FromTeam}) || p.KeepOnMax.Origin != cp.FromInstallation {
		t.Fatalf("do time: %+v %v", p, err)
	}
	if p, err := e.Svc.ViewPolicy(ctx, e.Bia, ""); err != nil || p.KeepSuspended.Value != 0 {
		t.Fatalf("pessoal: %+v %v", p, err)
	}
	if _, err := e.Svc.ViewPolicy(ctx, e.Bia, "web"); err == nil {
		t.Fatal("quem não é do time não vê a política dele")
	}
}

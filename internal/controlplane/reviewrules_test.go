package controlplane

import (
	"errors"
	"fmt"
	"testing"
)

func TestRegrasDoRevisor(t *testing.T) {
	p := EffectiveReview(ReviewRules{}, nil)
	if !p.Enabled.Value || p.ForkLogin.Value || p.MaxDiffKB.Value != 256 || p.MaxMinutes.Value != 20 || p.MaxComments.Value != 20 {
		t.Errorf("padrões: %+v", p)
	}
	org := ReviewRules{MaxDiffKB: new(int64(100))}
	team := &ReviewRules{Enabled: new(false), ForkLogin: new(true), MaxDiffKB: new(int64(500)), MaxMinutes: new(int64(5))}
	if p = EffectiveReview(org, team); p.Enabled.Value || p.ForkLogin.Value || p.MaxDiffKB.Value != 100 || p.MaxMinutes.Value != 5 {
		t.Errorf("o time só restringe: %+v", p)
	}
	for _, r := range []ReviewRules{{MaxDiffKB: new(int64(0))}, {MaxDiffKB: new(int64(2049))}, {MaxMinutes: new(int64(121))}, {MaxComments: new(int64(101))}} {
		if err := r.Check(); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("%+v: %v", r, err)
		}
	}
	if err := team.Check(); err != nil {
		t.Error(err)
	}
}

func TestMudancasDoRevisor(t *testing.T) {
	review := func(r ReviewRules) TeamPolicy { return TeamPolicy{Review: r} }
	for name, c := range map[string]struct {
		from, to ReviewRules
		org      bool
		want     string
	}{
		"liga":                     {ReviewRules{Enabled: new(false)}, ReviewRules{}, true, "[review.enabled de false para herdado (afrouxou)]"},
		"login no fork":            {ReviewRules{}, ReviewRules{ForkLogin: new(true)}, true, "[review.forkLogin de herdado para true (afrouxou)]"},
		"time deixa de tirar":      {ReviewRules{ForkLogin: new(false)}, ReviewRules{}, false, "[review.forkLogin de false para herdado (afrouxou)]"},
		"diff maior que o padrão":  {ReviewRules{}, ReviewRules{MaxDiffKB: new(int64(300))}, true, "[review.maxDiffKB de herdado para 300 (afrouxou)]"},
		"tempo menor":              {ReviewRules{}, ReviewRules{MaxMinutes: new(int64(5))}, true, "[review.maxMinutes de herdado para 5]"},
		"time volta ao da empresa": {ReviewRules{MaxComments: new(int64(5))}, ReviewRules{}, false, "[review.maxComments de 5 para herdado (afrouxou)]"},
	} {
		compare := TeamChanges
		if c.org {
			compare = OrganizationChanges
		}
		if got := fmt.Sprint(compare(review(c.from), review(c.to))); got != c.want {
			t.Errorf("%s: %s, esperado %s", name, got, c.want)
		}
	}
}

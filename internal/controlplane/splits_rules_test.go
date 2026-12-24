package controlplane

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"remote-agents/internal/controlplane/gitpush"
)

func TestRegrasDaTarefaDividida(t *testing.T) {
	p := EffectiveSplit(SplitRules{}, nil)
	if !p.Enabled.Value || p.MaxParts.Value != 4 || p.Parallel.Value != 2 {
		t.Errorf("padrões: %+v", p)
	}
	team := &SplitRules{Enabled: new(false), MaxParts: new(int64(9)), Parallel: new(int64(1))}
	if p = EffectiveSplit(SplitRules{MaxParts: new(int64(6))}, team); p.Enabled.Value || p.MaxParts.Value != 6 || p.Parallel.Value != 1 {
		t.Errorf("o time só restringe: %+v", p)
	}
	if err := p.Check(2); !errors.Is(err, ErrForbidden) {
		t.Errorf("desligada: %v", err)
	}
	if err := EffectiveSplit(SplitRules{}, nil).Check(5); !errors.Is(err, ErrInvalidInput) {
		t.Errorf("partes demais: %v", err)
	}
	for _, r := range []SplitRules{{MaxParts: new(int64(1))}, {MaxParts: new(int64(13))}, {Parallel: new(int64(0))}, {Parallel: new(int64(13))}} {
		if err := r.Check(); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("%+v: %v", r, err)
		}
	}
	if err := team.Check(); err != nil {
		t.Error(err)
	}
}

func TestMudancasDaTarefaDividida(t *testing.T) {
	for name, c := range map[string]struct {
		from, to SplitRules
		org      bool
		want     string
	}{
		"liga":                  {SplitRules{Enabled: new(false)}, SplitRules{}, true, "[split.enabled de false para herdado (afrouxou)]"},
		"menos partes":          {SplitRules{}, SplitRules{MaxParts: new(int64(2))}, true, "[split.maxParts de herdado para 2]"},
		"mais ao mesmo tempo":   {SplitRules{}, SplitRules{Parallel: new(int64(3))}, true, "[split.parallel de herdado para 3 (afrouxou)]"},
		"time volta ao herdado": {SplitRules{Parallel: new(int64(1))}, SplitRules{}, false, "[split.parallel de 1 para herdado (afrouxou)]"},
	} {
		compare := TeamChanges
		if c.org {
			compare = OrganizationChanges
		}
		if got := fmt.Sprint(compare(TeamPolicy{Split: c.from}, TeamPolicy{Split: c.to})); got != c.want {
			t.Errorf("%s: %s, esperado %s", name, got, c.want)
		}
	}
}

func TestDeQueParteEUmaSandbox(t *testing.T) {
	ref, ok := PartOf("spl-a1b2-p12-3")
	if !ok || ref != (PartRef{"spl-a1b2", "p12", 3}) || ref.Task() != "spl-a1b2-p12-3" || ref.Branch() != "agent/spl-a1b2/p12-3" || ref.Joins() {
		t.Errorf("%+v %v", ref, ok)
	}
	for _, task := range []string{"", "tsk-abc", "spl-a1", "spl-a1-p1", "spl-a1-px-1", "spl-a1-p1-1-1", "x-spl-a1-p1-1", "spl-a1-p1-1\n"} {
		if _, ok := PartOf(task); ok {
			t.Errorf("%q não é uma parte", task)
		}
	}
	join, _ := PartOf("spl-a1-join-1")
	one, _ := PartOf("spl-a1-p1-1")
	for ref, sees := range map[string][2]bool{ // a parte, a etapa final
		"HEAD": {true, true}, "refs/heads/main": {true, true}, "refs/tags/v1^{}": {true, true}, "refs/heads/agent/issue-1": {true, true},
		"refs/heads/agent/spl-a1/p1-1": {true, true}, "refs/heads/agent/spl-a1/p1-2": {false, true}, "refs/heads/agent/spl-a1/p2-1": {false, true},
		"refs/heads/agent/spl-a12/p1-1": {false, false}, "refs/pull/3/head": {false, false}, "refs/merge-requests/3/head": {false, false}, "refs/keep-around/abc": {false, false},
	} {
		if one.Sees(ref) != sees[0] || join.Sees(ref) != sees[1] {
			t.Errorf("%s: a parte %v, a etapa final %v", ref, one.Sees(ref), join.Sees(ref))
		}
	}
	if one.Writes("refs/heads/main") || one.Writes("refs/tags/agent/spl-a1/p1-1") || !one.Writes("refs/heads/agent/spl-a1/p1-1") {
		t.Error("o que uma parte publica")
	}
}

// Um push que a plataforma não leu até o fim pode mexer em mais do que mostrou.
func TestPushIlegivelDeUmaParte(t *testing.T) {
	part, ok := PartOf("spl-a1-p1-1")
	if !ok {
		t.Fatal("não reconheceu a parte")
	}
	own := gitpush.Push{Updates: []gitpush.Update{{Ref: "refs/heads/" + part.Branch()}}}
	if why := part.refusePush(own, nil).Why; why != "" {
		t.Errorf("no branch dela: %s", why)
	}
	if why := part.refusePush(own, errors.New("passou do limite")).Why; !strings.Contains(why, "ler o push inteiro") {
		t.Errorf("sem ler até o fim: %q", why)
	}
}

package controlplane

import (
	"errors"
	"fmt"
	"testing"
)

func TestRegrasDaCorrecaoDoCI(t *testing.T) {
	p := EffectiveFix(FixRules{}, nil)
	if !p.Enabled.Value || p.PipelineFiles.Value || p.MaxAttempts.Value != MaxFixAttempts || p.LogKB.Value != 32 {
		t.Errorf("padrões: %+v", p)
	}
	team := &FixRules{Enabled: new(false), PipelineFiles: new(true), MaxAttempts: new(int64(5)), LogKB: new(int64(4))}
	if p = EffectiveFix(FixRules{MaxAttempts: new(int64(3))}, team); p.Enabled.Value || p.PipelineFiles.Value || p.MaxAttempts.Value != 3 || p.LogKB.Value != 4 {
		t.Errorf("o time só restringe: %+v", p)
	}
	for _, r := range []FixRules{{MaxAttempts: new(int64(0))}, {MaxAttempts: new(int64(6))}, {LogKB: new(int64(0))}, {LogKB: new(int64(129))}} {
		if err := r.Check(); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("%+v: %v", r, err)
		}
	}
	if err := team.Check(); err != nil {
		t.Error(err)
	}
}

func TestMudancasDaCorrecaoDoCI(t *testing.T) {
	fix := func(r FixRules) TeamPolicy { return TeamPolicy{Fix: r} }
	for name, c := range map[string]struct {
		from, to FixRules
		org      bool
		want     string
	}{
		"liga":                  {FixRules{Enabled: new(false)}, FixRules{}, true, "[fix.enabled de false para herdado (afrouxou)]"},
		"arquivos do pipeline":  {FixRules{}, FixRules{PipelineFiles: new(true)}, true, "[fix.pipelineFiles de herdado para true (afrouxou)]"},
		"time deixa de tirar":   {FixRules{PipelineFiles: new(false)}, FixRules{}, false, "[fix.pipelineFiles de false para herdado (afrouxou)]"},
		"menos tentativas":      {FixRules{}, FixRules{MaxAttempts: new(int64(1))}, true, "[fix.maxAttempts de herdado para 1]"},
		"time volta ao herdado": {FixRules{MaxAttempts: new(int64(1))}, FixRules{}, false, "[fix.maxAttempts de 1 para herdado (afrouxou)]"},
		"mais log":              {FixRules{}, FixRules{LogKB: new(int64(64))}, true, "[fix.logKB de herdado para 64 (afrouxou)]"},
	} {
		compare := TeamChanges
		if c.org {
			compare = OrganizationChanges
		}
		if got := fmt.Sprint(compare(fix(c.from), fix(c.to))); got != c.want {
			t.Errorf("%s: %s, esperado %s", name, got, c.want)
		}
	}
}

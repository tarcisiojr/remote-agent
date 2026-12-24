package controlplane

import "fmt"

// Este arquivo tem as regras de dividir uma tarefa entre agentes. O pacote splits as executa.

// Limites das regras: MaxSplitParts é o maior número de partes que a organização pode
// permitir.
const (
	MinSplitParts        = 2
	MaxSplitParts        = 12
	defaultSplitParts    = 4
	defaultSplitParallel = 2
)

// SplitRules é o que a organização ou o time escolhe sobre dividir tarefas. Campo ausente
// herda: no time, da organização; na organização, o padrão.
type SplitRules struct {
	// Enabled deixa as pessoas dividirem uma tarefa. Cada divisão ainda precisa da
	// confirmação de quem é dono dela.
	Enabled *bool `json:"enabled,omitempty"`
	// MaxParts é o maior número de partes de uma tarefa, sem contar a etapa que as junta.
	MaxParts *int64 `json:"maxParts,omitempty"`
	// Parallel é quantas partes de uma tarefa trabalham ao mesmo tempo.
	Parallel *int64 `json:"parallel,omitempty"`
}

// Check confere os valores.
func (r SplitRules) Check() error {
	if r.MaxParts != nil && (*r.MaxParts < MinSplitParts || *r.MaxParts > MaxSplitParts) {
		return fmt.Errorf("%w: as partes de uma tarefa dividida vão de %d a %d", ErrInvalidInput, MinSplitParts, MaxSplitParts)
	}
	if r.Parallel != nil && (*r.Parallel < 1 || *r.Parallel > MaxSplitParts) {
		return fmt.Errorf("%w: as partes ao mesmo tempo vão de 1 a %d", ErrInvalidInput, MaxSplitParts)
	}
	return nil
}

// SplitPolicy é o que vale para dividir tarefas, com a origem de cada valor.
type SplitPolicy struct {
	Enabled  Toggle  `json:"enabled"`
	MaxParts Setting `json:"maxParts"`
	Parallel Setting `json:"parallel"`
}

// EffectiveSplit junta a organização e o time, que só desliga e diminui. team nil é um
// recurso pessoal.
func EffectiveSplit(org SplitRules, team *SplitRules) SplitPolicy {
	if team == nil {
		team = &SplitRules{}
	}
	on, onFrom := effective(true, org.Enabled, nil)
	parts, partsFrom := effective(int64(defaultSplitParts), org.MaxParts, nil)
	parallel, parallelFrom := effective(int64(defaultSplitParallel), org.Parallel, nil)
	return SplitPolicy{
		Enabled:  onlyOff(Toggle{on, onFrom}, team.Enabled),
		MaxParts: atMost(Setting{parts, partsFrom}, team.MaxParts),
		Parallel: atMost(Setting{parallel, parallelFrom}, team.Parallel),
	}
}

// Check diz se dá para dividir em parts partes; zero só confere se a divisão está ligada.
func (p SplitPolicy) Check(parts int) error {
	switch {
	case !p.Enabled.Value:
		return fmt.Errorf("%w: %s não deixa dividir tarefas entre agentes", ErrForbidden, p.Enabled.Origin.who())
	case parts > int(p.MaxParts.Value):
		return fmt.Errorf("%w: %s deixa dividir em até %d partes", ErrInvalidInput, p.MaxParts.Origin.who(), p.MaxParts.Value)
	}
	return nil
}

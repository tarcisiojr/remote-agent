package controlplane

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Este arquivo calcula o que vale para cada sandbox: os valores da organização
// (Limits) com o que o time dela apertou (TeamLimits).

// Size é um tamanho de sandbox do catálogo do administrador. A memória e os
// processadores são o total, também com Docker.
type Size struct {
	Name     string `json:"name"`
	CPUs     int    `json:"cpus"`
	MemoryMB int    `json:"memoryMb"`
}

const (
	maxSizes        = 10
	maxSizeName     = 40
	minSizeMemoryMB = 512
	maxSizeMemoryMB = 256 << 10
	maxSizeCPUs     = 64
)

// checkSizes confere o catálogo. Vazio é o de antes: cada blueprint diz o seu.
func checkSizes(sizes []Size) error {
	if len(sizes) > maxSizes {
		return fmt.Errorf("%w: o catálogo tem no máximo %d tamanhos", ErrInvalidInput, maxSizes)
	}
	seen := map[string]bool{}
	for _, size := range sizes {
		key := strings.ToLower(size.Name)
		switch {
		case size.Name == "" || size.Name != strings.TrimSpace(size.Name) || utf8.RuneCountInString(size.Name) > maxSizeName || strings.ContainsFunc(size.Name, HiddenRune):
			return fmt.Errorf("%w: dê a cada tamanho um nome de até %d caracteres", ErrInvalidInput, maxSizeName)
		case seen[key]:
			return fmt.Errorf("%w: o tamanho %q aparece duas vezes", ErrInvalidInput, size.Name)
		case size.CPUs < 1 || size.CPUs > maxSizeCPUs || size.MemoryMB < minSizeMemoryMB || size.MemoryMB > maxSizeMemoryMB:
			return fmt.Errorf("%w: o tamanho %q precisa ter de 1 a %d processadores e de %d MB a %d GB de memória",
				ErrInvalidInput, size.Name, maxSizeCPUs, minSizeMemoryMB, maxSizeMemoryMB>>10)
		}
		seen[key] = true
	}
	return nil
}

// TeamLimits é o que um time aperta nos valores da organização. Campo ausente
// herda. Zero não é "herda": é o mesmo que em Limits (nunca, ou proibido).
type TeamLimits struct {
	IdleSuspend   *int64 `json:"idleSuspend,omitempty"`
	DoneSuspend   *int64 `json:"doneSuspend,omitempty"`
	DoneKeep      *int64 `json:"doneKeep,omitempty"`
	KeepSuspended *int64 `json:"keepSuspended,omitempty"`
	KeepOnMax     *int64 `json:"keepOnMax,omitempty"`
	AgentTokenTTL *int64 `json:"agentTokenTTL,omitempty"`
	PrintKeep     *int64 `json:"printKeep,omitempty"`
	// Sizes são os nomes dos tamanhos que o time usa; vazio herda todos.
	Sizes []string `json:"sizes,omitempty"`
}

// Check confere os valores de um time, com os mesmos intervalos da organização.
func (t TeamLimits) Check() error {
	ranges := Limits{}.ranges()
	for name, value := range map[string]*int64{
		"idleSuspend": t.IdleSuspend, "doneSuspend": t.DoneSuspend, "doneKeep": t.DoneKeep, "keepSuspended": t.KeepSuspended, "keepOnMax": t.KeepOnMax, "agentTokenTTL": t.AgentTokenTTL,
		"printKeep": t.PrintKeep,
	} {
		if value == nil {
			continue
		}
		r := ranges[slices.IndexFunc(ranges, func(r limitRange) bool { return r.field == name })]
		if r.value = *value; !r.ok() {
			return r.refusal()
		}
	}
	if len(t.Sizes) > maxSizes || slices.ContainsFunc(t.Sizes, func(n string) bool { return n == "" || utf8.RuneCountInString(n) > maxSizeName }) {
		return fmt.Errorf("%w: escolha os tamanhos entre os do catálogo", ErrInvalidInput)
	}
	return nil
}

// PolicyOrigin diz de quem é um valor em vigor.
type PolicyOrigin string

const (
	FromInstallation PolicyOrigin = "installation" // ninguém ajustou
	FromOrganization PolicyOrigin = "organization"
	FromTeam         PolicyOrigin = "team"
)

// Setting é um número em vigor e de onde ele veio. Tempos em segundos.
type Setting struct {
	Value  int64        `json:"value"`
	Origin PolicyOrigin `json:"origin"`
}

// SizesSetting são os tamanhos permitidos e de onde vieram.
type SizesSetting struct {
	Value  []Size       `json:"value"`
	Origin PolicyOrigin `json:"origin"`
}

// Policy é a política em vigor para um recurso, com a origem de cada valor.
type Policy struct {
	IdleSuspend   Setting `json:"idleSuspend"`
	DoneSuspend   Setting `json:"doneSuspend"`
	DoneKeep      Setting `json:"doneKeep"`
	KeepSuspended Setting `json:"keepSuspended"`
	KeepOnMax     Setting `json:"keepOnMax"`
	AgentTokenTTL Setting `json:"agentTokenTTL"`
	PrintKeep     Setting `json:"printKeep"`
	// Os limites por pessoa somam as sandboxes dela em todos os times: o time
	// não os muda.
	SandboxesPerUser Setting `json:"sandboxesPerUser"`
	RunningPerUser   Setting `json:"runningPerUser"`
	PinnedPerUser    Setting `json:"pinnedPerUser"`
	// Sizes vazio deixa cada blueprint com os recursos dele.
	Sizes SizesSetting `json:"sizes"`
	// As regras de TeamPolicy.
	Rules
}

// EffectivePolicy junta a organização e o time. O time encurta tempos e tira
// tamanhos; o que ampliaria é ignorado. team nil é um recurso pessoal.
func EffectivePolicy(org Limits, origin PolicyOrigin, team *TeamLimits) Policy {
	if team == nil {
		team = &TeamLimits{}
	}
	set := func(v int64) Setting { return Setting{v, origin} }
	return Policy{
		IdleSuspend:      sooner(set(org.IdleSuspend), team.IdleSuspend),
		DoneSuspend:      sooner(set(org.DoneSuspend), team.DoneSuspend),
		DoneKeep:         sooner(set(org.DoneKeep), team.DoneKeep),
		KeepSuspended:    sooner(set(org.KeepSuspended), team.KeepSuspended),
		KeepOnMax:        atMost(set(org.KeepOnMax), team.KeepOnMax),
		AgentTokenTTL:    atMost(set(org.AgentTokenTTL), team.AgentTokenTTL),
		PrintKeep:        atMost(set(org.PrintKeep), team.PrintKeep),
		SandboxesPerUser: set(int64(org.SandboxesPerUser)),
		RunningPerUser:   set(int64(org.RunningPerUser)),
		PinnedPerUser:    set(int64(org.PinnedPerUser)),
		Sizes:            fewer(SizesSetting{slices.Clone(org.Sizes), origin}, team.Sizes),
	}
}

// Size acha um tamanho permitido pelo nome.
func (p Policy) Size(name string) (Size, bool) {
	i := slices.IndexFunc(p.Sizes.Value, func(s Size) bool { return s.Name == name })
	if name == "" || i < 0 {
		return Size{}, false
	}
	return p.Sizes.Value[i], true
}

// CheckSize recusa um tamanho que não está entre os permitidos; vazio é o do
// blueprint.
func (p Policy) CheckSize(name string) error {
	if _, ok := p.Size(name); name != "" && !ok {
		return fmt.Errorf("%w: o tamanho %q não está entre os permitidos", ErrInvalidInput, name)
	}
	return nil
}

// Resources é o que uma sandbox do blueprint recebe com o tamanho escolhido. Um
// tamanho que deixou de ser permitido volta ao do blueprint, e nada passa do
// maior permitido.
func (p Policy) Resources(bp Blueprint, size string) Resources {
	r := ResourcesOf(bp)
	chosen, ok := p.Size(size)
	if !ok {
		chosen, ok = p.Size(bp.Size)
	}
	if ok {
		r.CPUs, r.MemoryMB = chosen.CPUs, chosen.MemoryMB
	}
	if len(p.Sizes.Value) > 0 {
		cpus, memory := 0, 0
		for _, s := range p.Sizes.Value {
			cpus, memory = max(cpus, s.CPUs), max(memory, s.MemoryMB)
		}
		r.CPUs, r.MemoryMB = min(r.CPUs, cpus), min(r.MemoryMB, memory)
	}
	return r
}

// MovedSize é o tamanho que acompanha a sandbox na troca para bp: o que ela tinha,
// se ainda é permitido e não dá menos do que o blueprint, que foi escolhido por
// ter mais recursos. Vazio é o do blueprint.
func (p Policy) MovedSize(bp Blueprint, size string) string {
	with, without := p.Resources(bp, size), p.Resources(bp, "")
	if _, ok := p.Size(size); !ok || with.CPUs < without.CPUs || with.MemoryMB < without.MemoryMB {
		return ""
	}
	return size
}

// Policies é a política de cada time, lida de uma vez; o time vazio é o dos
// recursos pessoais. A de um time que não existe é a da organização: o recurso
// volta a ser pessoal.
type Policies func(teamID string) Policy

// Policies lê os valores em vigor.
func (s *Service) Policies(ctx context.Context) (Policies, error) {
	saved, err := s.store.Limits(ctx)
	if err != nil {
		return nil, err
	}
	if saved == nil {
		return s.policiesWith(ctx, s.DefaultLimits(), FromInstallation)
	}
	return s.policiesWith(ctx, s.complete(*saved), FromOrganization)
}

// RulesUnder são as regras de cada time se as da organização fossem org.
func (s *Service) RulesUnder(ctx context.Context, org TeamPolicy) (func(teamID string) Rules, error) {
	teams, err := s.store.ListTeams(ctx)
	if err != nil {
		return nil, err
	}
	personal, byTeam := EffectiveRules(org, nil), make(map[string]Rules, len(teams))
	for _, t := range teams {
		byTeam[t.ID] = EffectiveRules(org, &t.Policy)
	}
	return func(teamID string) Rules {
		if r, ok := byTeam[teamID]; ok {
			return r
		}
		return personal
	}, nil
}

func (s *Service) policiesWith(ctx context.Context, limits Limits, origin PolicyOrigin) (Policies, error) {
	teams, err := s.store.ListTeams(ctx)
	if err != nil {
		return nil, err
	}
	org, err := s.store.Organization(ctx)
	if err != nil {
		return nil, err
	}
	personal := EffectivePolicy(limits, origin, nil)
	personal.Rules = EffectiveRules(org.Policy, nil)
	byTeam := make(map[string]Policy, len(teams))
	for _, t := range teams {
		p := EffectivePolicy(limits, origin, &t.Policy.Limits)
		p.Rules = EffectiveRules(org.Policy, &t.Policy)
		byTeam[t.ID] = p
	}
	return func(teamID string) Policy {
		if p, ok := byTeam[teamID]; ok {
			return p
		}
		return personal
	}, nil
}

// PolicyFor é a política em vigor de um recurso.
func (s *Service) PolicyFor(ctx context.Context, teamID string) (Policy, error) {
	policies, err := s.Policies(ctx)
	if err != nil {
		return Policy{}, err
	}
	return policies(teamID), nil
}

// PolicyView é a política em vigor e o que impede agora uma sandbox nova.
type PolicyView struct {
	Policy
	// Budget vem quando o time atingiu a verba do mês e impede novas sandboxes. Não diz
	// valores: o membro não vê o gasto do time.
	Budget *BudgetBlock `json:"budget,omitempty"`
}

// BudgetBlock é o mês em que o time atingiu a verba e a data em que ele volta a criar.
type BudgetBlock struct {
	Month     string `json:"month"`     // AAAA-MM
	ReturnsOn string `json:"returnsOn"` // AAAA-MM-DD
}

// ViewPolicy mostra a política em vigor a quem usa a plataforma: a dos recursos
// pessoais ou a de um time que a pessoa vê.
func (s *Service) ViewPolicy(ctx context.Context, user User, teamID string) (PolicyView, error) {
	if teamID != "" {
		if err := Authorize(user, ViewTeam, Resource{TeamID: teamID}); err != nil {
			return PolicyView{}, err
		}
	}
	p, err := s.PolicyFor(ctx, teamID)
	if err != nil {
		return PolicyView{}, err
	}
	out := PolicyView{Policy: p}
	var reached *TeamBudgetError
	if errors.As(s.CheckTeamBudget(ctx, teamID), &reached) {
		out.Budget = &BudgetBlock{Month: reached.Month.Format("2006-01"), ReturnsOn: reached.Returns.Format(time.DateOnly)}
	}
	return out, nil
}

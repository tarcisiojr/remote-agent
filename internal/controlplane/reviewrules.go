package controlplane

import "fmt"

// Este arquivo tem as regras do revisor de código. O pacote automation o executa.

// Limites do que a organização pode escolher para o revisor.
const (
	maxReviewDiffKB   = 2048
	maxReviewMinutes  = 120
	maxReviewComments = 100
)

// Padrões do revisor.
const (
	defaultReviewDiffKB   = 256
	defaultReviewMinutes  = 20
	defaultReviewComments = 20
)

// ReviewRules é o que a organização ou o time escolhe sobre o revisor de código.
// Campo ausente herda: no time, da organização; na organização, o padrão.
type ReviewRules struct {
	// Enabled deixa os gatilhos revisarem MRs e PRs. Cada um ainda precisa ser ligado.
	Enabled *bool `json:"enabled,omitempty"`
	// ForkLogin leva o login e as chaves do agente à revisão de um fork.
	ForkLogin *bool `json:"forkLogin,omitempty"`
	// MaxDiffKB é a maior mudança que se revisa.
	MaxDiffKB *int64 `json:"maxDiffKB,omitempty"`
	// MaxMinutes é quanto o agente tem para revisar.
	MaxMinutes *int64 `json:"maxMinutes,omitempty"`
	// MaxComments é quantos comentários uma revisão publica.
	MaxComments *int64 `json:"maxComments,omitempty"`
}

// Check confere os valores.
func (r ReviewRules) Check() error {
	for _, limit := range []struct {
		value *int64
		max   int64
		what  string
	}{
		{r.MaxDiffKB, maxReviewDiffKB, "o tamanho da mudança revisada, em KB,"},
		{r.MaxMinutes, maxReviewMinutes, "o tempo da revisão, em minutos,"},
		{r.MaxComments, maxReviewComments, "o número de comentários da revisão"},
	} {
		if limit.value != nil && (*limit.value < 1 || *limit.value > limit.max) {
			return fmt.Errorf("%w: %s vai de 1 a %d", ErrInvalidInput, limit.what, limit.max)
		}
	}
	return nil
}

// ReviewPolicy é o que vale para o revisor, com a origem de cada valor.
type ReviewPolicy struct {
	Enabled     Toggle  `json:"enabled"`
	ForkLogin   Toggle  `json:"forkLogin"`
	MaxDiffKB   Setting `json:"maxDiffKB"`
	MaxMinutes  Setting `json:"maxMinutes"`
	MaxComments Setting `json:"maxComments"`
}

// EffectiveReview junta a organização e o time, que só desliga e diminui. team nil é
// um recurso pessoal.
func EffectiveReview(org ReviewRules, team *ReviewRules) ReviewPolicy {
	if team == nil {
		team = &ReviewRules{}
	}
	toggle := func(standard bool, org *bool) Toggle {
		value, origin := effective(standard, org, nil)
		return Toggle{value, origin}
	}
	limit := func(standard int64, org, team *int64) Setting {
		value, origin := effective(standard, org, nil)
		return atMost(Setting{value, origin}, team)
	}
	return ReviewPolicy{
		Enabled:     onlyOff(toggle(true, org.Enabled), team.Enabled),
		ForkLogin:   onlyOff(toggle(false, org.ForkLogin), team.ForkLogin),
		MaxDiffKB:   limit(defaultReviewDiffKB, org.MaxDiffKB, team.MaxDiffKB),
		MaxMinutes:  limit(defaultReviewMinutes, org.MaxMinutes, team.MaxMinutes),
		MaxComments: limit(defaultReviewComments, org.MaxComments, team.MaxComments),
	}
}

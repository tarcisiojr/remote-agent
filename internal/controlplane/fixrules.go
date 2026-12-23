package controlplane

import "fmt"

// Este arquivo tem as regras da correção do CI. O pacote automation a executa.

// maxFixLogKB é o maior trecho dos logs que a organização pode deixar ir ao agente, e
// defaultFixLogKB, o padrão.
const (
	maxFixLogKB     = 128
	defaultFixLogKB = 32
)

// FixRules é o que a organização ou o time escolhe sobre a correção do CI. Campo ausente
// herda: no time, da organização; na organização, o padrão.
type FixRules struct {
	// Enabled deixa os gatilhos corrigirem o CI. Cada um ainda precisa ser ligado.
	Enabled *bool `json:"enabled,omitempty"`
	// PipelineFiles deixa o agente continuar depois de mudar a definição do pipeline. Sem
	// isso, a plataforma para e avisa uma pessoa.
	PipelineFiles *bool `json:"pipelineFiles,omitempty"`
	// MaxAttempts é o teto das tentativas por MR, seja o que for que o gatilho peça.
	MaxAttempts *int64 `json:"maxAttempts,omitempty"`
	// LogKB é quanto dos logs vai ao agente, somando os jobs.
	LogKB *int64 `json:"logKB,omitempty"`
}

// Check confere os valores.
func (r FixRules) Check() error {
	if r.MaxAttempts != nil && (*r.MaxAttempts < 1 || *r.MaxAttempts > MaxFixAttempts) {
		return fmt.Errorf("%w: as tentativas de corrigir o CI vão de 1 a %d", ErrInvalidInput, MaxFixAttempts)
	}
	if r.LogKB != nil && (*r.LogKB < 1 || *r.LogKB > maxFixLogKB) {
		return fmt.Errorf("%w: o trecho dos logs do CI, em KB, vai de 1 a %d", ErrInvalidInput, maxFixLogKB)
	}
	return nil
}

// FixPolicy é o que vale para a correção do CI, com a origem de cada valor.
type FixPolicy struct {
	Enabled       Toggle  `json:"enabled"`
	PipelineFiles Toggle  `json:"pipelineFiles"`
	MaxAttempts   Setting `json:"maxAttempts"`
	LogKB         Setting `json:"logKB"`
}

// EffectiveFix junta a organização e o time, que só desliga e diminui. team nil é um
// recurso pessoal.
func EffectiveFix(org FixRules, team *FixRules) FixPolicy {
	if team == nil {
		team = &FixRules{}
	}
	toggle := func(standard bool, org *bool) Toggle {
		value, origin := effective(standard, org, nil)
		return Toggle{value, origin}
	}
	limit := func(standard int64, org *int64) Setting {
		value, origin := effective(standard, org, nil)
		return Setting{value, origin}
	}
	return FixPolicy{
		Enabled:       onlyOff(toggle(true, org.Enabled), team.Enabled),
		PipelineFiles: onlyOff(toggle(false, org.PipelineFiles), team.PipelineFiles),
		MaxAttempts:   atMost(limit(MaxFixAttempts, org.MaxAttempts), team.MaxAttempts),
		LogKB:         atMost(limit(defaultFixLogKB, org.LogKB), team.LogKB),
	}
}

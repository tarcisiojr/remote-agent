package protocol

import "fmt"

const (
	// AgentVariablesPath é onde o agentd busca as variáveis da sandbox dele.
	AgentVariablesPath = "/v1/agent/variables"
	// PlatformVariablesPath é a rota interna do control plane que a atende.
	PlatformVariablesPath = "/internal/variables"
	// MaxVariablesSize limita a resposta: 200 valores no tamanho máximo, com os escapes
	// do JSON, que podem ocupar seis vezes mais.
	MaxVariablesSize = 200 * 6 * (MaxEnvValue + 512)
)

// Variables são as variáveis de uma sandbox, já resolvidas, por nome.
type Variables struct {
	Values map[string]string `json:"values"`
	// Team são os nomes das que vêm do time: a sandbox as tira se não consegue conferir se
	// ainda valem.
	Team []string `json:"team"`
}

// Check confere os nomes, que vão para um arquivo lido pelo shell, e os tamanhos. O erro
// não cita valores.
func (v Variables) Check() error {
	if v.Values == nil {
		return fmt.Errorf("%w: sem variáveis", ErrInvalidMessage)
	}
	for name, value := range v.Values {
		if !envName.MatchString(name) || len(value) > MaxEnvValue {
			return fmt.Errorf("%w: variável", ErrInvalidMessage)
		}
	}
	return nil
}

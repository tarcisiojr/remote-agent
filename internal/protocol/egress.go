package protocol

import "time"

// EgressSync é o que o proxy de saída envia ao control plane.
type EgressSync struct {
	// Base são os destinos da instalação (EGRESS_ALLOW).
	Base []string `json:"base"`
	// Blocked são os domínios recusados desde a última sincronia.
	Blocked []EgressBlock `json:"blocked"`
}

// EgressBlock resume as recusas de um domínio.
type EgressBlock struct {
	Host   string    `json:"host"`
	Count  int       `json:"count"`
	LastAt time.Time `json:"lastAt"`
}

// EgressPolicy é a resposta: a allowlist que o proxy deve aplicar.
type EgressPolicy struct {
	Allow []string `json:"allow"`
}

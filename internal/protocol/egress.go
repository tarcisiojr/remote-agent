package protocol

import "time"

// EgressSync é o que o proxy de saída envia ao control plane.
type EgressSync struct {
	// Base são os destinos da instalação (EGRESS_ALLOW).
	Base []string `json:"base"`
	// Blocked são os domínios recusados desde a última sincronia.
	Blocked []EgressBlock `json:"blocked"`
	// Identifies diz que este proxy pergunta de quem é cada conexão (EgressCallerPath).
	Identifies bool `json:"identifies,omitempty"`
	// Sources são os endereços que se conectaram desde a última sincronia.
	Sources []string `json:"sources,omitempty"`
}

// EgressBlock resume as recusas de um domínio.
type EgressBlock struct {
	Host   string    `json:"host"`
	Count  int       `json:"count"`
	LastAt time.Time `json:"lastAt"`
	// Sandbox é de quem foram; vazio, não se soube.
	Sandbox string `json:"sandbox,omitempty"`
	// Cause é uma das constantes Cause*; vazio é CauseOrganization.
	Cause string `json:"cause,omitempty"`
}

// EgressPolicy é a resposta: a allowlist que o proxy deve aplicar.
type EgressPolicy struct {
	Allow []string `json:"allow"`
	// Narrowed diz que alguma sandbox tem destinos diferentes destes: antes de deixar
	// passar, o proxy precisa perguntar de quem é a conexão.
	Narrowed bool `json:"narrowed,omitempty"`
}

// EgressCallerQuery pergunta de quem é um endereço.
type EgressCallerQuery struct {
	IP string `json:"ip"`
}

// De quem é um endereço.
const (
	CallerSandbox = "sandbox"
	// CallerBuild é uma construção de imagem da plataforma.
	CallerBuild = "build"
	// CallerUnknown: não é de ninguém que a plataforma conheça.
	CallerUnknown = "unknown"
	// CallerAmbiguous: mais de um está de pé com ele.
	CallerAmbiguous = "ambiguous"
)

// EgressCaller é a resposta. Nunca traz nome nem e-mail.
type EgressCaller struct {
	Kind    string `json:"kind"`
	Sandbox string `json:"sandbox,omitempty"`
	// Allow são os destinos de quem chama, já calculados.
	Allow []string `json:"allow"`
	// Granted são os destinos liberados pelo nome completo ao blueprint ou ao time de quem
	// chama. Allow junta o que se repete, e um curinga esconderia que o nome também foi liberado.
	Granted []string `json:"granted,omitempty"`
	// Layers são as listas de que Allow saiu, na ordem: a primeira que não tem o
	// destino é a causa da recusa. Servem só para explicar.
	Layers []EgressLayer `json:"layers,omitempty"`
}

// EgressLayer é uma lista e o que dizer de quem ficou fora dela.
type EgressLayer struct {
	Cause string   `json:"cause"`
	Allow []string `json:"allow"`
}

// HeaderProxyStatus (RFC 9209) marca com ProxyDenied o 403 que é do proxy de saída, e não
// do destino.
const (
	HeaderProxyStatus = "Proxy-Status"
	ProxyDenied       = "remote-agents-egress; error=http_request_denied"
)

// Causas de uma recusa.
const (
	// CauseOrganization: a organização não libera o destino.
	CauseOrganization = "organization"
	// CauseBlueprint: a lista do blueprint da sandbox não o inclui.
	CauseBlueprint = "blueprint"
	// CauseLimit: a sandbox guarda o alcance que tinha antes de trocar de blueprint.
	CauseLimit = "limit"
	// CauseAddress: o destino está liberado, mas o nome aponta para um endereço que as
	// sandboxes não alcançam.
	CauseAddress = "address"
	// CauseWildcard: o nome aponta para a rede da empresa, e só um curinga o libera. O nome
	// completo resolve.
	CauseWildcard = "wildcard"
)

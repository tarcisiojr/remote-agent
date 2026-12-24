package controlplane

import (
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math"
)

// SecurityRules são todas as regras de segurança que a organização escolhe e que não
// dependem da instalação: é o que um arquivo de política leva. As três partes se
// guardam em lugares diferentes, mas se leem e se gravam juntas.
type SecurityRules struct {
	TeamPolicy
	// APITokens são as regras dos tokens de API.
	APITokens APITokenPolicy `json:"apiTokens"`
	// Profiles são as regras dos perfis e das skills.
	Profiles ProfilePolicy `json:"profiles"`
}

// Revision resume as regras. Quem grava com ela só troca as que viu.
func (r SecurityRules) Revision() string {
	data, _ := json.Marshal(r) // só números, textos e listas: não falha
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

// Check confere os valores das três partes.
func (r SecurityRules) Check() error {
	return cmp.Or(r.Limits.Check(), r.Authorship.Check(), r.Sharing.Check(), r.Sandbox.Check(), r.Git.Check(), r.Blueprints.Check(), r.Review.Check(),
		r.Fix.Check(), r.Recording.Check(), r.Login.Check(), r.APITokens.Check(), r.Profiles.Check())
}

// Direction diz para que lado uma regra mudou.
type Direction string

const (
	// Loosened é a regra que ficou mais aberta.
	Loosened Direction = "loosened"
	// Tightened é a que só fechou.
	Tightened Direction = "tightened"
	// Changed é a que não tem lado: identifica, e não barra.
	Changed Direction = "changed"
)

// HasDirection diz se a regra pode abrir ou fechar. A que não pode só identifica.
func HasDirection(rule string) bool { return ruleLoosens[rule] != nil || securityLoosens[rule] != nil }

// DirectionOf diz para que lado a organização mudou a regra. A troca que abre uma
// parte e fecha outra, como a de um branch protegido por outro, afrouxa.
func DirectionOf(rule string, from, to SecurityRules) Direction {
	opens := securityLoosens[rule]
	if of, ok := ruleLoosens[rule]; ok && of != nil {
		opens = func(from, to SecurityRules) bool { return of(from.TeamPolicy, to.TeamPolicy, false) }
	}
	switch {
	case opens == nil:
		return Changed
	case opens(from, to):
		return Loosened
	case opens(to, from):
		return Tightened
	}
	return Changed
}

// securityLoosens é ruleLoosens para o que está fora de TeamPolicy.
var securityLoosens = map[string]func(from, to SecurityRules) bool{
	"apiTokens.enabled": turnsOn(func(r SecurityRules) bool { return r.APITokens.Enabled }),
	"apiTokens.maxDays": grows(func(r SecurityRules) int { return r.APITokens.MaxDays }),
	"apiTokens.loginDays": grows(func(r SecurityRules) int {
		if r.APITokens.LoginDays == 0 { // não exige entrar de novo
			return math.MaxInt
		}
		return r.APITokens.LoginDays
	}),
	"profiles.personalSkills":    turnsOn(func(r SecurityRules) bool { return r.Profiles.PersonalSkills }),
	"profiles.commands":          turnsOn(func(r SecurityRules) bool { return r.Profiles.Commands }),
	"profiles.maxFileKb":         grows(func(r SecurityRules) int { return r.Profiles.MaxFileKB }),
	"profiles.maxFiles":          grows(func(r SecurityRules) int { return r.Profiles.MaxFiles }),
	"profiles.maxSkills":         grows(func(r SecurityRules) int { return r.Profiles.MaxSkills }),
	"profiles.maxLevelKb":        grows(func(r SecurityRules) int { return r.Profiles.MaxLevelKB }),
	"profiles.personalPlaybooks": turnsOn(func(r SecurityRules) bool { return r.Profiles.PersonalPlaybooks }),
	"profiles.maxPlaybooks":      grows(func(r SecurityRules) int { return r.Profiles.MaxPlaybooks }),
	"profiles.personalMcp":       turnsOn(func(r SecurityRules) bool { return r.Profiles.PersonalMCP }),
	"profiles.mcpLogins":         turnsOn(func(r SecurityRules) bool { return r.Profiles.MCPLogins }),
	"profiles.maxMcpServers":     grows(func(r SecurityRules) int { return r.Profiles.MaxMCPServers }),
	"profiles.maxMcpKb":          grows(func(r SecurityRules) int { return r.Profiles.MaxMCPKB }),
	"profiles.mcpSeconds":        grows(func(r SecurityRules) int { return r.Profiles.MCPSeconds }),
}

func turnsOn(allows func(SecurityRules) bool) func(from, to SecurityRules) bool {
	return func(from, to SecurityRules) bool { return allows(to) && !allows(from) }
}

func grows(size func(SecurityRules) int) func(from, to SecurityRules) bool {
	return func(from, to SecurityRules) bool { return size(to) > size(from) }
}

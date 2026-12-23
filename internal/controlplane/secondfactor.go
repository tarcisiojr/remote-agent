package controlplane

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Este arquivo tem o segundo fator das contas próprias: a regra da organização e o que se
// guarda de cada um (ADR 0057). O pacote access o confere.

// SecondFactorRule diz de quem a organização exige o segundo fator. Só vale para as contas
// próprias: o de quem entra por um provedor é do provedor.
type SecondFactorRule string

// As exigências, da mais aberta à mais fechada.
const (
	SecondFactorOptional SecondFactorRule = "optional"
	SecondFactorAdmins   SecondFactorRule = "admins"
	SecondFactorEveryone SecondFactorRule = "everyone"
)

// rank põe as exigências em ordem; zero não existe.
func (r SecondFactorRule) rank() int {
	switch r {
	case SecondFactorOptional:
		return 1
	case SecondFactorAdmins:
		return 2
	case SecondFactorEveryone:
		return 3
	}
	return 0
}

// SecondFactorSetting é a exigência em vigor e de onde ela veio.
type SecondFactorSetting struct {
	Value  SecondFactorRule `json:"value"`
	Origin PolicyOrigin     `json:"origin"`
}

// Demands diz se a regra exige o segundo fator desta pessoa.
func (p LoginPolicy) Demands(u User) bool {
	return u.IsLocal() && (p.SecondFactor.Value == SecondFactorEveryone || p.SecondFactor.Value == SecondFactorAdmins && u.Role == RoleAdmin)
}

// Proven diz se o login foi feito como a pessoa precisa: com o segundo fator, se ela tem um
// ou se a regra o exige.
func (l WebLogin) Proven(p LoginPolicy, u User) bool {
	return l.SecondFactor || !u.IsLocal() || !u.SecondFactor && !p.Demands(u)
}

// CheckSecondFactorRule recusa que alguém passe a exigir de si um segundo fator que ainda não
// tem. Ligar o próprio antes prova que a instalação confere códigos (o relógio dela está
// certo) e deixa ao menos uma pessoa que administra com como entrar.
func CheckSecondFactorRule(by User, from, to LoginRules) error {
	if by.SecondFactor || EffectiveLogin(from).Demands(by) || !EffectiveLogin(to).Demands(by) {
		return nil
	}
	return fmt.Errorf("%w: ligue primeiro o seu segundo fator, em Configurações → Senha e segundo fator; depois exija o dos outros", ErrConflict)
}

// factorValuePattern é um valor de acr ou de amr. Sem espaço: acr_values separa por ele.
var factorValuePattern = regexp.MustCompile(`^[!-~]{1,200}$`)

// CleanFactorValues arruma uma lista de valores de acr ou de amr.
func CleanFactorValues(values []string) ([]string, error) {
	out := []string{}
	for _, v := range values {
		v = strings.TrimSpace(v)
		if v == "" || slices.Contains(out, v) {
			continue
		}
		if !factorValuePattern.MatchString(v) {
			return nil, fmt.Errorf("%w: %.60q não é um valor de acr nem de amr", ErrInvalidInput, v)
		}
		out = append(out, v)
	}
	if len(out) > 20 {
		return nil, fmt.Errorf("%w: até 20 valores de acr e 20 de amr", ErrInvalidInput)
	}
	return out, nil
}

// DemandsFactor diz se o provedor precisa provar o segundo fator.
func (p LoginProvider) DemandsFactor() bool { return len(p.RequireACR)+len(p.RequireAMR) > 0 }

// FactorTOTP é o aplicativo de códigos (RFC 6238), o único tipo de fator que existe.
const FactorTOTP = "totp"

// SecondFactor é o segundo fator de uma pessoa. A chave fica no cofre, com este id.
type SecondFactor struct {
	ID        string
	UserID    string
	Kind      string
	CreatedAt time.Time
	// Replaces é o fator que a pessoa provou ter para começar a ligar este; vazio, ela não
	// tinha nenhum.
	Replaces string
	// ConfirmedAt é quando a pessoa provou que o tem; nil, ele ainda não vale.
	ConfirmedAt *time.Time
	// RecoveryLeft é quantos códigos de recuperação restam.
	RecoveryLeft int
}

// FactorActivation põe um segundo fator para valer.
type FactorActivation struct {
	UserID, ID string
	// Step é o passo do código que o confirmou: ele não serve de novo.
	Step int64
	// RecoveryHashes tomam o lugar dos códigos de recuperação de antes.
	RecoveryHashes []string
	At             time.Time
	// DropTokens apaga também os tokens de API da pessoa.
	DropTokens bool
}

// LoginStep é o login à espera do segundo fator: a senha estava certa, e ele ainda não vale
// nada. Fica preso ao navegador pelo cookie.
type LoginStep struct {
	UserID string
	// Setup diz que a pessoa precisa ligar o segundo fator, e não só provar o que tem.
	Setup bool
	// PasswordHash é a senha nova de quem entrou com a provisória, gravada só no fim.
	PasswordHash string
	ExpiresAt    time.Time
}

// secondFactorRule é a escolha da organização, com o padrão no lugar da ausência.
func secondFactorRule(chosen SecondFactorRule) SecondFactorSetting {
	origin := FromInstallation
	if chosen != "" {
		origin = FromOrganization
	}
	return SecondFactorSetting{cmp.Or(chosen, SecondFactorOptional), origin}
}

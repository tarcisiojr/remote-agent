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

// Proven diz se o login foi feito como a pessoa precisa: com o segundo fator, se ela tem um.
// Se ela não tem e a regra o exige, nenhum serve, nem o que provou um que já foi desligado.
func (l WebLogin) Proven(p LoginPolicy, u User) bool {
	switch {
	case !u.IsLocal():
		return true
	case u.SecondFactor:
		return l.SecondFactor
	}
	return !p.Demands(u)
}

// OwnFactorNeededError recusa que alguém exija de si o segundo fator que ainda não tem. É um
// conflito com código próprio: comparar de novo não resolve, ligar o fator sim.
type OwnFactorNeededError struct{}

func (OwnFactorNeededError) Error() string {
	return "ligue antes o seu segundo fator, em Configurações → Senha e segundo fator; sem ele, você sairia da plataforma ao exigi-lo"
}

func (OwnFactorNeededError) Unwrap() error { return ErrConflict }

// CheckSecondFactorRule recusa que alguém passe a exigir de si um segundo fator que ainda não
// tem. Ligar o próprio antes prova que a instalação confere códigos (o relógio dela está
// certo) e deixa ao menos uma pessoa que administra com como entrar.
func CheckSecondFactorRule(by User, from, to LoginRules) error {
	if by.SecondFactor || EffectiveLogin(from).Demands(by) || !EffectiveLogin(to).Demands(by) {
		return nil
	}
	return OwnFactorNeededError{}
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

// Quantos códigos errados uma conta aceita em cada janela.
const (
	FactorErrorsPerHour = 10
	FactorErrorsPerDay  = 30
)

// Tally é quantas tentativas houve desde o começo de uma janela.
type Tally struct {
	Count int
	Since time.Time
}

func (t Tally) next(now time.Time, window time.Duration) Tally {
	if t.Count == 0 || !t.Since.After(now.Add(-window)) {
		return Tally{1, now}
	}
	return Tally{t.Count + 1, t.Since}
}

// FactorTries são as tentativas de código de um segundo fator. Um acerto zera as duas.
type FactorTries struct {
	Hour, Day Tally
	// Refused diz que uma das janelas está cheia: esta tentativa não conta nem é conferida.
	Refused bool
}

// Next conta uma tentativa nas duas janelas.
func (t FactorTries) Next(now time.Time) FactorTries {
	next := FactorTries{Hour: t.Hour.next(now, time.Hour), Day: t.Day.next(now, 24*time.Hour)}
	if next.Hour.Count > FactorErrorsPerHour || next.Day.Count > FactorErrorsPerDay {
		t.Refused = true
		return t
	}
	return next
}

// FactorActivation põe um segundo fator para valer.
type FactorActivation struct {
	UserID, ID string
	// Step é o passo do código que o confirmou: ele não serve de novo.
	Step int64
	// RecoveryHashes tomam o lugar dos códigos de recuperação de antes.
	RecoveryHashes []string
	At             time.Time
	// PasswordHash é a senha nova de quem entrou com a provisória; vazio, ela não muda.
	PasswordHash string
	// DropAccess apaga também o que age pela pessoa sem o login: ver DroppedAccess.
	DropAccess bool
}

// DroppedAccess conta o que agia pela pessoa sem o login dela e foi apagado: os tokens de API
// e as contas de chat ligadas. Quem tomou a conta pode ter criado um, ou ligado a sua.
type DroppedAccess struct{ Tokens, Chats int }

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

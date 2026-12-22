package controlplane

import (
	"fmt"
	"slices"
	"strings"
)

// Este arquivo diz em quais branches uma sandbox publica. Quem lê o push e o
// recusa é o proxy de git, em api.

// Level diz para quais sandboxes uma regra vale.
type Level string

// Níveis, do mais aberto ao mais fechado.
const (
	LevelOff Level = "off"
	// LevelTasks são as sandboxes abertas por gatilho ou agendamento.
	LevelTasks Level = "tasks"
	LevelAll   Level = "all"
)

var levels = []Level{LevelOff, LevelTasks, LevelAll}

// rank ordena os níveis. O que não se conhece vale como o mais fechado.
func (l Level) rank() int {
	if i := slices.Index(levels, l); i >= 0 {
		return i
	}
	return len(levels) - 1
}

// Covers diz se a regra vale para a sandbox; task é a de uma tarefa.
func (l Level) Covers(task bool) bool {
	return l.rank() == LevelAll.rank() || l.rank() == LevelTasks.rank() && task
}

// LevelSetting é o nível em vigor e de onde veio.
type LevelSetting struct {
	Value  Level        `json:"value"`
	Origin PolicyOrigin `json:"origin"`
}

// BranchList são os nomes em vigor e quem disse o último deles.
type BranchList struct {
	Value  []string     `json:"value"`
	Origin PolicyOrigin `json:"origin"`
}

// GitRules é o que a organização ou o time escolhe sobre publicar código. Campo
// ausente herda: no time, da organização; na organização, o padrão.
type GitRules struct {
	// ProtectDefault é onde não se publica direto no branch padrão.
	ProtectDefault *Level `json:"protectDefault,omitempty"`
	// Protected são outros branches: "release/1.0" ou "release/*". O time só
	// acrescenta.
	Protected []string `json:"protected,omitempty"`
	// PushOptions é onde se recusam as opções de "git push -o" com que o servidor
	// abre e até aceita um MR por fora da plataforma.
	PushOptions *Level `json:"pushOptions,omitempty"`
}

// defaultProtect é o padrão de fábrica. A migração 0047 grava "off" nas
// instalações que já eram usadas: mudar aqui só afeta as novas.
const defaultProtect = LevelAll

// defaultPushOptions é o padrão das opções de push.
const defaultPushOptions = LevelTasks

// maxProtected limita a lista de cada nível, e maxBranchPattern, cada nome.
const (
	maxProtected     = 50
	maxBranchPattern = 200
)

// Check confere os valores.
func (g GitRules) Check() error {
	for _, l := range []*Level{g.ProtectDefault, g.PushOptions} {
		if l != nil && !slices.Contains(levels, *l) {
			return fmt.Errorf("%w: as regras de push valem para off, tasks ou all", ErrInvalidInput)
		}
	}
	if len(g.Protected) > maxProtected {
		return fmt.Errorf("%w: informe até %d branches protegidos", ErrInvalidInput, maxProtected)
	}
	for _, name := range g.Protected {
		if !validPattern(name) {
			return fmt.Errorf("%w: %q não é um nome de branch; use, por exemplo, release/1.0 ou release/*", ErrInvalidInput, name)
		}
	}
	return nil
}

// validPattern aceita um nome de branch, com "*" no lugar de qualquer trecho. Só
// "*" pararia todo push, inclusive o que abre um MR.
func validPattern(name string) bool {
	return len(name) <= maxBranchPattern && strings.Trim(name, "*") != "" && !strings.HasPrefix(name, "refs/") && !strings.HasPrefix(name, "/") &&
		!strings.HasSuffix(name, "/") && !strings.Contains(name, "//") && !strings.Contains(name, "..") &&
		!strings.ContainsFunc(name, func(r rune) bool { return r <= ' ' || r == 0x7f || strings.ContainsRune(`~^:?[\`, r) })
}

// GitPolicy é o que vale para publicar código, com a origem de cada valor.
type GitPolicy struct {
	ProtectDefault LevelSetting `json:"protectDefault"`
	Protected      BranchList   `json:"protected"`
	// PushOptions é a escolha; onde há branch protegido, elas são recusadas de
	// qualquer jeito (ver RefusesOptions).
	PushOptions LevelSetting `json:"pushOptions"`
}

// EffectiveGit junta a organização e o time, que só fecha mais. team nil é um
// recurso pessoal.
func EffectiveGit(org GitRules, team *GitRules) GitPolicy {
	p := GitPolicy{LevelSetting{defaultProtect, FromInstallation}, BranchList{[]string{}, FromInstallation}, LevelSetting{defaultPushOptions, FromInstallation}}
	if org.ProtectDefault != nil {
		p.ProtectDefault = LevelSetting{*org.ProtectDefault, FromOrganization}
	}
	if org.PushOptions != nil {
		p.PushOptions = LevelSetting{*org.PushOptions, FromOrganization}
	}
	p.Protected = union(p.Protected, org.Protected, FromOrganization)
	if team != nil {
		p.ProtectDefault = stricter(p.ProtectDefault, team.ProtectDefault)
		p.PushOptions = stricter(p.PushOptions, team.PushOptions)
		p.Protected = union(p.Protected, team.Protected, FromTeam)
	}
	return p
}

// stricter escolhe o nível mais fechado.
func stricter(org LevelSetting, team *Level) LevelSetting {
	if team == nil || team.rank() <= org.Value.rank() {
		return org
	}
	return LevelSetting{*team, FromTeam}
}

// union acrescenta à lista os nomes que faltam.
func union(list BranchList, more []string, origin PolicyOrigin) BranchList {
	for _, name := range more {
		if !slices.Contains(list.Value, name) {
			list = BranchList{append(slices.Clone(list.Value), name), origin}
		}
	}
	return list
}

// listed é o nível dos branches da lista: o do branch padrão, ou todas as
// sandboxes se ele não é protegido.
func (p GitPolicy) listed() Level {
	if p.ProtectDefault.Value == LevelOff {
		return LevelAll
	}
	return p.ProtectDefault.Value
}

// GuardsDefault diz se o branch padrão está protegido na sandbox: só então é
// preciso perguntar qual é.
func (p GitPolicy) GuardsDefault(task bool) bool { return p.ProtectDefault.Value.Covers(task) }

// Guards diz se há algum branch protegido na sandbox.
func (p GitPolicy) Guards(task bool) bool {
	return p.GuardsDefault(task) || len(p.Protected.Value) > 0 && p.listed().Covers(task)
}

// RefusesOptions diz se as opções de push são recusadas na sandbox. Com um branch
// protegido são sempre: uma delas manda o servidor aceitar o MR sozinho.
func (p GitPolicy) RefusesOptions(task bool) bool {
	return p.PushOptions.Value.Covers(task) || p.Guards(task)
}

// BranchUpdate é a mudança que um push pede. Creates diz que o branch ainda não
// existe; o servidor recusa o push se ele existir.
type BranchUpdate struct {
	Ref     string
	Creates bool
}

const branchRef = "refs/heads/"

// Refused acha o primeiro branch protegido entre as mudanças. defaultBranch vazio
// é o de um repositório sem commits. O branch padrão que ainda não existe pode
// ser criado: é o primeiro push do repositório.
func (p GitPolicy) Refused(updates []BranchUpdate, defaultBranch string, task bool) (branch string, origin PolicyOrigin, refused bool) {
	for _, u := range updates {
		name, ok := strings.CutPrefix(u.Ref, branchRef)
		if !ok {
			continue
		}
		if strings.EqualFold(name, defaultBranch) && !u.Creates && p.GuardsDefault(task) {
			return name, p.ProtectDefault.Origin, true
		}
		if p.listed().Covers(task) && slices.ContainsFunc(p.Protected.Value, func(pattern string) bool { return matchBranch(pattern, name) }) {
			return name, p.Protected.Origin, true
		}
	}
	return "", "", false
}

// matchBranch compara o nome com o padrão, em que "*" é qualquer trecho, com
// barras inclusive. Maiúsculas não contam: num servidor cujo disco as ignora, Main
// e main são o mesmo branch.
func matchBranch(pattern, name string) bool {
	pattern, name = strings.ToLower(pattern), strings.ToLower(name)
	parts := strings.Split(pattern, "*")
	if len(parts) == 1 {
		return pattern == name
	}
	name, ok := strings.CutPrefix(name, parts[0])
	if !ok {
		return false
	}
	last := len(parts) - 1
	for _, part := range parts[1:last] {
		i := strings.Index(name, part)
		if i < 0 {
			return false
		}
		name = name[i+len(part):]
	}
	return strings.HasSuffix(name, parts[last])
}

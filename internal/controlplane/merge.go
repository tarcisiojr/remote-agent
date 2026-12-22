package controlplane

import "slices"

// Este arquivo tem as formas de juntar a escolha da organização com a do time. Cada
// regra usa uma delas, e quem a chama é EffectiveRules ou EffectivePolicy.

// effective é o valor que vale e de quem ele é. Quem repete o valor que herdaria
// não mudou nada.
func effective[T comparable](value T, org, team *T) (T, PolicyOrigin) {
	origin := FromInstallation
	if org != nil {
		value, origin = *org, FromOrganization
	}
	if team != nil && *team != value {
		value, origin = *team, FromTeam
	}
	return value, origin
}

// sooner escolhe o menor tempo. Zero é "nunca", o maior de todos.
func sooner(org Setting, team *int64) Setting {
	if team == nil || *team == 0 || org.Value != 0 && *team >= org.Value {
		return org
	}
	return Setting{*team, FromTeam}
}

// atMost escolhe o menor valor. Zero é "proibido", o menor de todos.
func atMost(org Setting, team *int64) Setting {
	if team == nil || *team >= org.Value {
		return org
	}
	return Setting{*team, FromTeam}
}

// fewer deixa os tamanhos que o time escolheu. Se nenhum existe mais no
// catálogo, sobra o menor: tirar um tamanho não libera os outros.
func fewer(org SizesSetting, names []string) SizesSetting {
	if org.Value == nil {
		org.Value = []Size{}
	}
	if len(names) == 0 || len(org.Value) == 0 {
		return org
	}
	kept := slices.DeleteFunc(slices.Clone(org.Value), func(s Size) bool { return !slices.Contains(names, s.Name) })
	if len(kept) == len(org.Value) {
		return org
	}
	if len(kept) == 0 {
		kept = []Size{slices.MinFunc(org.Value, func(a, b Size) int { return a.MemoryMB - b.MemoryMB })}
	}
	return SizesSetting{kept, FromTeam}
}

// onlyOff aplica a escolha de um time que só pode desligar.
func onlyOff(org Toggle, team *bool) Toggle {
	if org.Value && team != nil && !*team {
		return Toggle{false, FromTeam}
	}
	return org
}

// onlyOn aplica a escolha de um time que só pode ligar.
func onlyOn(org Toggle, team *bool) Toggle {
	if !org.Value && team != nil && *team {
		return Toggle{true, FromTeam}
	}
	return org
}

// stricter escolhe o valor mais fechado, o de maior rank.
func stricter[T interface{ rank() int }](org T, origin PolicyOrigin, team *T) (T, PolicyOrigin) {
	if team == nil || (*team).rank() <= org.rank() {
		return org, origin
	}
	return *team, FromTeam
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

package controlplane

import (
	"slices"
	"strings"
)

// Este arquivo faz as contas com listas de destinos. Cada item é um nome exato
// ("pypi.org") ou um sufixo (".exemplo.com", que vale também para o próprio nome).

// covers diz se tudo o que item alcança, by também alcança.
func covers(by, item string) bool {
	if by == item {
		return true
	}
	return strings.HasPrefix(by, ".") && (item == by[1:] || strings.HasSuffix(item, by))
}

// HostWithin diz se a lista alcança tudo o que o item alcança.
func HostWithin(list []string, item string) bool {
	return slices.ContainsFunc(list, func(by string) bool { return covers(by, item) })
}

// HostsWithin diz se b alcança tudo o que a alcança.
func HostsWithin(a, b []string) bool {
	return !slices.ContainsFunc(a, func(item string) bool { return !HostWithin(b, item) })
}

// IntersectHosts é o que as duas listas alcançam. Entre dois itens, ou um contém o
// outro, e fica o menor, ou não há nada em comum. Nunca devolve nil: nada em comum
// não é o mesmo que não ter lista.
//
//	IntersectHosts([]string{".exemplo.com"}, []string{"api.exemplo.com", "pypi.org"}) // ["api.exemplo.com"]
func IntersectHosts(a, b []string) []string {
	var out []string
	for _, item := range a {
		if HostWithin(b, item) {
			out = append(out, item)
		}
	}
	for _, item := range b {
		if HostWithin(a, item) {
			out = append(out, item)
		}
	}
	return JoinHosts(out)
}

// JoinHosts é o que alguma das listas alcança, em ordem e sem o que outro item já
// contém. Nunca devolve nil.
func JoinHosts(lists ...[]string) []string {
	all := slices.Concat(lists...)
	out := []string{}
	for _, item := range all {
		inside := slices.ContainsFunc(all, func(by string) bool { return by != item && covers(by, item) })
		if !inside && !slices.Contains(out, item) {
			out = append(out, item)
		}
	}
	slices.SortFunc(out, func(a, b string) int { return strings.Compare(strings.TrimPrefix(a, "."), strings.TrimPrefix(b, ".")) })
	return out
}

// NarrowHosts aplica um limite que pode não existir: nil é sem limite, e uma lista
// vazia é nada.
func NarrowHosts(hosts, limit []string) []string {
	if limit == nil {
		return hosts
	}
	return IntersectHosts(hosts, limit)
}

// BothLimits junta dois limites que podem não existir: só é nil se os dois são.
func BothLimits(a, b []string) []string {
	if a == nil {
		return b
	}
	return NarrowHosts(a, b)
}

// LimitWithoutBlueprint é o limite da sandbox cujo blueprint foi apagado: a lista dele, dentro
// do limite que ela já tinha. Dos nomes completos, ficam os do time dela em grants: os do
// blueprint acabam com ele, e um nome que só estava na lista não conta.
func LimitWithoutBlueprint(sb Sandbox, list []string, grants []NetworkGrant) NetworkLimit {
	out := NetworkLimit{Hosts: BothLimits(list, sb.NetworkLimit)}
	for _, g := range grants {
		kept := sb.NetworkLimit == nil || slices.Contains(sb.NetworkLimitExact, g.Host)
		if g.TeamID != "" && g.TeamID == sb.TeamID && kept && !strings.HasPrefix(g.Host, ".") && HostWithin(out.Hosts, g.Host) {
			out.Exact = append(out.Exact, g.Host)
		}
	}
	return out
}

package network

import (
	"context"
	"slices"
	"strings"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/protocol"
)

// organization são os destinos que valem para todos, sem os que o administrador desligou.
type organization struct {
	hosts []string // instalação, agentes homologados e o que o administrador liberou
	// agents são os dos agentes homologados: entram em toda lista, porque sem a API do
	// modelo a sandbox não serve para nada.
	agents []string
	// installing são os das instalações em curso. Só as construções precisam deles; quem
	// não tem lista também os alcança, como sempre foi.
	installing []string
}

// all é a lista do proxy, na ordem em que a tela e os testes a esperam.
func (o organization) all() []string {
	out := []string{}
	for _, h := range slices.Concat(o.hosts, o.installing) {
		if !slices.Contains(out, h) {
			out = append(out, h)
		}
	}
	return out
}

// organization lê os destinos da organização.
func (s *Service) organization(ctx context.Context) (organization, error) {
	installation, err := s.installation()
	if err != nil {
		return organization{}, err
	}
	rules, err := s.store.ListNetworkRules(ctx)
	if err != nil {
		return organization{}, err
	}
	var agents cp.AgentHosts
	if s.Agents != nil {
		if agents, err = s.Agents(ctx); err != nil {
			return organization{}, err
		}
	}
	off := map[string]bool{}
	var allowed []string
	for _, r := range rules {
		if r.Allowed {
			allowed = append(allowed, r.Host)
		} else {
			off[r.Host] = true
		}
	}
	on := func(hosts []string) []string {
		return slices.DeleteFunc(slices.Clone(hosts), func(h string) bool { return off[h] })
	}
	return organization{
		hosts:      slices.Concat(on(installation), on(agents.Running), allowed),
		agents:     on(agents.Running),
		installing: on(agents.Installing),
	}, nil
}

// reach é até onde vai uma sandbox: o teto, a lista do blueprint e o limite dela. nil na
// lista ou no limite é não ter.
type reach struct {
	org         organization
	grants      []cp.NetworkGrant // em vigor, do blueprint e do time da sandbox
	list, limit []string
	// limitExact são os nomes do limite que quem administra liberou por inteiro.
	limitExact []string
}

// limited põe o limite da sandbox.
func (r *reach) limited(sb cp.Sandbox) { r.limit, r.limitExact = sb.NetworkLimit, sb.NetworkLimitExact }

// reachOf é o alcance de quem usa o blueprint e é do time em of; sem um deles, só o do outro.
func (s *Service) reachOf(ctx context.Context, org organization, of cp.NetworkTarget) (reach, error) {
	r, err := s.listOf(ctx, of.BlueprintID)
	if err != nil {
		return r, err
	}
	r.org = org
	r.grants, err = s.grants(ctx, of)
	return r, err
}

// sandboxReach é até onde vai a sandbox agora, com o time e o blueprint que ela tem.
func (s *Service) sandboxReach(ctx context.Context, org organization, sb cp.Sandbox) (reach, error) {
	team, err := s.teamOf(ctx, sb)
	if err != nil {
		return reach{}, err
	}
	r, err := s.reachOf(ctx, org, cp.NetworkTarget{BlueprintID: sb.Blueprint, TeamID: team})
	r.limited(sb)
	return r, err
}

// grants traz as liberações em vigor do blueprint e do time em of. Um alvo vazio não tem
// nenhuma.
func (s *Service) grants(ctx context.Context, of cp.NetworkTarget) ([]cp.NetworkGrant, error) {
	list, err := s.store.NetworkGrants(ctx, of)
	return grantsTo(s.active(list), of), err
}

// allGrants traz as liberações em vigor de todos.
func (s *Service) allGrants(ctx context.Context) ([]cp.NetworkGrant, error) {
	list, err := s.store.NetworkGrants(ctx, cp.NetworkTarget{})
	return s.active(list), err
}

func (s *Service) active(list []cp.NetworkGrant) []cp.NetworkGrant {
	now := s.now()
	return slices.DeleteFunc(list, func(g cp.NetworkGrant) bool { return !g.Active(now) })
}

// grantsTo são as do blueprint e as do time em of.
func grantsTo(list []cp.NetworkGrant, of cp.NetworkTarget) []cp.NetworkGrant {
	var out []cp.NetworkGrant
	for _, g := range list {
		if g.BlueprintID != "" && g.BlueprintID == of.BlueprintID || g.TeamID != "" && g.TeamID == of.TeamID {
			out = append(out, g)
		}
	}
	return out
}

// listOf traz só a lista do blueprint.
func (s *Service) listOf(ctx context.Context, blueprintID string) (r reach, err error) {
	list, err := s.store.NetworkList(ctx, blueprintID)
	if err == nil && list != nil {
		r.list = list.Hosts
	}
	return r, err
}

// lists traz as listas de todos os blueprints.
func (s *Service) lists(ctx context.Context) (map[string]reach, error) {
	all, err := s.store.NetworkLists(ctx)
	out := make(map[string]reach, len(all))
	for _, l := range all {
		out[l.BlueprintID] = reach{list: l.Hosts}
	}
	return out, err
}

// targetReach é até onde vai uma sandbox nova do blueprint, fora de um time, ou o que o
// time acrescenta à organização.
func (s *Service) targetReach(ctx context.Context, of cp.NetworkTarget) (reach, error) {
	org, err := s.organization(ctx)
	if err != nil {
		return reach{}, err
	}
	return s.reachOf(ctx, org, of)
}

// ceiling é o máximo da sandbox: nenhuma lista passa daqui.
func (r reach) ceiling() []string {
	return slices.Concat(r.org.hosts, hostsOf(r.grants))
}

func hostsOf(grants []cp.NetworkGrant) []string {
	var out []string
	for _, g := range grants {
		out = append(out, g.Host)
	}
	return out
}

// exact são os destinos que quem administra liberou pelo nome completo ao blueprint ou ao
// time. Só eles, e os da organização, levam à rede interna (ADR 0032): o nome que está
// apenas numa lista não conta. Com um limite, valem os que ele guarda como liberados.
func (r reach) exact() []string {
	return slices.DeleteFunc(hostsOf(r.grants), func(h string) bool {
		return strings.HasPrefix(h, ".") || r.limit != nil && !slices.Contains(r.limitExact, h)
	})
}

// named diz se quem administra liberou o destino pelo nome completo.
func (r reach) named(host string) bool {
	return slices.Contains(r.org.hosts, host) || slices.Contains(r.exact(), host)
}

// listed diz se a lista do blueprint deixa o destino passar; sem lista, deixa.
func (r reach) listed(host string) bool { return r.list == nil || cp.HostWithin(r.list, host) }

// scope é o teto dentro da lista e do limite, sem contar o que sempre entra.
func (r reach) scope() []string {
	return cp.JoinHosts(cp.NarrowHosts(cp.NarrowHosts(r.ceiling(), r.list), r.limit))
}

// narrowed diz se ela tem lista ou limite.
func (r reach) narrowed() bool { return r.list != nil || r.limit != nil }

// hosts são os destinos que valem.
func (r reach) hosts() []string {
	if !r.narrowed() {
		return cp.JoinHosts(r.ceiling(), r.org.installing)
	}
	return cp.JoinHosts(r.scope(), r.org.agents)
}

// layers explica uma recusa: a primeira camada sem o destino é a causa.
func (r reach) layers() []protocol.EgressLayer {
	out := []protocol.EgressLayer{{Cause: protocol.CauseOrganization, Allow: r.hosts()}}
	if r.narrowed() {
		out[0].Allow = cp.JoinHosts(r.ceiling())
	}
	if r.list != nil {
		out = append(out, protocol.EgressLayer{Cause: protocol.CauseBlueprint, Allow: r.list})
	}
	if r.limit != nil {
		out = append(out, protocol.EgressLayer{Cause: protocol.CauseLimit, Allow: r.limit})
	}
	return out
}

// beyond diz se r alcança algo que now não alcança. Um nome completo que now só cobre com um
// curinga conta: é ele que abre a rede interna.
func (r reach) beyond(now reach) bool {
	scope := r.scope()
	return !cp.HostsWithin(scope, cp.JoinHosts(now.scope(), r.org.agents)) ||
		slices.ContainsFunc(r.exact(), func(h string) bool { return cp.HostWithin(scope, h) && !now.named(h) })
}

// frozen é o alcance como um limite. Os nomes completos vão à parte: no meio dos destinos, não
// se distinguiriam dos que só a lista do blueprint tem.
func (r reach) frozen() cp.NetworkLimit {
	hosts := r.scope()
	return cp.NetworkLimit{Hosts: hosts, Exact: slices.DeleteFunc(r.exact(), func(h string) bool { return !cp.HostWithin(hosts, h) })}
}

// MoveLimit guarda na sandbox nova o alcance da atual, se o blueprint novo for mais longe.
// O limite que ela já tinha a acompanha. widens olha todos os times: dentro de um, dois
// blueprints podem parecer iguais só pelo que ele tem.
func (s *Service) MoveLimit(ctx context.Context, sb cp.Sandbox, to string) (limit cp.NetworkLimit, widens bool, err error) {
	org, err := s.organization(ctx)
	if err != nil {
		return limit, false, err
	}
	team, err := s.teamOf(ctx, sb)
	if err != nil {
		return limit, false, err
	}
	now, err := s.listOf(ctx, sb.Blueprint)
	if err != nil {
		return limit, false, err
	}
	next, err := s.listOf(ctx, to)
	if err != nil {
		return limit, false, err
	}
	all, err := s.allGrants(ctx)
	if err != nil {
		return limit, false, err
	}
	now.org, next.org = org, org
	now.limited(sb)
	in := func(team string) (reach, reach) {
		now.grants = grantsTo(all, cp.NetworkTarget{BlueprintID: sb.Blueprint, TeamID: team})
		next.grants = grantsTo(all, cp.NetworkTarget{BlueprintID: to, TeamID: team})
		return now, next
	}
	teams := []string{""}
	for _, g := range all {
		teams = append(teams, g.TeamID)
	}
	widens = slices.ContainsFunc(teams, func(team string) bool { now, next := in(team); return next.beyond(now) })
	if now, next := in(team); next.beyond(now) {
		return now.frozen(), true, nil
	}
	return cp.NetworkLimit{Hosts: sb.NetworkLimit, Exact: sb.NetworkLimitExact}, widens, nil
}

// CopyList é a lista do blueprint dentro do limite. O que o limite guarda de um time fica de
// fora: mais gente vê o blueprint.
func (s *Service) CopyList(ctx context.Context, blueprintID string, limit []string) ([]string, error) {
	list, err := s.store.NetworkList(ctx, blueprintID)
	if err != nil {
		return nil, err
	}
	if limit != nil {
		all, err := s.allGrants(ctx)
		if err != nil {
			return nil, err
		}
		org, err := s.organization(ctx)
		if err != nil {
			return nil, err
		}
		open := slices.Concat(org.hosts, hostsOf(grantsTo(all, cp.NetworkTarget{BlueprintID: blueprintID})))
		limit = slices.DeleteFunc(slices.Clone(limit), func(h string) bool {
			// Fora do que todos alcançam, pode ser de um time, inclusive já encerrado.
			return !overlap(h, open...) || !slices.Contains(open, h) && slices.ContainsFunc(all, func(g cp.NetworkGrant) bool { return g.TeamID != "" && g.Host == h })
		})
	}
	if list == nil {
		return limit, nil
	}
	return cp.BothLimits(list.Hosts, limit), nil
}

// TargetHosts são os destinos de uma sandbox nova do blueprint ou do time em of.
func (s *Service) TargetHosts(ctx context.Context, of cp.NetworkTarget) ([]string, error) {
	r, err := s.targetReach(ctx, of)
	return r.hosts(), err
}

// SandboxHosts são os destinos da sandbox agora.
func (s *Service) SandboxHosts(ctx context.Context, sb cp.Sandbox) ([]string, error) {
	org, err := s.organization(ctx)
	if err != nil {
		return nil, err
	}
	r, err := s.sandboxReach(ctx, org, sb)
	if err != nil {
		return nil, err
	}
	return r.hosts(), nil
}

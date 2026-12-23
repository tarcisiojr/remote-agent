package network

import (
	"context"
	"slices"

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
		hosts:      slices.Concat(on(s.installation()), on(agents.Running), allowed),
		agents:     on(agents.Running),
		installing: on(agents.Installing),
	}, nil
}

// reach é até onde vai uma sandbox: o teto, a lista do blueprint e o limite dela. nil na
// lista ou no limite é não ter.
type reach struct {
	org         organization
	list, limit []string
}

func (s *Service) reachOf(ctx context.Context, org organization, blueprintID string, limit []string) (reach, error) {
	r := reach{org: org, limit: limit}
	list, err := s.store.NetworkList(ctx, blueprintID)
	if err == nil && list != nil {
		r.list = list.Hosts
	}
	return r, err
}

// ceiling é o máximo do blueprint: nenhuma lista passa daqui.
func (r reach) ceiling() []string { return r.org.hosts }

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

// MoveLimit guarda na sandbox nova o alcance da atual, se o blueprint novo for mais longe.
// O limite que ela já tinha a acompanha.
func (s *Service) MoveLimit(ctx context.Context, sb cp.Sandbox, to string) ([]string, bool, error) {
	org, err := s.organization(ctx)
	if err != nil {
		return nil, false, err
	}
	now, err := s.reachOf(ctx, org, sb.Blueprint, sb.NetworkLimit)
	if err != nil {
		return nil, false, err
	}
	next, err := s.reachOf(ctx, org, to, nil)
	if err != nil {
		return nil, false, err
	}
	if cp.HostsWithin(next.scope(), cp.JoinHosts(now.scope(), org.agents)) {
		return sb.NetworkLimit, false, nil
	}
	return now.scope(), true, nil
}

// CopyList é a lista do blueprint dentro do limite.
func (s *Service) CopyList(ctx context.Context, blueprintID string, limit []string) ([]string, error) {
	list, err := s.store.NetworkList(ctx, blueprintID)
	if err != nil || list == nil {
		return limit, err
	}
	return cp.BothLimits(list.Hosts, limit), nil
}

// SandboxHosts são os destinos da sandbox agora.
func (s *Service) SandboxHosts(ctx context.Context, sb cp.Sandbox) ([]string, error) {
	org, err := s.organization(ctx)
	if err != nil {
		return nil, err
	}
	r, err := s.reachOf(ctx, org, sb.Blueprint, sb.NetworkLimit)
	if err != nil {
		return nil, err
	}
	return r.hosts(), nil
}

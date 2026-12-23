package network

import (
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/egress"
	"remote-agents/internal/protocol"
)

// maxSandboxBlocks limita os destinos recusados guardados por sandbox.
const maxSandboxBlocks = 50

// O que a pessoa pode fazer sobre um destino recusado à sandbox dela.
const (
	// NextRequest: pedir a quem administra.
	NextRequest = "request"
	// NextPending: já pedido, à espera.
	NextPending = "pending"
	// NextInclude: a organização libera, e a pessoa pode incluí-lo na lista do blueprint.
	NextInclude = "include"
	// NextAsk: falar com quem cuida do blueprint.
	NextAsk = "ask"
	// NextNone: nada muda esta sandbox. O limite de uma troca só some com ela, e há nomes da
	// rede interna que não se resolvem com uma liberação.
	NextNone = "none"
)

// SandboxBlock é um destino recusado à sandbox que continua fora do alcance dela.
type SandboxBlock struct {
	Host string `json:"host"`
	// Cause é organization, blueprint, limit, address ou wildcard.
	Cause string `json:"cause"`
	// Next é o que a pessoa pode fazer: request, pending, include, ask ou none.
	Next           string    `json:"next"`
	Count          int       `json:"count"`
	LastAt         time.Time `json:"lastAt"`
	AcceptsUploads bool      `json:"acceptsUploads,omitempty"`
	// Teams são os times da pessoa que alcançam o destino; a sandbox não é de nenhum deles.
	Teams []string `json:"teams,omitempty"`
}

// SandboxNetwork é o que a rede recusou a uma sandbox.
type SandboxNetwork struct {
	BlueprintID string `json:"blueprintId"`
	Blueprint   string `json:"blueprint"`
	// TeamID e Team são o time da sandbox, cujos destinos ela também alcança.
	TeamID string `json:"teamId,omitempty"`
	Team   string `json:"team,omitempty"`
	// For diz para quem a pessoa pode pedir um destino: team, blueprint ou os dois.
	For    []string       `json:"for"`
	Blocks []SandboxBlock `json:"blocks"`
}

// Para quem se pede um destino.
const (
	ForTeam      = "team"
	ForBlueprint = "blueprint"
)

// ownSandbox devolve a sandbox ao dono, que é o único que vê a rede dela.
func (s *Service) ownSandbox(ctx context.Context, user cp.User, id string) (cp.Sandbox, error) {
	sb, err := s.store.GetSandbox(ctx, id)
	if err != nil {
		return cp.Sandbox{}, err
	}
	if sb.Locked() { // como no resto da API, a de teste e a de revisor não existem para ninguém
		return cp.Sandbox{}, cp.ErrNotFound
	}
	return sb, cp.Authorize(user, cp.ViewSandboxNetwork, sb.Resource())
}

// Sandbox diz ao dono o que foi recusado à sandbox dele. Para os outros, inclusive quem
// administra, ela não existe: os destinos contam o que a pessoa fez.
func (s *Service) Sandbox(ctx context.Context, user cp.User, id string) (SandboxNetwork, error) {
	sb, err := s.ownSandbox(ctx, user, id)
	if err != nil {
		return SandboxNetwork{}, err
	}
	out := SandboxNetwork{BlueprintID: sb.Blueprint, Blueprint: sb.Blueprint, For: []string{}, Blocks: []SandboxBlock{}}
	blocks, err := s.store.SandboxBlocks(ctx, id)
	if err != nil || len(blocks) == 0 {
		return out, err
	}
	names, err := s.names(ctx)
	if err != nil {
		return SandboxNetwork{}, err
	}
	org, err := s.organization(ctx)
	if err != nil {
		return SandboxNetwork{}, err
	}
	r, err := s.sandboxReach(ctx, org, sb)
	if err != nil {
		return SandboxNetwork{}, err
	}
	all, err := s.allGrants(ctx)
	if err != nil {
		return SandboxNetwork{}, err
	}
	of := cp.NetworkTarget{BlueprintID: sb.Blueprint}
	if belongs(user, sb.TeamID) {
		of.TeamID = sb.TeamID
		out.TeamID, out.Team, out.For = sb.TeamID, names.of(cp.NetworkTarget{TeamID: sb.TeamID}).name, append(out.For, ForTeam)
	}
	waiting, err := s.waiting(ctx, of)
	if err != nil {
		return SandboxNetwork{}, err
	}
	out.Blueprint = names.blueprint(sb.Blueprint)
	// Quem perdeu o acesso ao blueprint segue com a sandbox, mas não pede por ele.
	var edits bool
	if b, err := s.blueprint(ctx, user, sb.Blueprint); err == nil {
		edits = cp.Can(user, cp.EditBlueprintNetwork, b.Resource())
		if cp.Can(user, cp.RequestNetworkHost, b.Resource()) {
			out.For = append(out.For, ForBlueprint)
		}
	}
	elsewhere := slices.DeleteFunc(all, func(g cp.NetworkGrant) bool { return g.TeamID == of.TeamID || !belongs(user, g.TeamID) })
	reached := r.hosts()
	for _, blocked := range blocks {
		item := SandboxBlock{Host: blocked.Host, Count: blocked.Count, LastAt: blocked.LastAt, AcceptsUploads: AcceptsUploads(blocked.Host)}
		asks := len(out.For) > 0
		if cp.HostWithin(reached, blocked.Host) {
			switch {
			case blocked.Cause == protocol.CauseAddress:
				item.Cause, item.Next = blocked.Cause, NextNone
			case blocked.Cause == protocol.CauseWildcard && !r.named(blocked.Host):
				item.Cause, item.Next = r.fullName(asks, slices.Contains(waiting, blocked.Host))
			default:
				continue // liberado depois da recusa
			}
		} else {
			item.Cause, item.Next = r.next(blocked.Host, edits, asks, cp.HostWithin(waiting, blocked.Host))
		}
		if item.Cause == protocol.CauseOrganization || item.Cause == protocol.CauseWildcard {
			for _, g := range elsewhere {
				name := names.of(cp.NetworkTarget{TeamID: g.TeamID}).name
				reaches := g.Host == blocked.Host || item.Cause == protocol.CauseOrganization && cp.HostWithin([]string{g.Host}, blocked.Host)
				if reaches && !slices.Contains(item.Teams, name) {
					item.Teams = append(item.Teams, name)
				}
			}
		}
		out.Blocks = append(out.Blocks, item)
	}
	return out, nil
}

// fullName diz o que fazer com um nome da rede interna que só um curinga libera. Uma
// liberação nova não passa pelo limite de uma troca de blueprint.
func (r reach) fullName(asks, waiting bool) (cause, next string) {
	switch {
	case r.limit != nil:
		return protocol.CauseLimit, NextNone
	case waiting:
		return protocol.CauseWildcard, NextPending
	case asks:
		return protocol.CauseWildcard, NextRequest
	}
	return protocol.CauseWildcard, NextNone
}

// next diz por que o destino está fora, e o que a pessoa pode fazer.
func (r reach) next(host string, edits, asks, waiting bool) (cause, next string) {
	open := cp.HostWithin(r.ceiling(), host)
	switch {
	case r.limit != nil && !cp.HostWithin(r.limit, host):
		return protocol.CauseLimit, NextNone
	case !r.listed(host) && !edits:
		return protocol.CauseBlueprint, NextAsk
	case open:
		return protocol.CauseBlueprint, NextInclude
	case waiting:
		return protocol.CauseOrganization, NextPending
	case asks:
		return protocol.CauseOrganization, NextRequest
	}
	return protocol.CauseOrganization, NextNone
}

// waiting são os destinos à espera de resposta para o blueprint e para o time em of.
func (s *Service) waiting(ctx context.Context, of cp.NetworkTarget) ([]string, error) {
	out := []string{}
	for _, filter := range []cp.NetworkRequestFilter{{BlueprintID: of.BlueprintID}, {TeamID: of.TeamID}} {
		if filter == (cp.NetworkRequestFilter{}) {
			continue
		}
		filter.Status = cp.RequestPending
		list, err := s.store.NetworkRequests(ctx, filter)
		if err != nil {
			return nil, err
		}
		for _, q := range list {
			if !slices.Contains(out, q.Host) {
				out = append(out, q.Host)
			}
		}
	}
	return out, nil
}

// BlockedHost é um domínio recusado como quem administra vê: em que blueprints, nunca de
// quem.
type BlockedHost struct {
	cp.NetworkBlock
	Blueprints []string `json:"blueprints"`
}

// Blocks devolve os domínios recusados que continuam fora da allowlist.
func (s *Service) Blocks(ctx context.Context) ([]BlockedHost, error) {
	allow, err := s.allowlist(ctx)
	if err != nil {
		return nil, err
	}
	blocks, err := s.store.ListNetworkBlocks(ctx)
	if err != nil {
		return nil, err
	}
	where, err := s.store.BlockedBlueprints(ctx)
	if err != nil {
		return nil, err
	}
	names, err := s.names(ctx)
	if err != nil {
		return nil, err
	}
	policy := egress.ParseAllowlist(strings.Join(allow, ","))
	out := []BlockedHost{}
	for _, b := range blocks {
		if policy.Allowed(b.Host) {
			continue
		}
		item := BlockedHost{NetworkBlock: b, Blueprints: []string{}}
		for _, id := range where[b.Host] {
			item.Blueprints = append(item.Blueprints, names.blueprint(id))
		}
		out = append(out, item)
	}
	return out, nil
}

// recordBlocks guarda as recusas. Só as da organização vão para a tela de quem administra:
// o que uma lista fechou foi escolha de quem cuida do blueprint. O dono da sandbox vê todas
// as dela.
func (s *Service) recordBlocks(ctx context.Context, blocked []protocol.EgressBlock) {
	byHost := map[string]cp.NetworkBlock{}
	var own []cp.SandboxBlock
	for _, b := range blocked {
		if !protocol.ValidHostname(b.Host) { // um item ruim derrubaria a gravação de todos
			continue
		}
		cause := b.Cause
		if cause == "" {
			cause = protocol.CauseOrganization
		}
		if b.Sandbox != "" {
			own = append(own, cp.SandboxBlock{SandboxID: b.Sandbox, Host: b.Host, Cause: cause, Count: b.Count, LastAt: b.LastAt})
		}
		if cause != protocol.CauseOrganization {
			continue
		}
		sum := byHost[b.Host]
		sum.Host, sum.Count = b.Host, sum.Count+b.Count
		if b.LastAt.After(sum.LastAt) {
			sum.LastAt = b.LastAt
		}
		byHost[b.Host] = sum
	}
	// Os bloqueios são só informativos: sem eles, a política segue valendo.
	since := s.now().Add(-blockRetention)
	if len(byHost) > 0 {
		if err := s.store.RecordNetworkBlocks(ctx, slices.Collect(maps.Values(byHost)), since, maxBlocks); err != nil {
			s.log.WarnContext(ctx, "falha ao guardar os bloqueios do proxy", "erro", err)
		}
	}
	if len(own) > 0 {
		// Em ordem, para duas gravações juntas não se travarem.
		slices.SortFunc(own, func(a, b cp.SandboxBlock) int {
			return strings.Compare(a.SandboxID+" "+a.Host, b.SandboxID+" "+b.Host)
		})
		if err := s.store.RecordSandboxBlocks(ctx, own, since, maxSandboxBlocks); err != nil {
			s.log.WarnContext(ctx, "falha ao guardar os bloqueios das sandboxes", "erro", err)
		}
	}
}

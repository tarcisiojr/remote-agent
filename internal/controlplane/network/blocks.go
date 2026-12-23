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
	// NextNone: nada muda esta sandbox. O limite de uma troca só some com ela, e um nome que
	// aponta para a rede interna não se resolve com uma liberação.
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
}

// SandboxNetwork é o que a rede recusou a uma sandbox.
type SandboxNetwork struct {
	BlueprintID string         `json:"blueprintId"`
	Blueprint   string         `json:"blueprint"`
	Blocks      []SandboxBlock `json:"blocks"`
}

// Sandbox diz ao dono o que foi recusado à sandbox dele. Para os outros, inclusive quem
// administra, ela não existe: os destinos contam o que a pessoa fez.
func (s *Service) Sandbox(ctx context.Context, user cp.User, id string) (SandboxNetwork, error) {
	sb, err := s.store.GetSandbox(ctx, id)
	if err != nil {
		return SandboxNetwork{}, err
	}
	if sb.Trial() { // como no resto da API, a de teste não existe para ninguém
		return SandboxNetwork{}, cp.ErrNotFound
	}
	if err := cp.Authorize(user, cp.ViewSandboxNetwork, sb.Resource()); err != nil {
		return SandboxNetwork{}, err
	}
	out := SandboxNetwork{BlueprintID: sb.Blueprint, Blueprint: sb.Blueprint, Blocks: []SandboxBlock{}}
	blocks, err := s.store.SandboxBlocks(ctx, id)
	if err != nil || len(blocks) == 0 {
		return out, err
	}
	names, err := s.blueprintNames(ctx)
	if err != nil {
		return SandboxNetwork{}, err
	}
	out.Blueprint = names.of(sb.Blueprint)
	r, err := s.blueprintReach(ctx, sb.Blueprint)
	if err != nil {
		return SandboxNetwork{}, err
	}
	r.limit = sb.NetworkLimit
	waiting, err := s.waiting(ctx, sb.Blueprint)
	if err != nil {
		return SandboxNetwork{}, err
	}
	// Quem perdeu o acesso ao blueprint segue com a sandbox, mas não pede por ele.
	var edits, asks bool
	if b, err := s.blueprint(ctx, user, sb.Blueprint); err == nil {
		edits, asks = cp.Can(user, cp.EditBlueprintNetwork, b.Resource()), cp.Can(user, cp.RequestNetworkHost, b.Resource())
	}
	reached := r.hosts()
	for _, blocked := range blocks {
		item := SandboxBlock{Host: blocked.Host, Count: blocked.Count, LastAt: blocked.LastAt, AcceptsUploads: AcceptsUploads(blocked.Host)}
		if cp.HostWithin(reached, blocked.Host) {
			switch blocked.Cause {
			case protocol.CauseAddress:
			case protocol.CauseWildcard:
				if slices.Contains(r.org.hosts, blocked.Host) || slices.Contains(r.granted(), blocked.Host) {
					continue // o nome completo foi liberado depois da recusa
				}
			default:
				continue // liberado depois da recusa
			}
			item.Cause, item.Next = blocked.Cause, NextNone
			out.Blocks = append(out.Blocks, item)
			continue
		}
		item.Cause, item.Next = r.next(blocked.Host, edits, asks, cp.HostWithin(waiting, blocked.Host))
		out.Blocks = append(out.Blocks, item)
	}
	return out, nil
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

// waiting são os destinos do blueprint à espera de resposta.
func (s *Service) waiting(ctx context.Context, blueprintID string) ([]string, error) {
	list, err := s.store.NetworkRequests(ctx, cp.NetworkRequestFilter{BlueprintID: blueprintID, Status: cp.RequestPending})
	out := make([]string, 0, len(list))
	for _, q := range list {
		out = append(out, q.Host)
	}
	return out, err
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
	names, err := s.blueprintNames(ctx)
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
			item.Blueprints = append(item.Blueprints, names.of(id))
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

package memstore

import (
	"context"
	"maps"
	"slices"
	"time"

	cp "remote-agents/internal/controlplane"
)

// networkState é o que se guarda da rede por blueprint.
type networkState struct {
	lists    map[string]cp.NetworkList // por blueprint
	revision int                       // a última dada a uma lista
	identity *cp.NetworkIdentity
	requests map[string]cp.NetworkRequest
	grants   map[grantKey]cp.NetworkGrant
	blocks   map[sandboxHost]cp.SandboxBlock
}

// putList grava a lista, com a trava de quem chama.
func (n *networkState) putList(l cp.NetworkList) cp.NetworkList {
	if n.lists == nil {
		n.lists = map[string]cp.NetworkList{}
	}
	l.Hosts = append([]string{}, l.Hosts...)
	n.revision++
	l.Revision = n.revision
	n.lists[l.BlueprintID] = l
	return l
}

func (s *Store) NetworkList(_ context.Context, blueprintID string) (*cp.NetworkList, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	l, ok := s.network.lists[blueprintID]
	if !ok {
		return nil, nil
	}
	l.Hosts = slices.Clone(l.Hosts)
	return &l, nil
}

func (s *Store) NetworkLists(context.Context) ([]cp.NetworkList, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]cp.NetworkList, 0, len(s.network.lists))
	for _, l := range s.network.lists {
		l.Hosts = slices.Clone(l.Hosts)
		out = append(out, l)
	}
	return out, nil
}

func (s *Store) PutNetworkList(_ context.Context, l cp.NetworkList) (cp.NetworkList, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.network.lists[l.BlueprintID].Revision != l.Revision {
		return cp.NetworkList{}, cp.ErrConflict
	}
	if _, ok := s.blueprints[l.BlueprintID]; l.Revision == 0 && !l.Catalog && !ok {
		return cp.NetworkList{}, cp.ErrNotFound
	}
	return s.network.putList(l), nil
}

func (s *Store) DeleteNetworkList(_ context.Context, blueprintID string, revision int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if l, ok := s.network.lists[blueprintID]; !ok || l.Revision != revision {
		return cp.ErrConflict
	}
	delete(s.network.lists, blueprintID)
	return nil
}

func (s *Store) NetworkNarrowed(_ context.Context, now time.Time) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, sb := range s.sandboxes {
		if sb.NetworkLimit != nil {
			return true, nil
		}
	}
	for _, g := range s.network.grants {
		if g.Active(now) {
			return true, nil
		}
	}
	return len(s.network.lists) > 0, nil
}

func (s *Store) NetworkIdentity(context.Context) (cp.NetworkIdentity, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.network.identity == nil {
		return cp.NetworkIdentity{State: cp.IdentityUnknown}, nil
	}
	return *s.network.identity, nil
}

func (s *Store) SetNetworkIdentity(_ context.Context, i cp.NetworkIdentity) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.network.identity = &i
	return nil
}

// DeleteBlueprint apaga também a rede dele. As sandboxes que ainda existirem ficam com a
// lista como limite.
func (s *Store) DeleteBlueprint(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.blueprints[id]
	if !ok {
		return cp.ErrNotFound
	}
	if b.TemplateVolume != "" {
		s.oldWorkspaces[b.TemplateVolume] = time.Now()
	}
	delete(s.blueprints, id)
	delete(s.upkeep, id)
	s.runs = slices.DeleteFunc(s.runs, func(r cp.BlueprintRun) bool { return r.BlueprintID == id })
	maps.DeleteFunc(s.network.requests, func(_ string, r cp.NetworkRequest) bool { return r.BlueprintID == id })
	maps.DeleteFunc(s.network.grants, func(k grantKey, _ cp.NetworkGrant) bool { return k.of.BlueprintID == id })
	l, ok := s.network.lists[id]
	if !ok {
		return nil
	}
	delete(s.network.lists, id)
	for _, sb := range s.sandboxes {
		if sb.Blueprint == id {
			limit := cp.LimitWithoutBlueprint(sb, l.Hosts, slices.Collect(maps.Values(s.network.grants)))
			sb.NetworkLimit, sb.NetworkLimitExact = limit.Hosts, limit.Exact
			s.sandboxes[sb.ID] = sb
		}
	}
	return nil
}

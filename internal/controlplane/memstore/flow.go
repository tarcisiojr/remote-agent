package memstore

import (
	"cmp"
	"context"
	"slices"
	"time"

	cp "remote-agents/internal/controlplane"
)

type cardKey struct {
	trigger string
	issue   int
}

// SetTriggerFlow troca o fluxo e, junto, os cartões que ele acompanha.
func (s *Store) SetTriggerFlow(_ context.Context, id string, f *cp.Flow, seen []cp.FlowCard) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.triggers[id]
	if !ok {
		return cp.ErrNotFound
	}
	same := t.Flow != nil && f != nil && t.Flow.BoardID == f.BoardID
	t.Flow, t.FlowError = f, ""
	s.triggers[id] = t
	for key, c := range s.flowCards {
		if key.trigger != id {
			continue
		}
		if c.Stage == "" || !same {
			delete(s.flowCards, key)
			continue
		}
		c.Tries, c.Disputes, c.NextTry = 0, 0, time.Now()
		s.flowCards[key] = c
	}
	for _, c := range seen {
		c.TriggerID = id
		if key := (cardKey{id, c.IssueIID}); s.flowCards[key].TriggerID == "" {
			s.flowCards[key] = c
		}
	}
	return nil
}

// SetFlowError guarda o que impede o fluxo de andar.
func (s *Store) SetFlowError(_ context.Context, id, text string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.triggers[id]
	if !ok {
		return cp.ErrNotFound
	}
	t.FlowError = text
	s.triggers[id] = t
	return nil
}

// FlowTriggers traz os gatilhos com fluxo.
func (s *Store) FlowTriggers(context.Context) ([]cp.Trigger, error) {
	return s.listTriggers(func(t cp.Trigger) bool { return t.Flow != nil })
}

func (s *Store) listCards(match func(cp.FlowCard) bool, order func(a, b cp.FlowCard) int) []cp.FlowCard {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []cp.FlowCard{}
	for _, c := range s.flowCards {
		if match(c) {
			out = append(out, c)
		}
	}
	slices.SortFunc(out, order)
	return out
}

func byIssue(a, b cp.FlowCard) int { return cmp.Compare(a.IssueIID, b.IssueIID) }

// FlowCards traz os cartões do gatilho; com issues, só os delas.
func (s *Store) FlowCards(_ context.Context, triggerID string, issues ...int) ([]cp.FlowCard, error) {
	return s.listCards(func(c cp.FlowCard) bool {
		return c.TriggerID == triggerID && (len(issues) == 0 || slices.Contains(issues, c.IssueIID))
	}, byIssue), nil
}

// FlowCard devolve um cartão.
func (s *Store) FlowCard(_ context.Context, triggerID string, iid int) (cp.FlowCard, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.flowCards[cardKey{triggerID, iid}]
	if !ok {
		return cp.FlowCard{}, cp.ErrNotFound
	}
	return c, nil
}

// PutFlowCard grava o cartão.
func (s *Store) PutFlowCard(_ context.Context, c cp.FlowCard) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.triggers[c.TriggerID]; !ok {
		return cp.ErrNotFound
	}
	s.flowCards[cardKey{c.TriggerID, c.IssueIID}] = c
	return nil
}

// DeleteFlowCard esquece o cartão.
func (s *Store) DeleteFlowCard(_ context.Context, triggerID string, iid int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.flowCards, cardKey{triggerID, iid})
	return nil
}

// DueFlowCards traz os cartões que falta mover.
func (s *Store) DueFlowCards(_ context.Context, now time.Time) ([]cp.FlowCard, error) {
	return s.listCards(func(c cp.FlowCard) bool { return c.Want != "" && !c.NextTry.After(now) }, func(a, b cp.FlowCard) int {
		return cmp.Or(a.NextTry.Compare(b.NextTry), byIssue(a, b))
	}), nil
}

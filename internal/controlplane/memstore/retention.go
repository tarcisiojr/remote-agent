package memstore

import (
	"context"
	"maps"
	"slices"
	"time"

	cp "remote-agents/internal/controlplane"
)

// DataRetention devolve nil quando ninguém mudou os prazos.
func (s *Store) DataRetention(context.Context) (*cp.DataRetention, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.retention == nil {
		return nil, nil
	}
	r := *s.retention
	return &r, nil
}

func (s *Store) retentionRevision() int64 {
	if s.retention == nil {
		return 0
	}
	return s.retention.Revision
}

// SetDataRetention grava os prazos e o registro da mudança.
func (s *Store) SetDataRetention(_ context.Context, r cp.DataRetention, change cp.AuditEntry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.Revision != s.retentionRevision() {
		return cp.ErrConflict
	}
	r.Revision++
	s.retention = &r
	s.appendAudit(change)
	return nil
}

// followed diz se o CI de um MR da tarefa ainda é acompanhado.
func (s *Store) followed(taskID string) bool {
	for _, f := range s.fixes {
		if f.TaskID == taskID && f.CheckAt != nil {
			return true
		}
	}
	return false
}

// sweep passa por todos os registros de um tipo e tira os que drop escolhe.
func (s *Store) sweep(kind cp.ExpiredKind, before time.Time, drop func(part int) bool) {
	old := func(part int, at time.Time) bool { return at.Before(before) && drop(part) }
	switch kind {
	case cp.ExpiredAudit:
		s.audit = slices.DeleteFunc(s.audit, func(e cp.AuditEntry) bool { return old(0, e.At) })
		for id, r := range s.network.requests {
			if r.Status != cp.RequestPending && old(1, r.DecidedAt) {
				delete(s.network.requests, id)
			}
		}
	case cp.ExpiredTasks:
		for id, t := range s.tasks {
			if _, alive := s.sandboxes[t.SandboxID]; !alive && t.State != cp.TaskStarting && t.State != cp.TaskWaiting && !s.flowCards[cardKey{t.TriggerID, t.IssueIID}].Change && !s.followed(id) && old(0, t.UpdatedAt) {
				delete(s.tasks, id)
				delete(s.notes, id)
				maps.DeleteFunc(s.fixes, func(_ string, f cp.ChangeFix) bool { return f.TaskID == id })
			}
		}
		for id, r := range s.reviews {
			if _, alive := s.sandboxes[r.SandboxID]; !alive && !r.Open() && old(1, r.UpdatedAt) {
				delete(s.reviews, id)
			}
		}
	case cp.ExpiredUsage:
		s.usage.runs = slices.DeleteFunc(s.usage.runs, func(r cp.UsageRun) bool { return r.EndedAt != nil && old(0, *r.EndedAt) })
		s.usage.sessions = slices.DeleteFunc(s.usage.sessions, func(o usageSession) bool { return old(1, o.at) })
		for id, t := range s.usage.tasks {
			if old(2, t.createdAt) {
				delete(s.usage.tasks, id)
			}
		}
	}
}

// CountExpired conta o que é de antes de cada data.
func (s *Store) CountExpired(_ context.Context, before map[cp.ExpiredKind]time.Time) (map[cp.ExpiredKind]int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[cp.ExpiredKind]int{}
	for kind, at := range before {
		s.sweep(kind, at, func(int) bool { out[kind]++; return false })
	}
	return out, nil
}

// PurgeExpired apaga um lote.
func (s *Store) PurgeExpired(_ context.Context, kind cp.ExpiredKind, before time.Time, limit int, revision int64, note func(n int) cp.AuditEntry) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if revision != s.retentionRevision() {
		return 0, cp.ErrConflict
	}
	total, parts := 0, [3]int{}
	s.sweep(kind, before, func(part int) bool {
		if parts[part] == limit {
			return false
		}
		parts[part]++
		total++
		return true
	})
	if total > 0 {
		s.appendAudit(note(total))
	}
	return total, nil
}

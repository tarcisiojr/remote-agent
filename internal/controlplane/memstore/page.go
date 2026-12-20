package memstore

import (
	"context"
	"slices"
	"strconv"
	"strings"

	cp "remote-agents/internal/controlplane"
)

// page aplica filtros, ordem, posição e limite, como o banco faria.
func page[T any](
	items []T, q cp.PageQuery, field func(T, string) any, position func(T) cp.Position, compareID func(a, b string) int,
) []T {
	out := []T{}
	for _, item := range items {
		skip := slices.ContainsFunc(q.Filters, func(f cp.Filter) bool { return !f.Match(field(item, f.Field)) })
		if !skip && q.Follows(position(item), compareID) {
			out = append(out, item)
		}
	}
	slices.SortFunc(out, func(a, b T) int {
		pa, pb := position(a), position(b)
		order := pa.At.Compare(pb.At)
		if order == 0 {
			order = compareID(pa.ID, pb.ID)
		}
		if !q.Asc {
			order = -order
		}
		return order
	})
	return out[:min(q.Limit, len(out))]
}

func compareNumbers(a, b string) int {
	x, _ := strconv.ParseInt(a, 10, 64)
	y, _ := strconv.ParseInt(b, 10, 64)
	return int(x - y)
}

// PageAudit traz um trecho da auditoria.
func (s *Store) PageAudit(_ context.Context, q cp.PageQuery) ([]cp.AuditEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return page(s.audit, q, func(e cp.AuditEntry, name string) any {
		return map[string]any{"actorId": e.ActorID, "actor": e.Actor, "action": e.Action, "target": e.Target, "at": e.At}[name]
	}, func(e cp.AuditEntry) cp.Position { return cp.Position{At: e.At, ID: strconv.FormatInt(e.ID, 10)} }, compareNumbers), nil
}

// PageTasks traz um trecho das tarefas.
func (s *Store) PageTasks(_ context.Context, ownerID string, q cp.PageQuery) ([]cp.Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	mine := []cp.Task{}
	for _, t := range s.tasks {
		if ownerID != "" && t.OwnerID != ownerID {
			continue
		}
		if _, alive := s.sandboxes[t.SandboxID]; t.State == cp.TaskRunning && !alive {
			t.State = cp.TaskStopped
		}
		mine = append(mine, t)
	}
	return page(mine, q, func(t cp.Task, name string) any {
		return map[string]any{
			"state": t.State, "sandboxId": t.SandboxID, "triggerId": t.TriggerID, "project": t.Project, "title": t.Title, "createdAt": t.CreatedAt,
		}[name]
	}, func(t cp.Task) cp.Position { return cp.Position{At: t.CreatedAt, ID: t.ID} }, strings.Compare), nil
}

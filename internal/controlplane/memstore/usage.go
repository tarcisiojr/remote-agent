package memstore

import (
	"context"
	"slices"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/authorship"
)

// usageData é o uso, como nas tabelas usage_* do banco.
type usageData struct {
	since, beat time.Time
	runs        []cp.UsageRun
	sessions    []usageSession
	tasks       map[string]usageTask
}

type usageSession struct {
	ownerID, teamID string
	cp.SessionGroup
	at time.Time
}

type usageTask struct {
	ownerID, teamID, state string
	createdAt              time.Time
}

func newUsageData() usageData {
	now := time.Now().UTC()
	return usageData{since: now, beat: now, tasks: map[string]usageTask{}}
}

func (s *Store) openRun(sandboxID string) *cp.UsageRun {
	i := slices.IndexFunc(s.usage.runs, func(r cp.UsageRun) bool { return r.SandboxID == sandboxID && r.EndedAt == nil })
	if i < 0 {
		return nil
	}
	return &s.usage.runs[i]
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

// setSandbox grava a sandbox e deixa o trecho aberto como ela está agora.
func (s *Store) setSandbox(sb cp.Sandbox) {
	s.sandboxes[sb.ID] = sb
	s.syncRun(sb)
}

// syncRun é a do pgstore.
func (s *Store) syncRun(sb cp.Sandbox) {
	want, on := cp.RunOf(sb)
	want.StartedAt = time.Now().UTC()
	open := s.openRun(sb.ID)
	if open != nil {
		if on {
			*open = open.Amend(want)
			if open.Same(want) {
				return
			}
		}
		want.StartedAt = later(open.StartedAt, want.StartedAt)
		open.EndedAt = &want.StartedAt
	}
	if on {
		s.usage.runs = append(s.usage.runs, want)
	}
}

// dropUsage termina o que ainda contava da sandbox apagada.
func (s *Store) dropUsage(sandboxID string) {
	s.syncRun(cp.Sandbox{ID: sandboxID})
	for _, t := range s.tasks {
		if t.SandboxID == sandboxID && s.usage.tasks[t.ID].state == cp.TaskRunning {
			s.setTaskUsage(t.ID, cp.TaskStopped)
		}
	}
}

func (s *Store) countSession(sb cp.Sandbox, m authorship.Mark) {
	s.usage.sessions = append(s.usage.sessions, usageSession{sb.OwnerID, sb.TeamID, cp.SessionGroup{Agent: m.Agent, Mode: string(m.Mode)}, time.Now().UTC()})
}

func (s *Store) countTask(t cp.Task) {
	s.usage.tasks[t.ID] = usageTask{t.OwnerID, s.triggers[t.TriggerID].TeamID, t.State, t.CreatedAt}
}

func (s *Store) setTaskUsage(id, state string) {
	if t, ok := s.usage.tasks[id]; ok {
		t.state = state
		s.usage.tasks[id] = t
	}
}

// SetSandboxResources guarda o que a sandbox reserva.
func (s *Store) SetSandboxResources(_ context.Context, id string, cpus, memoryMB int) error {
	return s.editSandbox(id, func(sb *cp.Sandbox) error { sb.CPUs, sb.MemoryMB = cpus, memoryMB; return nil })
}

// StartUsage repara o uso quando a plataforma sobe.
func (s *Store) StartUsage(context.Context) (time.Time, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	last := s.usage.beat
	for i, r := range s.usage.runs {
		if r.EndedAt == nil && s.sandboxes[r.SandboxID].State != cp.StateRunning {
			end := later(r.StartedAt, last)
			s.usage.runs[i].EndedAt = &end
		}
	}
	for _, sb := range s.sandboxes {
		s.syncRun(sb)
	}
	for id, u := range s.usage.tasks {
		t, ok := s.tasks[id]
		_, alive := s.sandboxes[t.SandboxID]
		switch {
		case !ok && cp.TaskEnded(u.state):
		case !ok || t.State == cp.TaskRunning && !alive:
			s.setTaskUsage(id, cp.TaskStopped)
		default:
			s.setTaskUsage(id, t.State)
		}
	}
	s.usage.beat = time.Now().UTC()
	return last, nil
}

// EndRun termina em at o trecho aberto da sandbox.
func (s *Store) EndRun(_ context.Context, sandboxID string, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if open := s.openRun(sandboxID); open != nil {
		end := later(open.StartedAt, at)
		open.EndedAt = &end
	}
	return nil
}

// BeatUsage registra que a plataforma está no ar.
func (s *Store) BeatUsage(context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.usage.beat = time.Now().UTC()
	return nil
}

// PurgeUsage apaga o uso antigo.
func (s *Store) PurgeUsage(_ context.Context, before time.Time, limit int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	runs, sessions, tasks := limit, limit, limit
	old := func(at time.Time, left *int) bool {
		if *left == 0 || !at.Before(before) {
			return false
		}
		*left--
		return true
	}
	s.usage.runs = slices.DeleteFunc(s.usage.runs, func(r cp.UsageRun) bool { return r.EndedAt != nil && old(*r.EndedAt, &runs) })
	s.usage.sessions = slices.DeleteFunc(s.usage.sessions, func(o usageSession) bool { return old(o.at, &sessions) })
	for id, t := range s.usage.tasks {
		if old(t.createdAt, &tasks) {
			delete(s.usage.tasks, id)
		}
	}
	return nil
}

// Usage soma o uso do período.
func (s *Store) Usage(_ context.Context, q cp.UsageQuery) (cp.UsageReport, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := cp.NewUsageReport(len(q.Edges) - 1)
	out.Since = s.usage.since
	for id, t := range s.teams {
		out.Names[id] = t.Name
	}
	from, to, now := q.Edges[0], q.Edges[len(q.Edges)-1], time.Now().UTC()
	mine := func(owner, team string) bool {
		return (q.OwnerID == "" || owner == q.OwnerID) && (q.TeamID == "" || team == q.TeamID)
	}
	group := func(team string) string {
		if _, ok := s.teams[team]; team != "" && !ok {
			return cp.UsageDeletedTeams
		}
		return team
	}
	within := func(at time.Time) bool { return !at.Before(from) && at.Before(to) }
	people := map[string]map[string]bool{}
	everyone := map[string]bool{}
	active := func(owner, team string) {
		if people[team] == nil {
			people[team] = map[string]bool{}
		}
		people[team][owner], everyone[owner] = true, true
	}
	for _, r := range s.usage.runs {
		end := now
		if r.EndedAt != nil {
			end = *r.EndedAt
		}
		if !mine(r.OwnerID, r.TeamID) || !r.StartedAt.Before(to) || !end.After(from) {
			continue
		}
		team := group(r.TeamID)
		out.UnknownResources = out.UnknownResources || r.CPUs == 0 && r.MemoryMB == 0
		if r.Kind == cp.UsageByPerson {
			active(r.OwnerID, team)
		}
		for day := range out.Days {
			lo, hi := later(r.StartedAt, q.Edges[day]), q.Edges[day+1]
			if end.Before(hi) {
				hi = end
			}
			if secs := hi.Sub(lo).Seconds(); secs > 0 {
				out.AddTime(team, r.Kind, day, cp.UsageTime{Seconds: secs, CPUSeconds: secs * float64(r.CPUs), MemoryMBSeconds: secs * float64(r.MemoryMB)})
			}
		}
	}
	for _, o := range s.usage.sessions {
		if mine(o.ownerID, o.teamID) && within(o.at) {
			out.AddSessions(group(o.teamID), o.SessionGroup, 1)
			if o.Mode == string(authorship.Assisted) {
				active(o.ownerID, group(o.teamID))
			}
		}
	}
	for _, t := range s.usage.tasks {
		if mine(t.ownerID, t.teamID) && within(t.createdAt) {
			out.AddTasks(group(t.teamID), t.state, 1)
		}
	}
	out.Total.ActivePeople = len(everyone)
	for team, list := range people {
		out.Team(team).ActivePeople = len(list)
	}
	return out, nil
}

// between é o tempo do trecho entre from e to; o aberto vai até agora.
func between(r cp.UsageRun, from, to time.Time) cp.UsageTime {
	end := time.Now().UTC()
	if r.EndedAt != nil {
		end = *r.EndedAt
	}
	if to.Before(end) {
		end = to
	}
	secs := max(0, end.Sub(later(r.StartedAt, from)).Seconds())
	return cp.UsageTime{Seconds: secs, CPUSeconds: secs * float64(r.CPUs), MemoryMBSeconds: secs * float64(r.MemoryMB), Unknown: secs > 0 && r.CPUs == 0 && r.MemoryMB == 0}
}

// TeamsTime soma o tempo de cada time entre from e to.
func (s *Store) TeamsTime(_ context.Context, from, to time.Time) (map[string]cp.UsageTime, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]cp.UsageTime{}
	for _, r := range s.usage.runs {
		if t := between(r, from, to); t.Seconds > 0 {
			sum := out[r.TeamID]
			sum.Add(t)
			out[r.TeamID] = sum
		}
	}
	return out, nil
}

// SandboxTime soma todo o tempo guardado da sandbox.
func (s *Store) SandboxTime(_ context.Context, sandboxID string) (sum cp.UsageTime, _ error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.usage.runs {
		if r.SandboxID == sandboxID {
			sum.Add(between(r, r.StartedAt, time.Now().UTC()))
		}
	}
	return sum, nil
}

// RestoreSandbox deixa a sandbox como scripts/backup/ajustes.py deixa a de um
// backup, direto no banco: em suspending, com o trecho ainda aberto. É dos testes.
func (s *Store) RestoreSandbox(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sb := s.sandboxes[id]
	sb.State = cp.StateSuspending
	s.sandboxes[id] = sb
}

// ElapseUsage leva d para trás tudo o que o uso já registrou, como se d tivesse
// passado. É dos testes, que não esperam o relógio.
func (s *Store) ElapseUsage(d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.usage.since, s.usage.beat = s.usage.since.Add(-d), s.usage.beat.Add(-d)
	for i := range s.usage.runs {
		r := &s.usage.runs[i]
		r.StartedAt = r.StartedAt.Add(-d)
		if r.EndedAt != nil {
			end := r.EndedAt.Add(-d)
			r.EndedAt = &end
		}
	}
	for i := range s.usage.sessions {
		s.usage.sessions[i].at = s.usage.sessions[i].at.Add(-d)
	}
	for id, t := range s.usage.tasks {
		t.createdAt = t.createdAt.Add(-d)
		s.usage.tasks[id] = t
	}
}

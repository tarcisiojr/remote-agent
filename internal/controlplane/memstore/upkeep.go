package memstore

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"time"

	cp "remote-agents/internal/controlplane"
)

func (s *Store) Upkeep(_ context.Context, blueprintID string) (cp.Upkeep, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u := s.upkeep[blueprintID]
	u.BlueprintID = blueprintID
	return u, nil
}

func (s *Store) ListUpkeep(context.Context) ([]cp.Upkeep, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.SortedFunc(maps.Values(s.upkeep), func(a, b cp.Upkeep) int {
		if a.NextRunAt == nil || b.NextRunAt == nil {
			if (a.NextRunAt == nil) != (b.NextRunAt == nil) {
				return cmp.Compare(btoi(a.NextRunAt == nil), btoi(b.NextRunAt == nil))
			}
			return cmp.Compare(a.BlueprintID, b.BlueprintID)
		}
		return cmp.Or(a.NextRunAt.Compare(*b.NextRunAt), cmp.Compare(a.BlueprintID, b.BlueprintID))
	}), nil
}

func btoi(v bool) int {
	if v {
		return 1
	}
	return 0
}

func (s *Store) SaveUpkeep(_ context.Context, u cp.Upkeep) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.upkeep[u.BlueprintID] = u
	return nil
}

func (s *Store) AdvanceUpkeep(_ context.Context, blueprintID string, from *time.Time, next time.Time) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u := s.upkeep[blueprintID]
	if !u.Refresh || u.PausedReason != "" || (u.NextRunAt == nil) != (from == nil) || from != nil && !u.NextRunAt.Equal(*from) {
		return false, nil
	}
	u.NextRunAt = &next
	s.upkeep[blueprintID] = u
	return true, nil
}

func (s *Store) PauseUpkeep(_ context.Context, blueprintID, reason string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u := s.upkeep[blueprintID]
	if !u.Refresh || u.PausedReason != "" {
		return false, nil
	}
	u.PausedReason = reason
	s.upkeep[blueprintID] = u
	return true, nil
}

func (s *Store) StartRun(_ context.Context, r cp.BlueprintRun, v *cp.BlueprintVersion) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.hasRun(r.BlueprintID) || v != nil && s.version(v.BlueprintID, v.Version) != nil {
		return cp.ErrConflict
	}
	if v != nil {
		s.addVersion(*v)
	}
	r.StateAt = r.CreatedAt
	s.runs = append(s.runs, r)
	return nil
}

func (s *Store) hasRun(blueprintID string) bool {
	return slices.ContainsFunc(s.runs, func(r cp.BlueprintRun) bool { return r.BlueprintID == blueprintID && r.FinishedAt == nil })
}

// activeRun acha a rodada, se ela ainda não terminou.
func (s *Store) activeRun(id string) *cp.BlueprintRun {
	i := slices.IndexFunc(s.runs, func(r cp.BlueprintRun) bool { return r.ID == id && r.FinishedAt == nil })
	if i < 0 {
		return nil
	}
	return &s.runs[i]
}

func (s *Store) MoveRun(_ context.Context, r cp.BlueprintRun, from string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	run := s.activeRun(r.ID)
	if run == nil || run.State != from {
		return false, nil
	}
	run.State, run.StateAt, run.SandboxID, run.Attempts, run.StartedAt, run.Error = r.State, r.StateAt, r.SandboxID, r.Attempts, r.StartedAt, r.Error
	run.Commit, run.Log = cmp.Or(r.Commit, run.Commit), cmp.Or(r.Log, run.Log)
	return true, nil
}

func (s *Store) FinishRun(_ context.Context, r cp.BlueprintRun, end cp.RunEnd) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	run := s.activeRun(r.ID)
	if run == nil {
		return false, nil
	}
	if end.Workspace != "" {
		b, ok := s.blueprints[r.BlueprintID]
		v := s.version(r.BlueprintID, r.Version)
		if !ok || v == nil || v.Status != cp.VersionTesting || run.State != cp.RunSaving {
			return false, nil
		}
		s.oldWorkspaces[b.TemplateVolume] = *r.FinishedAt
		delete(s.oldWorkspaces, end.Workspace)
		b.TemplateVolume, v.Workspace = end.Workspace, end.Workspace
		s.blueprints[b.ID] = b
	}
	run.State, run.StateAt, run.FinishedAt, run.Commit, run.Error, run.Log = r.State, *r.FinishedAt, r.FinishedAt, r.Commit, r.Error, r.Log
	if v := s.version(r.BlueprintID, r.Version); v != nil && end.Version != "" &&
		(v.Status == cp.VersionBuilding || v.Status == cp.VersionScanning || v.Status == cp.VersionTesting) {
		v.Status, v.Log = end.Version, v.Log+end.Note
	}
	if u, ok := s.upkeep[r.BlueprintID]; ok && end.Approved != "" && u.ResponsibleID == r.ResponsibleID {
		u.Approved = end.Approved
		s.upkeep[r.BlueprintID] = u
	}
	kept := 0
	for i := len(s.runs) - 1; i >= 0; i-- { // na ordem de criação
		if s.runs[i].BlueprintID != r.BlueprintID || s.runs[i].FinishedAt == nil {
			continue
		}
		if kept++; kept > cp.RunsKept {
			s.runs = slices.Delete(s.runs, i, i+1)
		}
	}
	s.emit(end.Facts)
	return true, nil
}

func (s *Store) ActiveRuns(context.Context) ([]cp.BlueprintRun, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(s.runs), func(r cp.BlueprintRun) bool { return r.FinishedAt != nil }), nil
}

func (s *Store) ListRuns(_ context.Context, blueprintID string) ([]cp.BlueprintRun, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []cp.BlueprintRun{}
	for _, r := range slices.Backward(s.runs) {
		if r.BlueprintID == blueprintID {
			r.Log = ""
			out = append(out, r)
		}
	}
	return out, nil
}

func (s *Store) GetRun(_ context.Context, blueprintID, id string) (cp.BlueprintRun, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.runs {
		if r.ID == id && r.BlueprintID == blueprintID {
			return r, nil
		}
	}
	return cp.BlueprintRun{}, cp.ErrNotFound
}

func (s *Store) UntestedVersions(context.Context) ([]cp.BlueprintVersion, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(s.versions), func(v cp.BlueprintVersion) bool {
		return v.Status != cp.VersionTesting || s.hasRun(v.BlueprintID)
	}), nil
}

func (s *Store) RejectedBlueprints(context.Context) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	newest := map[string]cp.BlueprintVersion{}
	for _, v := range s.versions {
		if v.Version >= newest[v.BlueprintID].Version {
			newest[v.BlueprintID] = v
		}
	}
	maps.DeleteFunc(newest, func(_ string, v cp.BlueprintVersion) bool { return v.Status != cp.VersionRejected })
	return slices.Sorted(maps.Keys(newest)), nil
}

func (s *Store) AddOldWorkspace(_ context.Context, volume string, since time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.oldWorkspaces[volume] = since
	return nil
}

func (s *Store) OldWorkspaces(_ context.Context, before time.Time) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []string{}
	for volume, since := range s.oldWorkspaces {
		used := false
		for _, b := range s.blueprints {
			used = used || b.TemplateVolume == volume
		}
		if since.Before(before) && !used {
			out = append(out, volume)
		}
	}
	slices.SortFunc(out, func(a, b string) int {
		return cmp.Or(s.oldWorkspaces[a].Compare(s.oldWorkspaces[b]), cmp.Compare(a, b))
	})
	return out, nil
}

func (s *Store) DropOldWorkspace(_ context.Context, volume string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.oldWorkspaces, volume)
	return nil
}

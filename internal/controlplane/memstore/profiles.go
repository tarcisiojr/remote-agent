package memstore

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"time"

	cp "remote-agents/internal/controlplane"
)

// profileData são os perfis: as versões de cada item, em ordem.
type profileData struct {
	policy     *cp.ProfilePolicy
	teamPolicy map[string]cp.TeamProfilePolicy
	items      map[string][]cp.ProfileItem
	dismissed  map[string]map[string]bool // pessoa → item
	sandboxes  map[string]cp.SandboxProfile
}

func newProfileData() profileData {
	return profileData{
		teamPolicy: map[string]cp.TeamProfilePolicy{}, items: map[string][]cp.ProfileItem{},
		dismissed: map[string]map[string]bool{}, sandboxes: map[string]cp.SandboxProfile{},
	}
}

// dropTeam apaga o perfil de um time apagado.
func (d *profileData) dropTeam(id string) {
	delete(d.teamPolicy, id)
	maps.DeleteFunc(d.items, func(_ string, versions []cp.ProfileItem) bool { return versions[0].TeamID == id })
}

func (s *Store) ProfilePolicy(context.Context) (cp.ProfilePolicy, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.profiles.policy == nil {
		return cp.DefaultProfilePolicy, nil
	}
	return *s.profiles.policy, nil
}

func (s *Store) SetProfilePolicy(_ context.Context, p cp.ProfilePolicy) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.profiles.policy = &p
	return nil
}

func (s *Store) TeamProfilePolicy(_ context.Context, teamID string) (cp.TeamProfilePolicy, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.teams[teamID]; !ok {
		return cp.DefaultTeamProfilePolicy, cp.ErrNotFound
	}
	if p, ok := s.profiles.teamPolicy[teamID]; ok {
		return p, nil
	}
	return cp.DefaultTeamProfilePolicy, nil
}

func (s *Store) SetTeamProfilePolicy(_ context.Context, teamID string, p cp.TeamProfilePolicy) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.teams[teamID]; !ok {
		return cp.ErrNotFound
	}
	s.profiles.teamPolicy[teamID] = p
	return nil
}

// current devolve os itens em vigor do perfil, com o conteúdo.
func (d *profileData) current(ref cp.ProfileRef) []cp.ProfileItem {
	out := []cp.ProfileItem{}
	for _, versions := range d.items {
		if last := versions[len(versions)-1]; last.ProfileRef == ref {
			out = append(out, last)
		}
	}
	slices.SortFunc(out, func(a, b cp.ProfileItem) int { return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Name, b.Name)) })
	return out
}

func (s *Store) ListProfileItems(_ context.Context, refs []cp.ProfileRef, files bool) ([]cp.ProfileItem, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []cp.ProfileItem{}
	for _, ref := range refs {
		for _, i := range s.profiles.current(ref) {
			if !files {
				i.Files = nil
			}
			out = append(out, i)
		}
	}
	return out, nil
}

func (s *Store) GetProfileItem(_ context.Context, id string, version int) (cp.ProfileItem, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	versions := s.profiles.items[id]
	for _, v := range versions {
		if last := versions[len(versions)-1]; v.Version == version || version == 0 && v.Version == last.Version {
			v.Enabled, v.Required, v.Uses = last.Enabled, last.Required, last.Uses
			return v, nil
		}
	}
	return cp.ProfileItem{}, cp.ErrNotFound
}

func (s *Store) ProfileVersions(_ context.Context, id string) ([]cp.ProfileVersion, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []cp.ProfileVersion{}
	for _, v := range slices.Backward(s.profiles.items[id]) {
		out = append(out, cp.ProfileVersion{
			Version: v.Version, Name: v.Name, Hash: v.Hash, Size: v.Size, Commands: v.Commands, AuthorID: v.AuthorID, SavedAt: v.SavedAt,
		})
	}
	return out, nil
}

func (s *Store) SaveProfileItem(_ context.Context, item cp.ProfileItem, limits cp.ProfilePolicy) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	skills, playbooks, size := 0, 0, item.Size
	for _, o := range s.profiles.current(item.ProfileRef) {
		if o.ID == item.ID {
			continue
		}
		switch o.Kind {
		case cp.ProfilePlaybook:
			playbooks++
		case cp.ProfileSkill:
			skills++
			size += o.Size
		default:
			size += o.Size
		}
		if o.Kind == item.Kind && o.Name == item.Name {
			return cp.ErrConflict
		}
	}
	if item.Kind == cp.ProfilePlaybook {
		if item.Version == 1 && playbooks >= limits.MaxPlaybooks {
			return cp.ErrProfileFull
		}
	} else if item.Kind == cp.ProfileSkill && item.Version == 1 && skills >= limits.MaxSkills || size > limits.MaxLevelKB<<10 {
		return cp.ErrProfileFull
	}
	versions := s.profiles.items[item.ID]
	if item.Version > 1 {
		if len(versions) == 0 || versions[len(versions)-1].Version != item.Version-1 {
			return cp.ErrProfileStale
		}
		last := versions[len(versions)-1]
		item.Enabled, item.Required, item.Uses = last.Enabled, last.Required, last.Uses
	}
	item.Files, item.SavedAt = maps.Clone(item.Files), time.Now().UTC()
	versions = append(slices.Clone(versions), item)
	s.profiles.items[item.ID] = versions[max(0, len(versions)-cp.KeptProfileVersions):]
	return nil
}

func (s *Store) SetProfileItemState(_ context.Context, id string, enabled, required bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	versions := s.profiles.items[id]
	if len(versions) == 0 {
		return cp.ErrNotFound
	}
	last := &versions[len(versions)-1]
	last.Enabled, last.Required = enabled, required
	return nil
}

func (s *Store) DeleteProfileItem(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.profiles.items[id]; !ok {
		return cp.ErrNotFound
	}
	delete(s.profiles.items, id)
	for _, items := range s.profiles.dismissed {
		delete(items, id)
	}
	return nil
}

func (s *Store) DismissedProfileItems(_ context.Context, userID string) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.AppendSeq([]string{}, slices.Values(slices.Sorted(maps.Keys(s.profiles.dismissed[userID])))), nil
}

func (s *Store) DismissProfileItem(_ context.Context, userID, id string, dismissed bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !dismissed {
		delete(s.profiles.dismissed[userID], id)
		return nil
	}
	if s.profiles.items[id] == nil {
		return nil
	}
	if s.profiles.dismissed[userID] == nil {
		s.profiles.dismissed[userID] = map[string]bool{}
	}
	s.profiles.dismissed[userID][id] = true
	return nil
}

func (s *Store) SandboxProfile(_ context.Context, sandboxID string) (cp.SandboxProfile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.profiles.sandboxes[sandboxID]
	if !ok {
		return cp.SandboxProfile{}, cp.ErrNotFound
	}
	return p, nil
}

func (s *Store) SetSandboxProfile(_ context.Context, p cp.SandboxProfile) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.sandboxes[p.SandboxID]; !ok {
		return cp.ErrNotFound
	}
	s.profiles.sandboxes[p.SandboxID] = p
	return nil
}

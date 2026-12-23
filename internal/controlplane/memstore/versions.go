package memstore

import (
	"cmp"
	"context"
	"slices"
	"time"

	cp "remote-agents/internal/controlplane"
)

func (s *Store) CreateBlueprintVersion(_ context.Context, v cp.BlueprintVersion) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.version(v.BlueprintID, v.Version) != nil {
		return cp.ErrConflict
	}
	s.addVersion(v)
	return nil
}

func (s *Store) addVersion(v cp.BlueprintVersion) {
	v.CreatedAt = time.Now().UTC()
	s.versions = append(s.versions, v)
}

func (s *Store) version(blueprintID string, n int) *cp.BlueprintVersion {
	for i := range s.versions {
		if s.versions[i].BlueprintID == blueprintID && s.versions[i].Version == n {
			return &s.versions[i]
		}
	}
	return nil
}

func (s *Store) ListBlueprintVersions(_ context.Context, blueprintID string) ([]cp.BlueprintVersion, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []cp.BlueprintVersion{}
	for _, v := range slices.Backward(s.versions) {
		if v.BlueprintID == blueprintID {
			v.Log = ""
			out = append(out, v)
		}
	}
	return out, nil
}

func (s *Store) BlueprintVersionLog(_ context.Context, blueprintID string, version int) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, v := range s.versions {
		if v.BlueprintID == blueprintID && v.Version == version {
			return v.Log, nil
		}
	}
	return "", nil
}

func (s *Store) ReadyBlueprintVersions(_ context.Context) ([]cp.BlueprintVersion, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out, seen := []cp.BlueprintVersion{}, map[string]bool{}
	for _, v := range slices.Backward(s.versions) {
		if v.Status == cp.VersionReady && !seen[v.BlueprintID] {
			seen[v.BlueprintID] = true
			v.Log = ""
			out = append(out, v)
		}
	}
	return out, nil
}

func (s *Store) SaveBuild(_ context.Context, done cp.BlueprintVersion) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.version(done.BlueprintID, done.Version)
	if v == nil || v.Status != cp.VersionBuilding || v.Image != done.Image {
		return false, nil
	}
	v.Status, v.Log, v.Proof = done.Status, done.Log, done.Proof
	return true, nil
}

func (s *Store) ImageVersions(context.Context) ([]cp.BlueprintVersion, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []cp.BlueprintVersion{}
	for _, v := range s.versions {
		if v.Image != "" {
			v.Log = ""
			out = append(out, v)
		}
	}
	slices.SortStableFunc(out, func(a, b cp.BlueprintVersion) int {
		return cmp.Or(cmp.Compare(a.BlueprintID, b.BlueprintID), b.Version-a.Version)
	})
	return out, nil
}

func (s *Store) SetBlueprintProof(_ context.Context, blueprintID string, n int, p cp.ImageProof) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if v := s.version(blueprintID, n); v != nil {
		v.Proof = p
		return nil
	}
	b, ok := s.blueprints[blueprintID]
	if !ok || n != 0 {
		return cp.ErrNotFound
	}
	b.Proof = p
	s.blueprints[blueprintID] = b
	return nil
}

func (s *Store) DeleteAutomaticVersions(_ context.Context, blueprintID string, versions []int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.versions = slices.DeleteFunc(s.versions, func(v cp.BlueprintVersion) bool {
		return v.BlueprintID == blueprintID && v.Automatic && slices.Contains(versions, v.Version)
	})
	return nil
}

func (s *Store) DeleteBlueprintVersions(_ context.Context, blueprintID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.versions = slices.DeleteFunc(s.versions, func(v cp.BlueprintVersion) bool { return v.BlueprintID == blueprintID })
	return nil
}

func (s *Store) FailBuildingVersions(_ context.Context, log string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.versions {
		if v := &s.versions[i]; v.Status == cp.VersionBuilding {
			v.Status, v.Log = cp.VersionFailed, v.Log+log
		}
	}
	return nil
}

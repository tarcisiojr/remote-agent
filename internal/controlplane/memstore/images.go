package memstore

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"time"

	cp "remote-agents/internal/controlplane"
)

func (s *Store) SetVersionStatus(_ context.Context, blueprintID string, n int, from, to string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.version(blueprintID, n)
	if v == nil || v.Status != from {
		return false, nil
	}
	v.Status = to
	return true, nil
}

func (s *Store) ImageScans(context.Context) ([]cp.ImageScan, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := slices.SortedFunc(maps.Values(s.imageScans), func(a, b cp.ImageScan) int { return cmp.Compare(a.Digest, b.Digest) })
	for i := range out {
		out[i].Findings = nil
	}
	return out, nil
}

func (s *Store) ImageFindings(_ context.Context, digest string) ([]cp.ImageFinding, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.imageScans[digest].Findings), nil
}

func (s *Store) SaveImageScan(_ context.Context, scan cp.ImageScan) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.imageScans == nil {
		s.imageScans = map[string]cp.ImageScan{}
	}
	scan.RequestedAt = nil
	s.imageScans[scan.Digest] = scan
	return nil
}

func (s *Store) RequestImageScan(_ context.Context, digest string, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	scan, ok := s.imageScans[digest]
	if !ok {
		return cp.ErrNotFound
	}
	scan.RequestedAt = &at
	s.imageScans[digest] = scan
	return nil
}

func (s *Store) DeleteImageScan(_ context.Context, digest string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.imageScans, digest)
	return nil
}

func (s *Store) CreateImageException(_ context.Context, e cp.ImageException) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.exception(e.ID) != nil {
		return cp.ErrConflict
	}
	s.exceptions = append(s.exceptions, e)
	return nil
}

func (s *Store) exception(id string) *cp.ImageException {
	i := slices.IndexFunc(s.exceptions, func(e cp.ImageException) bool { return e.ID == id })
	if i < 0 {
		return nil
	}
	return &s.exceptions[i]
}

func (s *Store) ImageExceptions(context.Context) ([]cp.ImageException, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := slices.Clone(s.exceptions)
	slices.Reverse(out)
	return append([]cp.ImageException{}, out...), nil
}

func (s *Store) RevokeImageException(_ context.Context, id, by string, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.exception(id)
	if e == nil || !e.Active(at) {
		return cp.ErrNotFound
	}
	e.RevokedBy, e.RevokedAt = by, &at
	return nil
}

func (s *Store) MarkImageException(_ context.Context, id string, closed bool) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.exception(id)
	if e == nil {
		return false, nil
	}
	mark := &e.Noticed
	if closed {
		mark = &e.Closed
	}
	first := !*mark
	*mark = true
	return first, nil
}

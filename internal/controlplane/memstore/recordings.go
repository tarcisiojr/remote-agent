package memstore

import (
	"bytes"
	"cmp"
	"context"
	"slices"
	"time"

	cp "remote-agents/internal/controlplane"
)

// savedRecording é uma gravação com os pedaços dela.
type savedRecording struct {
	cp.Recording
	data [][]byte
}

// CreateRecording começa uma gravação.
func (s *Store) CreateRecording(_ context.Context, r cp.Recording) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, o := range s.recordings {
		if o.ID == r.ID || o.EndedAt == nil && o.SandboxID == r.SandboxID && o.Session == r.Session {
			return cp.ErrConflict
		}
	}
	r.Teams = append([]string{}, r.Teams...)
	s.recordings = append(s.recordings, &savedRecording{Recording: r})
	return nil
}

// recording acha a gravação; nil se ela não existe.
func (s *Store) recording(id string) *savedRecording {
	if i := slices.IndexFunc(s.recordings, func(r *savedRecording) bool { return r.ID == id }); i >= 0 {
		return s.recordings[i]
	}
	return nil
}

// AppendRecording guarda o próximo pedaço.
func (s *Store) AppendRecording(_ context.Context, id string, seq int, data []byte, size, durationMS int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.recording(id)
	if r == nil || r.EndedAt != nil || r.Chunks != seq {
		return cp.ErrConflict
	}
	r.data = append(r.data, bytes.Clone(data))
	r.Chunks, r.Bytes, r.DurationMS = r.Chunks+1, r.Bytes+size, max(r.DurationMS, durationMS)
	return nil
}

// EndRecording para a gravação.
func (s *Store) EndRecording(_ context.Context, id string, at time.Time, why cp.RecordingEnd) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.recording(id)
	if r == nil || r.EndedAt != nil {
		return false, nil
	}
	r.EndedAt, r.End = &at, why
	return true, nil
}

// Recordings traz as gravações, da mais nova para a mais antiga.
func (s *Store) Recordings(_ context.Context, f cp.RecordingFilter) ([]cp.Recording, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []cp.Recording{}
	for _, r := range s.recordings {
		if f.Matches(r.Recording) {
			out = append(out, r.Recording)
		}
	}
	slices.SortFunc(out, func(a, b cp.Recording) int { return cmp.Or(b.StartedAt.Compare(a.StartedAt), cmp.Compare(b.ID, a.ID)) })
	return out, nil
}

// RecordingChunk traz um pedaço.
func (s *Store) RecordingChunk(_ context.Context, id string, seq int) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.recording(id)
	if r == nil || seq < 0 || seq >= len(r.data) {
		return nil, cp.ErrNotFound
	}
	return bytes.Clone(r.data[seq]), nil
}

// RecordingBytes soma o tamanho das gravações da pessoa e o de todas.
func (s *Store) RecordingBytes(_ context.Context, ownerID string) (person, all int64, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.recordings {
		all += r.Bytes
		if r.OwnerID == ownerID {
			person += r.Bytes
		}
	}
	return person, all, nil
}

// DeleteRecording apaga a gravação e o conteúdo.
func (s *Store) DeleteRecording(_ context.Context, id string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	before := len(s.recordings)
	s.recordings = slices.DeleteFunc(s.recordings, func(r *savedRecording) bool { return r.ID == id })
	return len(s.recordings) < before, nil
}

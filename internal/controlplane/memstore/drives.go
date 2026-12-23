package memstore

import (
	"context"
	"slices"
	"time"

	cp "remote-agents/internal/controlplane"
)

func openDrive(f cp.DriveFilter) func(cp.SessionDrive) bool {
	is := func(want, got string) bool { return want == "" || want == got }
	return func(d cp.SessionDrive) bool {
		return d.EndedAt == nil && is(f.ID, d.ID) && is(f.SandboxID, d.SandboxID) && is(f.ShareID, d.ShareID)
	}
}

// PutSessionDrive dá o controle, ou troca o prazo do que o mesmo convite já tem.
func (s *Store) PutSessionDrive(_ context.Context, d cp.SessionDrive) (cp.SessionDrive, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.sandboxes[d.SandboxID]; !ok {
		return cp.SessionDrive{}, cp.ErrNotFound
	}
	i := slices.IndexFunc(s.drives, openDrive(cp.DriveFilter{SandboxID: d.SandboxID}))
	if i < 0 {
		s.drives = append(s.drives, d)
		return d, nil
	}
	if s.drives[i].ShareID != d.ShareID {
		return cp.SessionDrive{}, cp.ErrConflict
	}
	s.drives[i].ExpiresAt = d.ExpiresAt
	return s.drives[i], nil
}

// SessionDrives traz os controles que ainda não acabaram.
func (s *Store) SessionDrives(_ context.Context, f cp.DriveFilter) ([]cp.SessionDrive, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	match, out := openDrive(f), []cp.SessionDrive{}
	for _, d := range s.drives {
		if match(d) {
			out = append(out, d)
		}
	}
	return out, nil
}

// MarkDriveTyped anota a primeira tecla.
func (s *Store) MarkDriveTyped(_ context.Context, id string, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.drives, openDrive(cp.DriveFilter{ID: id}))
	if i < 0 {
		return cp.ErrNotFound
	}
	if s.drives[i].TypedAt == nil {
		s.drives[i].TypedAt = &at
	}
	return nil
}

// EndSessionDrives encerra os controles escolhidos.
func (s *Store) EndSessionDrives(_ context.Context, f cp.DriveFilter, at time.Time, reason string) ([]cp.SessionDrive, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	match, out := openDrive(f), []cp.SessionDrive{}
	for i := range s.drives {
		if match(s.drives[i]) {
			s.drives[i].EndedAt, s.drives[i].Reason = &at, reason
			out = append(out, s.drives[i])
		}
	}
	return out, nil
}

// SandboxDrivers são as pessoas que já digitaram na sandbox.
func (s *Store) SandboxDrivers(_ context.Context, sandboxID string) ([]cp.User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	typed := slices.DeleteFunc(slices.Clone(s.drives), func(d cp.SessionDrive) bool { return d.SandboxID != sandboxID || d.TypedAt == nil })
	slices.SortStableFunc(typed, func(a, b cp.SessionDrive) int { return a.TypedAt.Compare(*b.TypedAt) })
	out := []cp.User{}
	for _, d := range typed {
		if u, ok := s.users[d.UserID]; ok && !slices.ContainsFunc(out, func(o cp.User) bool { return o.ID == u.ID }) {
			out = append(out, cp.User{ID: u.ID, Name: u.Name, Email: u.Email})
		}
	}
	return out, nil
}

// CopySandboxDrivers leva o registro de quem digitou para a sandbox que continua o trabalho.
func (s *Store) CopySandboxDrivers(_ context.Context, from, to string, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, d := range slices.Clone(s.drives) {
		if d.SandboxID != from || d.TypedAt == nil {
			continue
		}
		d.ID, d.SandboxID = to+"/"+d.ID, to
		if d.EndedAt == nil {
			d.EndedAt, d.Reason = &at, "sandbox trocada"
		}
		if !slices.ContainsFunc(s.drives, func(o cp.SessionDrive) bool { return o.ID == d.ID }) {
			s.drives = append(s.drives, d)
		}
	}
	return nil
}

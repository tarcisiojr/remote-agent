package memstore

import (
	"context"
	"slices"
	"strings"
	"time"

	cp "remote-agents/internal/controlplane"
)

func (s *Store) CodeApps(context.Context) ([]cp.CodeApp, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]cp.CodeApp{}, s.codeApps...), nil
}

func (s *Store) CreateCodeApp(_ context.Context, a cp.CodeApp) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if slices.ContainsFunc(s.codeApps, func(o cp.CodeApp) bool { return o.ID == a.ID || o.BaseURL == a.BaseURL }) {
		return cp.ErrConflict
	}
	a.CreatedAt = time.Now().UTC()
	a.UpdatedAt = a.CreatedAt
	s.codeApps = append(s.codeApps, a)
	slices.SortFunc(s.codeApps, func(a, b cp.CodeApp) int { return strings.Compare(a.BaseURL, b.BaseURL) })
	return nil
}

func (s *Store) SetCodeAppSlug(_ context.Context, id, slug string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.codeApps, func(a cp.CodeApp) bool { return a.ID == id })
	if i < 0 {
		return cp.ErrNotFound
	}
	s.codeApps[i].Slug, s.codeApps[i].UpdatedAt = slug, time.Now().UTC()
	return nil
}

func (s *Store) SetCodeAppKey(_ context.Context, id, slug string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.codeApps, func(a cp.CodeApp) bool { return a.ID == id })
	if i < 0 {
		return cp.ErrNotFound
	}
	s.codeApps[i].HasKey, s.codeApps[i].Slug, s.codeApps[i].UpdatedAt = true, slug, time.Now().UTC()
	return nil
}

func (s *Store) AppRobots(context.Context) ([]cp.Connection, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []cp.Connection{}
	for _, c := range s.connections {
		if c.Auth == cp.AuthInstallation {
			out = append(out, c)
		}
	}
	return out, nil
}

func (s *Store) DeleteCodeApp(_ context.Context, id string) ([]cp.Connection, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.codeApps, func(a cp.CodeApp) bool { return a.ID == id })
	if i < 0 {
		return nil, cp.ErrNotFound
	}
	s.codeApps = slices.Delete(s.codeApps, i, i+1)
	conns := []cp.Connection{}
	for key, c := range s.connections {
		if c.AppID == id {
			c.Reconnect, c.UpdatedAt = cp.ReconnectAppGone, time.Now().UTC()
			s.connections[key] = c
			conns = append(conns, c)
		}
	}
	return conns, nil
}

func (s *Store) CodeAppUses(context.Context) (map[string]int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]int{}
	for _, c := range s.connections {
		if c.AppID != "" {
			out[c.AppID]++
		}
	}
	return out, nil
}

func (s *Store) SetReconnect(_ context.Context, connectionID, appID, reason string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.connections[connectionID]
	if !ok || c.AppID != appID || c.Reconnect != "" {
		return false, nil
	}
	c.Reconnect, c.UpdatedAt = reason, time.Now().UTC()
	s.connections[connectionID] = c
	return true, nil
}

func (s *Store) GrantInUse(_ context.Context, appID, username string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.connections {
		if c.AppID == appID && strings.EqualFold(c.Username, username) {
			return true, nil
		}
	}
	return false, nil
}

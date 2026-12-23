package storetest

import (
	"context"
	"time"

	cp "remote-agents/internal/controlplane"
)

func (f *Faulty) PutGroupMember(ctx context.Context, teamID, userID, provider string, role cp.TeamRole) error {
	return run(f, "PutGroupMember", func() error { return f.Store.PutGroupMember(ctx, teamID, userID, provider, role) })
}

func (f *Faulty) UnsureGroups(ctx context.Context, userID, provider string) error {
	return run(f, "UnsureGroups", func() error { return f.Store.UnsureGroups(ctx, userID, provider) })
}

func (f *Faulty) LoginGroups(ctx context.Context, provider string) (cp.LoginGroups, error) {
	return query(f, "LoginGroups", func() (cp.LoginGroups, error) { return f.Store.LoginGroups(ctx, provider) })
}

func (f *Faulty) PutLoginGroups(ctx context.Context, g cp.LoginGroups) error {
	return run(f, "PutLoginGroups", func() error { return f.Store.PutLoginGroups(ctx, g) })
}

func (f *Faulty) ClearGroupsProblem(ctx context.Context, provider string) error {
	return run(f, "ClearGroupsProblem", func() error { return f.Store.ClearGroupsProblem(ctx, provider) })
}

func (f *Faulty) RemoveGroupMember(ctx context.Context, teamID, userID, provider string) error {
	return run(f, "RemoveGroupMember", func() error { return f.Store.RemoveGroupMember(ctx, teamID, userID, provider) })
}

func (f *Faulty) NoteGroupsProblem(ctx context.Context, provider, problem string, at, since time.Time) (bool, error) {
	return query(f, "NoteGroupsProblem", func() (bool, error) { return f.Store.NoteGroupsProblem(ctx, provider, problem, at, since) })
}

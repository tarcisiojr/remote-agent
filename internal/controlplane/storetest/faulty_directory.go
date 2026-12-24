package storetest

import (
	"context"
	"time"

	cp "remote-agents/internal/controlplane"
)

func (f *Faulty) Directory(ctx context.Context, provider string) (cp.Directory, error) {
	return query(f, "Directory", func() (cp.Directory, error) { return f.Store.Directory(ctx, provider) })
}

func (f *Faulty) PutDirectory(ctx context.Context, d cp.Directory) error {
	return run(f, "PutDirectory", func() error { return f.Store.PutDirectory(ctx, d) })
}

func (f *Faulty) NoteDirectoryProblem(ctx context.Context, provider, problem string, at time.Time) error {
	return run(f, "NoteDirectoryProblem", func() error { return f.Store.NoteDirectoryProblem(ctx, provider, problem, at) })
}

func (f *Faulty) ClaimDirectoryNotice(ctx context.Context, provider, key string, at, since time.Time) (bool, error) {
	return query(f, "ClaimDirectoryNotice", func() (bool, error) { return f.Store.ClaimDirectoryNotice(ctx, provider, key, at, since) })
}

func (f *Faulty) ManagedAccounts(ctx context.Context, provider string) ([]string, error) {
	return query(f, "ManagedAccounts", func() ([]string, error) { return f.Store.ManagedAccounts(ctx, provider) })
}

func (f *Faulty) SweepDirectoryUsers(ctx context.Context, provider string, at time.Time, keepFor time.Duration, keep int) error {
	return run(f, "SweepDirectoryUsers", func() error { return f.Store.SweepDirectoryUsers(ctx, provider, at, keepFor, keep) })
}

func (f *Faulty) CreateDirectoryToken(ctx context.Context, t cp.DirectoryToken, secret string, until time.Time) error {
	return run(f, "CreateDirectoryToken", func() error { return f.Store.CreateDirectoryToken(ctx, t, secret, until) })
}

func (f *Faulty) FindDirectoryToken(ctx context.Context, secret string) (cp.DirectoryToken, error) {
	return query(f, "FindDirectoryToken", func() (cp.DirectoryToken, error) { return f.Store.FindDirectoryToken(ctx, secret) })
}

func (f *Faulty) ListDirectoryTokens(ctx context.Context, provider string) ([]cp.DirectoryToken, error) {
	return query(f, "ListDirectoryTokens", func() ([]cp.DirectoryToken, error) { return f.Store.ListDirectoryTokens(ctx, provider) })
}

func (f *Faulty) SetDirectoryTokenUsed(ctx context.Context, id string, at time.Time) error {
	return run(f, "SetDirectoryTokenUsed", func() error { return f.Store.SetDirectoryTokenUsed(ctx, id, at) })
}

func (f *Faulty) DeleteDirectoryToken(ctx context.Context, provider, id string) error {
	return run(f, "DeleteDirectoryToken", func() error { return f.Store.DeleteDirectoryToken(ctx, provider, id) })
}

func (f *Faulty) CreateDirectoryUser(ctx context.Context, u cp.DirectoryUser) (cp.DirectoryChange, error) {
	return query(f, "CreateDirectoryUser", func() (cp.DirectoryChange, error) { return f.Store.CreateDirectoryUser(ctx, u) })
}

func (f *Faulty) ChangeDirectoryUser(ctx context.Context, provider, id string, at time.Time, change func(*cp.DirectoryUser) error) (cp.DirectoryChange, error) {
	return query(f, "ChangeDirectoryUser", func() (cp.DirectoryChange, error) {
		return f.Store.ChangeDirectoryUser(ctx, provider, id, at, change)
	})
}

func (f *Faulty) FindDirectoryUsers(ctx context.Context, provider string, q cp.DirectoryQuery) (list []cp.DirectoryUser, total int, err error) {
	err = run(f, "FindDirectoryUsers", func() (err error) {
		list, total, err = f.Store.FindDirectoryUsers(ctx, provider, q)
		return err
	})
	return list, total, err
}

func (f *Faulty) MeetDirectory(ctx context.Context, provider, accountID, key string, at time.Time) (cp.DirectoryChange, error) {
	return query(f, "MeetDirectory", func() (cp.DirectoryChange, error) {
		return f.Store.MeetDirectory(ctx, provider, accountID, key, at)
	})
}

func (f *Faulty) ReleaseFromProvider(ctx context.Context, accountID string) error {
	return run(f, "ReleaseFromProvider", func() error { return f.Store.ReleaseFromProvider(ctx, accountID) })
}

package storetest

import (
	"context"
	"time"

	cp "remote-agents/internal/controlplane"
)

func (f *Faulty) CreateDirectoryGroup(ctx context.Context, g cp.DirectoryGroup) (cp.DirectoryGroupChange, error) {
	return query(f, "CreateDirectoryGroup", func() (cp.DirectoryGroupChange, error) { return f.Store.CreateDirectoryGroup(ctx, g) })
}

func (f *Faulty) ChangeDirectoryGroup(ctx context.Context, provider, id string, at time.Time, change func(*cp.DirectoryGroup) error) (cp.DirectoryGroupChange, error) {
	return query(f, "ChangeDirectoryGroup", func() (cp.DirectoryGroupChange, error) {
		return f.Store.ChangeDirectoryGroup(ctx, provider, id, at, change)
	})
}

func (f *Faulty) FindDirectoryGroups(ctx context.Context, provider string, q cp.DirectoryQuery) (list []cp.DirectoryGroup, total int, err error) {
	err = run(f, "FindDirectoryGroups", func() error {
		list, total, err = f.Store.FindDirectoryGroups(ctx, provider, q)
		return err
	})
	return list, total, err
}

func (f *Faulty) ReceivedGroups(ctx context.Context, provider string) ([]cp.ReceivedGroup, error) {
	return query(f, "ReceivedGroups", func() ([]cp.ReceivedGroup, error) { return f.Store.ReceivedGroups(ctx, provider) })
}

func (f *Faulty) GroupStanding(ctx context.Context, provider, accountID string) (cp.GroupStanding, error) {
	return query(f, "GroupStanding", func() (cp.GroupStanding, error) { return f.Store.GroupStanding(ctx, provider, accountID) })
}

func (f *Faulty) GroupGaps(ctx context.Context, provider, accountID string, limit int) ([]string, error) {
	return query(f, "GroupGaps", func() ([]string, error) { return f.Store.GroupGaps(ctx, provider, accountID, limit) })
}

func (f *Faulty) SetGroupAdmin(ctx context.Context, accountID, provider string, admin bool) error {
	return run(f, "SetGroupAdmin", func() error { return f.Store.SetGroupAdmin(ctx, accountID, provider, admin) })
}

func (f *Faulty) ReviewDirectory(ctx context.Context, provider string, limit int) (cp.DirectoryReview, error) {
	return query(f, "ReviewDirectory", func() (cp.DirectoryReview, error) { return f.Store.ReviewDirectory(ctx, provider, limit) })
}

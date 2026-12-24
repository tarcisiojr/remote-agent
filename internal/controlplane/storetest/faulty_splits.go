package storetest

import (
	"context"

	cp "remote-agents/internal/controlplane"
)

func (f *Faulty) PutSplit(ctx context.Context, s cp.Split) (int, error) {
	return query(f, "PutSplit", func() (int, error) { return f.Store.PutSplit(ctx, s) })
}

func (f *Faulty) StartPart(ctx context.Context, s cp.Split, sb cp.Sandbox, quota cp.Quota) error {
	return run(f, "StartPart", func() error { return f.Store.StartPart(ctx, s, sb, quota) })
}

func (f *Faulty) GetSplit(ctx context.Context, id string) (cp.Split, error) {
	return query(f, "GetSplit", func() (cp.Split, error) { return f.Store.GetSplit(ctx, id) })
}

func (f *Faulty) ListSplits(ctx context.Context, ownerID string) ([]cp.Split, error) {
	return query(f, "ListSplits", func() ([]cp.Split, error) { return f.Store.ListSplits(ctx, ownerID) })
}

func (f *Faulty) OpenSplits(ctx context.Context) ([]cp.Split, error) {
	return query(f, "OpenSplits", func() ([]cp.Split, error) { return f.Store.OpenSplits(ctx) })
}

func (f *Faulty) DeleteSplit(ctx context.Context, id string) error {
	return run(f, "DeleteSplit", func() error { return f.Store.DeleteSplit(ctx, id) })
}

package storetest

import (
	"context"
	"time"

	cp "remote-agents/internal/controlplane"
)

func (f *Faulty) SetTriggerPrints(ctx context.Context, id string, p *cp.TriggerPrints) error {
	return run(f, "SetTriggerPrints", func() error { return f.Store.SetTriggerPrints(ctx, id, p) })
}

func (f *Faulty) AddPrintPost(ctx context.Context, p cp.PrintPost, limit int, since, stale time.Time) (cp.PrintPost, error) {
	return query(f, "AddPrintPost", func() (cp.PrintPost, error) { return f.Store.AddPrintPost(ctx, p, limit, since, stale) })
}

func (f *Faulty) SendPrintPost(ctx context.Context, id, upload string, at time.Time) error {
	return run(f, "SendPrintPost", func() error { return f.Store.SendPrintPost(ctx, id, upload, at) })
}

func (f *Faulty) FinishPrintPost(ctx context.Context, id string, at time.Time) error {
	return run(f, "FinishPrintPost", func() error { return f.Store.FinishPrintPost(ctx, id, at) })
}

func (f *Faulty) DropPrintPost(ctx context.Context, id string) error {
	return run(f, "DropPrintPost", func() error { return f.Store.DropPrintPost(ctx, id) })
}

func (f *Faulty) PrintPosts(ctx context.Context, sandboxID string) ([]cp.PrintPost, error) {
	return query(f, "PrintPosts", func() ([]cp.PrintPost, error) { return f.Store.PrintPosts(ctx, sandboxID) })
}

func (f *Faulty) PrintImage(ctx context.Context, sandboxID, id string, since time.Time) (cp.Print, []byte, error) {
	if f.failing("PrintImage") {
		return cp.Print{}, nil, ErrInjected
	}
	return f.Store.PrintImage(ctx, sandboxID, id, since)
}

func (f *Faulty) GetTrigger(ctx context.Context, id string) (cp.Trigger, error) {
	return query(f, "GetTrigger", func() (cp.Trigger, error) { return f.Store.GetTrigger(ctx, id) })
}
